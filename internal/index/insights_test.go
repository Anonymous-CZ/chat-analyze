package index

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestInsightsScopes(t *testing.T) {
	x, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	ctx := context.Background()
	o := InsightsOptions{Scope: "all", Timezone: "Asia/Shanghai"}
	empty, err := x.Insights(ctx, o)
	if err != nil || empty.Messages != 0 || empty.SpanDays != 0 || empty.DailyAverage != 0 || empty.TopSessions == nil || empty.Senders == nil || empty.DailySenders == nil {
		t.Fatalf("空库 %+v %v", empty, err)
	}
	start := time.Date(2025, 12, 31, 15, 59, 59, 999000000, time.UTC).UnixMilli()
	_, err = x.db.Exec(`insert into session(source,account,session_id,name,remark,type) values
	 ('wechat','a','s','张三','同学','private'),('dingtalk','a','s','同学','','group'),('wechat','b','s','同学','其他','private');
	 insert into msg(source,account,session_id,id,kind,is_self,sender_name,sent_at) values
	 ('wechat','a','s','1','text',1,'本人',?),('wechat','a','s','2','image',0,'张三',?),
	 ('dingtalk','a','s','1','text',0,'张三',?),('dingtalk','a','s','3','system',0,'同学',?),
	 ('wechat','b','s','1','text',0,'他人',?)`, start, start+1, start+86400001, start+86400001, start+3*86400000+1)
	if err != nil {
		t.Fatal(err)
	}
	a, err := x.Insights(ctx, o)
	if err != nil {
		t.Fatal(err)
	}
	if a.Messages != 5 || a.Sessions != 3 || a.Sources["wechat"] != 3 || a.Sources["dingtalk"] != 2 || a.ActiveDays != 4 || a.SpanDays != 5 || a.LongestStreak != 3 || a.DailyAverage != 1 || a.Hours[0] != 4 || a.Hours[23] != 1 || a.Daily["2026-01-01"] != 1 || a.Kinds["image"] != 1 || a.TopSessions[0].Name != "同学" || a.TopSessions[0].Messages != 2 {
		t.Fatalf("全局 %+v", a)
	}
	if len(a.DailySenders["2025-12-31"]) != 1 || a.DailySenders["2025-12-31"][0].Name != "我" || len(a.DailySenders["2026-01-01"]) != 1 || a.DailySenders["2026-01-02"][0].Name != "张三" || a.DailySenders["2026-01-04"][0].Name != "他人" {
		t.Fatalf("日历发送者 %+v", a.DailySenders)
	}
	if a.DailyByKind["image"]["2026-01-01"] != 1 || a.DailyByKind["text"]["2026-01-01"] != 0 ||
		a.DailyByKind["text"]["2026-01-02"] != 1 || a.DailyByKind["system"]["2026-01-02"] != 1 {
		t.Fatalf("跨日与同一时段的消息类型统计错误 %+v", a.DailyByKind)
	}
	o.Scope, o.Source, o.SessionID = "session", "mix", "同学"
	m, err := x.Insights(ctx, o)
	if err != nil || m.Messages != 4 || m.Sessions != 2 || m.SelfMessages != 1 || m.SessionType != "group" || len(m.Senders) != 3 {
		t.Fatalf("融合 %+v %v", m, err)
	}
	if len(m.DailySenders["2026-01-02"]) != 1 || m.DailySenders["2026-01-02"][0].Name != "张三" {
		t.Fatalf("群聊日历不应把群名当成员：%+v", m.DailySenders)
	}
	ss, err := x.ScopedSessions(ctx, o, 1)
	if err != nil || len(ss) != 1 || ss[0].Source != "dingtalk" || ss[0].ID != "s" {
		t.Fatalf("最近活跃 %+v %v", ss, err)
	}
	o.Source, o.Account, o.SessionID, o.From, o.To = "wechat", "a", "s", start+1, start+1
	p, err := x.Insights(ctx, o)
	if p.DailyByKind["image"]["2026-01-01"] != 1 || len(p.DailyByKind) != 1 {
		t.Fatalf("单会话时间范围 %+v", p.DailyByKind)
	}
	if err != nil || p.Messages != 1 || p.SpanDays != 1 || p.DailyAverage != 1 || p.SessionType != "private" || p.FirstAt != start+1 || p.LastAt != start+1 {
		t.Fatalf("单日 %+v %v", p, err)
	}
}

func TestInsightsInvalid(t *testing.T) {
	for _, o := range []InsightsOptions{{}, {Scope: "all", SessionID: "s"}, {Scope: "all", Account: "a"}, {Scope: "session", Source: "wechat", SessionID: "s"}, {Scope: "session", Source: "mix"}, {Scope: "all", From: 2, To: 1}, {Scope: "all", Timezone: "Bad/Zone"}} {
		if !errors.Is(o.Validate(), ErrInvalidInsights) {
			t.Errorf("接受了无效范围 %+v", o)
		}
	}
}

func TestInsightsTimezone(t *testing.T) {
	for _, tc := range []struct {
		zone  string
		width int64
	}{
		{"America/New_York", 3600000}, {"Asia/Kathmandu", 900000}, {"Australia/Lord_Howe", 1800000},
	} {
		loc, err := time.LoadLocation(tc.zone)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Date(2026, 1, 1, 0, 0, 0, 0, loc)
		if got := insightBucketMillis(start.UnixMilli(), start.AddDate(1, 0, 0).UnixMilli(), loc); got != tc.width {
			t.Errorf("%s: %d != %d", tc.zone, got, tc.width)
		}
	}
}
