package v4

import (
	"strings"
	"testing"

	"github.com/chenz/chat-analyze/internal/model"
)

// 引用内容在 refermsg/content 里是整段 <msg> XML（还可能引用套引用）。
// 落盘前必须摊平成纯文本，否则界面会显示一串标签。
func TestParseQuoteNormalizesReferContent(t *testing.T) {
	text := `<msg><appmsg appid="" sdkver="0"><title>纯佛系嘴硬</title><type>57</type>` +
		`<refermsg><displayname>雾凇</displayname><svrid>123</svrid><content>` +
		`<![CDATA[<msg><appmsg appid="" sdkver="0"><title>她不是不愿意么</title>` +
		`<des></des><action></action><type>57</type><showtype>0</showtype></appmsg></msg>]]>` +
		`</content></refermsg></appmsg></msg>`

	m := model.Message{
		Kind:      model.KindQuote,
		SessionID: "wxid_test",
		Text:      text,
		Extra:     map[string]string{},
	}
	parseContent(&m, nil, newTestReader(t))

	if m.Text != "纯佛系嘴硬" {
		t.Fatalf("正文应是自己写的那句话，得到 %q", m.Text)
	}
	if m.Quote == nil {
		t.Fatal("引用信息缺失")
	}
	if m.Quote.Sender != "雾凇" {
		t.Fatalf("引用人 = %q，期望 雾凇", m.Quote.Sender)
	}
	if m.Quote.Text != "她不是不愿意么" {
		t.Fatalf("引用正文 = %q，期望归一化后的纯文本", m.Quote.Text)
	}
	if strings.ContainsAny(m.Quote.Text, "<>") {
		t.Fatalf("引用正文仍含标签: %q", m.Quote.Text)
	}
	if m.Quote.MessageID != "123" {
		t.Fatalf("引用消息 ID = %q", m.Quote.MessageID)
	}
}
