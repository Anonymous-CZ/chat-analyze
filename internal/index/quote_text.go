package index

import (
	"encoding/xml"
	"strings"

	"github.com/chenz/chat-analyze/internal/model"
)

// cleanQuoteText 兜底清理「修复前导出的归档」里的引用正文。
//
// 当时的适配器把 refermsg/content 整段 XML 原样写进了 quote_text，界面上会露出
// <msg><appmsg …><title>…</title>… 这样的标签。新归档在解析侧已经归一化，
// 这里只处理以 <msg / <appmsg 开头的历史文本，普通引用正文原样返回。
//
// 为什么放在索引层：归档是整份重写的历史数据，用户不重新导出也应该能正常阅读；
// 这里只做「取 title/des」这种不依赖来源的通用提取，不引入任何来源包。
func cleanQuoteText(s string) string {
	t := strings.TrimSpace(s)
	if !strings.HasPrefix(t, "<msg") && !strings.HasPrefix(t, "<appmsg") {
		return s
	}
	for _, name := range []string{"title", "des", "feedesc"} {
		if v := firstElementText(t, name); v != "" {
			return v
		}
	}
	// 图片 / 表情 / 语音这类没有可读文字：给一个统一占位，别再退回 XML。
	return model.KindQuote.Placeholder()
}

// firstElementText 按文档顺序找第一个同名元素，返回它的纯文本。
//
// 用 Token + DecodeElement 而不是整树：历史脏数据里可能有未转义的 & 或截断的
// 嵌套 XML，宽松模式能尽量读出前半段，而不是整条引用变成空白。
func firstElementText(raw, name string) string {
	dec := xml.NewDecoder(strings.NewReader(raw))
	dec.Strict = false
	dec.AutoClose = xml.HTMLAutoClose
	dec.Entity = xml.HTMLEntity

	for {
		tok, err := dec.Token()
		if err != nil {
			return ""
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != name {
			continue
		}
		var v struct {
			Text string `xml:",chardata"`
		}
		if err := dec.DecodeElement(&v, &start); err != nil {
			return strings.TrimSpace(v.Text)
		}
		return strings.TrimSpace(v.Text)
	}
}
