package index

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestLanguageCounts(t *testing.T) {
	var c LanguageCounts
	c.addText("好呀！好呀!  走吧？\n见面吗～只说一次。")
	c.addText("好呀，走吧…")
	c.addText("1234，1234。")
	c.finish()
	if len(c.Phrases) != 2 || c.Phrases[0] != (PhraseCount{"好呀", 2}) || c.Phrases[1] != (PhraseCount{"走吧", 2}) {
		t.Fatal(c.Phrases)
	}
	if c.Particles["呀"] != 3 || c.Particles["吗"] != 1 || c.Particles["吧"] != 2 {
		t.Fatal(c.Particles)
	}
	if c.Punctuation["感叹号"] != 2 || c.Punctuation["波浪号"] != 1 || c.Punctuation["省略号"] != 1 {
		t.Fatal(c.Punctuation)
	}
	b, _ := json.Marshal(c)
	if strings.Contains(string(b), "只说一次") {
		t.Fatal("泄露单次短句")
	}
}

func TestLanguageScope(t *testing.T) {
	x, err := Open(filepath.Join(t.TempDir(), "language.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	_, err = x.db.Exec(`insert into session(source,account,session_id,name,type) values
 ('wechat','a','g','同名','group'),('dingtalk','b','s','同名','private');
 insert into msg(source,account,session_id,id,sent_at,sender_id,sender_name,kind,text) values
 ('wechat','a','g','1',1,'u','李','text','出发吧！'),
 ('wechat','a','g','2',2,'u','李','text','出发吧！'),
 ('wechat','a','g','3',3,'v','李','text','出发吧'),
 ('wechat','a','g','4',4,'v','李','voice','出发吧'),
 ('wechat','a','g','5',5,'g','群','text','出发吧'),
 ('dingtalk','b','s','6',6,'u','李','text','出发吧？')`)
	if err != nil {
		t.Fatal(err)
	}
	o := InsightsOptions{Scope: "session", Source: "mix", SessionID: "同名", Timezone: "Asia/Shanghai"}
	read := func() Topics {
		t.Helper()
		r, e := x.Topics(context.Background(), o)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	s := read()
	if len(s.Members) != 3 || s.Messages != 5 {
		t.Fatal(s)
	}
	for _, m := range s.Members {
		if m.Source == "wechat" && m.Sender == "u" {
			if m.Particles["吧"] != 2 || len(m.Phrases) != 1 || m.Phrases[0].Messages != 2 {
				t.Fatal(m)
			}
		} else if len(m.Phrases) != 0 || m.Particles["吧"] != 1 {
			t.Fatal(m)
		}
	}
	o.From, o.To = 2, 2
	if s = read(); len(s.Members) != 1 || len(s.Members[0].Phrases) != 0 || s.Members[0].Punctuation["感叹号"] != 1 {
		t.Fatal(s)
	}
	o = InsightsOptions{Scope: "all", Source: "dingtalk", Account: "b"}
	if s = read(); len(s.Members) != 1 || s.Members[0].Punctuation["问号"] != 1 {
		t.Fatal(s)
	}
}
