package ai

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/chenz/chat-analyze/internal/index"
	"github.com/chenz/chat-analyze/internal/model"
)

// Assistant 把模型配置与索引查询组合成「可分析的助手」。
type Assistant struct {
	store *Store
	idx   *index.Index

	// stickerLabel 由装配层注入：按消息查表情库里的语义标签。
	stickerLabel func(model.Message) string
}

// SetStickerLabel 注入表情标签查询（可选）。
func (a *Assistant) SetStickerLabel(fn func(model.Message) string) { a.stickerLabel = fn }

// NewAssistant 构造助手。
func NewAssistant(idx *index.Index) (*Assistant, error) {
	store, err := NewStore("")
	if err != nil {
		return nil, err
	}
	return &Assistant{store: store, idx: idx}, nil
}

// Models 返回脱敏后的模型列表。
func (a *Assistant) Models() []ModelView { return a.store.Models() }

// Store 暴露配置存储（供 server 的增删改接口使用）。
func (a *Assistant) Store() *Store { return a.store }

// Mode 是分析模式。
const (
	// ModeContext 把选定范围的记录一次性交给模型。
	ModeContext = "context"
	// ModeAgent 不预置记录，让模型自主调用只读工具检索。
	ModeAgent = "agent"
)

// AnalyzeRequest 是一次分析请求。
type AnalyzeRequest struct {
	ModelID   string `json:"modelId"`
	Mode      string `json:"mode"`
	Source    string `json:"source"`
	Account   string `json:"account"`
	SessionID string `json:"sessionId"`

	From int64 `json:"from"`
	To   int64 `json:"to"`

	BudgetChars int    `json:"budgetChars"`
	Compress    bool   `json:"compress"`
	Question    string `json:"question"`
	// Include 为 nil 时按「五类都纳入」处理（兼容不传该字段的旧客户端）。
	Include *Include `json:"include"`
}

// Event 是回流给前端的一条事件（由 server 写成 SSE）。
type Event struct {
	Type string `json:"type"` // start / delta / tool / usage / done / error
	Text string `json:"text,omitempty"`
	Data any    `json:"data,omitempty"`
}

// Analyze 执行一次分析，把过程事件通过 emit 推出。
//
// emit 由调用方保证串行（HTTP handler 里写 SSE 是单 goroutine），
// 因此这里不再加锁；返回的错误会由 server 转成 error 事件。
func (a *Assistant) Analyze(ctx context.Context, req AnalyzeRequest, emit func(Event)) error {
	if len(a.store.Models()) == 0 {
		return errors.New("还没有配置模型：请先在设置里添加一个 OpenAI 兼容服务")
	}

	model, ok := a.store.Get(req.ModelID)
	if !ok {
		// 未指定或已删除时退化为第一个模型，避免前端每次都要传。
		for _, m := range a.store.Models() {
			model, ok = a.store.Get(m.ID)
			break
		}
	}
	if !ok {
		return errors.New("找不到可用的模型配置")
	}

	apiKey, err := a.store.APIKey(model)
	if err != nil {
		return err
	}
	client := NewClient(model, apiKey)

	mode := req.Mode
	if mode == "" {
		mode = ModeContext
	}

	emit(Event{Type: "start", Data: map[string]any{
		"model": model.Name, "mode": mode,
	}})

	if mode == ModeAgent {
		return a.runAgent(ctx, client, req, model.ID, emit)
	}
	return a.runContext(ctx, client, req, model.ID, emit)
}

// includeOf 解析前端传来的类别开关；不传时默认全部纳入。
func includeOf(req AnalyzeRequest) Include {
	if req.Include != nil {
		return *req.Include
	}
	return AllInclude()
}

func (a *Assistant) runContext(ctx context.Context, client *Client, req AnalyzeRequest, modelID string, emit func(Event)) error {
	opts := ContextOptions{
		Source:          req.Source,
		Account:         req.Account,
		SessionID:       req.SessionID,
		BudgetChars:     req.BudgetChars,
		ModelWindow:     a.windowOf(modelID),
		Compress:        req.Compress,
		Include:         includeOf(req),
		Extra:           req.Question,
		DescribeSticker: a.stickerLabel,
	}
	if req.From > 0 {
		opts.From = time.UnixMilli(req.From)
	}
	if req.To > 0 {
		opts.To = time.UnixMilli(req.To)
	}

	built, err := BuildContext(a.idx, opts)
	if err != nil {
		return err
	}
	emit(Event{Type: "tool", Text: fmt.Sprintf("纳入 %d 条消息，约 %d 字", built.Messages, built.Chars), Data: map[string]any{
		"messages": built.Messages, "omitted": built.Omitted, "chars": built.Chars,
	}})

	msgs := []Message{
		{Role: "system", Content: built.System},
		{Role: "user", Content: built.User},
	}
	if err := a.store.WaitTurn(ctx, modelID); err != nil {
		return err
	}
	reply, err := client.Stream(ctx, msgs, nil, func(s string) {
		emit(Event{Type: "delta", Text: s})
	})
	if err != nil {
		return err
	}
	if reply.Usage != nil {
		emit(Event{Type: "usage", Data: reply.Usage})
	}
	emit(Event{Type: "done"})
	return nil
}

func (a *Assistant) runAgent(ctx context.Context, client *Client, req AnalyzeRequest, modelID string, emit func(Event)) error {
	question := req.Question
	if question == "" {
		question = "请分析这段聊天记录的重点。你可以先列出会话、检索关键词，再回答。"
	}

	msgs := []Message{
		{Role: "system", Content: systemPrompt() + "\n\n你可以调用工具自行检索聊天记录。每次调用后根据结果决定下一步，找到足够证据再回答。"},
		{Role: "user", Content: question},
	}

	tools := ToolSchemas()
	const maxSteps = 8
	for step := 0; step < maxSteps; step++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		// 每一步都是一次真实请求：按模型的 RPM 配置排队，别把限流打爆。
		if err := a.store.WaitTurn(ctx, modelID); err != nil {
			return err
		}
		reply, err := client.Stream(ctx, msgs, tools, func(s string) {
			emit(Event{Type: "delta", Text: s})
		})
		if err != nil {
			return err
		}
		if len(reply.ToolCalls) == 0 {
			if reply.Usage != nil {
				emit(Event{Type: "usage", Data: reply.Usage})
			}
			emit(Event{Type: "done"})
			return nil
		}

		msgs = append(msgs, Message{Role: "assistant", Content: reply.Content, ToolCalls: reply.ToolCalls})
		for _, tc := range reply.ToolCalls {
			emit(Event{Type: "tool", Text: tc.Function.Name, Data: map[string]any{
				"name": tc.Function.Name, "arguments": tc.Function.Arguments,
			}})
			result, terr := a.execTool(tc.Function.Name, tc.Function.Arguments)
			if terr != nil {
				result = "工具执行失败：" + terr.Error()
			}
			if len([]rune(result)) > 12000 {
				result = string([]rune(result)[:12000]) + "\n…（已截断）"
			}
			msgs = append(msgs, Message{
				Role:       "tool",
				Content:    result,
				ToolCallID: tc.ID,
				Name:       tc.Function.Name,
			})
		}
	}
	emit(Event{Type: "done"})
	return nil
}

func (a *Assistant) windowOf(modelID string) int {
	if m, ok := a.store.Get(modelID); ok {
		return m.ContextWindow
	}
	return 0
}
