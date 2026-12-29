package index

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestFootprintChanges(t *testing.T) {
	x, err := Open(filepath.Join(t.TempDir(), "changes.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	o := InsightsOptions{Scope: "all", Timezone: "Asia/Shanghai"}
	read := func() []*ChangeAccount {
		t.Helper()
		r, err := x.FootprintChanges(context.Background(), o)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := read(); r == nil || len(r) != 0 {
		t.Fatal(r)
	}
	at := time.Date(2025, 1, 1, 0, 0, 0, 0, time.FixedZone("east", 8*3600)).UnixMilli()
	_, err = x.db.Exec(`insert into session(source,account,session_id,name,type) values
 ('wechat','a','p','同名','private'),('wechat','b','p','同名','private'),
 ('dingtalk','a','p','同名','private'),('wechat','a','g','群','group'),
 ('wechat','a','x','来源不明','private');
 insert into msg(source,account,session_id,id,sent_at,sender_id,is_self,kind,quote_sender) values
 ('wechat','a','p','1',?,'p',0,'text',''),
 ('wechat','a','p','2',?,'a',0,'text',''),
 ('wechat','a','p','3',?,'a',1,'text',''),
 ('wechat','a','p','4',?,'p',0,'recall',''),
 ('wechat','a','g','5',?,'a',1,'text','同名'),
 ('wechat','a','g','6',?,'p',0,'text',''),
 ('wechat','b','p','7',?,'p',0,'text',''),
 ('dingtalk','a','p','8',?,'me',1,'text',''),
 ('wechat','a','x','9',?,'q',0,'text',''),
 ('wechat','a','x','10',?,'z',0,'text','')`, at-1800000, at, at+1800001, at+86400000, at, at, at, at, at, at)
	if err != nil {
		t.Fatal(err)
	}
	if r := read(); len(r) != 3 || len(r[2].Contacts) != 1 || r[2].Contacts[0].Months["2025-01"].Messages != 1 {
		t.Fatal(r)
	}
	o.Source, o.Account = "wechat", "a"
	r := read()
	if len(r) != 1 || r[0].Skipped != 1 || len(r[0].Contacts) != 1 || r[0].First != "2024-12-31" || r[0].Last != "2025-01-01" || *r[0].Groups["2025-01"] != (GroupActivity{2, 1, 1}) {
		t.Fatal(r)
	}
	if m := r[0].Contacts[0].Months["2025-01"]; *m != (ChangeMonth{2, 1, 1, 1, at + 1800001}) {
		t.Fatal(m)
	}
	o.Timezone = "UTC"
	if m := read()[0].Contacts[0].Months["2024-12"]; m.Messages != 3 || m.Days != 1 {
		t.Fatal(m)
	}
}
