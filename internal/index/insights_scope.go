package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata" // Windows 单文件发行版也要能加载浏览器传来的 IANA 时区。

	"github.com/chenz/chat-analyze/internal/model"
)

var ErrInvalidInsights = errors.New("无效的分析范围")

type InsightsOptions struct {
	Scope, Source, Account, SessionID, Timezone string
	From, To                                    int64 // Unix 毫秒，双端包含，零表示不限。
}

func (o InsightsOptions) location() (*time.Location, error) {
	if o.Timezone == "" {
		return time.Local, nil
	}
	return time.LoadLocation(o.Timezone)
}

func (o InsightsOptions) Validate() error {
	switch {
	case o.Scope != "all" && o.Scope != "session":
		return fmt.Errorf("%w：scope 必须为 all 或 session", ErrInvalidInsights)
	case o.Scope == "all" && o.SessionID != "":
		return fmt.Errorf("%w：全局分析不能指定会话", ErrInvalidInsights)
	case o.Account != "" && (o.Source == "" || o.Source == "mix"):
		return fmt.Errorf("%w：账号必须绑定具体平台", ErrInvalidInsights)
	case o.Scope == "session" && (o.SessionID == "" || o.Source == "" || (o.Source != "mix" && o.Account == "")):
		return fmt.Errorf("%w：请提供完整会话标识", ErrInvalidInsights)
	case o.From < 0 || o.To < 0 || (o.To != 0 && o.From > o.To):
		return fmt.Errorf("%w：日期区间无效", ErrInvalidInsights)
	}
	if _, err := o.location(); err != nil {
		return fmt.Errorf("%w：无法识别时区", ErrInvalidInsights)
	}
	return nil
}

const mixedSessionMatch = "coalesce(nullif(remark,''),nullif(name,''),session_id)=?"

// insightsWhere 供各消息查询共用。绑定参数，限定 m 别名，不把展示名当真实会话 ID。
func (x *Index) insightsWhere(o InsightsOptions) (string, []any, error) {
	return scopeWhere(o, true)
}

func scopeWhere(o InsightsOptions, analysis bool) (string, []any, error) {
	if err := o.Validate(); err != nil {
		return "", nil, err
	}
	conds := []string{"1=1"}
	var args []any
	add := func(cond string, arg any) { conds = append(conds, cond); args = append(args, arg) }
	if o.Source != "" && o.Source != "mix" {
		add("m.source=?", o.Source)
	}
	if o.Account != "" {
		add("m.account=?", o.Account)
	}
	if analysis && o.Scope == "all" {
		conds = append(conds, analysisSQL("m"))
	}
	if o.Scope == "session" {
		if o.Source == "mix" {
			add(`(m.source,m.account,m.session_id) in (select source,account,session_id from session s
 where `+mixedSessionMatch+" and "+visibleGroupSQL("s")+")", o.SessionID)
		} else {
			add("m.session_id=?", o.SessionID)
		}
	}
	if o.From > 0 {
		add("m.sent_at>=?", o.From)
	}
	if o.To > 0 {
		add("m.sent_at<=?", o.To)
	}
	return strings.Join(conds, " and "), args, nil
}

// ScopedSessions 返回范围内最近活跃的真实会话，计数与最后时间均只取区间内消息。
func (x *Index) ScopedSessions(ctx context.Context, o InsightsOptions, limit int) ([]model.Session, error) {
	where, args, err := x.insightsWhere(o)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	rows, err := x.db.QueryContext(ctx, sessionCounts(where)+` order by a.last_at desc,a.source,a.account,a.session_id limit ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var sessions []model.Session
	for rows.Next() {
		s, err := scanScopedSession(rows)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, s)
	}
	return sessions, rows.Err()
}

func sessionCounts(where string) string {
	return `select a.source,a.account,a.session_id,coalesce(s.name,''),coalesce(s.remark,''),coalesce(s.type,''),a.n,a.last_at
	 from (select m.source,m.account,m.session_id,count(*) n,max(m.sent_at) last_at from msg m where ` + where + `
	 group by m.source,m.account,m.session_id) a left join session s using(source,account,session_id)`
}

func scanScopedSession(rows *sql.Rows) (model.Session, error) {
	var s model.Session
	var last int64
	err := rows.Scan(&s.Source, &s.Account, &s.ID, &s.Name, &s.Remark, &s.Type, &s.Messages, &last)
	s.LastAt = fromMillis(last)
	return s, err
}
