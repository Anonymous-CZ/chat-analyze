// Package index 是来源无关的索引与查询层。
//
// 硬约束：本包只 import internal/model 与 internal/archive，
// 绝不 import internal/source/*。新增一个聊天软件时这里一行都不用改——
// 这正是源项目 pkg/index 反向依赖 pkg/wechat/pkg/dingtalk 的反面。
package index

import (
	"database/sql"
	"encoding/json"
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
	Archives  int `json:"archives"`
	Skipped   int `json:"skipped"`
	Sessions  int `json:"sessions"`
	Messages  int `json:"messages"`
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
	if _, err := db.Exec(schema); err != nil {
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
	if err == sql.ErrNoRows {
		_, err = x.db.Exec(`insert into meta(key,value) values('schema_version',?);`, fmt.Sprint(SchemaVersion))
		return err
	}
	if err != nil {
		return err
	}
	if cur != fmt.Sprint(SchemaVersion) {
		// 结构升级：直接清库重建，索引本身可以在几十秒内重建，不需要迁移代码。
		if err := x.Reset(); err != nil {
			return err
		}
		_, err = x.db.Exec(`update meta set value=? where key='schema_version';`, fmt.Sprint(SchemaVersion))
		return err
	}
	return nil
}

// Path 返回索引文件路径。
func (x *Index) Path() string { return x.path }

// Close 关闭索引。
func (x *Index) Close() error { return x.db.Close() }

// Reset 清空全部数据（结构升级或用户强制重建时使用）。
func (x *Index) Reset() error {
	for _, stmt := range []string{
		`delete from msg_fts;`, `delete from msg;`, `delete from session;`, `delete from sync_state;`,
	} {
		if _, err := x.db.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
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
			continue
		}
		for _, accEntry := range accounts {
			if !accEntry.IsDir() || strings.Contains(accEntry.Name(), ".tmp-") {
				continue
			}
			st.Archives++
			dir := filepath.Join(srcDir, accEntry.Name())
			rd, err := archive.Open(dir)
			if err != nil {
				continue
			}
			manifest := rd.Manifest()
			seen[manifest.Source+"\x00"+manifest.Account] = true
			fp := fingerprint(manifest)
			if x.isSynced(manifest.Source, manifest.Account, fp) {
				st.Skipped++
				continue
			}
			sessions, messages, err := x.loadArchive(rd)
			if err != nil {
				return st, fmt.Errorf("索引 %s 失败: %w", dir, err)
			}
			st.Sessions += sessions
			st.Messages += messages
			_ = x.markSynced(manifest.Source, manifest.Account, fp)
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
			`delete from msg_fts where source=? and account=?;`,
			`delete from msg where source=? and account=?;`,
			`delete from session where source=? and account=?;`,
			`delete from sync_state where source=? and account=?;`,
		} {
			if _, err = tx.Exec(stmt, k[0], k[1]); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func fingerprint(m archive.Manifest) string {
	return fmt.Sprintf("%d|%d|%d|%d", m.SchemaVersion, m.ExportedAt.Unix(), m.Messages, m.Sessions)
}

func (x *Index) isSynced(source, account, fp string) bool {
	var cur string
	err := x.db.QueryRow(`select fingerprint from sync_state where source=? and account=?;`, source, account).Scan(&cur)
	return err == nil && cur == fp
}

func (x *Index) markSynced(source, account, fp string) error {
	_, err := x.db.Exec(
		`insert into sync_state(source,account,fingerprint,synced_at) values(?,?,?,?)
		 on conflict(source,account) do update set fingerprint=excluded.fingerprint, synced_at=excluded.synced_at;`,
		source, account, fp, time.Now().Unix())
	return err
}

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
		`delete from msg_fts where source=? and account=?;`,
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
	for _, s := range list {
		if _, err = sessStmt.Exec(manifest.Source, manifest.Account, s.ID, s.Name, s.Remark,
			string(s.Type), s.Avatar, s.MemberCount, millis(s.LastAt), s.LastText,
			string(s.LastKind), s.Messages); err != nil {
			return 0, 0, err
		}
		sessions++
	}

	msgStmt, err := tx.Prepare(`insert or replace into msg
		(source,account,id,session_id,seq,sent_at,sender_id,sender_name,is_self,kind,text,
		 quote_sender,quote_text,attachments,extra)
		values(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	if err != nil {
		return 0, 0, err
	}
	defer msgStmt.Close()

	ftsStmt, err := tx.Prepare(`insert into msg_fts(source,account,msg_id,text) values(?,?,?,?)`)
	if err != nil {
		return 0, 0, err
	}
	defer ftsStmt.Close()

	// 归档带 selfUid 时以它为准复核 isSelf：
	// 旧版本把钉钉的 creatorType 当成「是否本人」，整库方向都是反的，
	// 有了本人 ID 就能在读索引时纠正，不必让用户重新导出。
	selfUID := manifest.SelfUID
	if selfUID == "" && manifest.Source == "dingtalk" {
		// 旧归档没有 selfUid：钉钉账号目录名形如 <uid>_v2，可以兜底推断。
		// 推断错也只会让方向跟以前一样（本来就全反），不会更差。
		selfUID = leadingDigits(manifest.Account, 9, 10)
	}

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
		attachJSON, _ := json.Marshal(m.Attachments)
		extraJSON, _ := json.Marshal(m.Extra)
		var quoteSender, quoteText string
		if m.Quote != nil {
			quoteSender, quoteText = m.Quote.Sender, m.Quote.Text
		}
		if _, e := msgStmt.Exec(m.Source, m.Account, m.ID, m.SessionID, m.Seq, millis(m.SentAt),
			m.SenderID, m.SenderName, boolInt(m.IsSelf), string(m.Kind), m.Text,
			quoteSender, quoteText, string(attachJSON), string(extraJSON)); e != nil {
			return e
		}
		searchable := m.Text
		if searchable == "" {
			searchable = m.Kind.Placeholder()
		}
		if _, e := ftsStmt.Exec(m.Source, m.Account, m.ID, Segment(searchable)); e != nil {
			return e
		}
		counts[m.SessionID]++
		if cur, ok := last[m.SessionID]; !ok || m.SentAt.After(cur.SentAt) {
			last[m.SessionID] = m
		}
		if m.Text != "" {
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

	// 回填每个会话的消息数与最后一条消息摘要（归档里的值可能缺失）。
	// 摘要优先用正文，非文本消息用类型占位，避免列表里出现空白行。
	for sessionID, n := range counts {
		summary, kind, at := "", "", int64(0)
		if m, ok := last[sessionID]; ok {
			kind = string(m.Kind)
			at = millis(m.SentAt)
		}
		if m, ok := lastText[sessionID]; ok {
			summary = m.Text
			kind = string(m.Kind)
			at = millis(m.SentAt)
		} else if m, ok := last[sessionID]; ok && summary == "" {
			// 整段会话都没有正文（只有图片/卡片）时，退回类型名。
			summary = m.Kind.Label()
		}
		if _, err = tx.Exec(
			`update session set messages=?,
			   last_text=case when ifnull(last_text,'')='' then ? else last_text end,
			   last_kind=case when ifnull(last_kind,'')='' then ? else last_kind end,
			   last_at=case when ifnull(last_at,0)=0 then ? else last_at end
			 where source=? and account=? and session_id=?;`,
			n, summary, kind, at, manifest.Source, manifest.Account, sessionID); err != nil {
			return sessions, messages, err
		}
	}

	if err = tx.Commit(); err != nil {
		return sessions, messages, err
	}
	return sessions, messages, nil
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
