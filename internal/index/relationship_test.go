package index

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestRelationship(t *testing.T) {
	x, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	_, err = x.db.Exec(`insert into session(source,account,session_id,type) values
 ('wechat','a','s','private'),('wechat','a','g','group')`)
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 1, 31, 15, 59, 0, 0, time.UTC)
	o := InsightsOptions{Scope: "session", Source: "wechat", Account: "a", SessionID: "s", Timezone: "Asia/Shanghai"}
	get := func(status string) []*InteractionMonth {
		t.Helper()
		r, e := x.Relationship(context.Background(), o)
		if e != nil || r.Status != status {
			t.Fatalf("%+v %v", r, e)
		}
		return r.Months
	}
	get("empty")
	add := func(id, sender, kind string, delta time.Duration, self bool) {
		t.Helper()
		_, e := x.db.Exec(`insert into msg(source,account,session_id,id,sender_id,sender_name,kind,is_self,sent_at)
 values ('wechat','a','s',?,?,'同名',?,?,?)`, id, sender, kind, self, base.Add(delta).UnixMilli())
		if e != nil {
			t.Fatal(e)
		}
	}
	add("0", "x", "system", 0, false)
	add("1", "x", "recall", time.Minute, false)
	get("empty")
	add("2", "a", "text", 0, false)
	add("3", "local", "image", time.Minute, true)
	m := get("ok")
	if len(m) != 2 || m[0].Self.Starts != 1 || m[0].Self.Ends != 0 || m[1].Self.Ends != 1 || m[1].Self.Followups[1] != 1 || m[1].Self.Replies != 0 {
		t.Fatalf("单方跨月 %+v", m)
	}
	add("4", "b", "text", 31*time.Minute, false)
	add("5", "b", "text", 36*time.Minute, false)
	add("6", "a", "text", 36*time.Minute+24*time.Hour, true)
	add("7", "b", "text", 36*time.Minute+48*time.Hour+time.Millisecond, false)
	m = get("ok")
	s, p := m[1].Self, m[1].Peer
	if p.Replies != 1 || p.ReplyMillis != 1800000 || p.Followups[1] != 0 || p.Followups[5] != 1 || p.Returns != 1 || s.Returns != 0 || p.Ends != 2 || s.Ends != 1 || s.Starts != 1 || p.Starts != 1 {
		t.Fatalf("间隔边界 %+v %+v", s, p)
	}
	o.Timezone = "UTC"
	if a := get("ok")[0]; a.Peer.Replies != 1 || a.Self.Messages != 2 {
		t.Fatalf("UTC %+v", a)
	}
	o.From = base.Add(31 * time.Minute).UnixMilli()
	o.To = o.From
	if a := get("ok")[0]; a.Peer.Starts != 1 || a.Peer.Ends != 1 || a.Peer.Replies != 0 || a.Self.Messages != 0 {
		t.Fatalf("区间 %+v", a)
	}
	o.From, o.To = 0, 0
	if _, err := x.db.Exec(`update session set remark='朋友' where session_id='s'`); err != nil {
		t.Fatal(err)
	}
	o.Source, o.Account, o.SessionID = "mix", "", "朋友"
	if get("ok")[0].Self.Messages != 2 {
		t.Fatal("唯一融合名应还原微信账号和本人身份")
	}
	o.Source, o.Account, o.SessionID = "wechat", "a", "s"
	add("8", "other", "text", time.Minute, false)
	get("ambiguous")
	o.SessionID = "g"
	get("scope")
	o.SessionID = "s"
	o.Account = "another"
	get("empty")
	o.Source, o.Account, o.SessionID = "mix", "", "朋友"
	get("ambiguous")
	if _, err := x.db.Exec(`insert into session(source,account,session_id,name,type) values ('wechat','c','duplicate','朋友','private')`); err != nil {
		t.Fatal(err)
	}
	get("scope")
	o = InsightsOptions{Scope: "all"}
	get("scope")
}
