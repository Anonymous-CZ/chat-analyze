package index

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestFootprint(t *testing.T) {
	x, err := Open(filepath.Join(t.TempDir(), "footprint.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	o := InsightsOptions{Scope: "all", Timezone: "Asia/Shanghai"}
	read := func() map[string]FootprintCount {
		t.Helper()
		r, err := x.Footprint(context.Background(), o)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := read(); r == nil || len(r) != 0 {
		t.Fatal(r)
	}
	t0 := time.Date(2023, 12, 31, 16, 0, 0, 0, time.UTC).UnixMilli()
	leap := time.Date(2024, 2, 29, 15, 59, 59, 999000000, time.UTC).UnixMilli()
	_, err = x.db.Exec(`insert into session(source,account,session_id,name,type,member_count) values
 ('wechat','a','p','同名','private',2),('wechat','b','p','同名','private',2),
 ('dingtalk','a','p','同名','private',2),('wechat','a','g','群','group',20),
 ('wechat','a','a','自己','private',1),('wechat','a','bad','多人','private',5);
 insert into msg(source,account,session_id,id,sent_at,sender_id,is_self,kind) values
 ('wechat','a','p','1',?,'a',1,'text'),
 ('wechat','a','p','2',?,'a',1,'text'),
 ('wechat','a','p','3',?,'a',1,'voice'),
 ('wechat','a','p','4',?,'a',1,'image'),
 ('wechat','a','p','5',?,'a',1,'text'),
 ('wechat','a','g','6',?,'a',1,'text'),
 ('wechat','b','p','7',?,'b',1,'text'),
 ('dingtalk','a','p','8',?,'me',1,'text'),
 ('wechat','a','p','9',?,'a',0,'text'),
 ('wechat','a','p','10',?,'a',1,'recall'),
 ('wechat','a','p','11',?,'a',1,'system'),
 ('wechat','a','p','12',0,'a',1,'text'),
 ('wechat','a','a','13',?,'a',1,'text'),
 ('wechat','a','bad','14',?,'a',1,'text'),
 ('wechat','a','g','15',?,'p',0,'text')`, t0-1, t0, t0+1, leap, leap+1, t0, t0, t0, t0, t0, t0, t0, t0, t0)
	if err != nil {
		t.Fatal(err)
	}
	r := read()
	if r["2023-12-31"] != (FootprintCount{1, 1}) || r["2024"] != (FootprintCount{9, 3}) || r["2024-01-01"] != (FootprintCount{7, 3}) || r["2024-02-29"].Messages != 1 || r["2024-03"].Contacts != 1 {
		t.Fatal(r)
	}
	o.Source, o.Account = "wechat", "a"
	if r = read(); r["2024"] != (FootprintCount{7, 1}) || r["2024-01"].Contacts != 1 {
		t.Fatal(r)
	}
	o.From, o.To = leap, leap
	if r = read(); len(r) != 3 || r["2024-02-29"].Messages != 1 {
		t.Fatal(r)
	}
	o.To = leap + 1
	o.Timezone = "UTC"
	if r = read(); r["2024-02-29"] != (FootprintCount{2, 1}) {
		t.Fatal(r)
	}
	o.Source, o.Account, o.From, o.To = "dingtalk", "", 0, 0
	if r = read(); r["2023"] != (FootprintCount{1, 1}) {
		t.Fatal(r)
	}
}
