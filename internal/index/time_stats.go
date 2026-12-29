package index

import (
	"context"
	"sort"
	"time"
)

// 只传非零频数。Slots 从周一 00 时到周日 23 时编号为 0..167。
type TimeCounts struct {
	Messages int            `json:"messages"`
	Daily    map[string]int `json:"daily"`
	Slots    map[int]int    `json:"slots"`
}

func (c *TimeCounts) add(day string, slot int) {
	if c.Messages == 0 {
		c.Daily = make(map[string]int)
		c.Slots = make(map[int]int)
	}
	c.Messages++
	c.Daily[day]++
	c.Slots[slot]++
}

type TimeMember struct {
	MemberIdentity
	TimeCounts
}

type TimeStats struct {
	Start   string        `json:"start"`
	End     string        `json:"end"`
	All     TimeCounts    `json:"all"`
	Members []*TimeMember `json:"members"`
}

func (x *Index) TimeStats(ctx context.Context, o InsightsOptions) (TimeStats, error) {
	where, args, err := x.insightsWhere(o)
	if err != nil {
		return TimeStats{}, err
	}
	loc, _ := o.location()
	rows, err := x.db.QueryContext(ctx, `select `+memberColumns+`,m.sent_at from msg m where `+where+` and m.sent_at>0`, args...)
	if err != nil {
		return TimeStats{}, err
	}
	defer rows.Close()
	out := TimeStats{Members: []*TimeMember{}}
	members := map[memberKey]*TimeMember{}
	for rows.Next() {
		var key memberKey
		var self bool
		var name string
		var at int64
		if err := rows.Scan(&key.source, &key.account, &self, &key.sender, &name, &at); err != nil {
			return TimeStats{}, err
		}
		local := time.UnixMilli(at).In(loc)
		day := local.Format(time.DateOnly)
		slot := ((int(local.Weekday())+6)%7)*24 + local.Hour()
		if out.Start == "" || day < out.Start {
			out.Start = day
		}
		if day > out.End {
			out.End = day
		}
		out.All.add(day, slot)
		id, ok := key.identify(self, name)
		if !ok {
			continue
		}
		m := members[key]
		if m == nil {
			m = &TimeMember{MemberIdentity: id}
			members[key] = m
			out.Members = append(out.Members, m)
		} else if id.Name != "" && (m.Name == "" || id.Name < m.Name) {
			m.Name = id.Name
		}
		m.add(day, slot)
	}
	if err := rows.Err(); err != nil {
		return TimeStats{}, err
	}
	// 所有成员使用同一日期轴，显式筛选保留首尾无消息的日期。
	if o.From != 0 {
		out.Start = time.UnixMilli(o.From).In(loc).Format(time.DateOnly)
	}
	if o.To != 0 {
		out.End = time.UnixMilli(o.To).In(loc).Format(time.DateOnly)
	}
	sort.Slice(out.Members, func(i, j int) bool {
		a, b := out.Members[i], out.Members[j]
		if a.Self != b.Self {
			return a.Self
		}
		if a.Messages != b.Messages {
			return a.Messages > b.Messages
		}
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		if a.Account != b.Account {
			return a.Account < b.Account
		}
		return a.Sender < b.Sender
	})
	return out, nil
}
