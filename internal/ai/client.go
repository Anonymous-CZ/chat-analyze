package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Message 是 OpenAI 协议里的一条消息。
type Message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Name       string     `json:"name,omitempty"`
}

// ToolCall 是一次函数调用。
type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

// ToolFunction 是函数名与参数（JSON 字符串）。
type ToolFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// Tool 是工具声明。
type Tool struct {
	Type     string     `json:"type"`
	Function ToolSchema `json:"function"`
}

// ToolSchema 是工具的函数签名。
type ToolSchema struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// Usage 是 token 用量。
type Usage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

// Reply 是一次完整回复。
type Reply struct {
	Content   string
	ToolCalls []ToolCall
	Usage     *Usage
}

// Client 是一个 OpenAI 兼容的聊天客户端。
//
// 所有云端服务（DeepSeek、Moonshot、SenseNova…）与本地服务（Ollama、LM Studio）
// 都走这一个实现，不为每家写适配器。
type Client struct {
	SingleAttempt bool
	BaseURL       string
	APIKey        string
	Model         string
	// Reasoning 为 low / medium / high 时透传给支持该字段的服务商。
	Reasoning string
	HTTP      *http.Client
}

// NewClient 依据模型配置构造客户端。
func NewClient(m Model, apiKey string) *Client {
	return &Client{
		BaseURL:   strings.TrimRight(m.BaseURL, "/"),
		APIKey:    apiKey,
		Model:     m.Model,
		Reasoning: m.Reasoning,
		HTTP: &http.Client{
			// 流式输出必须允许长连接；超时由 context 控制。
			Timeout: 0,
		},
	}
}

// endpoint 拼出对话接口地址，也允许用户直接粘完整的 /chat/completions 地址。
func (c *Client) endpoint() string {
	if strings.HasSuffix(c.BaseURL, "/chat/completions") {
		return c.BaseURL
	}
	return c.BaseURL + "/chat/completions"
}

type chatPayload struct {
	Model         string    `json:"model"`
	Messages      []Message `json:"messages"`
	Stream        bool      `json:"stream"`
	Temperature   float64   `json:"temperature,omitempty"`
	Tools         []Tool    `json:"tools,omitempty"`
	ToolChoice    string    `json:"tool_choice,omitempty"`
	StreamOptions *struct {
		IncludeUsage bool `json:"include_usage"`
	} `json:"stream_options,omitempty"`
	Reasoning string `json:"reasoning_effort,omitempty"`
}

// Stream 发起一次流式对话。
//
// onText 每收到一段增量文本就回调一次（用于 SSE 推给前端）；
// 返回完整的回复（含 tool_calls），由调用方决定是否继续工具循环。
func (c *Client) Stream(ctx context.Context, msgs []Message, tools []Tool, onText func(string)) (*Reply, error) {
	if c.BaseURL == "" || c.Model == "" {
		return nil, errors.New("模型未配置完整（BaseURL / 模型名）")
	}

	payload := chatPayload{
		Model:     c.Model,
		Messages:  msgs,
		Stream:    true,
		Tools:     tools,
		Reasoning: c.Reasoning,
	}
	if len(tools) > 0 {
		payload.ToolChoice = "auto"
	}
	payload.StreamOptions = &struct {
		IncludeUsage bool `json:"include_usage"`
	}{IncludeUsage: true}

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	var lastErr error
	for attempt := 0; attempt <= maxRateLimitRetries; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint(), bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		if c.APIKey != "" {
			req.Header.Set("Authorization", "Bearer "+c.APIKey)
		}

		resp, err := c.HTTP.Do(req)
		if err != nil {
			return nil, fmt.Errorf("请求模型服务失败: %w", err)
		}

		// 429 是限流、5xx 是供应商引擎临时不可用：都值得等一会儿重试。
		// 深度检索一次分析会连发多个请求，直接报错等于让用户白等半程。
		if !c.SingleAttempt && retryableStatus(resp.StatusCode) && attempt < maxRateLimitRetries {
			delay := retryAfter(resp, 3*time.Second)
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
			resp.Body.Close()
			lastErr = fmt.Errorf("模型服务限流（429）：%s", summarizeError(raw))
			timer := time.NewTimer(delay)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			}
			continue
		}

		if resp.StatusCode >= 400 {
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
			resp.Body.Close()
			return nil, fmt.Errorf("模型服务返回 %d: %s", resp.StatusCode, summarizeError(raw))
		}

		reply, err := parseSSE(resp.Body, onText)
		resp.Body.Close()
		return reply, err
	}
	if lastErr == nil {
		lastErr = errors.New("模型服务持续限流（429），已放弃重试")
	}
	return nil, lastErr
}

// maxRateLimitRetries 是限流/5xx 的最大重试次数（总共请求 1+2 次）。
const maxRateLimitRetries = 2

// retryableStatus 判断这个状态码值不值得重试：
// 429 是限流，502/503/504 是供应商引擎临时不可用（如 inference_error）。
func retryableStatus(code int) bool {
	switch code {
	case http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
}

// retryAfter 优先读服务商给的 Retry-After，缺失时退回 fallback；上限 30 秒，
// 避免异常的响应头把界面卡死。
func retryAfter(resp *http.Response, fallback time.Duration) time.Duration {
	v := strings.TrimSpace(resp.Header.Get("Retry-After"))
	if v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			d := time.Duration(n) * time.Second
			if d > 30*time.Second {
				return 30 * time.Second
			}
			return d
		}
	}
	return fallback
}

func summarizeError(raw []byte) string {
	s := strings.TrimSpace(string(raw))
	if len(s) > 400 {
		s = s[:400] + "…"
	}
	return s
}

type sseChoiceDelta struct {
	Content   string `json:"content"`
	ToolCalls []struct {
		Index    int    `json:"index"`
		ID       string `json:"id"`
		Type     string `json:"type"`
		Function struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	} `json:"tool_calls"`
}

type sseChunk struct {
	Choices []struct {
		Delta        sseChoiceDelta `json:"delta"`
		FinishReason string         `json:"finish_reason"`
	} `json:"choices"`
	Usage *Usage `json:"usage"`
}

func parseSSE(body io.Reader, onText func(string)) (*Reply, error) {
	reply := &Reply{}
	// tool_calls 是分片下发的，按 index 累积。
	acc := map[int]*ToolCall{}

	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)

	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, ":") || !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}

		var chunk sseChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		if chunk.Usage != nil {
			reply.Usage = chunk.Usage
		}
		for _, ch := range chunk.Choices {
			if ch.Delta.Content != "" {
				reply.Content += ch.Delta.Content
				if onText != nil {
					onText(ch.Delta.Content)
				}
			}
			for _, tc := range ch.Delta.ToolCalls {
				cur, ok := acc[tc.Index]
				if !ok {
					cur = &ToolCall{Type: "function"}
					acc[tc.Index] = cur
				}
				if tc.ID != "" {
					cur.ID = tc.ID
				}
				if tc.Function.Name != "" {
					cur.Function.Name += tc.Function.Name
				}
				if tc.Function.Arguments != "" {
					cur.Function.Arguments += tc.Function.Arguments
				}
			}
		}
	}
	if err := sc.Err(); err != nil && !errors.Is(err, io.EOF) {
		return reply, err
	}

	idxs := make([]int, 0, len(acc))
	for i := range acc {
		idxs = append(idxs, i)
	}
	sort.Ints(idxs)
	for _, i := range idxs {
		tc := acc[i]
		if tc.ID == "" {
			tc.ID = fmt.Sprintf("call_%d_%d", time.Now().UnixNano(), i)
		}
		reply.ToolCalls = append(reply.ToolCalls, *tc)
	}
	return reply, nil
}

// DiscoverModels 拉取服务商的模型清单（OpenAI 兼容的 GET /models）。
// 拿不到就返回错误，由前端降级成手动填写。
func DiscoverModels(ctx context.Context, baseURL, apiKey string) ([]string, error) {
	base := normalizeBaseURL(baseURL)
	if base == "" {
		return nil, errors.New("接口地址为空")
	}
	base = strings.TrimSuffix(base, "/chat/completions")

	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求模型列表失败: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("返回 %d: %s", resp.StatusCode, summarizeError(body))
	}

	var out struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("返回内容不是 OpenAI 兼容格式: %w", err)
	}

	ids := make([]string, 0, len(out.Data))
	for _, d := range out.Data {
		if d.ID != "" {
			ids = append(ids, d.ID)
		}
	}
	if len(ids) == 0 {
		return nil, errors.New("服务商没有返回任何模型")
	}
	sort.Strings(ids)
	return ids, nil
}

// Probe 发一次最小请求确认地址、Key、模型名是否正确。
func (c *Client) Probe(ctx context.Context) error {
	payload := chatPayload{
		Model:    c.Model,
		Messages: []Message{{Role: "user", Content: "ping"}},
	}
	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		return fmt.Errorf("返回 %d: %s", resp.StatusCode, summarizeError(raw))
	}
	return nil
}
