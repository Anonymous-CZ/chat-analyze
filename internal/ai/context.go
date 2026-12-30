package ai

import (
	"fmt"
	"strings"
	"time"

	"github.com/chenz/chat-analyze/internal/index"
	"github.com/chenz/chat-analyze/internal/model"
)

// Include 控制哪些非文本消息纳入上下文。
//
// 未开启的类别整条丢弃：图片/表情/视频/文件/语音本身没有文字，
// 对模型来说只是占位符，不感兴趣的类别留着只会白占预算。
type Include struct {
	Image bool `json:"image"`
	Emoji bool `json:"emoji"`
	Video bool `json:"video"`
	File  bool `json:"file"`
	Voice bool `json:"voice"`
}

// AllInclude 返回「五类都纳入」的默认值。
func AllInclude() Include {
	return Include{Image: true, Emoji: true, Video: true, File: true, Voice: true}
}

// ContextOptions 控制一次上下文构建。
type ContextOptions struct {
	Source    string
	Account   string
	SessionID string

	From     time.Time
	To       time.Time
	Location *time.Location

	// BudgetChars 是正文预算（字符数）。实际值取该值与「模型窗口 × 0.6」的较小者。
	BudgetChars int
	ModelWindow int
	// Compress 为 true 时合并同一人 3 分钟内的连发，覆盖更长时间但损失细节。
	Compress bool
	// Include 控制哪些非文本消息纳入上下文。
	Include Include
	// Extra 是用户的附加要求，直接追加到 prompt 末尾。
	Extra string
	// DescribeSticker 可选：把一条表情消息翻译成「表情：狗头保命」。
	//
	// 表情是纯图片，模型看不到内容，只能看到「[表情]」这种占位。
	// 有了表情库的人工/AI 标签，上下文里就能带上语义，分析质量差别很大。
	DescribeSticker func(m model.Message) string
}

// Context 是构建好的上下文。
type Context struct {
	System      string
	User        string
	Messages    int
	Omitted     int
	Chars       int
	FirstAt     time.Time
	LastAt      time.Time
	SessionName string
}

// ContextBudget 按中文字符粗估上下文容量，留 40% 给输出与提示词。
func ContextBudget(budget, window int) int {
	if budget <= 0 {
		budget = 60000
	}
	if chars := int(float64(window) * 0.6 * 1.5); chars > 0 && chars < budget {
		return chars
	}
	return budget
}

// BuildContext 从索引里取出消息并摊平成一段可发送的文本。
//
// 裁剪策略：从最新消息往回累计，超出预算就停。聊天分析的价值集中在最近的内容，
// 从旧往新截断会让模型看不到当下的问题。
func BuildContext(idx *index.Index, o ContextOptions) (Context, error) {
	var out Context

	f := index.Filter{Source: o.Source, Account: o.Account}
	out.SessionName = idx.SessionTitle(f, o.SessionID)

	var from, to int64
	if !o.From.IsZero() {
		from = o.From.UnixMilli()
	}
	if !o.To.IsZero() {
		to = o.To.UnixMilli()
	}

	msgs, err := idx.RangeMessages(f, o.SessionID, from, to, 0)
	if err != nil {
		return out, err
	}
	if len(msgs) == 0 {
		return out, fmt.Errorf("所选时间范围内没有消息")
	}

	budget := ContextBudget(o.BudgetChars, o.ModelWindow)

	// 从后往前挑选，直到预算用尽。
	var picked []piece
	used := 0
	omitted := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if o.Location != nil {
			m.SentAt = m.SentAt.In(o.Location)
		}
		body, ok := renderBody(m, o.Include, o.DescribeSticker)
		if !ok {
			continue
		}
		who := senderOf(m)
		line := formatLine(m.SentAt, who, body)
		if used+len([]rune(line)) > budget {
			omitted = i + 1
			break
		}
		picked = append(picked, piece{at: m.SentAt, who: who, body: body})
		used += len([]rune(line))
	}
	if len(picked) == 0 {
		return out, fmt.Errorf("预算过小，无法纳入任何消息")
	}

	// 反转为时间正序。
	for i, j := 0, len(picked)-1; i < j; i, j = i+1, j-1 {
		picked[i], picked[j] = picked[j], picked[i]
	}
	if o.Compress {
		picked = mergeConsecutive(picked, 3*time.Minute)
	}

	var sb strings.Builder
	for _, p := range picked {
		sb.WriteString(formatLine(p.at, p.who, p.body))
		sb.WriteString("\n")
	}

	out.Messages = len(picked)
	out.Omitted = omitted
	out.Chars = len([]rune(sb.String()))
	out.FirstAt = picked[0].at
	out.LastAt = picked[len(picked)-1].at
	out.System = systemPrompt()
	out.User = userPrompt(out.SessionName, out.FirstAt, out.LastAt, sb.String(), o.Extra)
	return out, nil
}

// piece 是一条已渲染的消息片段；压缩模式会把同人连发的 body 拼在一起。
type piece struct {
	at   time.Time
	who  string
	body string
}

// mergeConsecutive 合并同一人 gap 内的连续发言。
//
// 聊天里一句话拆成好几条很常见，逐条送进模型既浪费预算又难读；
// 合并后时间取该段第一条，body 用 ⏎ 分隔。
func mergeConsecutive(in []piece, gap time.Duration) []piece {
	if len(in) < 2 {
		return in
	}
	out := make([]piece, 0, len(in))
	out = append(out, in[0])
	for _, p := range in[1:] {
		last := &out[len(out)-1]
		if p.who == last.who && p.at.Sub(last.at) <= gap {
			last.body += " ⏎ " + p.body
			continue
		}
		out = append(out, p)
	}
	return out
}

func renderBody(m model.Message, inc Include, describe func(model.Message) string) (string, bool) {
	if !kindIncluded(m.Kind, inc) {
		return "", false
	}
	body := m.Text
	// 与全文索引保持一致，语音转写可与说明文字同时存在。
	if m.VoiceText != "" {
		body = m.DisplayText()
	}

	// 图片/表情本身没有文字，但表情库有标签时把它写进上下文，
	// 否则模型只能看到「[表情]」，完全不知道自己错过了什么。
	if body == "" && describe != nil && (m.Kind == model.KindSticker || m.Kind == model.KindImage) {
		if label := describe(m); label != "" {
			body = "[" + m.Kind.Label() + "：" + label + "]"
		}
	}

	if body == "" {
		body = m.Kind.Placeholder()
	}
	if m.Quote != nil && m.Quote.Text != "" {
		body = fmt.Sprintf("（引用 %s：%s）%s", m.Quote.Sender, truncate(m.Quote.Text, 80), body)
	}
	if len(m.Attachments) > 0 {
		body += fmt.Sprintf(" [附件 %d 个]", len(m.Attachments))
	}
	return body, true
}

// kindIncluded 判断某类消息是否纳入上下文；文本类消息永远纳入。
func kindIncluded(k model.Kind, inc Include) bool {
	switch k {
	case model.KindImage:
		return inc.Image
	case model.KindSticker:
		return inc.Emoji
	case model.KindVideo:
		return inc.Video
	case model.KindFile:
		return inc.File
	case model.KindVoice:
		return inc.Voice
	}
	return true
}

func senderOf(m model.Message) string {
	if m.IsSelf {
		return "我"
	}
	if m.SenderName != "" {
		return m.SenderName
	}
	return m.SenderID
}

func formatLine(at time.Time, who, body string) string {
	return fmt.Sprintf("[%s] %s：%s", at.Format("2006-01-02 15:04"), who, body)
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func systemPrompt() string {
	return `你是一个聊天记录分析助手。用户会给你一段来自他自己设备上的聊天记录导出内容。

要求：
1. 严格基于聊天记录回答，不要编造记录里没有的事实；无法确定时明确说明。
2. 引用结论时尽量带上时间与人名，便于用户回到原文核对。
3. 涉及人物评价、矛盾冲突时保持中立，只描述可观察到的事实与多种可能解释。
4. 输出使用简体中文，结构清晰；列表、时间线、表格按内容需要选择，不要为了排版而排版。
5. 如果用户要求总结，先给一句话结论，再给要点，最后给待办或风险提示（如果有）。`
}

func userPrompt(session string, from, to time.Time, body, extra string) string {
	var sb strings.Builder
	sb.WriteString("会话：")
	sb.WriteString(session)
	sb.WriteString("\n")
	if !from.IsZero() {
		sb.WriteString(fmt.Sprintf("时间范围：%s ~ %s\n", from.Format("2006-01-02 15:04"), to.Format("2006-01-02 15:04")))
	}
	sb.WriteString("\n聊天记录（按时间正序，格式为 [时间] 发送人：内容）：\n")
	sb.WriteString(body)
	if strings.TrimSpace(extra) != "" {
		sb.WriteString("\n用户要求：")
		sb.WriteString(strings.TrimSpace(extra))
	} else {
		sb.WriteString("\n请总结这段对话：先给一句话结论，再列出关键要点、达成的共识与未决事项。")
	}
	return sb.String()
}
