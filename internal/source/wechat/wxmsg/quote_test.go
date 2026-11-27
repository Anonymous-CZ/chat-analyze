package wxmsg

import "testing"

func TestQuoteText(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			// 线上真实形态：引用的是另一条引用，content 里是整段 <msg> XML。
			name: "引用套引用",
			raw: `<msg><appmsg appid="" sdkver="0"><title>她不是不愿意么</title>` +
				`<des></des><action></action><type>57</type><showtype>0</showtype></appmsg></msg>`,
			want: "她不是不愿意么",
		},
		{
			name: "普通文本",
			raw:  "晚上吃什么",
			want: "晚上吃什么",
		},
		{
			name: "引用文件",
			raw:  `<msg><appmsg><title>排期.xlsx</title><type>6</type></appmsg></msg>`,
			want: "排期.xlsx",
		},
		{
			name: "只有描述",
			raw:  `<msg><appmsg><title></title><des>这是一段说明</des><type>5</type></appmsg></msg>`,
			want: "这是一段说明",
		},
		{
			name: "图片占位",
			raw:  `<msg><img md5="abc"/></msg>`,
			want: "[图片]",
		},
		{
			name: "表情占位",
			raw:  `<msg><emoji md5="abc"/></msg>`,
			want: "[表情]",
		},
		{
			name: "转账金额",
			raw:  `<msg><appmsg><type>2000</type><wcpayinfo><feedesc>¥88.00</feedesc></wcpayinfo></appmsg></msg>`,
			want: "¥88.00",
		},
		{
			// 历史脏数据：截断 / 未闭合，也要尽量读出 title。
			name: "截断的 XML",
			raw:  `<msg><appmsg><title>她不是不愿意么</title><des>`,
			want: "她不是不愿意么",
		},
		{
			name: "空内容",
			raw:  "   ",
			want: "",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := QuoteText(c.raw); got != c.want {
				t.Fatalf("QuoteText(%q) = %q，期望 %q", c.raw, got, c.want)
			}
		})
	}
}

// 嵌套引用的正文是未转义的 XML 文本，不能被当成标签丢掉。
func TestQuoteTextNestedRefer(t *testing.T) {
	raw := `<msg><appmsg><title>外层回复</title><type>57</type><refermsg><content>` +
		`<msg><appmsg><title>更早的那句话</title><type>1</type></appmsg></msg>` +
		`</content></refermsg></appmsg></msg>`
	if got := QuoteText(raw); got != "外层回复" {
		t.Fatalf("QuoteText = %q，期望外层回复", got)
	}

	// 外层没有 title 时才下沉到嵌套内容。真实数据里 content 是 CDATA，
	// 里面的 <msg> 不会被外层解析器当成子元素。
	raw2 := `<msg><appmsg><type>57</type><refermsg><content>` +
		`<![CDATA[<msg><appmsg><title>更早的那句话</title><type>1</type></appmsg></msg>]]>` +
		`</content></refermsg></appmsg></msg>`
	if got := QuoteText(raw2); got != "更早的那句话" {
		t.Fatalf("QuoteText = %q，期望更早的那句话", got)
	}

	// 也有实现把嵌套内容写成转义实体，解码后同样是 XML 文本。
	raw3 := `<msg><appmsg><type>57</type><refermsg><content>` +
		`&lt;msg&gt;&lt;appmsg&gt;&lt;title&gt;更早的那句话&lt;/title&gt;&lt;/appmsg&gt;&lt;/msg&gt;` +
		`</content></refermsg></appmsg></msg>`
	if got := QuoteText(raw3); got != "更早的那句话" {
		t.Fatalf("QuoteText = %q，期望更早的那句话", got)
	}
}
