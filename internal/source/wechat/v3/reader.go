// Package v3 读取微信 3.x（WeChat.exe）已解密的数据目录。
//
// 3.x 的结构：
//   - MicroMsg.db：Contact（联系人）、Session（会话）
//   - MSG0.db … MSG10.db 等：MSG 表，所有会话混在同一张表，用 StrTalker 区分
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
	"strconv"
	"strings"
	"sync"

	"github.com/chenz/chat-analyze/internal/model"
)

// Reader 是一个已解密 3.x 账号的数据读取器。
type Reader struct {
	coverage []string
	root     string
	account  string

	core  *sql.DB // MicroMsg.db
	msg   []shard // MSG*.db
	media []shard // MediaMSG*.db

	self model.Member

	userMu    sync.RWMutex
	userCache map[string]model.Member

	attachMu    sync.RWMutex
	attachCache map[string][]string

	// voiceIdx 在打开时构建，各语音 worker 只读。
	voiceIdx map[int64]voiceRef
}

type shard struct {
	*sql.DB
	name string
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

	files, err := DatabaseFiles(msgDir)
	if err != nil {
		return nil, err
	}
	for _, rel := range files {
		db, err := openRO(filepath.Join(msgDir, rel))
		if err != nil {
			r.Close()
			return nil, fmt.Errorf("打开 %s 失败: %w", shardLabel(rel), err)
		}
		part := shard{db, shardLabel(rel)}
		switch {
		case strings.EqualFold(rel, "MicroMsg.db"):
			r.core = db
		case strings.HasPrefix(strings.ToUpper(filepath.Base(rel)), "MEDIA"):
			r.media = append(r.media, part)
		default:
			r.msg = append(r.msg, part)
		}
	}
	if r.core == nil {
		r.Close()
		return nil, fmt.Errorf("缺少 Msg/MicroMsg.db")
	}
	if len(r.msg) == 0 {
		r.Close()
		return nil, fmt.Errorf("%s 下没有 MSG*.db", msgDir)
	}

	if err := r.buildVoiceIndex(); err != nil {
		r.Close()
		return nil, err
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
	var n int
	if err = db.QueryRow("select count(*) from sqlite_master").Scan(&n); err != nil {
		db.Close()
		return nil, err
	}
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
// 迁移进来的历史会话可能不在最近会话表中。
func (r *Reader) Sessions() ([]model.Session, error) {
	list, err := r.sessionsFromTable()
	if err != nil && !strings.Contains(err.Error(), "no such table") && !strings.Contains(err.Error(), "no such column") {
		return nil, fmt.Errorf("读取 MicroMsg.db Session: %w", err)
	}
	return r.sessionsFromMessages(list)
}

// 不假定分片一定从 0 开始，只提示已发现的消息库编号之间存在空档。
func (r *Reader) GapWarning() string {
	numbers := map[int]bool{}
	low, high := -1, -1
	for _, db := range r.msg {
		name := filepath.Base(db.name)
		n, err := strconv.Atoi(name[3 : len(name)-3])
		if err != nil {
			continue
		}
		numbers[n] = true
		if low < 0 || n < low {
			low = n
		}
		if n > high {
			high = n
		}
	}
	if len(numbers) > 0 && high-low > len(numbers)-1 {
		return fmt.Sprintf("MSG%d 至 MSG%d 编号不连续，仅发现 %d 个不同编号，请核对源目录", low, high, len(numbers))
	}
	return ""
}

func (r *Reader) Coverage() []string { return r.coverage }

func (r *Reader) sessionsFromTable() ([]model.Session, error) {
	rows, err := r.core.Query(
		`select ifnull(strUsrName,''), ifnull(nTime,0), ifnull(strContent,''), ifnull(nMsgType,0)
		 from Session where nTime > 0 order by nTime desc;`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	// core 只有一个连接，必须先释放 Session 游标，再查询 Contact。
	type recent struct {
		user, text string
		ts         int64
		kind       int
	}
	var items []recent
	for rows.Next() {
		var item recent
		if err := rows.Scan(&item.user, &item.ts, &item.text, &item.kind); err != nil {
			return nil, err
		}
		if item.user != "" {
			items = append(items, item)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	out := make([]model.Session, 0, len(items))
	for _, item := range items {
		out = append(out, r.buildSession(item.user, item.ts, item.text, item.kind, 0))
	}
	return out, nil
}

func (r *Reader) sessionsFromMessages(list []model.Session) ([]model.Session, error) {
	byID := map[string]model.Session{}
	for _, s := range list {
		if prev, ok := byID[s.ID]; !ok || s.LastAt.After(prev.LastAt) {
			byID[s.ID] = s
		}
	}
	r.coverage = nil
	total := 0
	for _, db := range r.msg {
		n, err := r.scanSessions(db, byID)
		if err != nil {
			return nil, fmt.Errorf("读取分片 %s 失败: %w", db.name, err)
		}
		total += n
	}
	if total == 0 {
		return nil, fmt.Errorf("%d 个 MSG 分片均无消息，停止导出", len(r.msg))
	}
	r.coverage = append(r.coverage, fmt.Sprintf("3.x 消息分片 %d 个，语音分片 %d 个，原始记录 %d 条（筛选和去重前）", len(r.msg), len(r.media), total))
	out := make([]model.Session, 0, len(byID))
	for _, s := range byID {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].LastAt.Equal(out[j].LastAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].LastAt.After(out[j].LastAt)
	})
	return out, nil
}

func (r *Reader) scanSessions(db shard, byID map[string]model.Session) (int, error) {
	rows, err := db.Query(`select ifnull(StrTalker,''),count(localId),count(*),min(localId),
     coalesce(min(case when CreateTime>0 then CreateTime end),0),coalesce(max(CreateTime),0)
     from MSG group by StrTalker`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var first, last int64
	total := 0
	for rows.Next() {
		var user string
		var n, valid int
		var minID sql.NullInt64
		var lo, hi int64
		if err := rows.Scan(&user, &valid, &n, &minID, &lo, &hi); err != nil {
			return 0, err
		}
		if valid != n || minID.Int64 < 0 {
			return 0, fmt.Errorf("分片含无效 localId，无法安全分页")
		}
		if user == "" {
			return 0, fmt.Errorf("%d 条消息缺少会话标识", n)
		}
		total += n
		if lo > 0 && (first == 0 || lo < first) {
			first = lo
		}
		if hi > last {
			last = hi
		}
		if old, ok := byID[user]; !ok || unixTime(hi).After(old.LastAt) {
			byID[user] = r.buildSession(user, hi, "", 0, 0)
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	dates := "无有效日期"
	if first > 0 {
		dates = unixTime(first).Format("2006-01-02") + " 至 " + unixTime(last).Format("2006-01-02")
	}
	r.coverage = append(r.coverage, fmt.Sprintf("%s · %d 条 · %s", db.name, total, dates))
	return total, nil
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
