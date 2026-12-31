// Package index 是来源无关的索引与查询层。
//
// 硬约束：本包只 import internal/model 与 internal/archive，
// 绝不 import internal/source/*。新增一个聊天软件时这里一行都不用改——
// 这正是源项目 pkg/index 反向依赖 pkg/wechat/pkg/dingtalk 的反面。
package index

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/model"
)

// Index 是一个 SQLite FTS5 索引。
type Index struct {
	db   *sql.DB
	path string
}

// Stats 是一次同步的结果。
type Stats struct {
	Archives  int   `json:"archives"`
	Skipped   int   `json:"skipped"`
	Sessions  int   `json:"sessions"`
	Messages  int   `json:"messages"`
	ElapsedMS int64 `json:"elapsedMs"`
}

// Open 打开或创建索引文件。
func Open(path string) (*Index, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", path+"?_busy_timeout=5000")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	// 先只创建元数据表，避免给即将丢弃的旧消息表创建耗时的复合索引。
	if _, err := db.Exec(schemaMeta); err != nil {
		db.Close()
		return nil, fmt.Errorf("初始化索引失败: %w", err)
	}
	idx := &Index{db: db, path: path}
	if err := idx.checkSchemaVersion(); err != nil {
		db.Close()
		return nil, err
	}
	return idx, nil
}

func (x *Index) checkSchemaVersion() error {
	var cur string
	err := x.db.QueryRow(`select value from meta where key='schema_version';`).Scan(&cur)
	if errors.Is(err, sql.ErrNoRows) {
		if _, err = x.db.Exec(schema); err != nil {
			return fmt.Errorf("初始化索引失败: %w", err)
		}
		_, err = x.db.Exec(`insert into meta(key,value) values('schema_version',?);`, fmt.Sprint(SchemaVersion))
		return err
	}
	if err != nil {
		return err
	}
	if cur == fmt.Sprint(SchemaVersion) {
		_, err = x.db.Exec(schema)
		return err
	}
	// 结构升级：直接删表重建。索引本身几十秒就能重建，不需要迁移代码。
	// 不能只 delete 行：新增列不会出现在已存在的表上（CREATE TABLE IF NOT EXISTS
	// 会静默跳过），之后插入会报 "table msg has no column named ..."。
	return x.Reset()
}

// Path 返回索引文件路径。
func (x *Index) Path() string { return x.path }

// Close 关闭索引。
func (x *Index) Close() error { return x.db.Close() }

// Reset 清空全部数据并重建表结构（结构升级或用户强制重建时使用）。
//
// 必须是「删表 + 重建」而不是 delete 行：索引结构变化（新增列）时，
// delete 无法改变已存在的表结构，后续插入会报 "no such column"。
func (x *Index) Reset() error {
	for _, stmt := range []string{
		`drop table if exists msg_fts;`,
		`drop table if exists msg;`,
		`drop table if exists session;`,
		`drop table if exists group_scan;`,
		`drop table if exists group_signal;`,
		`drop table if exists sync_state;`,
		`drop table if exists meta;`,
	} {
		if _, err := x.db.Exec(stmt); err != nil {
			return err
		}
	}
	if _, err := x.db.Exec(schema); err != nil {
		return err
	}
	_, err := x.db.Exec(`insert into meta(key,value) values('schema_version',?);`, fmt.Sprint(SchemaVersion))
	return err
}

// Sync 扫描归档根目录 <root>/<source>/<account>，把变化的归档并入索引。
//
// 增量策略：归档的 manifest 指纹（导出时间 + 消息数）未变就整段跳过；
// 变了则删除该账号旧数据后重灌——这比逐条 diff 简单得多，且归档是整份重写的，
// 语义上本来就不存在「部分更新」。
func (x *Index) Sync(root string) (Stats, error) {
	start := time.Now()
	var st Stats

	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return st, nil
		}
		return st, err
	}

	// seen 记录本轮真实存在的 来源+账号，用于清理已被删除的归档。
	seen := map[string]bool{}

	for _, srcEntry := range entries {
		if !srcEntry.IsDir() || strings.HasPrefix(srcEntry.Name(), ".") {
			continue
		}
		srcDir := filepath.Join(root, srcEntry.Name())
		accounts, err := os.ReadDir(srcDir)
		if err != nil {
			return st, err
		}
		for _, accEntry := range accounts {
			if !accEntry.IsDir() || strings.Contains(accEntry.Name(), ".tmp-") {
				continue
			}
			dir := filepath.Join(srcDir, accEntry.Name())
			rd, err := archive.Open(dir)
			if err != nil {
				// 非归档目录可以跳过，损坏的归档必须报错，不能误删已有索引。
				if _, statErr := os.Stat(filepath.Join(dir, "manifest.json")); os.IsNotExist(statErr) {
					continue
				}
				return st, fmt.Errorf("打开归档 %s 失败: %w", dir, err)
			}
			st.Archives++
			manifest := rd.Manifest()
			seen[manifest.Source+"\x00"+manifest.Account] = true
			fp := fingerprint(manifest)
			if x.isSynced(manifest.Source, manifest.Account, fp) {
				if err := x.ensureGroupScan(manifest); err != nil {
					return st, fmt.Errorf("补算群聊筛选: %w", err)
				}
				st.Skipped++
				continue
			}
			sessions, messages, err := x.loadArchive(rd)
			if err != nil {
				return st, fmt.Errorf("索引 %s 失败: %w", dir, err)
			}
			st.Sessions += sessions
			st.Messages += messages
		}
	}

	// 归档被删掉/换了目录时，索引里的旧数据必须一起清掉，
	// 否则界面会一直显示已经不存在的会话。
	if err := x.pruneMissing(seen); err != nil {
		return st, err
	}

	st.ElapsedMS = time.Since(start).Milliseconds()
	return st, nil
}

// pruneMissing 删除索引里已经找不到对应归档的来源/账号数据。
func (x *Index) pruneMissing(seen map[string]bool) error {
	rows, err := x.db.Query(`select source, account from (
		select distinct source, account from session
		union select distinct source, account from msg
		union select distinct source, account from sync_state);`)
	if err != nil {
		return err
	}
	defer rows.Close()

	var stale [][2]string
	for rows.Next() {
		var src, acc string
		if err := rows.Scan(&src, &acc); err != nil {
			return err
		}
		if !seen[src+"\x00"+acc] {
			stale = append(stale, [2]string{src, acc})
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(stale) == 0 {
		return nil
	}

	tx, err := x.db.Begin()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	for _, k := range stale {
		for _, stmt := range []string{
			deleteAccountFTS,
			`delete from msg where source=? and account=?;`,
			`delete from session where source=? and account=?;`,
			`delete from sync_state where source=? and account=?;`,
			`delete from group_scan where source=? and account=?;`,
			`delete from group_signal where source=? and account=?;`,
		} {
			if _, err = tx.Exec(stmt, k[0], k[1]); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func fingerprint(m archive.Manifest) string {
	// import:rev 必须进指纹：补充消息不改变导出时间，否则导入后索引不会重建。
	return fmt.Sprintf("%d|%d|%d|%d|%s", m.SchemaVersion, m.ExportedAt.UnixNano(), m.Messages, m.Sessions,
		m.Extra[archive.ImportRevisionKey])
}

func (x *Index) isSynced(source, account, fp string) bool {
	var cur string
	err := x.db.QueryRow(`select fingerprint from sync_state where source=? and account=?;`, source, account).Scan(&cur)
	return err == nil && cur == fp
}

const deleteAccountFTS = `delete from msg_fts where rowid in (select docid from msg where source=? and account=?)`

// loadArchive 把一个归档整体灌入索引（先清后写，单事务）。
func (x *Index) loadArchive(rd *archive.Reader) (sessions, messages int, err error) {
	manifest := rd.Manifest()

	tx, err := x.db.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	for _, stmt := range []string{
		deleteAccountFTS,
		`delete from msg where source=? and account=?;`,
		`delete from session where source=? and account=?;`,
	} {
		if _, err = tx.Exec(stmt, manifest.Source, manifest.Account); err != nil {
			return 0, 0, err
		}
	}

	sessStmt, err := tx.Prepare(`insert or replace into session
		(source,account,session_id,name,remark,type,avatar,member_count,last_at,last_text,last_kind,messages)
		values(?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return 0, 0, err
	}
	defer sessStmt.Close()

	list, err := rd.Sessions()
	if err != nil {
		return 0, 0, err
	}
	// 群成员/私聊备注优先的展示名：旧归档里的 senderName 可能只有昵称，
	// 索引时用会话成员表补一层，避免必须重新导出才能看到备注名。
	memberNames := map[string]string{}
	sessionTitles := map[string]string{}
	for _, s := range list {
		for _, mem := range s.Members {
			name := mem.Remark
			if name == "" {
				name = mem.Name
			}
			if name != "" {
				memberNames[mem.ID] = name
			}
		}
		if t := s.Title(); t != "" {
			sessionTitles[s.ID] = t
		}
		if _, err = sessStmt.Exec(manifest.Source, manifest.Account, s.ID, s.Name, s.Remark,
			string(s.Type), s.Avatar, s.MemberCount, millis(s.LastAt), s.LastText,
			string(s.LastKind), s.Messages); err != nil {
			return 0, 0, err
		}
		sessions++
	}

	msgStmt, err := tx.Prepare(`insert into msg
		(source,account,id,session_id,seq,sent_at,sender_id,sender_name,is_self,kind,text,voice_text,
		 quote_sender,quote_text,attachments,extra)
		values(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return 0, 0, err
	}
	defer msgStmt.Close()

	ftsStmt, err := tx.Prepare(`insert into msg_fts(rowid,text,quote_text) values(?,?,?)`)
	if err != nil {
		return 0, 0, err
	}
	defer ftsStmt.Close()

	// 归档带 selfUid 时以它为准复核 isSelf：
	// 旧版本把钉钉的 creatorType 当成「是否本人」，整库方向都是反的，
	// 有了本人 ID 就能在读索引时纠正，不必让用户重新导出。
	selfUID := manifest.SelfUID
	if selfUID == "" {
		// 旧归档没有 selfUid：从账号目录名兜底推断。
		// 钉钉目录形如 <uid>_v2；微信 4.x 形如 wxid_xxx_95d8（去掉 4 位后缀）。
		switch manifest.Source {
		case "dingtalk":
			selfUID = leadingDigits(manifest.Account, 9, 10)
		case "wechat":
			selfUID = wechatSelfUID(manifest.Account)
		}
	}

	// 兼容旧归档：修复前 4.x 导出把不同分片的 local_id 撞成同一个 id，
	// `insert or replace` 会让后写入的消息覆盖先写入的（界面上直接少消息）。
	// 这里给重复 id 补一个确定性后缀，保证每条消息都能被看到；
	// 重新导出后 id 本身已唯一，不会再走这条分支。
	seenIDs := make(map[string]int, 1024)

	counts := map[string]int{}
	// last 记录每个会话最新的一条消息，用于回填列表摘要。
	// 归档里的 session.last_text 经常是空的（来源适配器不一定算），
	// 但会话列表没有摘要等于没法扫读，所以这里统一兜底。
	last := map[string]model.Message{}
	// 摘要专用：最新一条「有正文」的消息。
	// 会话最后一条常常是撤回提示、系统卡片或正文没解析出来的消息，
	// 拿它当摘要会让整列显示「文本」「卡片」，扫读价值为零。
	lastText := map[string]model.Message{}

	err = rd.IterateMessages(func(m model.Message) error {
		if selfUID != "" && m.SenderID != "" {
			m.IsSelf = m.SenderID == selfUID
		}
		// 展示名优先用备注：群成员表 > 私聊对象标题。
		if !m.IsSelf && m.SenderID != "" {
			if name := memberNames[m.SenderID]; name != "" {
				m.SenderName = name
			} else if m.SenderID == m.SessionID {
				if name := sessionTitles[m.SessionID]; name != "" {
					m.SenderName = name
				}
			}
		}
		baseID := m.ID
		for n := seenIDs[baseID]; seenIDs[m.ID] > 0; n++ {
			m.ID = fmt.Sprintf("%s#%d", baseID, n+1)
			seenIDs[baseID] = n + 1
		}
		seenIDs[m.ID] = 1

		attachJSON, _ := json.Marshal(m.Attachments)
		extraJSON, _ := json.Marshal(m.Extra)
		var quoteSender, quoteText string
		if m.Quote != nil {
			quoteSender, quoteText = m.Quote.Sender, m.Quote.Text
		}
		result, e := msgStmt.Exec(m.Source, m.Account, m.ID, m.SessionID, m.Seq, millis(m.SentAt),
			m.SenderID, m.SenderName, boolInt(m.IsSelf), string(m.Kind), m.Text, m.VoiceText,
			quoteSender, quoteText, string(attachJSON), string(extraJSON))
		if e != nil {
			return e
		}
		docID, e := result.LastInsertId()
		if e != nil {
			return e
		}
		// 引用单列，避免短语跨越正文和引用的边界。
		if _, e := ftsStmt.Exec(docID, Segment(m.DisplayText()), Segment(cleanQuoteText(quoteText))); e != nil {
			return e
		}
		counts[m.SessionID]++
		if cur, ok := last[m.SessionID]; !ok || m.SentAt.After(cur.SentAt) {
			last[m.SessionID] = m
		}
		if m.Text != "" || m.VoiceText != "" {
			if cur, ok := lastText[m.SessionID]; !ok || m.SentAt.After(cur.SentAt) {
				lastText[m.SessionID] = m
			}
		}
		messages++
		return nil
	})
	if err != nil {
		return sessions, messages, err
	}

	// 回填每个会话的消息数与最后一条消息摘要。
	//
	// 必须无条件覆盖：手机端补导的消息写在 imports/ 里，不会更新 sessions.jsonl，
	// 若沿用归档里的 last_at，会话列表会一直停在 PC 端导出时的位置。
	// 摘要优先用正文，非文本消息用类型名，避免列表里出现空白行。
	for sessionID, n := range counts {
		summary, kind, at := "", "", int64(0)
		if m, ok := last[sessionID]; ok {
			kind = string(m.Kind)
			at = millis(m.SentAt)
		}
		if m, ok := lastText[sessionID]; ok {
			summary = m.DisplayText()
			kind = string(m.Kind)
			at = millis(m.SentAt)
		} else if m, ok := last[sessionID]; ok {
			summary = m.Kind.Label()
		}
		if _, err = tx.Exec(
			`update session set messages=?, last_text=?, last_kind=?, last_at=?
			 where source=? and account=? and session_id=?;`,
			n, summary, kind, at, manifest.Source, manifest.Account, sessionID); err != nil {
			return sessions, messages, err
		}
	}

	if err = refreshGroupScan(tx, manifest); err != nil {
		return sessions, messages, err
	}
	if _, err = tx.Exec(`insert into sync_state(source,account,fingerprint,synced_at) values(?,?,?,?)
		on conflict(source,account) do update set fingerprint=excluded.fingerprint, synced_at=excluded.synced_at`,
		manifest.Source, manifest.Account, fingerprint(manifest), time.Now().Unix()); err != nil {
		return sessions, messages, err
	}
	if err = tx.Commit(); err != nil {
		return sessions, messages, err
	}
	return sessions, messages, nil
}

// wechatSelfUID 从账号目录名还原真实 wxid。
//
// 4.x 的目录名是 wxid_xxx_95d8，消息里的 Name2Id.user_name 是 wxid_xxx；
// 3.x 的目录名通常就是 wxid_xxx，原样返回。非 wxid 账号不做推断。
func wechatSelfUID(account string) string {
	if !strings.HasPrefix(strings.ToLower(account), "wxid_") {
		return ""
	}
	if i := strings.LastIndex(account, "_"); i > 0 && len(account)-i-1 == 4 {
		return account[:i]
	}
	return account
}

// leadingDigits 取字符串开头的连续数字，长度需落在 [min,max] 内。
// 用于从 «698258546_v2» 这类账号目录名里还原登录 uid。
func leadingDigits(s string, min, max int) string {
	n := 0
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	if n < min || n > max {
		return ""
	}
	return s[:n]
}

func millis(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
