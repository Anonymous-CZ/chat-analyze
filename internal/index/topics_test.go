package index

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestTopicTokens(t *testing.T) {
	var words []string
	for _, s := range []string{"明天讨论项目项目，人工智能 Go go 123 🐣 星河湾！𠮷野", "[图片]"} {
		topicTokens(s, func(w string) { words = append(words, w) })
	}
	if !reflect.DeepEqual(words, []string{"明天", "讨论", "项目", "项目", "人工智能", "go", "go", "星河", "河湾", "𠮷野"}) {
		t.Fatal(words)
	}
}

func TestTopics(t *testing.T) {
	x, e := Open(filepath.Join(t.TempDir(), "test.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer x.Close()
	_, e = x.db.Exec(`insert into session(source,account,session_id,name,type) values
 ('wechat','a','g','同名','group'),('dingtalk','b','s','同名','private');
 insert into msg(source,account,session_id,id,sent_at,sender_id,sender_name,kind,text) values
 ('wechat','a','g','1',1,'u','李','text','我们讨论项目项目 Go'),
 ('wechat','a','g','2',2,'v','李','text','项目开会'),
 ('wechat','a','g','3',3,'g','同名','text','开会'),
 ('wechat','a','g','4',4,'v','李','voice','项目'),
 ('wechat','a','g','5',5,'a','本人','text','聊天记录'),
 ('dingtalk','b','s','6',6,'u','李','text','项目聊天 go'),
 ('dingtalk','b','s','7',7,'u','李','text','[图片]')`)
	if e != nil {
		t.Fatal(e)
	}
	for i, body := range []string{"我们讨论项目项目 Go", "项目开会", "开会", "项目", "聊天记录", "项目聊天 go", "[图片]"} {
		if _, e = x.db.Exec("insert into msg_fts(rowid,text) values(?,?)", i+1, Segment(body)); e != nil {
			t.Fatal(e)
		}
	}
	o := InsightsOptions{Scope: "session", Source: "wechat", Account: "a", SessionID: "g", Timezone: "Asia/Shanghai"}
	read := func() Topics {
		t.Helper()
		result, err := x.Topics(context.Background(), o)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	hits := func(word string, m *MemberIdentity, n int) []TopicHit {
		t.Helper()
		h, e := x.TopicHits(context.Background(), o, word, m)
		if e != nil || len(h) != n {
			t.Fatalf("%s %+v %v", word, h, e)
		}
		return h
	}
	r := read()
	if r.Messages != 4 || len(r.Members) != 3 || r.Terms[0].Word != "项目" || r.Terms[0].Count != 3 || len(r.Terms[0].ByMember) != 2 {
		t.Fatal(r)
	}
	for _, w := range r.Terms {
		if w.Word == "开会" && len(w.ByMember) != 1 {
			t.Fatal(w)
		}
	}
	b, _ := json.Marshal(r)
	if strings.Contains(string(b), "项目项目") || !strings.Contains(string(b), `"pos":"名词"`) || !strings.Contains(string(b), `"stop":true`) {
		t.Fatal(string(b))
	}
	hits("聊天", nil, 0)
	hits("项目", nil, 2)
	member := &MemberIdentity{Source: "wechat", Account: "a", Sender: "u"}
	if hits("项目", member, 1)[0].ID != "1" {
		t.Fatal("同名混淆")
	}
	o.Source, o.Account, o.SessionID = "mix", "", "同名"
	if r = read(); len(r.Members) != 4 || r.Terms[0].Count != 4 {
		t.Fatal(r)
	}
	hits("项目", nil, 3)
	hits("go", member, 1)
	hits("聊天", nil, 1)
	o.From, o.To = 2, 2
	hits("项目", nil, 1)
	hits("项目", member, 0)
	if read().Messages != 1 {
		t.Fatal("范围")
	}
	o = InsightsOptions{Scope: "all", Source: "dingtalk", Account: "b"}
	if read().Messages != 1 {
		t.Fatal("来源")
	}
	o.From = 8
	if read().Messages != 0 {
		t.Fatal("空范围")
	}
}
