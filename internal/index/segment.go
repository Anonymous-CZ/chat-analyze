package index

import (
	"strings"
	"unicode"
)

// Segment 把中文文本切成单字，其余字符按空白分隔。
//
// 为什么不用分词词典：聊天记录的查询以「人名 + 关键词」为主，两字即可命中；
// FTS5 的 unicode61 分词器对连续汉字无能为力（整段被当成一个 token），
// 逐字切分保留位置，允许用 FTS 短语匹配任意长度的连续汉字。
func Segment(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s) * 2)
	prevSpace := true
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Han, r):
			if !prevSpace {
				b.WriteByte(' ')
			}
			b.WriteRune(r)
			b.WriteByte(' ')
			prevSpace = true
		case unicode.IsSpace(r):
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '@' || r == '.' || r == '-':
			b.WriteRune(r)
			prevSpace = false
		default:
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
		}
	}
	return strings.TrimSpace(b.String())
}

// FTSQuery 把用户输入转成安全的 FTS5 查询串。
//
// 每个空白分隔的词独立成为安全的短语，多个词用 AND 连接。
func FTSQuery(q string) string {
	tokens := strings.Fields(q)
	if len(tokens) == 0 {
		return ""
	}
	parts := make([]string, 0, len(tokens))
	for _, t := range tokens {
		t = Segment(t)
		if strings.Trim(t, "_@.- ") == "" {
			continue
		}
		parts = append(parts, `"`+strings.ReplaceAll(t, `"`, `""`)+`"`)
	}
	return strings.Join(parts, " AND ")
}

// LikePattern 生成 LIKE 用的模糊串，用于标题等短字段的快速匹配。
func LikePattern(q string) string {
	q = strings.ReplaceAll(q, "%", `\%`)
	q = strings.ReplaceAll(q, "_", `\_`)
	return "%" + q + "%"
}
