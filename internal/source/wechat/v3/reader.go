// Package v3 读取微信 3.x（WeChat.exe）已解密的数据目录。
//
// 3.x 的结构：
//   - MicroMsg.db：Contact（联系人）、Session（会话）
//   - MSG0.db … MSG9.db：MSG 表，所有会话混在同一张表，用 StrTalker 区分
//   - MediaMSG0.db …：Media 表存语音原始 silk
//   - FileStorage/：Cache、Image、MsgAttach、Video、File、Voice、HeadImage
//
// 与 4.x 的差异集中在「表结构」与「附件定位」；归一化后的 model 完全一致。
package v3

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/chenz/chat-analyze/internal/model"
)

// Reader 是一个已解密 3.x 账号的数据读取器。
type Reader struct {
	root    string
	account string

	core  *sql.DB   // MicroMsg.db
	msg   []*sql.DB // MSG*.db
	media []*sql.DB // MediaMSG*.db

	self model.Member

	userMu    sync.RWMutex
	userCache map[string]model.Member

	attachMu    sync.RWMutex
	attachCache map[string][]string

	// voiceIndex: MsgSvrID -> Media.db 中的库与 key
	voiceOnce sync.Once
	voiceMu   sync.RWMutex
	voiceIdx  map[int64]voiceRef
}

type voiceRef struct {
	db  *sql.DB
	key string
}

// Open 打开解密后的 3.x 账号目录（含 Msg/ 与 FileStorage/）。
func Open(accountDir string) (*Reader, error) {
	return OpenData(accountDir, filepath.Join(accountDir, "Msg"))
}

// OpenData 同时指定「附件根目录」与「已解密数据库目录」。
//
// 导出时数据库会被解密到临时目录，而 FileStorage 仍在原始账号目录。
func OpenData(root, msgDir string) (*Reader, error) {
	if st, err := os.Stat(msgDir); err != nil || !st.IsDir() {
		return nil, fmt.Errorf("%s 下没有 Msg 目录", msgDir)
	}

	r := &Reader{
		root:        root,
		account:     filepath.Base(filepath.Clean(root)),
		userCache:   map[string]model.Member{},
		attachCache: map[string][]string{},
	}

	var err error
	if r.core, err = openRO(filepath.Join(msgDir, "MicroMsg.db")); err != nil {
		return nil, fmt.Errorf("打开 MicroMsg.db 失败: %w", err)
	}

	entries, err := os.ReadDir(msgDir)
	if err != nil {
		r.Close()
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	for _, name := range names {
		upper := strings.ToUpper(name)
		switch {
		case strings.HasPrefix(upper, "MSG") && strings.HasSuffix(upper, ".DB"):
			if db, e := openRO(filepath.Join(msgDir, name)); e == nil {
				r.msg = append(r.msg, db)
			}
		case strings.HasPrefix(upper, "MEDIAMSG") && strings.HasSuffix(upper, ".DB"):
			if db, e := openRO(filepath.Join(msgDir, name)); e == nil {
				r.media = append(r.media, db)
			}
		}
	}
	if len(r.msg) == 0 {
		r.Close()
		return nil, fmt.Errorf("%s 下没有 MSG*.db", msgDir)
	}

	r.self = r.resolveSelf()
	return r, nil
}

func openRO(path string) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", path+"?mode=ro&_busy_timeout=5000")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// Close 释放全部句柄。
func (r *Reader) Close() error {
	for _, db := range r.msg {
		_ = db.Close()
	}
	for _, db := range r.media {
		_ = db.Close()
	}
	if r.core != nil {
		_ = r.core.Close()
	}
	return nil
}

// Root 返回原始账号目录。
func (r *Reader) Root() string { return r.root }

// Account 返回账号标识。
func (r *Reader) Account() string { return r.account }

// Self 返回本人信息。
func (r *Reader) Self() model.Member { return r.self }

func (r *Reader) resolveSelf() model.Member {
	var user string
	if err := r.core.QueryRow(`select ifnull(UserName,'') from Contact where Type=3 limit 1;`).Scan(&user); err == nil && user != "" {
		if m := r.userInfo(user); m.Name != "" {
			return m
		}
	}
	return model.Member{ID: r.account, Name: r.account, IsSelf: true}
}

// userInfo 从 Contact 表读取一个人。
func (r *Reader) userInfo(userName string) model.Member {
	if userName == "" {
		return model.Member{}
	}
	r.userMu.RLock()
	if m, ok := r.userCache[userName]; ok {
		r.userMu.RUnlock()
		return m
	}
	r.userMu.RUnlock()

	m := model.Member{ID: userName}
	var nick, remark, alias string
	err := r.core.QueryRow(
		`select ifnull(NickName,''), ifnull(Remark,''), ifnull(Alias,'')
		 from Contact where UserName=? limit 1;`, userName).
		Scan(&nick, &remark, &alias)
	if err == nil {
		m.Name = nick
		m.Remark = remark
		if m.Name == "" {
			m.Name = alias
		}
	}
	if m.Name == "" {
		m.Name = userName
	}

	r.userMu.Lock()
	r.userCache[userName] = m
	r.userMu.Unlock()
	return m
}

// Sessions 返回会话列表。
//
// 优先用 Session 表（有最后一条消息摘要），缺失时退化为对 MSG 表做聚合，
// 保证在没有 Session 表的旧版本上仍能列出会话。
func (r *Reader) Sessions() ([]model.Session, error) {
	if list, err := r.sessionsFromTable(); err == nil && len(list) > 0 {
		return list, nil
	}
	return r.sessionsFromMessages()
}

func (r *Reader) sessionsFromTable() ([]model.Session, error) {
	rows, err := r.core.Query(
		`select ifnull(strUsrName,''), ifnull(nTime,0), ifnull(strContent,''), ifnull(nMsgType,0)
		 from Session where nTime > 0 order by nTime desc;`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.Session
	for rows.Next() {
		var user, text string
		var ts, msgType int64
		if err := rows.Scan(&user, &ts, &text, &msgType); err != nil || user == "" {
			continue
		}
		out = append(out, r.buildSession(user, ts, text, int(msgType), 0))
	}
	return out, rows.Err()
}

func (r *Reader) sessionsFromMessages() ([]model.Session, error) {
	seen := map[string]bool{}
	var out []model.Session
	for _, db := range r.msg {
		rows, err := db.Query(
			`select ifnull(StrTalker,''), max(CreateTime)
			 from MSG where StrTalker is not null group by StrTalker;`)
		if err != nil {
			continue
		}
		for rows.Next() {
			var user string
			var ts int64
			if err := rows.Scan(&user, &ts); err != nil || user == "" || seen[user] {
				continue
			}
			seen[user] = true
			out = append(out, r.buildSession(user, ts, "", 0, 0))
		}
		// 循环内不能 defer：单连接池下 defer 会把连接占到函数结束。
		err = rows.Err()
		//nolint:sqlclosecheck // 循环内不能 defer：连接池只有 1 个连接，defer 会把它占到函数结束
		rows.Close()
		if err != nil {
			continue
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastAt.After(out[j].LastAt) })
	return out, nil
}

func (r *Reader) buildSession(user string, ts int64, text string, msgType, subType int) model.Session {
	info := r.userInfo(user)
	s := model.Session{
		ID:       user,
		Source:   "wechat",
		Account:  r.account,
		Name:     info.Name,
		Remark:   info.Remark,
		Type:     sessionType(user),
		LastAt:   unixTime(ts),
		LastText: text,
		LastKind: kindOfSession(msgType, subType),
	}
	if s.Name == "" {
		s.Name = user
	}
	if head := r.headImage(user); head != "" {
		s.Avatar = head
	}
	return s
}

func sessionType(user string) model.SessionType {
	switch {
	case strings.HasSuffix(user, "@chatroom"):
		return model.SessionGroup
	case strings.HasPrefix(user, "gh_"):
		return model.SessionOfficial
	case user == "filehelper":
		return model.SessionSystem
	}
	return model.SessionPrivate
}

// headImage 返回导出的头像相对路径（存在才返回）。
func (r *Reader) headImage(user string) string {
	rel := filepath.ToSlash(filepath.Join("FileStorage", "HeadImage", user+".headimg"))
	if st, err := os.Stat(filepath.Join(r.root, filepath.FromSlash(rel))); err == nil && !st.IsDir() {
		return rel
	}
	return ""
}

// Members 返回群成员。
func (r *Reader) Members(roomID string) ([]model.Member, error) {
	if !strings.HasSuffix(roomID, "@chatroom") {
		return nil, nil
	}
	var chatRoomData string
	if err := r.core.QueryRow(`select ifnull(ChatRoomData,'') from Contact where UserName=? limit 1;`, roomID).Scan(&chatRoomData); err != nil {
		return nil, nil
	}
	var out []model.Member
	for _, id := range strings.Split(chatRoomData, "^G") {
		id = strings.TrimSpace(strings.SplitN(id, "^", 2)[0])
		if id == "" || id == roomID {
			continue
		}
		info := r.userInfo(id)
		out = append(out, model.Member{
			ID:     id,
			Name:   info.Name,
			Remark: info.Remark,
			IsSelf: id == r.self.ID,
		})
	}
	return out, nil
}

func (r *Reader) listDir(relDir string) []string {
	r.attachMu.RLock()
	names, ok := r.attachCache[relDir]
	r.attachMu.RUnlock()
	if ok {
		return names
	}
	entries, err := os.ReadDir(filepath.Join(r.root, filepath.FromSlash(relDir)))
	if err == nil {
		names = make([]string, 0, len(entries))
		for _, e := range entries {
			if !e.IsDir() {
				names = append(names, e.Name())
			}
		}
	}
	r.attachMu.Lock()
	r.attachCache[relDir] = names
	r.attachMu.Unlock()
	return names
}
