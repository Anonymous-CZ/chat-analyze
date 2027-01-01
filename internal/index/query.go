package index

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/chenz/chat-analyze/internal/model"
)

// Filter 限定查询范围。Source 为空表示全部来源（融合视图）。
type Filter struct {
	Source  string
	Account string
}

func (f Filter) where(alias string) (string, []any) {
	var conds []string
	var args []any
	if f.Source != "" && f.Source != "mix" {
		conds = append(conds, alias+".source = ?")
		args = append(args, f.Source)
	}
	if f.Account != "" {
		conds = append(conds, alias+".account = ?")
		args = append(args, f.Account)
	}
	if len(conds) == 0 {
		return "", nil
	}
	return " where " + strings.Join(conds, " and "), args
}

// Sessions 返回会话列表（按最后消息时间倒序）。
//
// Source 为 "mix" 或空且存在多个来源时，按会话名合并成融合视图。
func (x *Index) Sessions(f Filter, limit int) ([]model.Session, error) {
	return x.sessionList(f, limit, false)
}

// ImportSessions 保留补充导入目标的完整可见性。
func (x *Index) ImportSessions(f Filter, limit int) ([]model.Session, error) {
	return x.sessionList(f, limit, true)
}

func (x *Index) sessionList(f Filter, limit int, all bool) ([]model.Session, error) {
	if limit <= 0 {
		limit = 500
	}
	where, args := f.where("s")
	// 空会话（0 条消息）不进列表：钉钉库里会留下一堆点了头像自动建的空白会话，
	// 混在真实对话里会让列表显得脏。
	if where == "" {
		where = ` where s.messages > 0`
	} else {
		where += ` and s.messages > 0`
	}
	if !all {
		where += " and " + visibleGroupSQL("s")
	}
	query := `select s.source, s.account, s.session_id, ifnull(s.name,''), ifnull(s.remark,''),
	                 ifnull(s.type,''), ifnull(s.avatar,''), s.member_count, s.last_at,
	                 ifnull(s.last_text,''), ifnull(s.last_kind,''), s.messages
	          from session s` + where + ` order by s.last_at desc limit ?;`
	args = append(args, limit)

	out, err := x.scanSessions(query, args...)
	if err != nil {
		return nil, err
	}

	if f.Source == "" || f.Source == "mix" {
		return MergeSessions(out), nil
	}
	return out, nil
}

// TopSessions 按消息条数取会话，用于概览的「活跃会话」。
//
// 不能用 Sessions()（按最后消息时间排序）：一个昨天刚建的空会话会排在
// 一个聊了六千条的老会话前面，那显然不是「活跃」。
func (x *Index) TopSessions(f Filter, limit int) ([]model.Session, error) {
	if limit <= 0 {
		limit = 10
	}
	where, args := f.analysisWhere("s")
	where += " and s.messages>0"
	query := `select s.source, s.account, s.session_id, ifnull(s.name,''), ifnull(s.remark,''),
	                 ifnull(s.type,''), ifnull(s.avatar,''), s.member_count, s.last_at,
	                 ifnull(s.last_text,''), ifnull(s.last_kind,''), s.messages
	          from session s` + where + ` order by s.messages desc limit ?;`
	args = append(args, limit)
	return x.scanSessions(query, args...)
}

func (x *Index) scanSessions(query string, args ...any) ([]model.Session, error) {
	rows, err := x.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.Session
	for rows.Next() {
		var s model.Session
		var stype, lastKind string
		var lastAt int64
		if err := rows.Scan(&s.Source, &s.Account, &s.ID, &s.Name, &s.Remark, &stype,
			&s.Avatar, &s.MemberCount, &lastAt, &s.LastText, &lastKind, &s.Messages); err != nil {
			continue
		}
		s.Type = model.SessionType(stype)
		s.LastKind = model.Kind(lastKind)
		s.LastAt = fromMillis(lastAt)
		out = append(out, s)
	}
	return out, rows.Err()
}

// Messages 返回一个会话的消息，按时间升序。
//
// before 为 0 表示取最新一页；否则取 sent_at < before 的更早一页（供上滑加载）。
func (x *Index) Messages(f Filter, sessionID string, before int64, limit int) ([]model.Message, error) {
	if limit <= 0 || limit > 2000 {
		limit = 200
	}
	if f.Source == "" || f.Source == "mix" {
		return x.mergedMessages(f, sessionID, before, limit)
	}

	query := `select source, account, id, session_id, seq, sent_at, ifnull(sender_id,''),
	                 ifnull(sender_name,''), is_self, kind, ifnull(text,''), ifnull(voice_text,''),
	                 ifnull(quote_sender,''), ifnull(quote_text,''), ifnull(attachments,''), ifnull(extra,'')
	          from msg where source=? and account=? and session_id=?`
	args := []any{f.Source, f.Account, sessionID}
	if before > 0 {
		query += ` and sent_at < ?`
		args = append(args, before)
	}
	query += ` order by sent_at desc limit ?;`
	args = append(args, limit)

	msgs, err := x.scanMessages(query, args...)
	if err != nil {
		return nil, err
	}
	reverse(msgs)
	return msgs, nil
}

// mergedMessages 融合视图：同名会话跨来源按时间混排。
func (x *Index) mergedMessages(f Filter, title string, before int64, limit int) ([]model.Message, error) {
	keys, err := x.sessionKeysByTitle(title)
	if err != nil || len(keys) == 0 {
		return nil, err
	}
	conds := make([]string, 0, len(keys))
	args := make([]any, 0, len(keys)*3+3)
	for _, k := range keys {
		conds = append(conds, "(source=? and account=? and session_id=?)")
		args = append(args, k.source, k.account, k.sessionID)
	}
	query := `select source, account, id, session_id, seq, sent_at, ifnull(sender_id,''),
	                 ifnull(sender_name,''), is_self, kind, ifnull(text,''), ifnull(voice_text,''),
	                 ifnull(quote_sender,''), ifnull(quote_text,''), ifnull(attachments,''), ifnull(extra,'')
	          from msg where (` + strings.Join(conds, " or ") + `)`
	if f.Account != "" {
		query += ` and account = ?`
		args = append(args, f.Account)
	}
	if before > 0 {
		query += ` and sent_at < ?`
		args = append(args, before)
	}
	query += ` order by sent_at desc limit ?;`
	args = append(args, limit)

	msgs, err := x.scanMessages(query, args...)
	if err != nil {
		return nil, err
	}
	reverse(msgs)
	return msgs, nil
}

type sessionKey struct {
	source, account, sessionID string
}

// sessionKeysByTitle 按「展示名」反查真实会话键。
//
// 融合会话的 ID 是 s.Title()（备注优先），不能只匹配 name：
// 有备注的会话（微信常见）会因此一条消息都查不到。
func (x *Index) sessionKeysByTitle(title string) ([]sessionKey, error) {
	rows, err := x.db.Query(
		`select source, account, session_id from session s
 where `+mixedSessionMatch+" and "+visibleGroupSQL("s"), title)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []sessionKey
	for rows.Next() {
		var k sessionKey
		if err := rows.Scan(&k.source, &k.account, &k.sessionID); err == nil {
			out = append(out, k)
		}
	}
	return out, rows.Err()
}

// SessionKeysForTitle 返回展示名对应的 (source, account, sessionID) 集合，
// 供 AI 工具在融合视图里按会话过滤检索结果。
func (x *Index) SessionKeysForTitle(title string) (map[string]bool, error) {
	keys, err := x.sessionKeysByTitle(title)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(keys))
	for _, k := range keys {
		out[k.source+"\x00"+k.account+"\x00"+k.sessionID] = true
	}
	return out, nil
}

func (x *Index) scanMessages(query string, args ...any) ([]model.Message, error) {
	rows, err := x.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []model.Message
	for rows.Next() {
		var m model.Message
		var kind string
		var isSelf int
		var sentAt int64
		var attachJSON, extraJSON, quoteSender, quoteText string
		if err := rows.Scan(&m.Source, &m.Account, &m.ID, &m.SessionID, &m.Seq, &sentAt,
			&m.SenderID, &m.SenderName, &isSelf, &kind, &m.Text, &m.VoiceText,
			&quoteSender, &quoteText, &attachJSON, &extraJSON); err != nil {
			continue
		}
		m.IsSelf = isSelf == 1
		m.Kind = model.Kind(kind)
		m.SentAt = fromMillis(sentAt)
		if attachJSON != "" && attachJSON != "null" {
			_ = json.Unmarshal([]byte(attachJSON), &m.Attachments)
		}
		if extraJSON != "" && extraJSON != "null" {
			_ = json.Unmarshal([]byte(extraJSON), &m.Extra)
		}
		if quoteSender != "" || quoteText != "" {
			m.Quote = &model.Quote{Sender: quoteSender, Text: cleanQuoteText(quoteText)}
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func reverse(list []model.Message) {
	for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
		list[i], list[j] = list[j], list[i]
	}
}

// Hit 是一条检索命中。
type Hit struct {
	score       float64
	Total       int           `json:"-"`
	Message     model.Message `json:"message"`
	SessionName string        `json:"sessionName"`
	Source      string        `json:"source"`
}

// Search 全文检索。
func (x *Index) Search(f Filter, q string, limit int) ([]Hit, error) {
	hits, _, err := x.SearchPage(context.Background(), SearchOptions{Filter: f, Query: q, Limit: limit})
	return hits, err
}

func (x *Index) scanHits(ctx context.Context, query string, args ...any) ([]Hit, error) {
	rows, err := x.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("检索失败: %w", err)
	}
	defer rows.Close()

	var out []Hit
	for rows.Next() {
		var m model.Message
		var kind string
		var isSelf int
		var sentAt int64
		var h Hit
		var attachJSON, extraJSON, quoteSender, quoteText, sessionName string
		if err := rows.Scan(&m.Source, &m.Account, &m.ID, &m.SessionID, &m.Seq, &sentAt,
			&m.SenderID, &m.SenderName, &isSelf, &kind, &m.Text, &m.VoiceText,
			&quoteSender, &quoteText, &attachJSON, &extraJSON, &sessionName, &h.score, &h.Total); err != nil {
			return nil, err
		}
		m.IsSelf = isSelf == 1
		m.Kind = model.Kind(kind)
		m.SentAt = fromMillis(sentAt)
		if attachJSON != "" && attachJSON != "null" {
			_ = json.Unmarshal([]byte(attachJSON), &m.Attachments)
		}
		if quoteSender != "" || quoteText != "" {
			m.Quote = &model.Quote{Sender: quoteSender, Text: cleanQuoteText(quoteText)}
		}
		h.Message, h.SessionName, h.Source = m, sessionName, m.Source
		out = append(out, h)
	}
	return out, rows.Err()
}

// Overview 是首页概览统计。
type Overview struct {
	Messages    int             `json:"messages"`
	Sessions    int             `json:"sessions"`
	Sources     map[string]int  `json:"sources"`
	FirstAt     time.Time       `json:"firstAt"`
	LastAt      time.Time       `json:"lastAt"`
	Monthly     []MonthBucket   `json:"monthly"`
	Kinds       []KindBucket    `json:"kinds"`
	TopSessions []model.Session `json:"topSessions"`
	IndexSizeKB int64           `json:"indexSizeKb"`
}

// MonthBucket 是一个月的消息量。
type MonthBucket struct {
	Month string `json:"month"`
	Count int    `json:"count"`
}

// KindBucket 是一种消息类型的数量。
type KindBucket struct {
	Kind  string `json:"kind"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

func (f Filter) analysisWhere(alias string) (string, []any) {
	where, args := f.where(alias)
	if where == "" {
		where = " where 1=1"
	}
	return where + " and " + analysisSQL(alias), args
}

func (x *Index) Overview(f Filter) (Overview, error) {
	ov := Overview{Sources: map[string]int{}}

	where, args := f.analysisWhere("m")

	var first, last int64
	if err := x.db.QueryRow(`select count(*), ifnull(min(sent_at),0), ifnull(max(sent_at),0) from msg m`+where, args...).
		Scan(&ov.Messages, &first, &last); err != nil {
		return ov, err
	}
	ov.FirstAt, ov.LastAt = fromMillis(first), fromMillis(last)

	// 会话表别名是 s，不能复用上面针对 msg（别名 m）的条件，
	// 否则带筛选时会出现 "no such column: m.source"。
	sessWhere, sessArgs := f.analysisWhere("s")
	if err := x.db.QueryRow(`select count(*) from session s`+sessWhere, sessArgs...).Scan(&ov.Sessions); err != nil {
		return ov, err
	}

	srcRows, err := x.db.Query(`select m.source, count(*) from msg m`+where+` group by m.source;`, args...)
	if err == nil {
		for srcRows.Next() {
			var name string
			var n int
			if err := srcRows.Scan(&name, &n); err == nil {
				ov.Sources[name] = n
			}
		}
		srcRows.Close()
	}

	monthWhere := where
	if monthWhere == "" {
		monthWhere = " where m.sent_at > 0"
	} else {
		monthWhere += " and m.sent_at > 0"
	}
	monthRows, err := x.db.Query(`select strftime('%Y-%m', m.sent_at/1000, 'unixepoch', 'localtime') as mon, count(*)
		from msg m`+monthWhere+` group by mon;`, args...)
	counts := map[string]int{}
	var minMonth, maxMonth string
	if err == nil {
		for monthRows.Next() {
			var mon string
			var n int
			if err := monthRows.Scan(&mon, &n); err == nil {
				counts[mon] = n
				if minMonth == "" || mon < minMonth {
					minMonth = mon
				}
				if mon > maxMonth {
					maxMonth = mon
				}
			}
		}
		monthRows.Close()
	}
	// 从最早有数据的月铺到最晚，中间缺的月份补 0。
	//
	// 早期版本取「最近 12 个月」，结果归档跨 7 年的用户看到一张几乎全空的图：
	// 数据都在更早年份，而最近 12 个月只有零星几条。跨度本身就是信息，
	// 所以完整铺开（上限 180 个月，防异常时间戳把图撑爆）。
	const maxMonths = 180
	if minMonth != "" {
		start, e1 := time.ParseInLocation("2006-01", minMonth, time.Local)
		end, e2 := time.ParseInLocation("2006-01", maxMonth, time.Local)
		if e1 == nil && e2 == nil {
			for m, i := start, 0; !m.After(end) && i < maxMonths; m, i = m.AddDate(0, 1, 0), i+1 {
				key := m.Format("2006-01")
				ov.Monthly = append(ov.Monthly, MonthBucket{Month: key, Count: counts[key]})
			}
		}
	}

	kindRows, err := x.db.Query(`select m.kind, count(*) from msg m`+where+` group by m.kind order by count(*) desc;`, args...)
	if err == nil {
		for kindRows.Next() {
			var b KindBucket
			if err := kindRows.Scan(&b.Kind, &b.Count); err == nil {
				b.Label = model.Kind(b.Kind).Label()
				ov.Kinds = append(ov.Kinds, b)
			}
		}
		kindRows.Close()
	}

	top, err := x.TopSessions(f, 10)
	if err == nil {
		ov.TopSessions = top
	}

	if st, err := os.Stat(x.path); err == nil {
		ov.IndexSizeKB = st.Size() / 1024
	}
	return ov, nil
}

// Accounts 返回索引里出现过的 来源+账号 组合，供前端下拉切换。
func (x *Index) Accounts() ([]AccountRef, error) {
	rows, err := x.db.Query(`select source, account, count(*), ifnull(max(last_at),0)
		from session group by source, account order by source, account;`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []AccountRef
	for rows.Next() {
		var a AccountRef
		var lastAt int64
		if err := rows.Scan(&a.Source, &a.Account, &a.Sessions, &lastAt); err != nil {
			continue
		}
		a.LastAt = fromMillis(lastAt)
		out = append(out, a)
	}
	return out, rows.Err()
}

// AccountRef 是一个归档账号的摘要。
type AccountRef struct {
	Source   string    `json:"source"`
	Account  string    `json:"account"`
	Sessions int       `json:"sessions"`
	LastAt   time.Time `json:"lastAt"`
}

func fromMillis(ms int64) time.Time {
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).Local()
}

var _ = sql.ErrNoRows

// MessageAttachments 仅从真实会话读取单条消息，不展开融合会话。
func (x *Index) MessageAttachments(source, account, session, id string) ([]model.Attachment, error) {
	var raw string
	err := x.db.QueryRow("SELECT ifnull(attachments,'[]') FROM msg WHERE source=? AND account=? AND session_id=? AND id=?", source, account, session, id).Scan(&raw)
	if err != nil {
		return nil, err
	}
	var items []model.Attachment
	err = json.Unmarshal([]byte(raw), &items)
	return items, err
}
