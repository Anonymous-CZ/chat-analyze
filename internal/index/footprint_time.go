package index

import (
	"context"
	"fmt"
	"math"
	"sort"
	"time"
)

const footprintGap = 5 * time.Minute

type ChatDuration struct {
	PrivateMS float64 `json:"privateMs"`
	GroupMS   float64 `json:"groupMs"`
}

type chatEdge struct {
	at    int64
	group bool
	delta int
}

// 按区间端点扫描。同类多会话只计一次，两类同时活跃时各分一半。
func unionChatTime(edges []chatEdge) ChatDuration {
	sort.Slice(edges, func(i, j int) bool { return edges[i].at < edges[j].at })
	var result ChatDuration
	var last int64
	var private, group int
	for _, e := range edges {
		ms := float64(e.at - last)
		switch {
		case private > 0 && group > 0:
			result.PrivateMS += ms / 2
			result.GroupMS += ms / 2
		case private > 0:
			result.PrivateMS += ms
		case group > 0:
			result.GroupMS += ms
		}
		if e.group {
			group += e.delta
		} else {
			private += e.delta
		}
		last = e.at
	}
	return result
}

// FootprintTime 只在打开时间投入时查询时间戳和会话键，不加载正文。
// 读取筛选边界两侧至多五分钟以保留跨界区间，输出前裁剪到 [from,to]。
func (x *Index) FootprintTime(ctx context.Context, o InsightsOptions) (map[string]ChatDuration, error) {
	if o.Scope != "all" {
		return nil, fmt.Errorf("%w：足迹仅支持按平台和账号筛选", ErrInvalidInsights)
	}
	if err := o.Validate(); err != nil {
		return nil, err
	}
	loc, _ := o.location()
	from, until := o.From, int64(math.MaxInt64)
	gap := footprintGap.Milliseconds()
	o.From = max(0, o.From-gap)
	if o.To > 0 && o.To < math.MaxInt64 {
		until = o.To + 1
		o.To = min(o.To, math.MaxInt64-gap) + gap
	}
	where, args, err := x.insightsWhere(o)
	if err != nil {
		return nil, err
	}
	rows, err := x.db.QueryContext(ctx, `select m.source,m.account,m.session_id,m.sent_at,s.type='group'
 from msg m join session s using(source,account,session_id)
 where `+where+` and m.is_self=1 and m.sent_at>0 and m.session_id<>'' and `+conversationMessages+`
 and (s.type='group' or (s.type='private' and coalesce(s.member_count,0)<=2
 and m.session_id<>m.account and m.session_id<>coalesce(m.sender_id,'')))
 order by m.sent_at`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type identity struct{ source, account, session string }
	previous := map[identity]int64{}
	daily := map[string][]chatEdge{}
	add := func(day string, start, end int64, group bool) {
		if start < end {
			daily[day] = append(daily[day], chatEdge{start, group, 1}, chatEdge{end, group, -1})
		}
	}
	for rows.Next() {
		var key identity
		var at int64
		var group bool
		if err := rows.Scan(&key.source, &key.account, &key.session, &at, &group); err != nil {
			return nil, err
		}
		last, ok := previous[key]
		previous[key] = at
		if !ok || at <= last || at-last > gap {
			continue
		}
		start, end := max(last, from), min(at, until)
		if start >= end {
			continue
		}
		day := func(ms int64) string { return time.UnixMilli(ms).In(loc).Format(time.DateOnly) }
		first, final := day(start), day(end-1)
		if first != final {
			// 查找日期实际变化的毫秒，不假设每个本地日都恰好 24 小时。
			boundary := start + int64(sort.Search(int(end-start), func(i int) bool { return day(start+int64(i)) != first }))
			add(first, start, boundary, group)
			start = boundary
		}
		add(final, start, end, group)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make(map[string]ChatDuration, len(daily))
	for day, edges := range daily {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		out[day] = unionChatTime(edges)
	}
	return out, nil
}
