package index

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestJourney(t *testing.T) {
	x, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	o := InsightsOptions{Scope: "session", Source: "wechat", Account: "a", SessionID: "s", Timezone: "Asia/Shanghai"}
	read := func() Journey {
		t.Helper()
		j, e := x.Journey(context.Background(), o)
		if e != nil {
			t.Fatal(e)
		}
		return j
	}
	if j := read(); j.Messages != 0 || j.Months == nil {
		t.Fatal(j)
	}
	start := time.Date(2025, 12, 31, 15, 45, 0, 0, time.UTC).UnixMilli()
	half := int64(1800000)
	day := int64(86400000)
	_, err = x.db.Exec(`insert into session(source,account,session_id,name,type) values
 ('wechat','a','s','同名','group'),('wechat','b','s','同名','private');
 insert into msg(source,account,session_id,id,sender_name,kind,text,sent_at) values
 ('wechat','a','s','0','甲','text','无日期',0),
 ('wechat','a','s','1','甲','text','第一条',?),
 ('wechat','a','s','2','乙','image','',?),
 ('wechat','a','s','3','丙','text','另起',?),
 ('wechat','a','s','4','丁','text','一天',?),
 ('wechat','a','s','5','甲','system','通知',?),
 ('wechat','a','s','6','甲','recall','撤回',?),
 ('wechat','a','s','7','乙','text','最后',?),
 ('wechat','b','s','8','戊','text','不同会话',?)`,
		start, start+half, start+2*half+1, start+2*half+1+day, start+3*day, start+4*day, start+80*day, start+half+1)
	if err != nil {
		t.Fatal(err)
	}
	j := read()
	if j.Messages != 5 || len(j.Months) != 3 || j.Months[1] != (JourneyMonth{"2026-01", 3, 2}) || j.First.Preview != "第一条" || j.Last.Preview != "最后" || j.Longest.Messages != 2 || j.Longest.End-j.Longest.Start != half || j.Longest.Last.Preview != "[图片]" || j.Silence == nil || j.Silence.Start != start+2*half+1+day || j.Silence.Last.Sender != "乙" {
		t.Fatalf("%+v", j)
	}
	o.To = start + 2*half + 1 + day
	if j := read(); j.Silence != nil {
		t.Fatalf("恰好24小时 %+v", j)
	}
	o.To = start
	if j := read(); j.Messages != 1 || j.First != j.Last || j.Longest.Messages != 1 || j.Silence != nil {
		t.Fatalf("单条 %+v", j)
	}
	o.From, o.To = start+1, start+half-1
	if read().Messages != 0 {
		t.Fatal("空区间")
	}
	o.From, o.To = 0, 0
	o.Timezone = "UTC"
	if j := read(); j.Months[0].Messages != 3 {
		t.Fatal(j.Months)
	}
	o.Source, o.Account, o.SessionID = "mix", "", "同名"
	if j := read(); j.Messages != 6 || j.Longest.Messages != 2 || j.Months[0].Days != 1 {
		t.Fatalf("融合串段 %+v", j)
	}
	o = InsightsOptions{Scope: "all", Source: "wechat", Account: "b"}
	if j := read(); j.Messages != 1 || j.First.Sender != "戊" {
		t.Fatal(j)
	}
	if _, err := x.db.Exec(`update msg set sender_id=session_id,sender_name='同名' where account='a' and id='1'`); err != nil {
		t.Fatal(err)
	}
	o.Account = "a"
	if j := read(); j.First.Sender != "未知群成员" {
		t.Fatal("群名不应当作成员", j.First)
	}
}
