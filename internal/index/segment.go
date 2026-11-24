package index

import (
	"strings"
	"unicode"
)

// Segment 把中文文本切成单字，其余字符按空白分隔。
//
// 为什么不用分词词典：聊天记录的查询以「人名 + 关键词」为主，两字即可命中；
// FTS5 的 unicode61 分词器对连续汉字无能为力（整段被当成一个 token），
// 逐字切分后用 AND 连接即可做到「输入两个汉字就能搜到」，
// 代价是索引略大、无法做短语匹配——对导出浏览场景完全够用。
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
// 逐字切分后每个 token 加双引号并用 AND 连接：
// 既避免用户输入 MATCH 语法字符（如 "*  OR NEAR(" ）导致语法错误，
// 也保证多字查询是「同时包含」而不是「包含任一」。
func FTSQuery(q string) string {
	tokens := strings.Fields(Segment(q))
	if len(tokens) == 0 {
		return ""
	}
	parts := make([]string, 0, len(tokens))
	for _, t := range tokens {
		if t == "" {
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
