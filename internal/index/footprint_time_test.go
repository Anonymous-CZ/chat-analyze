package index

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestFootprintTime(t *testing.T) {
	x, err := Open(filepath.Join(t.TempDir(), "duration.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	o := InsightsOptions{Scope: "all", Timezone: "Asia/Shanghai"}
	read := func() map[string]ChatDuration {
		t.Helper()
		r, e := x.FootprintTime(context.Background(), o)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	if r := read(); r == nil || len(r) != 0 {
		t.Fatal(r)
	}
	_, err = x.db.Exec(`insert into session(source,account,session_id,type) values
 ('wechat','a','p','private'),('wechat','a','q','private'),('wechat','b','p','private'),
 ('dingtalk','a','p','group'),('wechat','a','bot','official')`)
	if err != nil {
		t.Fatal(err)
	}
	midnight := time.Date(2024, 1, 1, 0, 0, 0, 0, time.FixedZone("UTC+8", 8*3600)).UnixMilli()
	minute := int64(60000)
	seq := 0
	add := func(source, account, session string, at int64, self bool, kind string) {
		t.Helper()
		seq++
		_, e := x.db.Exec(`insert into msg(source,account,session_id,id,sent_at,is_self,kind) values(?,?,?,?,?,?,?)`, source, account, session, seq, at, self, kind)
		if e != nil {
			t.Fatal(e)
		}
	}
	add("wechat", "a", "p", midnight-2*minute, true, "text")
	add("wechat", "a", "p", midnight-2*minute, true, "image")
	add("wechat", "a", "p", midnight-minute, false, "text")
	add("wechat", "a", "p", midnight, true, "system")
	add("wechat", "b", "p", midnight, true, "text")
	add("wechat", "a", "p", 0, true, "text")
	add("wechat", "a", "bot", midnight, true, "text")
	add("wechat", "a", "bot", midnight+minute, true, "text")
	if r := read(); len(r) != 0 {
		t.Fatal("单条、同时间、非本人或跨账号误计", r)
	}
	add("wechat", "a", "p", midnight+3*minute, true, "voice")
	add("wechat", "a", "p", midnight+8*minute+1, true, "text")
	if r := read(); len(r) != 2 || r["2023-12-31"].PrivateMS != 120000 || r["2024-01-01"].PrivateMS != 180000 {
		t.Fatal("跨年与阈值", r)
	}
	add("wechat", "a", "q", midnight+minute, true, "text")
	add("wechat", "a", "q", midnight+4*minute, true, "text")
	add("dingtalk", "a", "p", midnight+2*minute, true, "text")
	add("dingtalk", "a", "p", midnight+6*minute, true, "text")
	if r := read(); r["2024-01-01"] != (ChatDuration{180000, 180000}) {
		t.Fatal("跨类型重叠", r)
	}
	o.From, o.To = midnight, midnight+minute-1
	if r := read(); len(r) != 1 || r["2024-01-01"].PrivateMS != 60000 {
		t.Fatal("边界裁剪", r)
	}
	o.From, o.To = 0, 0
	o.Timezone = "UTC"
	if r := read(); len(r) != 1 || r["2023-12-31"] != (ChatDuration{300000, 180000}) {
		t.Fatal("时区", r)
	}
	o.Source, o.Account = "wechat", "a"
	if r := read(); r["2023-12-31"] != (ChatDuration{360000, 0}) {
		t.Fatal("同类去重", r)
	}
	o.Account = "b"
	if r := read(); len(r) != 0 {
		t.Fatal("单条消息", r)
	}
	o.Timezone = "America/New_York"
	// 秋季回拨，实际相隔两分钟，不能按墙钟相减。
	fall := time.Date(2024, 11, 3, 6, 0, 0, 0, time.UTC).UnixMilli()
	add("wechat", "b", "p", fall-minute, true, "text")
	add("wechat", "b", "p", fall+minute, true, "text")
	if r := read(); r["2024-11-03"].PrivateMS != 120000 {
		t.Fatal("夏令时", r)
	}
}
