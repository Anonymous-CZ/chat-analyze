package index

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

func TestTypeStats(t *testing.T) {
	x, err := Open(filepath.Join(t.TempDir(), "types.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	o := InsightsOptions{Scope: "session", Source: "wechat", Account: "a", SessionID: "g", Timezone: "Asia/Shanghai"}
	read := func() TypeStats {
		t.Helper()
		result, err := x.TypeStats(context.Background(), o)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	if s := read(); s.All.Messages != 0 || s.Members == nil {
		t.Fatal(s)
	}
	_, err = x.db.Exec(`insert into session(source,account,session_id,name,type) values
 ('wechat','a','g','同名','group'),('wechat','b','g','同名','private'),('dingtalk','a','g','同名','group');
 insert into msg(source,account,session_id,id,sent_at,sender_id,sender_name,is_self,kind,text,voice_text) values
 ('wechat','a','g','1',1,'u','小李',0,'text','  你😀𠮷  ',''),
 ('wechat','a','g','2',2,'u','旧名',0,'voice','[语音]','转写🔊'),
 ('wechat','a','g','3',3,'v','小李',0,'voice','不该计数',''),
 ('wechat','a','g','4',4,'v','小李',0,'image','媒体说明',''),
 ('wechat','a','g','5',5,'g','群名',0,'system','系统通知',''),
 ('wechat','a','g','6',6,'a','本人',0,'text','[图片]',''),
 ('wechat','a','g','7',7,'other','本人',1,'text','é',''),
 ('wechat','a','g','8',8,'','小李',0,'text','   ',''),
 ('wechat','b','g','9',9,'g','小李',0,'text','私聊',''),
 ('dingtalk','a','g','10',10,'u','小李',0,'text','不同来源','')`)
	if err != nil {
		t.Fatal(err)
	}
	s := read()
	if s.All.Messages != 8 || s.All.Kinds["voice"] != 2 || s.All.Kinds["text"] != 4 || len(s.All.Text) != 2 || s.All.Text[3] != 1 || s.All.Text[2] != 1 || len(s.All.Voice) != 1 || s.All.Voice[3] != 1 {
		t.Fatal(s.All)
	}
	if len(s.Members) != 3 || !s.Members[0].Self || s.Members[0].Messages != 2 || s.Members[1].Sender != "u" || s.Members[1].Voice[3] != 1 || s.Members[2].Sender != "v" || len(s.Members[2].Text) != 0 {
		t.Fatal(s.Members)
	}
	encoded, _ := json.Marshal(s)
	if strings.Contains(string(encoded), "你😀") || strings.Contains(string(encoded), "转写🔊") {
		t.Fatal("统计不应返回原文")
	}
	o.Source, o.Account, o.SessionID = "mix", "", "同名"
	if s = read(); s.All.Messages != 10 || len(s.Members) != 5 {
		t.Fatal(s)
	}
	o.From, o.To = 3, 4
	if s = read(); s.All.Messages != 2 || len(s.Members) != 1 || s.Members[0].Sender != "v" || len(s.All.Text) != 0 || len(s.All.Voice) != 0 {
		t.Fatal(s)
	}
	o = InsightsOptions{Scope: "all", Source: "wechat", Account: "b"}
	if s = read(); s.All.Messages != 1 || s.Members[0].Sender != "g" {
		t.Fatal(s)
	}
	o = InsightsOptions{Scope: "all"}
	if s = read(); s.All.Messages != 10 || len(s.Members) != 5 {
		t.Fatal(s)
	}
}
