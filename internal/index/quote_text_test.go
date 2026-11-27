package index

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/model"
)

// 修复前的归档里 quote_text 是整段 refermsg/content XML，读取时必须净化。
func TestCleanQuoteText(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "旧归档的引用 XML",
			raw: `<msg><appmsg appid="" sdkver="0"><title>她不是不愿意么</title>` +
				`<des></des><action></action><type>57</type><showtype>0</showtype></appmsg></msg>`,
			want: "她不是不愿意么",
		},
		{
			name: "普通文本原样返回",
			raw:  "晚上吃什么 <3",
			want: "晚上吃什么 <3",
		},
		{
			name: "只有描述",
			raw:  `<msg><appmsg><des>一段说明</des><type>5</type></appmsg></msg>`,
			want: "一段说明",
		},
		{
			name: "没有可读文字",
			raw:  `<msg><img md5="abc"/></msg>`,
			want: "[引用]",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := cleanQuoteText(c.raw); got != c.want {
				t.Fatalf("cleanQuoteText(%q) = %q，期望 %q", c.raw, got, c.want)
			}
		})
	}
}

// 旧归档不重新导出也要能正常阅读：读取路径必须当场净化。
func TestReadPathCleansLegacyQuoteText(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "wechat", "demo")
	w, err := archive.NewWriter(target, archive.Manifest{
		Source: "wechat", Account: "demo", Full: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-time.Hour)
	if err := w.WriteSession(model.Session{
		ID: "s1", Source: "wechat", Account: "demo", Name: "张三", LastAt: at, Messages: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := w.WriteMessage(model.Message{
		ID: "m1", Source: "wechat", Account: "demo", SessionID: "s1", Seq: 1, SentAt: at,
		Kind: model.KindQuote, Text: "纯佛系嘴硬", SenderName: "张三",
		Quote: &model.Quote{
			Sender: "雾凇",
			Text: `<msg><appmsg appid="" sdkver="0"><title>她不是不愿意么</title>` +
				`<des></des><type>57</type></appmsg></msg>`,
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Commit(); err != nil {
		t.Fatal(err)
	}

	idx, err := Open(filepath.Join(root, "index", "test.fts.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	if _, err := idx.Sync(root); err != nil {
		t.Fatal(err)
	}

	msgs, err := idx.Messages(Filter{Source: "wechat", Account: "demo"}, "s1", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 || msgs[0].Quote == nil {
		t.Fatalf("读取结果不完整: %+v", msgs)
	}
	if got := msgs[0].Quote.Text; got != "她不是不愿意么" {
		t.Fatalf("引用正文 = %q，期望净化后的纯文本", got)
	}

	hits, err := idx.Search(Filter{}, "纯佛系", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 {
		t.Fatalf("检索命中 %d 条，期望 1", len(hits))
	}
	if hits[0].Message.Quote == nil || hits[0].Message.Quote.Text != "她不是不愿意么" {
		t.Fatalf("检索结果里的引用正文未净化: %+v", hits[0].Message.Quote)
	}
}
