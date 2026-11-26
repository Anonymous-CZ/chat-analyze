// Package importer 把外部 AI（手机端「千问办公」等）导出的聊天记录，
// 解析成归档里的补充消息。
//
// 设计取舍：
//   - 走 imports/ 而不是重写 messages.jsonl：归档是导出器整份重写的产物，
//     任何一次 PC 端重导都会覆盖，补充数据必须独立存放；
//   - 解析入口统一产出 Document：粘贴文本、zip 内的多个 txt、固定 schema 的 JSON
//     都走同一套 Section + Merge 逻辑，去重与索引语义完全一致。
package importer

import (
	"fmt"
	"strings"
	"time"

	"github.com/chenz/chat-analyze/internal/model"
)

// Meta 是导入文本头部声明的元信息。
type Meta struct {
	Session  string // 会话名；空表示沿用请求里选中的会话
	Self     string // 「我」在聊天里显示的昵称
	Range    string // 导出时间范围，仅展示用
	Platform string // dingtalk / wechat
}

// Section 是一段「同一个会话」的消息。
//
// 一段文本里可以出现多个 #session，这样手机端可以一次性导出全部会话，
// 不必一个一个复制粘贴。
type Section struct {
	Meta     Meta
	Messages []model.Message
	FirstAt  time.Time
	LastAt   time.Time
}

// BadLine 记录一条无法识别的消息，用于告诉用户「哪份文件的第几条没进来」。
type BadLine struct {
	File string `json:"file,omitempty"`
	Line int    `json:"line"`
}

// Document 是一次解析的结果。
type Document struct {
	// Meta 是文件级默认值（#self / #range / #platform），会复制到每个 Section。
	Meta     Meta
	Sections []Section
	// BadLines 记录无法识别的消息；File 为空表示直接粘贴的文本。
	BadLines []BadLine
	// DataLines 是尝试解析为消息的总行数（不含头部与空行）。
	DataLines int
	// Bytes 是消息正文的总字节数，用于「超大导入」确认。
	Bytes int64
	// Files 是成功解析的文件名（zip 导入时非空）。
	Files []string
	// Ignored 是被跳过的文件及原因（不支持的类型、解析失败等）。
	Ignored []string
}

// TotalMessages 返回解析到的消息总数。
func (d Document) TotalMessages() int {
	n := 0
	for _, s := range d.Sections {
		n += len(s.Messages)
	}
	return n
}

// timeLayouts 覆盖大模型最常见的几种时间写法。
var timeLayouts = []string{
	"2006-01-02 15:04:05",
	"2006-01-02 15:04",
	"2006/01/02 15:04:05",
	"2006/01/02 15:04",
	"2006-1-2 15:04:05",
	"2006-1-2 15:04",
	"2006-01-02T15:04:05",
	"2006-01-02T15:04:05Z07:00",
	"2006-01-02 15:04:05.000",
	"2006年1月2日 15:04:05",
	"2006年1月2日 15:04",
}

// placeholderKinds 把模型输出的占位符映射回消息类型。
//
// 直接复用 model 的占位文案，避免在这里维护第二份中文映射表。
var placeholderKinds = func() map[string]model.Kind {
	m := map[string]model.Kind{}
	for _, spec := range model.AllKinds() {
		if spec.Placeholder != "" {
			m[spec.Placeholder] = spec.Kind
		}
	}
	return m
}()

// Parse 解析直接粘贴的文本。
func Parse(text string) (Document, error) {
	return parseText(text, "", "")
}

// parseText 解析一段文本；file 用于坏行定位，fallbackSession 用于
// 「一个 txt 没有 #session 头部」时把文件名当会话名。
func parseText(text, file, fallbackSession string) (Document, error) {
	var doc Document
	var cur *Section

	flush := func() {
		if cur == nil || len(cur.Messages) == 0 {
			cur = nil
			return
		}
		doc.Sections = append(doc.Sections, *cur)
		cur = nil
	}
	add := func(m model.Message) {
		if cur == nil {
			// 没有 #session 时，整段归入「当前请求选中的会话」。
			cur = &Section{Meta: doc.Meta}
		}
		cur.Messages = append(cur.Messages, m)
		doc.Bytes += int64(len(m.Text))
		if cur.FirstAt.IsZero() || m.SentAt.Before(cur.FirstAt) {
			cur.FirstAt = m.SentAt
		}
		if cur.LastAt.IsZero() || m.SentAt.After(cur.LastAt) {
			cur.LastAt = m.SentAt
		}
	}

	text = strings.TrimPrefix(text, "\ufeff")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")

	for i, raw := range strings.Split(text, "\n") {
		lineNo := i + 1
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		// 大模型习惯用代码块包裹；只去掉围栏行，内容照常解析。
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			continue
		}
		// 引用块前缀。
		if strings.HasPrefix(line, ">") {
			line = strings.TrimSpace(strings.TrimLeft(line, ">"))
			if line == "" {
				continue
			}
		}
		if strings.HasPrefix(line, "#") {
			key, val := parseHeader(line)
			switch key {
			case "会话", "conversation":
				key = "session"
			case "me", "本人", "我":
				key = "self"
			case "时间范围":
				key = "range"
			case "来源":
				key = "platform"
			}
			switch key {
			case "session":
				if cur != nil && cur.Meta.Session != "" && !sameName(cur.Meta.Session, val) {
					flush()
				}
				if cur == nil {
					cur = &Section{Meta: doc.Meta}
				}
				cur.Meta.Session = val
				doc.Meta.Session = val
			case "self", "range", "platform":
				switch key {
				case "self":
					doc.Meta.Self = val
				case "range":
					doc.Meta.Range = val
				case "platform":
					doc.Meta.Platform = val
				}
				if cur != nil {
					cur.Meta.Self = doc.Meta.Self
					cur.Meta.Range = doc.Meta.Range
					cur.Meta.Platform = doc.Meta.Platform
				}
			}
			continue
		}
		if isColumnHeader(line) {
			continue
		}
		// Markdown 表格的分隔行（|---|---|）不是消息，也不算坏行。
		if strings.HasPrefix(line, "|") && isMarkdownSeparator(line) {
			continue
		}

		doc.DataLines++
		m, ok := parseRow(line)
		if !ok {
			doc.BadLines = append(doc.BadLines, BadLine{File: file, Line: lineNo})
			continue
		}
		add(m)
	}
	flush()

	// 一个文件只有一个会话、且没有写 #session 时，用文件名兜底。
	if fallbackSession != "" && len(doc.Sections) == 1 && doc.Sections[0].Meta.Session == "" {
		doc.Sections[0].Meta.Session = fallbackSession
	}

	if doc.TotalMessages() == 0 {
		return doc, fmt.Errorf("没有解析到任何消息：每行需要是「时间 + Tab + 发送人 + Tab + 正文」")
	}
	return doc, nil
}

// mergeDocuments 把 src 合并进 dst（zip 内多个文件时使用）。
func mergeDocuments(dst *Document, src Document) {
	if dst.Meta.Self == "" {
		dst.Meta.Self = src.Meta.Self
	}
	if dst.Meta.Range == "" {
		dst.Meta.Range = src.Meta.Range
	}
	if dst.Meta.Platform == "" {
		dst.Meta.Platform = src.Meta.Platform
	}
	dst.Sections = append(dst.Sections, src.Sections...)
	dst.BadLines = append(dst.BadLines, src.BadLines...)
	dst.DataLines += src.DataLines
	dst.Bytes += src.Bytes
	dst.Files = append(dst.Files, src.Files...)
	dst.Ignored = append(dst.Ignored, src.Ignored...)
}

// parseHeader 解析 #key value / #key\tvalue / #key: value。
func parseHeader(line string) (key, val string) {
	body := strings.TrimSpace(strings.TrimPrefix(line, "#"))
	if body == "" {
		return "", ""
	}
	// 依次尝试 Tab、中英文冒号；都没有时按第一个空格切。
	if i := strings.IndexAny(body, "\t:："); i >= 0 {
		key, val = body[:i], body[i+1:]
	} else if fields := strings.Fields(body); len(fields) >= 2 {
		key, val = fields[0], strings.Join(fields[1:], " ")
	} else {
		return "", ""
	}
	return strings.ToLower(strings.TrimSpace(key)), strings.TrimSpace(val)
}

func sameName(a, b string) bool {
	return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b))
}

// isColumnHeader 识别 `time	sender	text` 或 Markdown 表头。
func isColumnHeader(line string) bool {
	lower := strings.ToLower(line)
	fields := strings.Fields(strings.NewReplacer("\t", " ", "|", " ").Replace(lower))
	if len(fields) < 2 {
		return false
	}
	if fields[0] != "time" && fields[0] != "时间" && fields[0] != "sentat" {
		return false
	}
	return strings.Contains(lower, "sender") || strings.Contains(lower, "发送人") ||
		strings.Contains(lower, "内容") || strings.Contains(lower, "text")
}

// parseRow 解析一行消息。优先 Tab，兼容 Markdown 表格。
func parseRow(line string) (model.Message, bool) {
	var timeCell, senderCell, textCell string

	switch {
	case strings.Contains(line, "\t"):
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) < 3 {
			return model.Message{}, false
		}
		timeCell, senderCell, textCell = parts[0], parts[1], parts[2]
	case strings.HasPrefix(line, "|"):
		cells := strings.Split(line, "|")
		// 去掉首尾空单元（| a | b | c |）。
		if len(cells) >= 2 && strings.TrimSpace(cells[0]) == "" {
			cells = cells[1:]
		}
		if len(cells) >= 1 && strings.TrimSpace(cells[len(cells)-1]) == "" {
			cells = cells[:len(cells)-1]
		}
		if len(cells) < 3 || isSeparator(cells) {
			return model.Message{}, false
		}
		timeCell = cells[0]
		senderCell = cells[1]
		var rest []string
		for _, c := range cells[2:] {
			rest = append(rest, strings.TrimSpace(c))
		}
		textCell = strings.Join(rest, " | ")
	default:
		return model.Message{}, false
	}

	at, ok := parseTime(timeCell)
	if !ok {
		return model.Message{}, false
	}
	sender := strings.TrimSpace(senderCell)
	if sender == "" {
		return model.Message{}, false
	}
	text := unescape(strings.TrimSpace(textCell))

	return model.Message{
		SentAt:     at,
		SenderName: sender,
		Text:       text,
		Kind:       inferKind(sender, text),
	}, true
}

// inferKind 根据发送人与正文判断消息类型。
func inferKind(sender, text string) model.Kind {
	// 系统消息没有「人」，单独归类，前端的左右分栏也不会把它当成某个人。
	if sender == "系统" || sender == "系统消息" || sender == "system" {
		return model.KindSystem
	}
	if text == "" {
		return model.KindOther
	}
	if k, ok := placeholderKinds[text]; ok {
		return k
	}
	// 「[引用] 原文」这类带后缀的占位符也要归类，正文保持完整以便检索。
	for ph, k := range placeholderKinds {
		if strings.HasPrefix(text, ph) {
			return k
		}
	}
	return model.KindText
}

func isSeparator(cells []string) bool {
	seen := 0
	for _, c := range cells {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		seen++
		if strings.Trim(c, ":- ") != "" {
			return false
		}
	}
	return seen > 0
}

// isMarkdownSeparator 判断 `|---|---|` 这样的表格分隔行。
func isMarkdownSeparator(line string) bool {
	cells := strings.Split(line, "|")
	count := 0
	for _, c := range cells {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		count++
		if strings.Trim(c, ":- ") != "" {
			return false
		}
	}
	return count > 0
}

func parseTime(cell string) (time.Time, bool) {
	s := strings.TrimSpace(cell)
	s = strings.Trim(s, "[]")
	// 去掉可能的分秒内多个空格。
	s = strings.Join(strings.Fields(s), " ")
	for _, layout := range timeLayouts {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// unescape 处理提示词里约定的转义：\n、\t、\r、\\。
// 其它反斜杠原样保留，避免破坏 Windows 路径之类的正文。
func unescape(s string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			switch s[i+1] {
			case 'n':
				b.WriteByte('\n')
				i++
				continue
			case 't':
				b.WriteByte('\t')
				i++
				continue
			case 'r':
				b.WriteByte('\r')
				i++
				continue
			case '\\':
				b.WriteByte('\\')
				i++
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
