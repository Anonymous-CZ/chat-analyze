package index

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"

	"github.com/chenz/chat-analyze/internal/model"
)

type SearchOptions struct {
	Alternatives                   []string // 每组内部 AND，组间 OR。仅由受限搜索工具传入。
	Member                         *MemberIdentity
	Order                          string
	Analysis                       bool // 分析工具遵循统计口径，普通检索仍覆盖原始索引。
	Filter                         Filter
	Query, SessionID, Kind, Cursor string
	From, To                       int64
	Limit                          int
}

type searchCursor struct {
	Score               float64
	At                  int64
	Source, Account, ID string
}

var ErrSearchCursor = errors.New("检索游标无效，请重新搜索")

func (x *Index) searchSQL(o SearchOptions) (string, []any, error) {
	scope := InsightsOptions{Scope: "all", Source: o.Filter.Source, Account: o.Filter.Account, SessionID: o.SessionID, From: o.From, To: o.To}
	if o.SessionID != "" {
		scope.Scope = "session"
		if scope.Source == "" {
			scope.Source = "mix"
		}
	}
	where, args, err := scopeWhere(scope, o.Analysis)
	if err != nil {
		return "", nil, err
	}
	match := FTSQuery(o.Query)
	if len(o.Alternatives) > 0 {
		if match == "" || len(o.Alternatives) > 4 {
			return "", nil, ErrInvalidInsights
		}
		match = "(" + match + ")"
		for _, alt := range o.Alternatives {
			part := FTSQuery(alt)
			if part == "" {
				return "", nil, ErrInvalidInsights
			}
			match += " OR (" + part + ")"
		}
	}
	if match == "" && (o.SessionID == "" || strings.TrimSpace(o.Query) != "") {
		return "", nil, nil
	}
	from := "msg m"
	score := "0"
	if match != "" {
		from = "msg_fts cross join msg m on m.docid=msg_fts.rowid"
		where += " and msg_fts match ?"
		args = append(args, match)
		if o.Order == "rank" {
			score = "-msg_fts.rank"
		}
	}
	if o.Kind == "visual" {
		where += " and m.kind in ('image','video')"
	} else if o.Kind != "" {
		where += " and m.kind=?"
		args = append(args, o.Kind)
	}
	if u := o.Member; u != nil {
		if o.SessionID == "" || u.Source == "" || u.Account == "" || (!u.Self && u.Sender == "") {
			return "", nil, ErrInvalidInsights
		}
		where += " and m.source=? and m.account=? and " + searchSelf + "=?"
		args = append(args, u.Source, u.Account, u.Self)
		if !u.Self {
			where += " and " + searchSender + "=?"
			args = append(args, u.Sender)
		}
	}
	dir, cmp := " desc", "<"
	if o.Order == "oldest" {
		dir, cmp = " asc", ">"
	}
	order := "m.sent_at" + dir + ",m.source" + dir + ",m.account" + dir + ",m.id" + dir
	total := "0"
	if o.SessionID != "" && o.Cursor == "" {
		total = "count(*) over()"
	}
	if o.Cursor != "" {
		b, err := base64.RawURLEncoding.DecodeString(o.Cursor)
		var c searchCursor
		if err != nil || json.Unmarshal(b, &c) != nil || c.Source == "" || c.Account == "" || c.ID == "" {
			return "", nil, ErrSearchCursor
		}
		if score != "0" {
			where += " and (" + score + ",m.sent_at,m.source,m.account,m.id)<(?,?,?,?,?)"
			args = append(args, c.Score)
		} else {
			where += " and (m.sent_at,m.source,m.account,m.id)" + cmp + "(?,?,?,?)"
		}
		args = append(args, c.At, c.Source, c.Account, c.ID)
	}
	// 先对命中键分页，只取这一页的正文、附件和会话标题。FTS 驱动查询，避免稀有词扫描整库。
	query := `with page as materialized (
		select m.docid, ` + score + ` as weight, ` + total + ` as hits from ` + from + `
		where ` + where + `
 order by weight desc,` + order + ` limit ?
	)
	select m.source,m.account,m.id,m.session_id,m.seq,m.sent_at,ifnull(m.sender_id,''),
	       ifnull(m.sender_name,''),m.is_self,m.kind,ifnull(m.text,''),ifnull(m.voice_text,''),
	       ifnull(m.quote_sender,''),ifnull(m.quote_text,''),ifnull(m.attachments,''),
	       ifnull(m.extra,''),coalesce(nullif(s.remark,''),nullif(s.name,''),m.session_id),page.weight,page.hits
	from page join msg m on m.docid=page.docid
	left join session s on s.source=m.source and s.account=m.account and s.session_id=m.session_id
	order by page.weight desc,` + order
	return query, append(args, o.Limit+1), nil
}

// SearchPage 按时间和消息唯一键倒序分页，时间戳相同也不会漏掉命中。
func (x *Index) SearchPage(ctx context.Context, o SearchOptions) ([]Hit, string, error) {
	if o.Limit <= 0 || o.Limit > 500 {
		o.Limit = 100
	}
	query, args, err := x.searchSQL(o)
	if err != nil || query == "" {
		return nil, "", err
	}
	hits, err := x.scanHits(ctx, query, args...)
	if err != nil || len(hits) <= o.Limit {
		return hits, "", err
	}
	m := hits[o.Limit-1].Message
	b, err := json.Marshal(searchCursor{hits[o.Limit-1].score, millis(m.SentAt), m.Source, m.Account, m.ID})
	if err != nil {
		return nil, "", err
	}
	return hits[:o.Limit], base64.RawURLEncoding.EncodeToString(b), nil
}

// MessagesAround 按真实会话键定位，包含目标和前后各至多 50 条消息。
func (x *Index) MessagesAround(f Filter, sessionID, aroundID string) ([]model.Message, model.Session, error) {
	var s model.Session
	sessions, err := x.scanSessions(`select source,account,session_id,ifnull(name,''),ifnull(remark,''),
		ifnull(type,''),ifnull(avatar,''),member_count,last_at,ifnull(last_text,''),ifnull(last_kind,''),messages
		from session where source=? and account=? and session_id=?`, f.Source, f.Account, sessionID)
	if err != nil {
		return nil, s, err
	}
	if len(sessions) == 0 {
		return nil, s, sql.ErrNoRows
	}
	msgs, err := x.scanMessages(`with target as (
		select sent_at,seq,id from msg where source=?1 and account=?2 and session_id=?3 and id=?4
	), earlier as (
		select docid from msg where source=?1 and account=?2 and session_id=?3
		and (sent_at,seq,id)<=(select * from target) order by sent_at desc,seq desc,id desc limit 51
	), later as (
		select docid from msg where source=?1 and account=?2 and session_id=?3
		and (sent_at,seq,id)>(select * from target) order by sent_at,seq,id limit 50
	)
	select source,account,id,session_id,seq,sent_at,ifnull(sender_id,''),ifnull(sender_name,''),is_self,kind,
		ifnull(text,''),ifnull(voice_text,''),ifnull(quote_sender,''),ifnull(quote_text,''),ifnull(attachments,''),ifnull(extra,'')
	from msg where docid in (select docid from earlier union all select docid from later) order by sent_at,seq,id`, f.Source, f.Account, sessionID, aroundID)
	if err != nil {
		return nil, s, err
	}
	if len(msgs) == 0 {
		return nil, s, sql.ErrNoRows
	}
	return msgs, sessions[0], nil
}

const searchSelf = "(m.is_self=1 or (m.source='wechat' and coalesce(m.sender_id,'')=m.account))"
const searchSender = `case when ` + searchSelf + ` then '' when m.sender_id=m.session_id and exists(
 select 1 from session s where s.source=m.source and s.account=m.account and s.session_id=m.session_id and s.type='group')
 then '' else coalesce(m.sender_id,'') end`

// 只读会话的成员键和展示名，不解析正文或附件。
func (x *Index) SearchMembers(ctx context.Context, f Filter, id string) ([]MemberIdentity, error) {
	if f.Source == "" {
		f.Source = "mix"
	}
	where, args, err := scopeWhere(InsightsOptions{Scope: "session", Source: f.Source, Account: f.Account, SessionID: id}, false)
	if err != nil {
		return nil, err
	}
	rows, err := x.db.QueryContext(ctx, `select m.source,m.account,`+searchSelf+`,`+searchSender+`,max(coalesce(m.sender_name,'')) from msg m where `+where+` group by 1,2,3,4 order by count(*) desc,1,2,4`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []MemberIdentity{}
	for rows.Next() {
		var u MemberIdentity
		if err := rows.Scan(&u.Source, &u.Account, &u.Self, &u.Sender, &u.Name); err != nil {
			return nil, err
		}
		if u.Self {
			u.Name = "我"
		} else if strings.TrimSpace(u.Sender) == "" {
			continue
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
