package dingtalk

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/chenz/chat-analyze/internal/model"
)

// 卡片正文常是 Markdown，直接显示会露出链接与图片语法。
var (
	mdImageRe = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`)
	mdLinkRe  = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	mdHeadRe  = regexp.MustCompile(`(?m)^#{1,6}\s*`)
)

// CleanMarkdown 去掉 Markdown 语法，只留人能读的文字。
//
//	![](https://.../x.jpg)  →  （删除）
//	[朱婕妤](dingtalk://...) →  朱婕妤
//	### 标题                 →  标题
func CleanMarkdown(s string) string {
	if s == "" {
		return ""
	}
	s = mdImageRe.ReplaceAllString(s, "")
	s = mdLinkRe.ReplaceAllString(s, "$1")
	s = mdHeadRe.ReplaceAllString(s, "")
	// 折叠多余空行，避免摘要里出现大段空白。
	for strings.Contains(s, "\n\n\n") {
		s = strings.ReplaceAll(s, "\n\n\n", "\n\n")
	}
	return strings.TrimSpace(s)
}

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
// textOf 统一出口：任何分支抽出来的文字都过一次 Markdown 清理，
// 避免卡片里的 "### 标题"、"[名字](dingtalk://...)" 直接漏到界面上。
func textOf(ct int, m map[string]any) string {
	return CleanMarkdown(textOfRaw(ct, m))
}

func textOfRaw(ct int, m map[string]any) string {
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
					str := strings.TrimSpace(asString(s))
					// 只收「人话」：卡片里的跳转链接、base64、JSON 片段当正文会污染列表。
					if str != "" && looksLikeText(str) {
						parts = append(parts, str)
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

// attachmentMarkdown 取附件里的原始 Markdown 正文（没有则返回空）。
func attachmentMarkdown(m map[string]any) string {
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
		Markdown string `json:"markdown"`
	}
	if err := json.Unmarshal([]byte(ext), &payload); err != nil {
		return ""
	}
	return strings.TrimSpace(payload.Markdown)
}

// QuoteMarkdown 是钉钉引用消息的 Markdown 结构拆解结果。
type QuoteMarkdown struct {
	Sender    string // 被引用消息的发送人
	QuoteText string // 被引用的原话
	Text      string // 自己写的回复
	ImageURL  string // 被引用消息里的图片
}

// ParseQuoteMarkdown 拆解钉钉的引用 Markdown。
//
// 实际格式长这样（引用块用 "> " 前缀）：
//
//	> ###### 徐广亮
//	> ![FromImage](https://down.dingtalk.com/.../xxx.jpg)
//	> ------------------
//	> #### 测试引用消息
//
// 直接当正文显示会让用户看到一堆 # 和 URL，所以必须拆开：
// 发送人进 Quote、图片进附件、剩下的是正文。
func ParseQuoteMarkdown(md string) QuoteMarkdown {
	var (
		out             QuoteMarkdown
		quoted, reply   []string
		afterSeparator  bool
	)
	for _, raw := range strings.Split(md, "\n") {
		line := strings.TrimSpace(raw)
		// 去掉引用前缀，可能连续多层。
		for strings.HasPrefix(line, ">") {
			line = strings.TrimSpace(strings.TrimPrefix(line, ">"))
		}
		if line == "" {
			continue
		}
		// 分隔线是「引用区」与「回复区」的边界：之前是被引用的内容，之后才是自己写的。
		if strings.HasPrefix(line, "---") {
			afterSeparator = true
			continue
		}
		if strings.HasPrefix(line, "######") {
			if out.Sender == "" {
				out.Sender = strings.TrimSpace(strings.TrimPrefix(line, "######"))
			}
			continue
		}
		if strings.HasPrefix(line, "![") {
			if i := strings.Index(line, "]("); i >= 0 {
				if j := strings.LastIndex(line, ")"); j > i+2 {
					if out.ImageURL == "" {
						out.ImageURL = strings.TrimSpace(line[i+2 : j])
					}
				}
			}
			continue
		}
		if strings.HasPrefix(line, "####") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "####"))
		}
		// 正文里也可能混着链接语法，统一清理。
		line = CleanMarkdown(line)
		if line == "" {
			continue
		}
		if afterSeparator {
			reply = append(reply, line)
		} else {
			quoted = append(quoted, line)
		}
	}

	out.QuoteText = strings.TrimSpace(strings.Join(quoted, "\n"))
	out.Text = strings.TrimSpace(strings.Join(reply, "\n"))
	// 没有分隔线时（纯引用、没有回复），整段都算被引用的原话。
	if out.Text == "" && out.QuoteText != "" && out.Sender != "" {
		out.Text = ""
	}
	return out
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
		s = CleanMarkdown(strings.ReplaceAll(s, "[图片]", ""))
		if s != "" {
			return s
		}
	}
	return ""
}

// looksLikeText 粗判一段字符串是不是「人能读的话」。
//
// 钉钉卡片里混着 `{dingtalk://dingtalkclient/...}`、`|||{SIAELAg...}` 这类
// 结构化片段，直接当正文会让会话列表出现一串乱码。
func looksLikeText(s string) bool {
	r := []rune(s)
	if len(r) < 2 {
		return false
	}
	noise := 0
	for _, c := range r {
		switch c {
		case '{', '}', '|', '\\', '"', '<', '>', '=':
			noise++
		}
	}
	// 符号占比过高（>25%）基本就是 JSON/URL 而不是自然语言。
	if noise*4 > len(r) {
		return false
	}
	// 有中文或空格就认为可读；纯字母数字长串（base64/hash）则要求带空格。
	hasHan, hasSpace := false, false
	for _, c := range r {
		if c >= 0x4E00 && c <= 0x9FFF {
			hasHan = true
			break
		}
		if c == ' ' {
			hasSpace = true
		}
	}
	if hasHan || hasSpace {
		return true
	}
	return len(r) <= 16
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
