//go:build windows

package wechat

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/media"
	"github.com/chenz/chat-analyze/internal/model"
	"github.com/chenz/chat-analyze/internal/platform"
	"github.com/chenz/chat-analyze/internal/source"
	"github.com/chenz/chat-analyze/internal/source/wechat/keyring"
	"github.com/chenz/chat-analyze/internal/source/wechat/sqlcipher"
	"github.com/chenz/chat-analyze/internal/source/wechat/v3"
	"github.com/chenz/chat-analyze/internal/source/wechat/v4"
)

// voiceProvider 是「取语音字节」的包内契约：v3/v4 各自实现，导出层不感知版本。
//
// 之所以单独成接口而不是塞进 reader：语音只在微信系来源里存在，
// 后续新增来源不实现它也不会编译失败，导出层按类型断言降级即可。
type voiceProvider interface {
	// VoiceBytes 返回原始 SILK 字节与来源自带的转写文本（没有则为空串）。
	VoiceBytes(m model.Message) (silk []byte, transcript string, err error)
}

// voiceStats 累计语音处理结果，导出结束时写进 manifest 供用户核对。
//
// attachMedia 在多个 worker 里并发执行，必须用原子计数。
type voiceStats struct {
	missing     atomic.Int64 // 找不到音频 / 解码失败
	transcribed atomic.Int64 // 带转写文本的语音条数
}

// reader 是 v3/v4 读取器的共同接口，导出编排只依赖它。
type reader interface {
	Root() string
	Account() string
	Self() model.Member
	Sessions() ([]model.Session, error)
	Messages(sessionID string, fn func(model.Message) error) error
	Members(sessionID string) ([]model.Member, error)
	Close() error
}

// Export 把一个账号导出为标准归档。
func (s *Source) Export(ctx context.Context, acc model.Account, dst string, o model.ExportOptions, p source.ProgressFunc) (*archive.Manifest, error) {
	if p == nil {
		p = source.Nop
	}
	if acc.DataDir == "" {
		return nil, fmt.Errorf("账号 %s 缺少数据目录，请先执行 list 重新探测", acc.ID)
	}

	isV4 := isV4Dir(acc.DataDir)
	p(model.Progress{Phase: "keys", Message: "正在提取数据库密钥"})

	keys, err := s.resolveKeys(ctx, acc, isV4)
	if err != nil {
		return nil, err
	}

	return s.exportDatabases(ctx, acc, dst, o, p, isV4, keys)
}

func (s *Source) exportDatabases(ctx context.Context, acc model.Account, dst string, o model.ExportOptions, p source.ProgressFunc, isV4 bool, keys *keyring.Result) (*archive.Manifest, error) {
	if o.Boundary != nil {
		if err := o.Boundary(0, -1, 0); err != nil {
			return nil, err
		}
	}
	p(model.Progress{Phase: "decrypt", Message: "正在解密数据库"})
	workDir, cleanup, err := s.prepareDecrypted(acc, keys, isV4, p)
	if err != nil {
		return nil, err
	}
	defer cleanup()

	rd, err := openReader(acc, workDir, isV4)
	if err != nil {
		return nil, err
	}
	defer rd.Close()
	if o.Boundary != nil {
		if err := o.Boundary(0, -1, 0); err != nil {
			return nil, err
		}
	}

	manifest := archive.Manifest{
		Source:      "wechat",
		Account:     acc.ID,
		DisplayName: acc.DisplayName,
		AppVersion:  acc.Version,
		ToolVersion: toolVersion,
		// selfUid 落盘后，索引读取时可以复核 isSelf；判定规则出错也不用重新导出。
		SelfUID:    rd.Self().ID,
		ExportedAt: time.Now(),
		Full:       o.Full || !o.Incremental,
		Extra:      map[string]string{"wechat:kind": map[bool]string{true: "v4", false: "v3"}[isV4]},
	}

	// 按会话导出走「合并」：旧归档里的其它会话原样保留，只替换选中的这几个。
	merge := len(o.Sessions) > 0
	if merge {
		// 只覆盖了部分会话，不能声称「全量覆盖了旧数据」。
		manifest.Full = false
	}

	target := filepath.Join(dst, "wechat", archive.AccountDir(acc.ID))
	svc := s.newMediaService(acc, o)
	sessions, err := rd.Sessions()
	if err != nil {
		return nil, fmt.Errorf("读取会话列表失败: %w", err)
	}
	if legacy, ok := rd.(*v3.Reader); ok {
		if warning := legacy.GapWarning(); warning != "" {
			manifest.Extra["wechat:shardWarning"] = warning
			p(model.Progress{Phase: "parse", Err: warning})
		}
		manifest.Extra["wechat:shardCoverage"] = strings.Join(legacy.Coverage(), "\n")
		for _, line := range legacy.Coverage() {
			p(model.Progress{Phase: "parse", Message: line})
		}
	}
	if merge {
		sessions, err = filterSessions(sessions, o.Sessions)
		if err != nil {
			return nil, err
		}
	}

	if merge && len(sessions) != len(sessionSet(o.Sessions)) {
		return nil, errors.New("部分选中会话不存在，已停止合并")
	}
	for i := range sessions {
		if i%32 == 0 && o.Boundary != nil {
			if err := o.Boundary(0, -1, 0); err != nil {
				return nil, err
			}
		}
		if members, merr := rd.Members(sessions[i].ID); merr == nil && len(members) > 0 {
			sessions[i].Members = members
			sessions[i].MemberCount = len(members)
		}
	}
	cache := newStickerCache()
	voices := &voiceStats{}
	counts := map[string]int{}
	attachments, nextMediaEvent := 0, 200
	run := archive.SessionExport{Sessions: sessions, Progress: p, Read: rd.Messages, Process: func(w *archive.Writer, batch []model.Message) error {
		err := source.ProcessMediaBatch(ctx, o, w, batch, func(sink media.Sink, m *model.Message) { s.attachMedia(sink, svc, rd, m, cache, voices) }, func(m model.Message) error {
			attachments += len(m.Attachments)
			if attachments >= nextMediaEvent {
				nextMediaEvent += 200
				p(model.Progress{Phase: "media", Current: attachments, Message: fmt.Sprintf("已处理 %d 个附件", attachments)})
			}
			return w.WriteMessage(m)
		})
		// 断点中的计数与本轮新增数量相加。
		for k, n := range map[string]int{"wechat:voiceMissing": int(voices.missing.Load()), "wechat:voiceText": int(voices.transcribed.Load()), "wechat:mediaFailed": int(svc.Failures()), "wechat:mediaDeferred": int(svc.DeferredCount())} {
			if n > counts[k] {
				prev, _ := strconv.Atoi(manifest.Extra[k])
				manifest.Extra[k] = strconv.Itoa(prev + n - counts[k])
				counts[k] = n
			}
		}
		return err
	}}
	return run.WriteSessions(ctx, target, manifest, archive.MergeOptions{Enabled: merge, ReplaceSessions: sessionSet(o.Sessions)}, o)
}

func isV4Dir(dir string) bool {
	st, err := os.Stat(filepath.Join(dir, "db_storage"))
	return err == nil && st.IsDir()
}

// resolveKeys 取数据库密钥。已有的归档目录（已解密过）不需要密钥。
func (s *Source) resolveKeys(ctx context.Context, acc model.Account, isV4 bool) (*keyring.Result, error) {
	req := keyring.Request{
		IsV4:        isV4,
		PID:         acc.ProcessID,
		AccountName: acc.ID,
		Version:     acc.Version,
		UseCache:    true,
	}
	if isV4 {
		req.DBStorage = filepath.Join(acc.DataDir, "db_storage")
	} else {
		req.AccountDir = acc.DataDir
		if acc.ProcessID != 0 {
			if m, ok := platform.FindModule(acc.ProcessID, "WeChatWin.dll"); ok {
				req.DllBaseAddr, req.DllBaseSize = m.Base, m.Size
				req.Is64Bits = true
			}
		}
	}
	res, err := keyring.Resolve(req)
	if err != nil {
		hint := "微信未登录或数据未回盘"
		if !isV4 {
			hint = "请以管理员身份运行，或先用 wdb keys 排查"
		}
		return res, fmt.Errorf("提取数据库密钥失败（%s）：%w", hint, err)
	}
	return res, nil
}

// prepareDecrypted 把加密库解密到一个临时目录，返回该目录。
func (s *Source) prepareDecrypted(acc model.Account, keys *keyring.Result, isV4 bool, p source.ProgressFunc) (string, func(), error) {
	tmp, err := os.MkdirTemp("", "chat-analyze-wechat-*")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(tmp) }

	if !isV4 {
		key := keys.Keys[keyring.V3Rel]
		if len(key) == 0 {
			cleanup()
			return "", nil, fmt.Errorf("缺少 3.x 数据库密钥")
		}
		srcMsg := filepath.Join(acc.DataDir, "Msg")
		dstMsg := filepath.Join(tmp, "Msg")
		if err := os.MkdirAll(dstMsg, 0o755); err != nil {
			cleanup()
			return "", nil, err
		}
		files, err := v3.DatabaseFiles(srcMsg)
		if err != nil {
			cleanup()
			return "", nil, err
		}
		for i, rel := range files {
			src, dst := filepath.Join(srcMsg, rel), filepath.Join(dstMsg, rel)
			if err := prepareV3File(src, dst, key); err != nil {
				cleanup()
				return "", nil, fmt.Errorf("3.x 解密或复制 Msg/%s 失败，已停止导出: %w", filepath.ToSlash(rel), err)
			}
			p(model.Progress{Phase: "decrypt", Current: i + 1, Total: len(files), Message: "Msg/" + filepath.ToSlash(rel)})
		}
		return tmp, cleanup, nil
	}

	dbStorage := filepath.Join(acc.DataDir, "db_storage")
	dstRoot := filepath.Join(tmp, "db_storage")
	total := len(keys.Keys)
	i := 0
	for rel, key := range keys.Keys {
		i++
		src := filepath.Join(dbStorage, filepath.FromSlash(rel))
		dst := filepath.Join(dstRoot, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			continue
		}
		if err := sqlcipher.V4.DecryptFile(src, key, dst); err != nil {
			_ = media.CopyTo(src, dst)
		}
		p(model.Progress{Phase: "decrypt", Current: i, Total: total, Message: rel})
	}

	// 未在密钥映射里的 .db（新建的空库）原样复制，避免表缺失导致读取失败。
	_ = filepath.Walk(dbStorage, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() || !strings.HasSuffix(strings.ToLower(info.Name()), ".db") {
			return nil
		}
		rel, relErr := filepath.Rel(dbStorage, path)
		if relErr != nil {
			return nil
		}
		dst := filepath.Join(dstRoot, rel)
		if _, statErr := os.Stat(dst); statErr == nil {
			return nil
		}
		_ = os.MkdirAll(filepath.Dir(dst), 0o755)
		_ = media.CopyTo(path, dst)
		return nil
	})
	return tmp, cleanup, nil
}

// 仅明确标识为 SQLite 的明文库可直接复制，不把解密失败的密文当成可用数据库。
func prepareV3File(src, dst string, key []byte) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return err
	}
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	var header [16]byte
	_, err = io.ReadFull(f, header[:])
	f.Close()
	if err != nil {
		return err
	}
	if string(header[:]) == "SQLite format 3\x00" {
		return media.CopyTo(src, dst)
	}
	return sqlcipher.V3.DecryptFile(src, key, dst)
}

func openReader(acc model.Account, workDir string, isV4 bool) (reader, error) {
	if isV4 {
		return v4.OpenData(acc.DataDir, filepath.Join(workDir, "db_storage"))
	}
	return v3.OpenData(acc.DataDir, filepath.Join(workDir, "Msg"))
}

// newMediaService 构造媒体服务：4.x 需要额外推导图片 V2 密钥。
func (s *Source) newMediaService(acc model.Account, o model.ExportOptions) *media.Service {
	key := media.ImageKey{}
	if isV4Dir(acc.DataDir) {
		if aes, xor, err := media.DetectImageKey(acc.DataDir); err == nil {
			key = media.ImageKey{AES: aes, XOR: xor, OK: true}
		}
	}
	svc := media.NewService(o.FFmpegPath, key)
	svc.DeferImages = o.DeferImages
	return svc
}

// attachMedia 把消息里的原始附件路径转换并写入归档。
//
// 它会在并发管线的 worker 里被调用，因此：
//   - 只能通过 sink 写附件（由 lockedSink 串行化）；
//   - 读库操作仅限 v3 的 MediaMSG 句柄，不能碰正在分页的 MSG 连接（连接池为 1）。
func (s *Source) attachMedia(sink media.Sink, svc *media.Service, rd reader, m *model.Message,
	stickers *stickerCache, voices *voiceStats) {
	root := rd.Root()

	// 4.x 表情：内容不在本地明文缓存里，按消息自带的 aeskey + CDN 地址抓取。
	if m.Kind == model.KindSticker {
		s.attachSticker(sink, svc, m, stickers)
	}

	// 语音：v3 在 MediaMSG.db，v4 在 media_*.db 的 VoiceInfo 表。
	// 位置差异由各自 reader 的 VoiceBytes 吸收，这里只处理统一后的 SILK 字节。
	if m.Kind == model.KindVoice {
		s.attachVoice(sink, svc, rd, m, voices)
	}

	if len(m.Attachments) == 0 {
		return
	}
	out := make([]model.Attachment, 0, len(m.Attachments))
	for _, a := range m.Attachments {
		// 缩略图不单独入归档：原图已在本地，多存一份只增加体积。
		if a.Type == "thumb" {
			continue
		}
		// remote/ 是「只有 CDN 地址、本地没有文件」的占位（4.x 表情常见）：
		// 归档格式允许这种附件，导出后表情库会按 URL 下载，这里不能丢。
		if strings.HasPrefix(filepath.ToSlash(a.Path), "remote/") {
			out = append(out, a)
			continue
		}
		// 已经是归档内路径的附件（语音转 MP3 时直接写入归档）不需要再转换；
		// 若按源文件去 stat 会失败，表现为 MP3 在盘上但消息里没有语音。
		if strings.HasPrefix(filepath.ToSlash(a.Path), "attachments/") {
			out = append(out, a)
			continue
		}
		abs := filepath.Join(root, filepath.FromSlash(a.Path))
		if _, err := os.Stat(abs); err != nil {
			continue
		}
		att, err := svc.Store(sink, abs, a.Type)
		if err != nil && att.Path == "" {
			continue
		}
		if a.FileName != "" && att.FileName == "" {
			att.FileName = a.FileName
		}
		out = append(out, att)
	}
	m.Attachments = out
}

// attachVoice 取语音字节、转 MP3、写归档，并带上来源自带的转写文本。
//
// 失败只计数不中断导出：微信可能没有缓存这条语音（例如在手机上听过、PC 未落盘），
// 归档里该消息保留占位符，前端会显示「[语音未导出]」。
func (s *Source) attachVoice(sink media.Sink, svc *media.Service, rd reader, m *model.Message, stats *voiceStats) {
	// 转写可能来自消息 XML（微信 4.1），音频取不到时也要保留，所以先计数。
	hasTranscript := strings.TrimSpace(m.VoiceText) != ""
	if hasTranscript {
		stats.transcribed.Add(1)
	}

	vp, ok := rd.(voiceProvider)
	if !ok {
		return
	}
	silk, transcript, err := vp.VoiceBytes(*m)
	if err != nil {
		stats.missing.Add(1)
		svc.Fail()
		return
	}
	mp3, err := media.SilkToMP3(silk)
	if err != nil {
		stats.missing.Add(1)
		svc.Fail()
		return
	}
	rel := media.AttachmentPath("voices", voiceKey(*m), ".mp3")
	if err := sink.WriteAttachmentBytes(rel, mp3); err != nil {
		return
	}

	att := model.Attachment{
		Type: "voice", Path: rel, Mime: "audio/mpeg", Size: int64(len(mp3)),
	}
	if ms := voiceDurationMs(*m); ms > 0 {
		// 微信只给毫秒，归档统一存秒；不足 1 秒按 1 秒算，避免显示 0。
		att.Duration = (ms + 999) / 1000
	}
	m.Attachments = append(m.Attachments, att)

	// 少数版本把转写存在媒体库里（VoiceInfo 列）；消息 XML 已有的优先，避免覆盖。
	if t := strings.TrimSpace(transcript); t != "" && !hasTranscript {
		m.VoiceText = t
		stats.transcribed.Add(1)
	}
}

// voiceKey 生成稳定的归档文件名种子（同一语音重导得到同一路径）。
//
// v3 沿用「账号:svrId」，保持既有归档路径不变；v4 没有 svrId 时用消息 ID
// （分片名 + local_id），它在 source+account 内唯一。
func voiceKey(m model.Message) string {
	if svr := m.Extra["wechat:svrId"]; svr != "" {
		return fmt.Sprintf("%s:%s", m.Account, svr)
	}
	return m.Source + "|" + m.Account + "|" + m.ID
}

// voiceDurationMs 从来源写入的 Extra 里取语音时长（毫秒）。
func voiceDurationMs(m model.Message) int {
	raw := m.Extra["wechat:voiceMs"]
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// attachSticker 下载并解密 4.x 表情消息（XML 自带 aeskey 与 CDN 地址）。
//
// 4.x 的本地表情缓存（cache/<月>/Emoticon、business/emoticon）是加密的，且密钥
// 不等于消息里的 aeskey，无法离线还原；但消息本身带着密钥与地址，用
// AES-128-CBC 解开就能拿到明文 GIF（动图）或 wxgf（静帧，交给 ffmpeg）。
func (s *Source) attachSticker(sink media.Sink, svc *media.Service, m *model.Message, cache *stickerCache) {
	if m.Extra == nil {
		return
	}
	rawURL := m.Extra["wechat:stickerUrl"]
	keyHex := m.Extra["wechat:stickerKey"]
	name := m.Extra["wechat:stickerMd5"]
	// 密钥只在本函数内使用，不写进归档。
	delete(m.Extra, "wechat:stickerUrl")
	delete(m.Extra, "wechat:stickerKey")
	delete(m.Extra, "wechat:stickerMd5")
	if len(m.Extra) == 0 {
		m.Extra = nil
	}
	if rawURL == "" || len(keyHex) != 32 || name == "" || len(m.Attachments) > 0 {
		return
	}

	if att, done := cache.get(name); done {
		if att.Path != "" {
			m.Attachments = append(m.Attachments, att)
		}
		return
	}
	key, err := hex.DecodeString(keyHex)
	if err != nil {
		cache.put(name, model.Attachment{})
		svc.Fail()
		return
	}
	att, err := svc.StoreRemote(sink, rawURL, name, "sticker", key)
	if err != nil {
		// 失败不写附件，前端退回 [表情]；同时记住失败，避免同一张图反复重试。
		cache.put(name, model.Attachment{})
		svc.Fail()
		return
	}
	cache.put(name, att)
	m.Attachments = append(m.Attachments, att)
}

// stickerCache 是跨会话共享的表情去重表。
//
// 并发管线里多个 worker 会同时读写，必须加锁；同一张表情若在两个 worker 里
// 同时未命中，可能各自下载一次，但落盘路径相同且由 lockedSink 串行化，
// 结果仍然正确（只是多花一次流量）。
type stickerCache struct {
	mu sync.Mutex
	m  map[string]model.Attachment
}

func newStickerCache() *stickerCache {
	return &stickerCache{m: map[string]model.Attachment{}}
}

func (c *stickerCache) get(name string) (model.Attachment, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	att, ok := c.m[name]
	return att, ok
}

func (c *stickerCache) put(name string, att model.Attachment) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[name] = att
}

// filterSessions 按用户勾选的会话 ID 过滤，保持读库时的原始顺序。
//
// 一个都没匹配到通常意味着会话已被删除或换了账号，必须报错而不是
// 静默产出一份空归档。
func filterSessions(sessions []model.Session, want []string) ([]model.Session, error) {
	keep := make(map[string]bool, len(want))
	for _, id := range want {
		keep[id] = true
	}
	out := make([]model.Session, 0, len(want))
	for _, ses := range sessions {
		if keep[ses.ID] {
			out = append(out, ses)
			delete(keep, ses.ID)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("选中的会话都不存在，请重新检测后再试")
	}
	return out, nil
}

// sessionSet 把勾选的会话 ID 转成集合，供合并写入替换旧会话。
func sessionSet(ids []string) map[string]bool {
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id != "" {
			out[id] = true
		}
	}
	return out
}

// keyHex 仅用于诊断输出，绝不打印完整密钥。
func keyHex(k []byte) string {
	if len(k) < 4 {
		return "****"
	}
	return hex.EncodeToString(k[:2]) + "**"
}
