package index

import (
	"context"
	"database/sql"
	"sort"
	"time"

	"github.com/chenz/chat-analyze/internal/model"
)

type InsightSession struct {
	Source   string `json:"source"`
	Account  string `json:"account"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	Messages int    `json:"messages"`
}

type InsightSender struct {
	Name     string `json:"name"`
	Messages int    `json:"messages"`
}

type Insights struct {
	Messages      int                        `json:"messages"`
	Sessions      int                        `json:"sessions"`
	SessionType   model.SessionType          `json:"sessionType"`
	FirstAt       int64                      `json:"firstAt"`
	LastAt        int64                      `json:"lastAt"`
	SpanDays      int                        `json:"spanDays"`
	ActiveDays    int                        `json:"activeDays"`
	DailyAverage  float64                    `json:"dailyAverage"`
	LongestStreak int                        `json:"longestStreak"`
	Daily         map[string]int             `json:"daily"`
	DailyByKind   map[string]map[string]int  `json:"dailyByKind"`
	DailySenders  map[string][]InsightSender `json:"dailySenders"`
	Hours         [24]int                    `json:"hours"`
	Kinds         map[string]int             `json:"kinds"`
	Sources       map[string]int             `json:"sources"`
	TopSessions   []InsightSession           `json:"topSessions"`
	Senders       []InsightSender            `json:"senders"`
	SelfMessages  int                        `json:"selfMessages"`
}

// Insights 的每个分布都读取同一份快照，避免同步中途改变分母。
func (x *Index) Insights(ctx context.Context, o InsightsOptions) (Insights, error) {
	var out Insights
	where, args, err := x.insightsWhere(o)
	if err != nil {
		return out, err
	}
	loc, err := o.location()
	if err != nil {
		return out, err
	}
	tx, err := x.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	out = Insights{Daily: map[string]int{}, DailySenders: map[string][]InsightSender{}, Kinds: map[string]int{}, Sources: map[string]int{}, TopSessions: []InsightSession{}, Senders: []InsightSender{}}
	query := func(sqlText string, scan func(*sql.Rows) error) error {
		rows, err := tx.QueryContext(ctx, sqlText, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if err := scan(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	err = query(sessionCounts(where)+` order by a.n desc,a.source,a.account,a.session_id`, func(rows *sql.Rows) error {
		s, err := scanScopedSession(rows)
		if err != nil {
			return err
		}
		out.Sessions++
		out.Messages += s.Messages
		out.Sources[s.Source] += s.Messages
		if o.Scope == "session" && (out.SessionType == "" || s.Type == model.SessionGroup) {
			out.SessionType = s.Type
		}
		if len(out.TopSessions) < 10 {
			name := s.Title()
			if name == "" {
				name = s.ID
			}
			out.TopSessions = append(out.TopSessions, InsightSession{s.Source, s.Account, s.ID, name, s.Messages})
		}
		return nil
	})
	if err != nil || out.Messages == 0 {
		return out, err
	}
	err = query(`select m.kind,count(*),sum(m.is_self),min(m.sent_at),max(m.sent_at) from msg m where `+where+` group by m.kind`, func(rows *sql.Rows) error {
		var kind string
		var count, self int
		var first, last int64
		if err := rows.Scan(&kind, &count, &self, &first, &last); err != nil {
			return err
		}
		if len(out.Kinds) == 0 || first < out.FirstAt {
			out.FirstAt = first
		}
		if last > out.LastAt {
			out.LastAt = last
		}
		out.Kinds[kind] = count
		out.SelfMessages += self
		return nil
	})
	if err != nil {
		return out, err
	}
	// 按 UTC 时间桶压缩后再在 Go 中转换时区，避免传输每条消息。桶宽由区间内的
	// 时区偏移和夏令时切换点决定，保证桶不会跨本地小时边界。
	width := insightBucketMillis(out.FirstAt, out.LastAt, loc)
	out.DailyByKind = make(map[string]map[string]int, len(out.Kinds))
	dailyRows, err := tx.QueryContext(ctx, `select min(m.sent_at),m.kind,count(*) from msg m where `+where+` group by m.sent_at/?,m.kind`, append(args, width)...)
	if err != nil {
		return out, err
	}
	for dailyRows.Next() {
		var at int64
		var count int
		var kind string
		if err := dailyRows.Scan(&at, &kind, &count); err != nil {
			_ = dailyRows.Close()
			return out, err
		}
		t := time.UnixMilli(at).In(loc)
		day := t.Format(time.DateOnly)
		out.Daily[day] += count
		if out.DailyByKind[kind] == nil {
			out.DailyByKind[kind] = make(map[string]int)
		}
		out.DailyByKind[kind][day] += count
		out.Hours[t.Hour()] += count
	}
	if err := dailyRows.Err(); err != nil {
		_ = dailyRows.Close()
		return out, err
	}
	if err := dailyRows.Close(); err != nil {
		return out, err
	}
	// 日历悬停需要“这天谁发了多少条”。按同一时间桶 + 发送者聚合，
	// 再在 Go 里换算本地日期；噪声消息不进入明细，避免群名再次冒充成员。
	byDay := map[string]map[string]int{}
	rows, err := tx.QueryContext(ctx, `select min(m.sent_at),case
			when m.is_self then '我' else coalesce(max(nullif(m.sender_name,'')),nullif(m.sender_id,''),'未知成员')
		end,count(*)
		from msg m where `+where+` and m.kind not in ('system','recall','other','call')
		and (m.is_self or ifnull(m.sender_id,'') != m.session_id)
		group by m.sent_at/?,m.source,m.account,m.is_self,case
			when m.is_self then '' else coalesce(nullif(m.sender_id,''),m.sender_name)
		end`, append(args, width)...)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var at int64
		var sender string
		var count int
		if err := rows.Scan(&at, &sender, &count); err != nil {
			_ = rows.Close()
			return out, err
		}
		day := time.UnixMilli(at).In(loc).Format(time.DateOnly)
		if byDay[day] == nil {
			byDay[day] = map[string]int{}
		}
		byDay[day][sender] += count
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return out, err
	}
	if err := rows.Close(); err != nil {
		return out, err
	}
	for day, senders := range byDay {
		names := make([]string, 0, len(senders))
		for name := range senders {
			names = append(names, name)
		}
		sort.Slice(names, func(i, j int) bool {
			if senders[names[i]] != senders[names[j]] {
				return senders[names[i]] > senders[names[j]]
			}
			return names[i] < names[j]
		})
		if len(names) > 8 {
			names = names[:8]
		}
		list := make([]InsightSender, 0, len(names))
		for _, name := range names {
			list = append(list, InsightSender{Name: name, Messages: senders[name]})
		}
		out.DailySenders[day] = list
	}
	out.calendarStats()
	if o.Scope == "session" && out.SessionType == model.SessionGroup {
		// 微信群系统消息没有真实发送者，导出时会退化成会话 ID/群名；
		// 通话、撤回等噪声也不是成员发言，不进入排行。
		err = query(`select case when m.is_self then '我' else coalesce(max(nullif(m.sender_name,'')),nullif(m.sender_id,''),'未知成员') end,count(*) n
		from msg m where `+where+` and m.kind not in ('system','recall','other','call')
		and (m.is_self or ifnull(m.sender_id,'') != m.session_id)
		group by m.source,m.account,m.is_self,case when m.is_self then '' else coalesce(nullif(m.sender_id,''),m.sender_name) end
		order by n desc,1 limit 10`, func(rows *sql.Rows) error {
			var sender InsightSender
			if err := rows.Scan(&sender.Name, &sender.Messages); err != nil {
				return err
			}
			out.Senders = append(out.Senders, sender)
			return nil
		})
		if err != nil {
			return out, err
		}
	}
	return out, tx.Commit()
}

func insightBucketMillis(first, last int64, loc *time.Location) int64 {
	width := int64(3600)
	reduce := func(v int64) {
		if v < 0 {
			v = -v
		}
		for v != 0 {
			width, v = v, width%v
		}
	}
	for t := time.UnixMilli(first).In(loc); t.UnixMilli() <= last; {
		_, offset := t.Zone()
		reduce(int64(offset))
		_, end := t.ZoneBounds()
		if end.IsZero() || end.UnixMilli() > last {
			break
		}
		if !end.After(t) {
			return 1000
		}
		reduce(end.Unix())
		t = end
	}
	return width * 1000
}

func (out *Insights) calendarStats() {
	days := make([]string, 0, len(out.Daily))
	for day := range out.Daily {
		days = append(days, day)
	}
	sort.Strings(days)
	out.ActiveDays = len(days)
	// 使用公历日期的序号，以免 23 或 25 小时的夏令时切换日打断连续记录。
	var first, prev int64
	var streak int
	for i, day := range days {
		t, _ := time.Parse(time.DateOnly, day)
		ordinal := t.Unix() / 86400
		if i == 0 {
			first = ordinal
		}
		if ordinal != prev+1 {
			streak = 0
		}
		streak++
		out.LongestStreak = max(out.LongestStreak, streak)
		prev = ordinal
	}
	out.SpanDays = int(prev-first) + 1
	out.DailyAverage = float64(out.Messages) / float64(out.SpanDays)
}
