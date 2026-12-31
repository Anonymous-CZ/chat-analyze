package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/chenz/chat-analyze/internal/index"
	"github.com/chenz/chat-analyze/internal/model"
)

// ToolSchemas 返回只读工具声明，模型只能在分析请求内进一步缩小查询范围。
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
				Description: "按最后消息时间倒序列出范围内的会话，返回本次可用的会话编号。",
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
				Description: "在用户选定范围内全文检索，返回命中的消息与所在会话编号。",
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query":     str("关键词"),
						"limit":     num("返回条数，默认 30，最多 100"),
						"sessionId": str("可选，使用 list_sessions 或 search_messages 返回的编号，如 S1"),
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
						"sessionId": str("使用 list_sessions 或 search_messages 返回的编号，如 S1"),
						"from":      str("起始时间，格式 2006-01-02 或 2006-01-02 15:04，可省略"),
						"to":        str("结束时间，同上，包含该日或该分钟"),
						"limit":     num("返回条数，默认 200，最多 500"),
					},
					"required": []string{"sessionId"},
				},
			},
		},
		{
			Type: "function",
			Function: ToolSchema{
				Name:        "stats",
				Description: "查看用户选定范围内的全量统计。",
				Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
			},
		},
	}
}

// 会话编号只在一次分析内有效，避免同名、跨账号重复 ID，且无需发送账号原值。
type sessionRef struct{ source, account, id string }

type analysisTools struct {
	idx     *index.Index
	scope   index.InsightsOptions
	loc     *time.Location
	summary string
	refs    map[string]sessionRef
	names   map[sessionRef]string
}

func analysisLocation(zone string) (*time.Location, error) {
	if zone == "" {
		return time.Local, nil
	}
	return time.LoadLocation(zone)
}

func newAnalysisTools(ctx context.Context, idx *index.Index, o index.InsightsOptions) (*analysisTools, error) {
	loc, err := analysisLocation(o.Timezone)
	if err != nil {
		return nil, err
	}
	stats, err := idx.Insights(ctx, o)
	if err != nil {
		return nil, err
	}
	if stats.Messages == 0 {
		return nil, errors.New("所选范围内没有消息")
	}
	summary := fmt.Sprintf("消息 %d 条，会话 %d 个，时间 %s 至 %s（%s），活跃 %d 天，最长连续活跃 %d 天，我发送 %d 条。"+
		"\n平台分布 %v，类型分布 %v。跨度 %d 天，日均 %.2f 条。各小时消息量（0 至 23 时）%v。",
		stats.Messages, stats.Sessions, time.UnixMilli(stats.FirstAt).In(loc).Format(time.DateTime),
		time.UnixMilli(stats.LastAt).In(loc).Format(time.DateTime), loc, stats.ActiveDays, stats.LongestStreak,
		stats.SelfMessages, stats.Sources, stats.Kinds, stats.SpanDays, stats.DailyAverage, stats.Hours)
	return &analysisTools{
		idx: idx, scope: o, loc: loc, summary: summary,
		refs: make(map[string]sessionRef), names: make(map[sessionRef]string),
	}, nil
}

func (t *analysisTools) reference(source, account, id string) string {
	ref := sessionRef{source, account, id}
	if name, ok := t.names[ref]; ok {
		return name
	}
	name := fmt.Sprintf("S%d", len(t.refs)+1)
	t.refs[name], t.names[ref] = ref, name
	return name
}

func (t *analysisTools) exec(ctx context.Context, name, rawArgs string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var args struct {
		Query, SessionID, From, To string
		Limit                      int
	}
	if strings.TrimSpace(rawArgs) != "" {
		if err := json.Unmarshal([]byte(rawArgs), &args); err != nil {
			return "", fmt.Errorf("工具参数错误: %w", err)
		}
	}
	limit := args.Limit
	if limit <= 0 {
		limit = 30
	}
	limit = min(limit, 100)
	o := t.scope
	if args.SessionID != "" {
		ref, ok := t.refs[args.SessionID]
		if !ok {
			return "", errors.New("请先使用 list_sessions 或 search_messages 获取有效会话编号")
		}
		o.Source, o.Account, o.SessionID = ref.source, ref.account, ref.id
	}
	f := index.Filter{Source: o.Source, Account: o.Account}
	var sb strings.Builder
	switch name {
	case "list_sessions":
		sessions, err := t.idx.ScopedSessions(ctx, t.scope, limit)
		if err != nil {
			return "", err
		}
		for _, s := range sessions {
			id := t.reference(s.Source, s.Account, s.ID)
			fmt.Fprintf(&sb, "- [%s %s] %s（%d 条，最后 %s）\n",
				id, s.Source, s.Title(), s.Messages, s.LastAt.In(t.loc).Format("2006-01-02 15:04"))
		}
		if sb.Len() == 0 {
			return "没有会话", nil
		}
	case "search_messages":
		if strings.TrimSpace(args.Query) == "" {
			return "", errors.New("query 不能为空")
		}
		hits, _, err := t.idx.SearchPage(ctx, index.SearchOptions{
			Analysis: true, Filter: f, SessionID: o.SessionID, Query: args.Query, Limit: limit, From: o.From, To: o.To,
		})
		if err != nil {
			return "", err
		}
		for _, h := range hits {
			m := h.Message
			id := t.reference(m.Source, m.Account, m.SessionID)
			fmt.Fprintf(&sb, "- [%s %s] %s | %s\n", id, m.Source, h.SessionName, t.formatMessage(m, 200))
		}
		if sb.Len() == 0 {
			return "没有命中", nil
		}
	case "fetch_messages":
		if args.SessionID == "" {
			return "", errors.New("sessionId 不能为空")
		}
		from, err := t.parseTime(args.From, false)
		if err != nil {
			return "", err
		}
		to, err := t.parseTime(args.To, true)
		if err != nil {
			return "", err
		}
		from = max(o.From, from)
		if to == 0 || (o.To > 0 && o.To < to) {
			to = o.To
		}
		if to > 0 && from > to {
			return "", errors.New("时间窗与分析范围不重叠")
		}
		limit = args.Limit
		if limit <= 0 {
			limit = 200
		}
		msgs, err := t.idx.RangeMessages(f, o.SessionID, from, to, min(limit, 500))
		if err != nil {
			return "", err
		}
		for _, m := range msgs {
			fmt.Fprintln(&sb, t.formatMessage(m, 1200))
		}
		if sb.Len() == 0 {
			return "该时间窗内没有消息", nil
		}
	case "stats":
		return t.summary, nil
	default:
		return "", fmt.Errorf("未知工具: %s", name)
	}
	return sb.String(), nil
}

func (t *analysisTools) formatMessage(m model.Message, limit int) string {
	who := m.SenderName
	if m.IsSelf {
		who = "我"
	}
	body, _ := renderBody(m, AllInclude(), nil)
	return formatLine(m.SentAt.In(t.loc), who, truncate(body, limit))
}

func (t *analysisTools) parseTime(s string, end bool) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	for _, layout := range []string{"2006-01-02 15:04", time.DateOnly, "2006/01/02"} {
		at, err := time.ParseInLocation(layout, s, t.loc)
		if err != nil {
			continue
		}
		if end {
			if layout == "2006-01-02 15:04" {
				at = at.Add(time.Minute)
			} else {
				at = at.AddDate(0, 0, 1)
			}
			at = at.Add(-time.Millisecond)
		}
		if at.UnixMilli() < 0 {
			break
		}
		return at.UnixMilli(), nil
	}
	return 0, errors.New("时间格式错误，请使用 2006-01-02 或 2006-01-02 15:04")
}
