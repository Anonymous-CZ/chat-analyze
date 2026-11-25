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
	ctVoice     = 300
	ctVideo     = 301
	ctFile      = 501
	ctRichText  = 1200
	ctRichBtn   = 1201
	ctRichTip   = 1202
	ctCard      = 2900
	ctCardAlt   = 2950
	ctRichImage = 3100 // 富文本图片气泡，旧代码误判为引用消息
	ctApproval  = 1400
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
	case ctRichImage:
		return model.KindText
	case ctApproval:
		return model.KindCard
	case ctVideoCall:
		return model.KindCall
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
	case ctRichImage:
		// 3100 是富文本图片消息：文字藏在附件 extension.desc，不是引用正文。
		if s, ok := richImageDesc(m); ok && s != "" {
			return s
		}
		if s := firstString(m, "text"); s != "" {
			return s
		}
		return firstString(m, "quoteText", "content")
	case ctRichText, ctRichBtn, ctRichTip:
		if s := extractRich(m); s != "" {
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
	if ct == ctRichImage {
		if _, ok := richImageDesc(m); ok {
			return model.KindImage
		}
		return model.KindText
	}
	return kindOfContent(ct)
}
