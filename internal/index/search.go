package index

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"

	"github.com/chenz/chat-analyze/internal/model"
)

type SearchOptions struct {
	Analysis                       bool // 分析工具遵循统计口径，普通检索仍覆盖原始索引。
	Filter                         Filter
	Query, SessionID, Kind, Cursor string
	From, To                       int64
	Limit                          int
}

type searchCursor struct {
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
	if match == "" {
		return "", nil, nil
	}
	if o.Kind != "" {
		where += " and m.kind=?"
		args = append(args, o.Kind)
	}
	if o.Cursor != "" {
		b, err := base64.RawURLEncoding.DecodeString(o.Cursor)
		var c searchCursor
		if err != nil || json.Unmarshal(b, &c) != nil || c.Source == "" || c.Account == "" || c.ID == "" {
			return "", nil, ErrSearchCursor
		}
		where += " and (m.sent_at,m.source,m.account,m.id)<(?,?,?,?)"
		args = append(args, c.At, c.Source, c.Account, c.ID)
	}
	// 先对命中键分页，只取这一页的正文、附件和会话标题。FTS 驱动查询，避免稀有词扫描整库。
	query := `with page as materialized (
		select m.docid from msg_fts cross join msg m on m.docid=msg_fts.rowid
		where ` + where + ` and msg_fts match ?
		order by m.sent_at desc,m.source desc,m.account desc,m.id desc limit ?
	)
	select m.source,m.account,m.id,m.session_id,m.seq,m.sent_at,ifnull(m.sender_id,''),
	       ifnull(m.sender_name,''),m.is_self,m.kind,ifnull(m.text,''),ifnull(m.voice_text,''),
	       ifnull(m.quote_sender,''),ifnull(m.quote_text,''),ifnull(m.attachments,''),
	       ifnull(m.extra,''),coalesce(nullif(s.remark,''),nullif(s.name,''),m.session_id)
	from page join msg m on m.docid=page.docid
	left join session s on s.source=m.source and s.account=m.account and s.session_id=m.session_id
	order by m.sent_at desc,m.source desc,m.account desc,m.id desc`
	return query, append(args, match, o.Limit+1), nil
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
	b, err := json.Marshal(searchCursor{millis(m.SentAt), m.Source, m.Account, m.ID})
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
