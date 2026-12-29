package index

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestTimeStats(t *testing.T) {
	x, err := Open(filepath.Join(t.TempDir(), "time.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	o := InsightsOptions{Scope: "session", Source: "wechat", Account: "a", SessionID: "g", Timezone: "Asia/Shanghai"}
	read := func() TimeStats {
		t.Helper()
		s, e := x.TimeStats(context.Background(), o)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	if s := read(); s.All.Messages != 0 || len(s.Members) != 0 || s.Start != "" {
		t.Fatal(s)
	}
	// 周日 23:59 至周一 00:00，跨年。
	a := time.Date(2023, 12, 31, 15, 59, 59, 999000000, time.UTC).UnixMilli()
	fall := time.Date(2024, 11, 3, 5, 30, 0, 0, time.UTC).UnixMilli()
	_, err = x.db.Exec(`insert into session(source,account,session_id,name,type) values
 ('wechat','a','g','同名','group'),('dingtalk','b','s','同名','private');
 insert into msg(source,account,session_id,id,sent_at,sender_id,sender_name,is_self,kind) values
 ('wechat','a','g','1',?,'u','李',0,'text'),
 ('wechat','a','g','2',?,'v','李',0,'voice'),
 ('wechat','a','g','3',?,'g','群',0,'system'),
 ('wechat','a','g','4',?,'a','本人',0,'image'),
 ('wechat','a','g','5',0,'u','李',0,'text'),
 ('dingtalk','b','s','6',?,'u','李',0,'text'),
 ('dingtalk','b','s','7',?,'u','李',0,'text')`, a, a+1, a+1, a+1, fall, fall+3600000)
	if err != nil {
		t.Fatal(err)
	}
	s := read()
	if s.Start != "2023-12-31" || s.End != "2024-01-01" || s.All.Messages != 4 || s.All.Slots[167] != 1 || s.All.Slots[0] != 3 || len(s.Members) != 3 || !s.Members[0].Self || s.Members[1].Daily["2023-12-31"] != 1 || s.Members[2].Daily["2024-01-01"] != 1 {
		t.Fatal(s)
	}
	o.Timezone = "UTC"
	if s = read(); s.All.Daily["2023-12-31"] != 4 || s.All.Slots[159] != 1 || s.All.Slots[160] != 3 {
		t.Fatal(s)
	}
	o.From, o.To = a-86400000, a
	if s = read(); s.All.Messages != 1 || s.Start != "2023-12-30" || s.End != "2023-12-31" {
		t.Fatal(s)
	}
	o.From, o.To = a+2, a+3000
	if read().All.Messages != 0 {
		t.Fatal("空范围")
	}
	o = InsightsOptions{Scope: "session", Source: "mix", SessionID: "同名", Timezone: "America/New_York"}
	if s = read(); s.All.Messages != 6 || len(s.Members) != 4 || s.All.Slots[145] != 2 {
		t.Fatal(s)
	}
	o = InsightsOptions{Scope: "all", Source: "dingtalk", Account: "b", Timezone: "America/New_York"}
	if s = read(); s.All.Messages != 2 || s.All.Daily["2024-11-03"] != 2 || s.All.Slots[145] != 2 {
		t.Fatal(s)
	}
	o = InsightsOptions{Scope: "all"}
	if read().All.Messages != 6 {
		t.Fatal("全局统计")
	}
}
