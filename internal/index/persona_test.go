package index

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPersonaBoundaries(t *testing.T) {
	x, err := Open(filepath.Join(t.TempDir(), "p.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	s := PersonaScope{Source: "wechat", Account: "a", Timezone: "Asia/Shanghai", Start: "2024-02-29", End: "2024-02-29"}
	at := time.Date(2024, 2, 28, 16, 0, 0, 0, time.UTC).UnixMilli()
	end := at + 86400000
	_, err = x.db.Exec(`insert into msg(source,account,id,session_id,sent_at,sender_id,is_self,kind,text,quote_text) values
 ('wechat','a','1','p',?,'me',1,'text','今天看电影啦！',''),
 ('wechat','a','2','g',?,'me',1,'text','今天看电影啦！',''),
 ('wechat','a','3','g',?,'me',1,'text','看电影',''),
 ('wechat','a','4','g',?,'me',1,'text','看电影',''),
 ('wechat','a','5','g',?,'me',1,'text','周末考试',''),
 ('wechat','a','6','g',?,'me',1,'text','未来',''),
 ('wechat','a','7','g',?,'me',1,'text','过去',''),
 ('wechat','a','8','p',?,'me',1,'text','引用','别人'),
 ('wechat','a','9','p',?,'me',0,'text','非本人',''),
 ('wechat','a','10','p',?,'other',1,'text','身份不符合',''),
 ('wechat','a','11','p',?,'me',1,'voice','转写',''),
 ('wechat','b','12','p',?,'me',1,'text','其他账号',''),
 ('dingtalk','a','13','p',?,'me',1,'text','其他来源','')`,
		at, at+1, at+2, at+3, end-1, end, at-1, at, at, at, at, at, at)
	if err != nil {
		t.Fatal(err)
	}
	read := func() PersonaPreview {
		p, err := x.PersonaPreview(context.Background(), s, "me")
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := read()
	if p.Stats.Count != 5 || p.Stats.Days != 1 || !strings.Contains(p.Notes.Interests, "电影 ×4") || !strings.Contains(p.Notes.Events, "考试") || p.Notes.Phrases == "" {
		t.Fatal(p)
	}
	s.Excluded = []string{p.Samples[0].Key}
	if q := read(); q.Stats.Count != 4 || q.Notes != (PersonaNotes{}) || q.Stats.Fingerprint == p.Stats.Fingerprint {
		t.Fatal(q)
	}
	if _, err := x.PersonaPreview(context.Background(), s, ""); err == nil {
		t.Fatal("unverified identity")
	}
	s.Source = "mix"
	if _, err := x.PersonaPreview(context.Background(), s, "me"); err == nil {
		t.Fatal("mixed identity")
	}
	s.Source = "wechat"
	s.Excluded = nil
	_, err = x.db.Exec(`with recursive n(i) as (values(1) union all select i+1 from n where i<301)
 insert into msg(source,account,id,session_id,sent_at,sender_id,is_self,kind,text)
 select 'wechat','a','test'||i,'p',?+i,'me',1,'text','跑步' from n`, at)
	if err != nil {
		t.Fatal(err)
	}
	if q := read(); q.Stats.Count != 300 || !q.Stats.Limited {
		t.Fatal(q.Stats)
	}
}
