package ai

import (
	"fmt"
	"strings"
	"time"

	"github.com/chenz/chat-analyze/internal/index"
	"github.com/chenz/chat-analyze/internal/model"
)

// ContextOptions 控制一次上下文构建。
type ContextOptions struct {
	Source    string
	Account   string
	SessionID string

	From time.Time
	To   time.Time

	// BudgetChars 是正文预算（字符数）。实际值取该值与「模型窗口 × 0.6」的较小者。
	BudgetChars int
	ModelWindow int
	// Compress 为 true 时合并同一人连续消息，覆盖更长时间但损失细节。
	Compress bool
	// IncludeMedia 为 true 时把附件以占位文字形式纳入。
	IncludeMedia bool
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

	budget := o.BudgetChars
	if budget <= 0 {
		budget = 60000
	}
	if o.ModelWindow > 0 {
		// 粗略换算：中文 1 字符 ≈ 1 token 的 1/1.5，留 40% 给输出与提示词。
		windowChars := int(float64(o.ModelWindow) * 0.6 * 1.5)
		if windowChars > 0 && windowChars < budget {
			budget = windowChars
		}
	}

	// 从后往前挑选，直到预算用尽。
	type line struct {
		at   time.Time
		text string
	}
	var picked []line
	used := 0
	omitted := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		text := renderMessage(m, o.IncludeMedia, o.DescribeSticker)
		if text == "" {
			continue
		}
		if o.Compress && len(picked) > 0 && strings.HasPrefix(text, "…") {
			continue
		}
		if used+len([]rune(text)) > budget {
			omitted = i + 1
			break
		}
		picked = append(picked, line{at: m.SentAt, text: text})
		used += len([]rune(text))
	}
	if len(picked) == 0 {
		return out, fmt.Errorf("预算过小，无法纳入任何消息")
	}

	// 反转为时间正序。
	for i, j := 0, len(picked)-1; i < j; i, j = i+1, j-1 {
		picked[i], picked[j] = picked[j], picked[i]
	}

	var sb strings.Builder
	for _, l := range picked {
		sb.WriteString(l.text)
		sb.WriteString("\n")
	}

	out.Messages = len(picked)
	out.Omitted = omitted
	out.Chars = used
	out.FirstAt = picked[0].at
	out.LastAt = picked[len(picked)-1].at
	out.System = systemPrompt()
	out.User = userPrompt(out.SessionName, picked[0].at, picked[len(picked)-1].at, sb.String(), o.Extra)
	return out, nil
}

func renderMessage(m model.Message, includeMedia bool, describe func(model.Message) string) string {
	ts := m.SentAt.Format("2006-01-02 15:04")
	who := m.SenderName
	if who == "" {
		who = m.SenderID
	}
	if m.IsSelf {
		who = "我"
	}
	body := m.Text
	// 语音消息正文为空，但本地库若存了微信的转写，就把它当内容交给模型。
	if body == "" && m.VoiceText != "" {
		body = m.VoiceText
	}

	// 图片/表情本身没有文字，但表情库有标签时把它写进上下文，
	// 否则模型只能看到「[表情]」，完全不知道自己错过了什么。
	if body == "" && describe != nil && (m.Kind == model.KindSticker || m.Kind == model.KindImage) {
		if label := describe(m); label != "" {
			body = "[" + m.Kind.Label() + "：" + label + "]"
		}
	}

	if body == "" {
		if !includeMedia {
			return ""
		}
		body = m.Kind.Placeholder()
	}
	if m.Quote != nil && m.Quote.Text != "" {
		body = fmt.Sprintf("（引用 %s：%s）%s", m.Quote.Sender, truncate(m.Quote.Text, 80), body)
	}
	if len(m.Attachments) > 0 && includeMedia {
		body += fmt.Sprintf(" [附件 %d 个]", len(m.Attachments))
	}
	return fmt.Sprintf("[%s] %s：%s", ts, who, body)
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
