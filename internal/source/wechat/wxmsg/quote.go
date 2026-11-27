package wxmsg

import (
	"strconv"
	"strings"

	"github.com/chenz/chat-analyze/internal/model"
)

// QuoteText 把引用消息里的 refermsg/content 转成可读文本。
//
// 引用内容不是一个纯字符串：它通常是一整段 <msg> XML（里面可能又是引用、
// 链接、文件、图片、表情…）。早期直接把它写进 quote_text，界面就会露出一串
// 标签（例如 <msg><appmsg …><title>…</title>…）。这里的优先级是：
//
//	appmsg.title → appmsg.des → 嵌套引用的正文 → 类型占位符 → 所有后代文本
//
// 图片 / 表情 / 视频 / 语音 / 位置没有文字可读，返回统一占位符（[图片] 等）。
func QuoteText(raw string) string { return quoteText(raw, 0) }

func quoteText(raw string, depth int) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// 大部分引用正文本来就是纯文本，先走快路径。
	if !strings.HasPrefix(s, "<") {
		return s
	}
	// 引用套引用最多跟三层：再深就没有信息量，也避免畸形数据递归过深。
	if depth >= 3 {
		return ""
	}

	doc, _ := Parse(s)
	if doc == nil {
		return ""
	}

	appmsg := doc
	if appmsg.Name != "appmsg" {
		appmsg = doc.Find("/msg/appmsg")
		if appmsg == nil {
			appmsg = doc.Find("/appmsg")
		}
	}
	if appmsg != nil {
		if v := strings.TrimSpace(appmsg.Val("/title")); v != "" {
			return v
		}
		if v := strings.TrimSpace(appmsg.Val("/des")); v != "" {
			return v
		}
		appType, _ := strconv.Atoi(strings.TrimSpace(appmsg.Val("/type")))
		switch appType {
		case AppRefer:
			// 引用的是另一条引用：真正的内容在它的 refermsg/content 里。
			if inner := quoteText(appmsg.Val("/refermsg/content"), depth+1); inner != "" {
				return inner
			}
		case AppTransfer:
			if v := strings.TrimSpace(appmsg.Val("/wcpayinfo/feedesc")); v != "" {
				return v
			}
		}
		if k := KindOfApp(appType); k != model.KindOther {
			return k.Placeholder()
		}
		if v := appmsg.InnerText(); v != "" {
			return v
		}
	}

	if v := quotePlaceholder(doc); v != "" {
		return v
	}
	// 最后兜底：只取文本节点，绝不把标签本身返回给上层。
	if v := doc.InnerText(); v != "" {
		return v
	}
	return ""
}

// quotePlaceholder 识别非 appmsg 的引用内容（图片 / 表情 / 视频 / 语音 / 位置）。
func quotePlaceholder(doc *Node) string {
	kinds := map[string]model.Kind{
		"img":      model.KindImage,
		"emoji":    model.KindSticker,
		"videomsg": model.KindVideo,
		"voicemsg": model.KindVoice,
		"location": model.KindLocation,
	}
	if k, ok := kinds[doc.Name]; ok {
		return k.Placeholder()
	}
	for _, c := range doc.Children {
		if k, ok := kinds[c.Name]; ok {
			return k.Placeholder()
		}
	}
	return ""
}
