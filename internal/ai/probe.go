package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// ToolProbe 是一次工具调用能力探测的结果。
//
// 判定只有三种：yes / no / unknown。unknown 不代表不能用，而是「这次没测出来」——
// 比如端点接受了 tools 参数但模型没按 tool_choice 发起调用。
type ToolProbe struct {
	Verdict  string `json:"verdict"` // yes / no / unknown
	Detail   string `json:"detail"`
	Latency  string `json:"latency"`
	Endpoint string `json:"endpoint"`
}

// probeTool 是一个极简的 function，只用来验证端点是否真的接受 tools 参数。
func probeTool() []Tool {
	return []Tool{{
		Type: "function",
		Function: ToolSchema{
			Name:        "ping",
			Description: "连通性测试工具，固定返回 pong。收到请求时必须调用一次。",
			Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
		},
	}}
}

type probeResp struct {
	Choices []struct {
		Message struct {
			ToolCalls []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// ProbeToolSupport 发一个最小请求，判断该模型/端点是否支持 OpenAI 风格的 function calling。
// 「深度检索」模式依赖该结论：不支持时不发 tools，避免直接 400。
func ProbeToolSupport(ctx context.Context, m Model, apiKey string) ToolProbe {
	start := time.Now()
	out := ToolProbe{Endpoint: m.BaseURL, Verdict: "unknown"}

	client := NewClient(m, apiKey)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	call := func(choice string) (int, []byte, error) {
		payload, _ := json.Marshal(map[string]any{
			"model":       m.Model,
			"messages":    []Message{{Role: "user", Content: "请调用 ping 工具，本次不需要任何参数。"}},
			"tools":       probeTool(),
			"tool_choice": choice,
			"max_tokens":  64,
			"stream":      false,
		})

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, client.endpoint(), bytes.NewReader(payload))
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		if apiKey != "" {
			req.Header.Set("Authorization", "Bearer "+apiKey)
		}

		resp, err := (&http.Client{}).Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
		return resp.StatusCode, body, nil
	}

	code, body, err := call("required")
	if err != nil {
		out.Detail = "请求失败: " + err.Error()
		out.Latency = time.Since(start).Truncate(time.Millisecond).String()
		return out
	}

	// 有的端点不认 tool_choice=required，但认 auto —— 退一步再试一次。
	if code == http.StatusBadRequest && strings.Contains(strings.ToLower(string(body)), "tool_choice") {
		code, body, err = call("auto")
		if err != nil {
			out.Detail = "请求失败: " + err.Error()
			out.Latency = time.Since(start).Truncate(time.Millisecond).String()
			return out
		}
	}

	out.Latency = time.Since(start).Truncate(time.Millisecond).String()

	switch code {
	case http.StatusOK:
		var r probeResp
		if jerr := json.Unmarshal(body, &r); jerr != nil {
			out.Detail = "返回内容不是 OpenAI 兼容格式: " + jerr.Error()
			return out
		}
		if r.Error != nil && r.Error.Message != "" {
			out.Detail = r.Error.Message
			return out
		}
		var names []string
		for _, ch := range r.Choices {
			for _, tc := range ch.Message.ToolCalls {
				names = append(names, tc.Function.Name)
			}
		}
		if len(names) > 0 {
			out.Verdict = "yes"
			out.Detail = fmt.Sprintf("模型发起了 %d 次工具调用（%s）", len(names), strings.Join(names, ", "))
			return out
		}
		out.Detail = "端点接受了 tools 参数，但模型没有发起调用（可能忽略了 tool_choice，也可能只是回复了文本）"
		return out

	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		msg := summarizeError(body)
		lower := strings.ToLower(msg)
		if strings.Contains(lower, "tool") || strings.Contains(lower, "function") || strings.Contains(lower, "unknown field") {
			out.Verdict = "no"
			out.Detail = "端点拒绝了 tools 参数：" + msg
			return out
		}
		out.Detail = "请求被拒绝，但原因与工具无关：" + msg
		return out

	default:
		out.Detail = fmt.Sprintf("HTTP %d：%s", code, summarizeError(body))
		return out
	}
}
