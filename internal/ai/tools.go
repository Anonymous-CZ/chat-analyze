package ai

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/chenz/chat-analyze/internal/index"
)

// ToolSchemas 返回只读工具声明。
//
// 工具集刻意保持最小：模型能自己找会话、搜关键词、按时间取消息、看统计就够了。
// 所有工具都是只读的——分析绝不能改动用户的聊天数据。
func ToolSchemas() []Tool {
	str := func(desc string) map[string]any {
		return map[string]any{"type": "string", "description": desc}
	}
	num := func(desc string) map[string]any {
		return map[string]any{"type": "integer", "description": desc}
	}
	return []Tool{
		{
			Type: "function",
			Function: ToolSchema{
				Name:        "list_sessions",
				Description: "列出会话（按最后消息时间倒序），用于找到要分析的会话 ID。",
				Parameters: map[string]any{
					"type":       "object",
					"properties": map[string]any{"limit": num("返回条数，默认 30，最多 100")},
				},
			},
		},
		{
			Type: "function",
			Function: ToolSchema{
				Name:        "search_messages",
				Description: "在全部聊天记录里做中文全文检索，返回命中的消息与所在会话。",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query":     str("关键词，两个汉字即可命中"),
						"limit":     num("返回条数，默认 30"),
						"sessionId": str("可选：只在该会话内检索"),
					},
					"required": []string{"query"},
				},
			},
		},
		{
			Type: "function",
			Function: ToolSchema{
				Name:        "fetch_messages",
				Description: "按时间窗取某个会话的消息（时间正序）。",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"sessionId": str("会话 ID"),
						"from":      str("起始时间，格式 2006-01-02 或 2006-01-02 15:04，可省略"),
						"to":        str("结束时间，同上"),
						"limit":     num("返回条数，默认 200"),
					},
					"required": []string{"sessionId"},
				},
			},
		},
		{
			Type: "function",
			Function: ToolSchema{
				Name:        "stats",
				Description: "查看整体统计：消息总数、会话数、时间跨度、类型分布。",
				Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
			},
		},
	}
}

// execTool 执行一个工具调用，返回给模型的文本结果。
func (a *Assistant) execTool(name, rawArgs string) (string, error) {
	var args map[string]any
	if strings.TrimSpace(rawArgs) != "" {
		if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
			return "", fmt.Errorf("参数不是合法 JSON: %w", err)
		}
	}
	f := index.Filter{}

	switch name {
	case "list_sessions":
		limit := intArg(args, "limit", 30, 100)
		sessions, err := a.idx.Sessions(f, limit)
		if err != nil {
			return "", err
		}
		var sb strings.Builder
		for _, s := range sessions {
			sb.WriteString(fmt.Sprintf("- [%s] %s（%d 条，最后 %s）\n", s.Source, s.Title(), s.Messages, s.LastAt.Format("2006-01-02 15:04")))
		}
		if sb.Len() == 0 {
			return "没有会话", nil
		}
		return sb.String(), nil

	case "search_messages":
		q, _ := args["query"].(string)
		if q == "" {
			return "", fmt.Errorf("query 不能为空")
		}
		limit := intArg(args, "limit", 30, 100)
		if sid, ok := args["sessionId"].(string); ok && sid != "" {
			// 会话内检索：用 RangeMessages 的会话条件走 LIKE 代价高，这里改用 FTS + 过滤。
			hits, err := a.idx.Search(f, q, 300)
			if err != nil {
				return "", err
			}
			// 融合视图里 sid 是展示名（备注优先），要按真实会话键过滤。
			var allowed map[string]bool
			if f.Source == "" || f.Source == "mix" {
				if allowed, err = a.idx.SessionKeysForTitle(sid); err != nil {
					return "", err
				}
			}
			var sb strings.Builder
			n := 0
			for _, h := range hits {
				if allowed != nil {
					if !allowed[h.Message.Source+"\x00"+h.Message.Account+"\x00"+h.Message.SessionID] {
						continue
					}
				} else if h.Message.SessionID != sid {
					continue
				}
				sb.WriteString(formatHit(h))
				if n++; n >= limit {
					break
				}
			}
			if n == 0 {
				return "该会话内没有命中", nil
			}
			return sb.String(), nil
		}
		hits, err := a.idx.Search(f, q, limit)
		if err != nil {
			return "", err
		}
		var sb strings.Builder
		for _, h := range hits {
			sb.WriteString(formatHit(h))
		}
		if sb.Len() == 0 {
			return "没有命中", nil
		}
		return sb.String(), nil

	case "fetch_messages":
		sid, _ := args["sessionId"].(string)
		if sid == "" {
			return "", fmt.Errorf("sessionId 不能为空")
		}
		from := parseTime(args["from"])
		to := parseTime(args["to"])
		limit := intArg(args, "limit", 200, 2000)
		msgs, err := a.idx.RangeMessages(f, sid, from, to, limit)
		if err != nil {
			return "", err
		}
		if len(msgs) == 0 {
			return "该时间窗内没有消息", nil
		}
		var sb strings.Builder
		for _, m := range msgs {
			who := m.SenderName
			if m.IsSelf {
				who = "我"
			}
			fmt.Fprintf(&sb, "[%s] %s：%s\n",
				m.SentAt.Format("2006-01-02 15:04"), who, m.DisplayText())
		}
		return sb.String(), nil

	case "stats":
		ov, err := a.idx.Overview(f)
		if err != nil {
			return "", err
		}
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("消息 %d 条，会话 %d 个，时间跨度 %s ~ %s\n",
			ov.Messages, ov.Sessions,
			ov.FirstAt.Format("2006-01-02"), ov.LastAt.Format("2006-01-02")))
		for _, k := range ov.Kinds {
			sb.WriteString(fmt.Sprintf("- %s：%d\n", k.Label, k.Count))
		}
		return sb.String(), nil
	}
	return "", fmt.Errorf("未知工具: %s", name)
}

func formatHit(h index.Hit) string {
	who := h.Message.SenderName
	if h.Message.IsSelf {
		who = "我"
	}
	body := h.Message.DisplayText()
	return fmt.Sprintf("- [%s] %s | %s：%s\n", h.Message.SentAt.Format("2006-01-02 15:04"), h.SessionName, who, truncate(body, 200))
}

func intArg(args map[string]any, key string, def, max int) int {
	v, ok := args[key]
	if !ok {
		return def
	}
	var n int
	switch t := v.(type) {
	case float64:
		n = int(t)
	case int:
		n = t
	default:
		return def
	}
	if n <= 0 {
		return def
	}
	if n > max {
		return max
	}
	return n
}

func parseTime(v any) int64 {
	s, ok := v.(string)
	if !ok || strings.TrimSpace(s) == "" {
		return 0
	}
	s = strings.TrimSpace(s)
	for _, layout := range []string{"2006-01-02 15:04", "2006-01-02", "2006/01/02"} {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t.UnixMilli()
		}
	}
	return 0
}
