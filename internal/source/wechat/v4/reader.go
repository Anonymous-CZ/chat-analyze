// Package v4 读取微信 4.x（Weixin.exe）已解密的数据目录。
//
// 结构与 3.x 的差异：
//   - 会话在 session.db 的 SessionTable
//   - 每个会话的消息在 Msg_<md5(username)> 表，且可能分散在多个 message_N.db 分片
//   - 发送人通过 Msg.real_sender_id 关联 Name2Id 的 rowid
//   - message_content 可能是 zstd 压缩（魔数 28 b5 2f fd）
//
// 本包只读已解密的 SQLite 与原始附件，不接触进程内存，也不决定归档布局。
package v4

import (
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/chenz/chat-analyze/internal/model"
)

// Reader 是一个已解密账号的数据读取器。
type Reader struct {
	root      string // 原始账号目录（附件在 root/msg 下）
	dbStorage string
	account   string

	session *sql.DB
	contact *sql.DB
	// msgShards 是 message_0.db / message_1.db …：4.x 会把同一张 Msg_ 表
	// 按时间拆到多个库里，local_id 只在单个分片内唯一。
	msgShards []msgShard
	// mediaShards 是 media_0.db / media_1.db …：语音 BLOB 存在 VoiceInfo 表里，
	// 不在文件系统。只有第一次遇到语音消息时才扫索引（见 voice.go）。
	mediaShards []mediaShard

	// 语音索引：svr_id → 行、会话+local_id → 行、会话+create_time → 行。
	// 首次用到语音时由 sync.Once 建立，之后只读，worker 可并发查询。
	voiceOnce    sync.Once
	voiceBySvr   map[int64]voiceRef
	voiceByLocal map[string]voiceRef
	voiceByTime  map[string][]voiceRef

	self model.Member

	userMu    sync.RWMutex
	userCache map[string]model.Member
	userMiss  map[string]bool

	// 附件目录列表缓存：同一月份目录会被大量消息命中，重复 ReadDir 是主要瓶颈。
	attachMu    sync.RWMutex
	attachCache map[string][]string

	// 收藏表情的 md5 → CDN 地址，首次用到时从 emoticon.db 读。
	stickerOnce sync.Once
	stickerURLs map[string]string
}

// Open 打开 <accountDir>/db_storage。
//
// accountDir 形如 Documents\xwechat_files\wxid_xxx_95d8，
// 账号标识保留目录名（含 4 位后缀），因为它同时是数据目录的唯一标识。
func Open(accountDir string) (*Reader, error) {
	return OpenData(accountDir, filepath.Join(accountDir, "db_storage"))
}

// OpenData 同时指定「附件根目录」与「已解密数据库目录」。
//
// 导出时数据库会被解密到临时目录，而附件仍在原始账号目录，
// 因此两者必须分开传入，不能假设它们在同一棵树下。
func OpenData(root, dbStorage string) (*Reader, error) {
	if st, err := os.Stat(dbStorage); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("%s 下没有 db_storage", dbStorage)
	}

	r := &Reader{
		root:        root,
		dbStorage:   dbStorage,
		account:     filepath.Base(filepath.Clean(root)),
		userCache:   map[string]model.Member{},
		userMiss:    map[string]bool{},
		attachCache: map[string][]string{},
	}

	var err error
	if r.session, err = openDB(filepath.Join(dbStorage, "session", "session.db")); err != nil {
		return nil, fmt.Errorf("打开 session.db 失败: %w", err)
	}
	if r.contact, err = openDB(filepath.Join(dbStorage, "contact", "contact.db")); err != nil {
		r.Close()
		return nil, fmt.Errorf("打开 contact.db 失败: %w", err)
	}

	msgDir := filepath.Join(dbStorage, "message")
	entries, err := os.ReadDir(msgDir)
	if err != nil {
		r.Close()
		return nil, fmt.Errorf("读取 message 目录失败: %w", err)
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			continue
		}
		lower := strings.ToLower(name)
		if !strings.HasSuffix(lower, ".db") {
			continue
		}
		switch {
		case strings.HasPrefix(lower, "message_"):
			db, err := openDB(filepath.Join(msgDir, name))
			if err != nil {
				continue
			}
			r.msgShards = append(r.msgShards, msgShard{db: db, name: name})
		case strings.HasPrefix(lower, "media"):
			db, err := openDB(filepath.Join(msgDir, name))
			if err != nil {
				continue
			}
			r.mediaShards = append(r.mediaShards, mediaShard{db: db, name: name})
		}
	}

	// 少数版本把媒体库放在 db_storage/media/ 下，而不是 message/media_*.db。
	mediaDir := filepath.Join(dbStorage, "media")
	if entries, mErr := os.ReadDir(mediaDir); mErr == nil {
		for _, e := range entries {
			name := e.Name()
			if e.IsDir() || !strings.HasSuffix(strings.ToLower(name), ".db") {
				continue
			}
			db, err := openDB(filepath.Join(mediaDir, name))
			if err != nil {
				continue
			}
			r.mediaShards = append(r.mediaShards, mediaShard{db: db, name: name})
		}
	}

	r.self = r.resolveSelf()
	return r, nil
}

func openDB(path string) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	// 只读打开：导出目录可能被用户同时浏览，绝不能写坏。
	db, err := sql.Open("sqlite3", path+"?mode=ro&_busy_timeout=5000")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// Close 释放全部句柄。
func (r *Reader) Close() error {
	for _, shard := range r.msgShards {
		_ = shard.db.Close()
	}
	for _, shard := range r.mediaShards {
		_ = shard.db.Close()
	}
	if r.contact != nil {
		_ = r.contact.Close()
	}
	if r.session != nil {
		_ = r.session.Close()
	}
	return nil
}

// Root 返回原始账号目录，导出层据此解析附件绝对路径。
func (r *Reader) Root() string { return r.root }

// StickerURL 返回收藏/自建表情 md5 对应的 CDN 地址，查不到返回空串。
//
// 4.x 的本地表情缓存（cache\<月>\Emoticon、business\emoticon）是加密的，密钥不在
// emoticon.db 里；能离线还原的只有「收藏表情」——emoticon.db 的
// kNonStoreEmoticonTable 记了它们的 cdn_url，导出层据此挂 remote/ 占位附件，
// 再由表情库按地址下载。
func (r *Reader) StickerURL(md5 string) string {
	r.stickerOnce.Do(func() {
		r.stickerURLs = loadEmoticonURLs(filepath.Join(r.dbStorage, "emoticon", "emoticon.db"))
	})
	return r.stickerURLs[strings.ToLower(strings.TrimSpace(md5))]
}

// loadEmoticonURLs 读取 md5 → cdn_url（缺失时退回 thumb_url）。
func loadEmoticonURLs(dbPath string) map[string]string {
	out := map[string]string{}
	if _, err := os.Stat(dbPath); err != nil {
		return out
	}
	db, err := openDB(dbPath)
	if err != nil {
		return out
	}
	defer db.Close()

	rows, err := db.Query(`select ifnull(md5,''), ifnull(cdn_url,''), ifnull(thumb_url,'') from kNonStoreEmoticonTable`)
	if err != nil {
		return out
	}
	defer rows.Close()

	for rows.Next() {
		var md5, cdn, thumb string
		if err := rows.Scan(&md5, &cdn, &thumb); err != nil {
			continue
		}
		md5 = strings.ToLower(strings.TrimSpace(md5))
		if md5 == "" {
			continue
		}
		u := strings.TrimSpace(cdn)
		if u == "" {
			u = strings.TrimSpace(thumb)
		}
		if u == "" {
			continue
		}
		out[md5] = u
	}
	if err := rows.Err(); err != nil {
		return out
	}
	return out
}

// Account 返回账号标识。
func (r *Reader) Account() string { return r.account }

// Self 返回本人信息。
func (r *Reader) Self() model.Member { return r.self }

func (r *Reader) resolveSelf() model.Member {
	// 4.x 账号目录形如 wxid_xxx_95d8，messages 里 Name2Id.user_name 存的是
	// 去掉后缀的真实 wxid。这里必须先按真实 wxid 查联系人，再退到目录名。
	//
	// 不能拿 userInfo 的返回值来判断「联系人是否存在」：userInfo 查不到时
	// 会把 userName 兜底成 Name，永远非空，会导致 self.ID 带着 _95d8 后缀，
	// 于是一条消息都匹配不上（所有气泡都跑到左边）。
	var ids []string
	if real, ok := realWxID(r.account); ok {
		ids = append(ids, real)
	}
	if len(ids) == 0 {
		ids = append(ids, r.account)
	}

	for _, id := range ids {
		if m, ok := r.contactInfo(id); ok {
			m.ID = id
			m.IsSelf = true
			return m
		}
	}

	id := r.account
	if real, ok := realWxID(r.account); ok {
		id = real
	}
	return model.Member{ID: id, Name: r.account, IsSelf: true}
}

// realWxID 从 4.x 账号目录名（wxid_xxx_95d8）还原真实 wxid。
func realWxID(account string) (string, bool) {
	if !strings.HasPrefix(strings.ToLower(account), "wxid_") {
		return "", false
	}
	if i := strings.LastIndex(account, "_"); i > 0 && len(account)-i-1 == 4 {
		return account[:i], true
	}
	return "", false
}

// userInfo 从 contact 表读取一个人；不存在时返回仅含 ID 的最小记录。
func (r *Reader) userInfo(userName string) model.Member {
	if m, ok := r.contactInfo(userName); ok {
		return m
	}
	if userName == "" {
		return model.Member{}
	}
	return model.Member{ID: userName, Name: userName}
}

// contactInfo 只在 contact 表确实有这一行时才返回 ok=true。
func (r *Reader) contactInfo(userName string) (model.Member, bool) {
	if userName == "" {
		return model.Member{}, false
	}
	r.userMu.RLock()
	if m, ok := r.userCache[userName]; ok {
		r.userMu.RUnlock()
		return m, true
	}
	if r.userMiss[userName] {
		r.userMu.RUnlock()
		return model.Member{}, false
	}
	r.userMu.RUnlock()

	m := model.Member{ID: userName}
	var alias, remark, nick, small, big string
	err := r.contact.QueryRow(
		`select ifnull(alias,''), ifnull(remark,''), ifnull(nick_name,''),
		        ifnull(small_head_url,''), ifnull(big_head_url,'')
		 from contact where username=? limit 1;`, userName).
		Scan(&alias, &remark, &nick, &small, &big)
	if err != nil {
		// 群成员退群后 contact 里没有记录：缓存未命中，避免每条消息都查一次。
		r.userMu.Lock()
		r.userMiss[userName] = true
		r.userMu.Unlock()
		return model.Member{}, false
	}
	m.Name = nick
	m.Remark = remark
	if m.Name == "" {
		m.Name = alias
	}
	if m.Name == "" {
		m.Name = userName
	}
	// 头像：优先本地导出文件，其次 CDN 地址（前端可显示，离线时降级为字母头像）
	if big != "" {
		m.Avatar = big
	} else {
		m.Avatar = small
	}

	r.userMu.Lock()
	r.userCache[userName] = m
	r.userMu.Unlock()
	return m, true
}

// Sessions 返回全部会话（按最后消息时间倒序）。
func (r *Reader) Sessions() ([]model.Session, error) {
	rows, err := r.session.Query(
		`select ifnull(username,''), ifnull(summary,''), ifnull(last_timestamp,0),
		        ifnull(last_msg_type,0), ifnull(last_msg_sub_type,0)
		 from SessionTable where last_timestamp > 0
		 order by last_timestamp desc;`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.Session
	for rows.Next() {
		var username, summary string
		var ts, lastType, lastSub int64
		if err := rows.Scan(&username, &summary, &ts, &lastType, &lastSub); err != nil {
			continue
		}
		if username == "" {
			continue
		}
		info := r.userInfo(username)
		s := model.Session{
			ID:       username,
			Source:   "wechat",
			Account:  r.account,
			Name:     info.Name,
			Remark:   info.Remark,
			Type:     sessionType(username),
			LastAt:   unixTime(ts),
			LastKind: kindOfSession(int(lastType), int(lastSub)),
			LastText: summary,
			Avatar:   avatarRel(info.Avatar),
		}
		if s.Name == "" {
			s.Name = username
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func sessionType(username string) model.SessionType {
	switch {
	case strings.HasSuffix(username, "@chatroom"):
		return model.SessionGroup
	case strings.HasPrefix(username, "gh_"):
		return model.SessionOfficial
	case username == "filehelper", strings.HasPrefix(username, "weixin"):
		return model.SessionSystem
	}
	return model.SessionPrivate
}

// Members 返回群成员（单聊返回空）。
func (r *Reader) Members(roomID string) ([]model.Member, error) {
	if !strings.HasSuffix(roomID, "@chatroom") {
		return nil, nil
	}
	rows, err := r.contact.Query(
		`select ifnull(c.username,''), ifnull(c.nick_name,''), ifnull(c.remark,''), ifnull(c.big_head_url,'')
		 from chatroom_member m
		 join contact room on m.room_id = room.id
		 join contact c on m.member_id = c.id
		 where room.username = ?;`, roomID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.Member
	for rows.Next() {
		var id, nick, remark, big string
		if err := rows.Scan(&id, &nick, &remark, &big); err != nil {
			continue
		}
		name := nick
		if name == "" {
			name = id
		}
		out = append(out, model.Member{
			ID:     id,
			Name:   name,
			Remark: remark,
			Avatar: avatarRel(big),
			IsSelf: id == r.self.ID,
		})
	}
	return out, rows.Err()
}

// msgShard 是一个消息库分片。name 会进消息 ID：local_id 只在分片内唯一。
type msgShard struct {
	db   *sql.DB
	name string
}

// mediaShard 是一个媒体库分片（语音 BLOB 在 VoiceInfo 表里）。
type mediaShard struct {
	db   *sql.DB
	name string
}

// sessionHash 与会话表名同构：Msg_<md5(会话 ID)>。
// 语音关联也复用它，避免两处各算一遍哈希。
func sessionHash(userName string) string {
	//nolint:gosec // md5 只用于复刻微信的表名规则，不承担安全职责
	sum := md5.Sum([]byte(userName))
	return hex.EncodeToString(sum[:])
}

// SessionHash 暴露会话表名哈希（Msg_<hash>），供诊断探针复用。
//
// 正常导出不经过这里；单独导出是因为 md5 规则必须与读写两侧完全一致。
func SessionHash(userName string) string { return sessionHash(userName) }

// msgTable 定位会话的消息表及其所在分片。
func (r *Reader) msgTable(userName string) (string, []msgShard) {
	table := "Msg_" + sessionHash(userName)
	var hits []msgShard
	for _, shard := range r.msgShards {
		var cnt int
		if err := shard.db.QueryRow(`select count(*) from sqlite_master where type='table' and name=?;`, table).Scan(&cnt); err != nil {
			continue
		}
		if cnt > 0 {
			hits = append(hits, shard)
		}
	}
	return table, hits
}

// avatarRel 把头像 URL 归一：HTTP 地址原样保留，空值返回空串。
func avatarRel(url string) string {
	if strings.HasPrefix(url, "http") {
		return url
	}
	return ""
}
