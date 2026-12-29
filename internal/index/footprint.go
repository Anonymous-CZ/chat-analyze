package index

import (
	"context"
	"fmt"
	"time"
)

type FootprintCount struct {
	Messages int `json:"messages"`
	Contacts int `json:"contacts"`
}

// Footprint 一次查询返回本地年、月、日三个粒度的非空桶。只返回计数，不读取正文。
// 私聊以平台、账号、原始会话 ID 区分，不能按同名会话推断跨账号身份。
func (x *Index) Footprint(ctx context.Context, o InsightsOptions) (map[string]FootprintCount, error) {
	if o.Scope != "all" {
		return nil, fmt.Errorf("%w：足迹仅支持按平台和账号筛选", ErrInvalidInsights)
	}
	where, args, err := x.insightsWhere(o)
	if err != nil {
		return nil, err
	}
	loc, _ := o.location()
	rows, err := x.db.QueryContext(ctx, `select m.sent_at,m.source,m.account,m.session_id,
 coalesce(s.type='private' and coalesce(s.member_count,0)<=2 and m.session_id<>''
 and m.session_id<>m.account and m.session_id<>coalesce(m.sender_id,''),0)
 from msg m left join session s using(source,account,session_id)
 where `+where+` and m.is_self=1 and m.sent_at>0 and `+conversationMessages+`
 order by m.source,m.account,m.session_id,m.sent_at`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]FootprintCount)
	// 按原始会话顺序读，只需保留当前私聊已计入的周期，避免保存整库联系人集合。
	type identity struct{ source, account, session string }
	var previous identity
	seen := map[string]bool{}
	for rows.Next() {
		var at int64
		var key identity
		var direct bool
		if err := rows.Scan(&at, &key.source, &key.account, &key.session, &direct); err != nil {
			return nil, err
		}
		if key != previous {
			clear(seen)
			previous = key
		}
		day := time.UnixMilli(at).In(loc).Format(time.DateOnly)
		for _, period := range []string{day[:4], day[:7], day} {
			count := out[period]
			count.Messages++
			if direct && !seen[period] {
				count.Contacts++
				seen[period] = true
			}
			out[period] = count
		}
	}
	return out, rows.Err()
}
