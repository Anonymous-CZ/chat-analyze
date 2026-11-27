//go:build windows

package wechat

import (
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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

	target := filepath.Join(dst, "wechat", safeName(acc.ID))
	w, err := archive.NewWriter(target, manifest)
	if err != nil {
		return nil, err
	}

	svc := s.newMediaService(acc, o)
	sessions, err := rd.Sessions()
	if err != nil {
		w.Abort()
		return nil, fmt.Errorf("读取会话列表失败: %w", err)
	}

	// 会话与成员先落盘：即使消息阶段中断，已导出的部分仍可浏览。
	for i := range sessions {
		if members, merr := rd.Members(sessions[i].ID); merr == nil && len(members) > 0 {
			sessions[i].Members = members
			sessions[i].MemberCount = len(members)
		}
		if err := w.WriteSession(sessions[i]); err != nil {
			w.Abort()
			return nil, err
		}
	}

	// 同一张表情会在会话里反复出现：按 md5 记下已处理结果，只下载一次。
	stickerCache := map[string]model.Attachment{}

	total := len(sessions)
	for i, ses := range sessions {
		if err := ctx.Err(); err != nil {
			w.Abort()
			return nil, err
		}
		p(model.Progress{Phase: "parse", Current: i + 1, Total: total, Message: ses.Title()})

		err := rd.Messages(ses.ID, func(m model.Message) error {
			s.attachMedia(w, svc, rd, &m, stickerCache)
			return w.WriteMessage(m)
		})
		if err != nil {
			// 单个会话失败不应中断整个导出：记录后继续，用户可在日志里定位。
			p(model.Progress{Phase: "parse", Current: i + 1, Total: total, Message: ses.Title(), Err: err.Error()})
		}
	}

	if svc.Failed > 0 {
		manifest.Extra["wechat:mediaFailed"] = fmt.Sprint(svc.Failed)
	}
	p(model.Progress{Phase: "done", Current: total, Total: total, Message: "导出完成"})

	final, err := w.Commit()
	if err != nil {
		return nil, err
	}
	return &final, nil
}

func isV4Dir(dir string) bool {
	st, err := os.Stat(filepath.Join(dir, "db_storage"))
	return err == nil && st.IsDir()
}

func safeName(s string) string {
	bad := `<>:"/\|?*`
	out := strings.Map(func(r rune) rune {
		if strings.ContainsRune(bad, r) || r < 32 {
			return '_'
		}
		return r
	}, s)
	return strings.Trim(out, ". ")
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
		files, _ := filepath.Glob(filepath.Join(srcMsg, "*.db"))
		for i, f := range files {
			dst := filepath.Join(dstMsg, filepath.Base(f))
			if err := sqlcipher.V3.DecryptFile(f, key, dst); err != nil {
				// xInfo.db 等未加密库：直接复制。
				_ = media.CopyTo(f, dst)
			}
			p(model.Progress{Phase: "decrypt", Current: i + 1, Total: len(files), Message: filepath.Base(f)})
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
	return media.NewService(o.FFmpegPath, key)
}

// attachMedia 把消息里的原始附件路径转换并写入归档。
func (s *Source) attachMedia(w *archive.Writer, svc *media.Service, rd reader, m *model.Message, stickerCache map[string]model.Attachment) {
	root := rd.Root()

	// 4.x 表情：内容不在本地明文缓存里，按消息自带的 aeskey + CDN 地址抓取。
	if m.Kind == model.KindSticker {
		s.attachSticker(w, svc, m, stickerCache)
	}

	// 3.x 语音：原始 silk 存在 MediaMSG 库里，需要按 svrId 取字节再转 MP3。
	if m.Kind == model.KindVoice {
		if vr, ok := rd.(*v3.Reader); ok {
			if svr := m.Extra["wechat:svrId"]; svr != "" {
				var id int64
				if _, err := fmt.Sscan(svr, &id); err == nil && id > 0 {
					if buf, verr := vr.VoiceData(id); verr == nil {
						if mp3, merr := media.SilkToMP3(buf); merr == nil {
							rel := media.AttachmentPath("voices", fmt.Sprintf("%s:%d", m.Account, id), ".mp3")
							if werr := w.WriteAttachmentBytes(rel, mp3); werr == nil {
								m.Attachments = append(m.Attachments, model.Attachment{
									Type: "voice", Path: rel, Mime: "audio/mpeg", Size: int64(len(mp3)),
								})
							}
						}
					}
				}
			}
		}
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
		abs := filepath.Join(root, filepath.FromSlash(a.Path))
		if _, err := os.Stat(abs); err != nil {
			continue
		}
		att, err := svc.Store(w, abs, a.Type)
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

// attachSticker 下载并解密 4.x 表情消息（XML 自带 aeskey 与 CDN 地址）。
//
// 4.x 的本地表情缓存（cache/<月>/Emoticon、business/emoticon）是加密的，且密钥
// 不等于消息里的 aeskey，无法离线还原；但消息本身带着密钥与地址，用
// AES-128-CBC 解开就能拿到明文 GIF（动图）或 wxgf（静帧，交给 ffmpeg）。
func (s *Source) attachSticker(sink media.Sink, svc *media.Service, m *model.Message, cache map[string]model.Attachment) {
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

	if att, done := cache[name]; done {
		if att.Path != "" {
			m.Attachments = append(m.Attachments, att)
		}
		return
	}
	key, err := hex.DecodeString(keyHex)
	if err != nil {
		cache[name] = model.Attachment{}
		svc.Failed++
		return
	}
	att, err := svc.StoreRemote(sink, rawURL, name, "sticker", key)
	if err != nil {
		// 失败不写附件，前端退回 [表情]；同时记住失败，避免同一张图反复重试。
		cache[name] = model.Attachment{}
		svc.Failed++
		return
	}
	cache[name] = att
	m.Attachments = append(m.Attachments, att)
}

// keyHex 仅用于诊断输出，绝不打印完整密钥。
func keyHex(k []byte) string {
	if len(k) < 4 {
		return "****"
	}
	return hex.EncodeToString(k[:2]) + "**"
}
