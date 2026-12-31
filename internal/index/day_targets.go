package index

import (
	"context"
	"fmt"
	"time"

	"github.com/chenz/chat-analyze/internal/model"
)

// DayTarget 只返回定位键和会话统计。Messages 与格子一样包含所有记录，ID 只取可对话的消息。
type DayTarget struct {
	Session  model.Session `json:"session"`
	Messages int           `json:"messages"`
	ID       string        `json:"id"`
}

func (x *Index) DayTargets(ctx context.Context, o InsightsOptions, date string) ([]DayTarget, error) {
	out := []DayTarget{}
	if err := o.Validate(); err != nil {
		return nil, err
	}
	loc, _ := o.location()
	start, err := time.ParseInLocation(time.DateOnly, date, loc)
	if err != nil || start.Format(time.DateOnly) != date {
		return nil, fmt.Errorf("%w：日期无效", ErrInvalidInsights)
	}
	if date > time.Now().In(loc).Format(time.DateOnly) {
		return out, nil
	}
	// 下一自然日的零点可能相距 23 或 25 小时。
	end := start.AddDate(0, 0, 1).UnixMilli() - 1
	if o.From > end || o.To > 0 && o.To < start.UnixMilli() {
		return out, nil
	}
	if o.From < start.UnixMilli() {
		o.From = start.UnixMilli()
	}
	if o.To == 0 || o.To > end {
		o.To = end
	}
	where, args, err := x.insightsWhere(o)
	if err != nil {
		return nil, err
	}
	// 先在当天范围内按真实会话分组，再按统一时间序选出融合会话首条。
	rows, err := x.db.QueryContext(ctx, `with ranked as (
 select m.source,m.account,m.session_id,m.sent_at,m.seq,m.id,
 case when `+conversationMessages+` then 0 else 1 end noise,
 count(*) over(partition by m.source,m.account,m.session_id) n,
 row_number() over(partition by m.source,m.account,m.session_id
 order by case when `+conversationMessages+` then 0 else 1 end,m.sent_at,m.seq,m.id) pos
 from msg m where `+where+`)
 select r.source,r.account,r.session_id,coalesce(s.name,''),coalesce(s.remark,''),coalesce(s.type,''),s.messages,s.last_at,
 s.member_count,r.n,case when r.noise=0 then r.id else '' end
 from ranked r join session s using(source,account,session_id) where r.pos=1
 order by r.noise,r.sent_at,r.seq,r.source,r.account,r.session_id,r.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t DayTarget
		var at int64
		s := &t.Session
		if err := rows.Scan(&s.Source, &s.Account, &s.ID, &s.Name, &s.Remark, &s.Type, &s.Messages, &at, &s.MemberCount, &t.Messages, &t.ID); err != nil {
			return nil, err
		}
		s.LastAt = fromMillis(at)
		out = append(out, t)
	}
	return out, rows.Err()
}
