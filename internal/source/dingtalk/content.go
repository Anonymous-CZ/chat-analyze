package dingtalk

import (
	"encoding/json"
	"strings"

	"github.com/chenz/chat-analyze/internal/model"
)

// 钉钉 contentType 常量。数值来自逆向与源项目 config.py 的 CONTENT_TYPE_NAMES，
// 这里是唯一的映射点（前端不再维护第二份）。
const (
	ctText      = 1
	ctImage     = 2
	ctSystem    = 102 // 系统消息
	ctSystemAlt = 104 // 系统通知
	ctVoice     = 300
	ctVideo     = 301
	ctFile      = 501
	ctCall      = 1101 // 通话记录
	ctRichText  = 1200
	ctRichBtn   = 1201
	ctRichTip   = 1202
	ctApproval  = 1400
	ctSchedule  = 1600 // 日程
	ctCard      = 2900
	ctCardAlt   = 2950
	// ctQuote 是引用消息：既有被引用的内容，也可能是「图片 + 文字」组合。
	// 早期版本按「富文本图片」处理，结果引用整段丢失、图片下的文字也不显示。
	ctQuote  = 3100
	ctVideoCall = 2100
)

// kindOfContent 把钉钉 contentType 映射为统一 Kind。
func kindOfContent(ct int) model.Kind {
	switch ct {
	case ctText:
		return model.KindText
	case ctImage:
		return model.KindImage
	case ctVoice:
		return model.KindVoice
	case ctVideo:
		return model.KindVideo
	case ctFile:
		return model.KindFile
	case ctRichText, ctRichBtn, ctRichTip:
		return model.KindText
	case ctCard, ctCardAlt:
		return model.KindCard
	case ctQuote:
		return model.KindQuote
	case ctApproval:
		return model.KindCard
	case ctSchedule:
		return model.KindCard
	case ctVideoCall, ctCall:
		return model.KindCall
	case ctSystem, ctSystemAlt:
		return model.KindSystem
	}
	return model.KindOther
}

// textOf 从 JSON 正文里抽取可读文本。
//
// 目标是「摊平成纯文本」：任何 contentType 都不允许把原始 JSON 交给前端或 AI。
func textOf(ct int, m map[string]any) string {
	switch ct {
	case ctImage, ctVoice, ctVideo:
		return ""
	case ctFile:
		if s := firstString(m, "fileName", "name", "title"); s != "" {
			return s
		}
		return ""
	case ctQuote:
		// 引用消息的可读内容在 attachments[0].extension.desc 里（形如「[图片]你写的这句话」），
		// 不是在顶层 text 字段。早期当成图片处理，于是整段文字被丢掉。
		if s := attachmentPlain(m); s != "" {
			return s
		}
		if s := firstString(m, "text", "content", "replyText"); s != "" {
			return s
		}
		return ""
	case ctRichText, ctRichBtn, ctRichTip:
		// 富文本有两种落法：一种把文字铺在 content 里（extractRich 能拿到），
		// 另一种整段塞进 attachments[0].extension.markdown（引用/Markdown 卡片）。
		// 后者如果不处理，就会出现「1200 + 正文为空」→ 界面显示「[非文本消息]」。
		if s := extractRich(m); s != "" {
			return s
		}
		if s := attachmentPlain(m); s != "" {
			return s
		}
		return firstString(m, "text")
	case ctCard, ctCardAlt, ctApproval:
		if s := firstString(m, "title", "text", "content"); s != "" {
			return s
		}
		return extractRich(m)
	}
	if s := firstString(m, "text"); s != "" {
		return s
	}
	return extractRich(m)
}

// extractRich 递归提取富文本里的可读片段，最多 3 层，避免结构异常时爆栈。
func extractRich(m map[string]any) string {
	var parts []string
	var walk func(any, int)
	walk = func(v any, depth int) {
		if depth > 3 || len(parts) > 40 {
			return
		}
		switch t := v.(type) {
		case map[string]any:
			for _, k := range []string{"text", "title", "desc", "content", "subtitle"} {
				if s, ok := t[k]; ok {
					if str := asString(s); strings.TrimSpace(str) != "" {
						parts = append(parts, strings.TrimSpace(str))
					}
				}
			}
			for _, k := range []string{"content", "richText", "sections", "items", "elements"} {
				if sub, ok := t[k]; ok {
					walk(sub, depth+1)
				}
			}
		case []any:
			for _, item := range t {
				walk(item, depth+1)
			}
		}
	}
	walk(m, 0)

	// 去重但保留顺序。
	seen := map[string]bool{}
	var out []string
	for _, p := range parts {
		if seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return strings.Join(out, "\n")
}

// attachmentPlain 从 attachments[0].extension 里取「人能读的那段话」。
//
// 钉钉把不同消息的正文塞在同一个 extension 对象的不同键里：
//   - 引用/图片：desc（可能带 "[图片]" 前缀）
//   - Markdown 富文本：markdown（整段正文）+ title
//
// 三种都试一遍，比按 contentType 猜更耐版本变化。
func attachmentPlain(m map[string]any) string {
	attachments, ok := m["attachments"].([]any)
	if !ok || len(attachments) == 0 {
		return ""
	}
	first, ok := attachments[0].(map[string]any)
	if !ok {
		return ""
	}
	ext, _ := first["extension"].(string)
	if ext == "" {
		return ""
	}

	var payload struct {
		Desc     string `json:"desc"`
		Markdown string `json:"markdown"`
		Title    string `json:"title"`
	}
	if err := json.Unmarshal([]byte(ext), &payload); err != nil {
		return ""
	}
	for _, s := range []string{payload.Markdown, payload.Desc, payload.Title} {
		s = strings.TrimSpace(strings.ReplaceAll(s, "[图片]", ""))
		if s != "" {
			return s
		}
	}
	return ""
}

func richImageDesc(m map[string]any) (string, bool) {
	attachments, ok := m["attachments"].([]any)
	if !ok || len(attachments) == 0 {
		return "", false
	}
	first, ok := attachments[0].(map[string]any)
	if !ok {
		return "", false
	}
	ext, _ := first["extension"].(string)
	if ext == "" {
		return "", false
	}
	var payload struct {
		Desc string `json:"desc"`
	}
	if err := json.Unmarshal([]byte(ext), &payload); err != nil {
		return "", false
	}
	if !strings.Contains(payload.Desc, "[图片]") {
		return "", false
	}
	return strings.TrimSpace(strings.ReplaceAll(payload.Desc, "[图片]", "")), true
}

func messageKind(ct int, m map[string]any) model.Kind {
	return kindOfContent(ct)
}

// quoteOf 从引用消息里取出「被引用的是谁、说了什么」。
//
// 钉钉不同版本的结构不一致：有的把引用放在嵌套的 quote 对象里，
// 有的平铺成 quoteText / senderName。这里按可能性依次尝试，取第一个有内容的。
func quoteOf(m map[string]any) (sender, text string) {
	for _, key := range []string{"quote", "quoted", "quoteMsg", "reference"} {
		q, ok := m[key].(map[string]any)
		if !ok {
			continue
		}
		s := firstString(q, "senderName", "name", "nick", "displayName", "senderId")
		t := firstString(q, "text", "content", "desc", "title")
		if t != "" || s != "" {
			return s, t
		}
	}
	if s, t := firstString(m, "senderName", "quoteSender", "quotedSender"),
		firstString(m, "quoteText", "quotedText", "quoteContent"); t != "" || s != "" {
		return s, t
	}
	// 钉钉 3100 的实际结构：attachments[0].extension.payload(V2) 里是富文本引用。
	return quoteFromExtension(m)
}

// quoteFromExtension 从 extension.payloadV2 / payload 里抽引用内容。
func quoteFromExtension(m map[string]any) (string, string) {
	attachments, ok := m["attachments"].([]any)
	if !ok || len(attachments) == 0 {
		return "", ""
	}
	first, ok := attachments[0].(map[string]any)
	if !ok {
		return "", ""
	}
	ext, _ := first["extension"].(string)
	if ext == "" {
		return "", ""
	}

	var payload struct {
		Payload   string `json:"payload"`
		PayloadV2 string `json:"payloadV2"`
		Desc      string `json:"desc"`
	}
	if err := json.Unmarshal([]byte(ext), &payload); err != nil {
		return "", ""
	}

	for _, raw := range []string{payload.PayloadV2, payload.Payload} {
		if raw == "" {
			continue
		}
		var body map[string]any
		if json.Unmarshal([]byte(raw), &body) != nil {
			continue
		}
		if t := extractRich(body); t != "" {
			return "", t
		}
	}
	return "", ""
}
