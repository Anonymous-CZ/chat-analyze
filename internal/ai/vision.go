package ai

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// ImagePart 是一张待发送的图片。
type ImagePart struct {
	Data []byte
	Mime string
}

type visionImage struct {
	URL string `json:"url"`
}

type visionPart struct {
	Type     string       `json:"type"`
	Text     string       `json:"text,omitempty"`
	ImageURL *visionImage `json:"image_url,omitempty"`
}

type visionMessage struct {
	Role    string       `json:"role"`
	Content []visionPart `json:"content"`
}

// Vision 发一次多模态请求：一段文字 + 若干图片，返回纯文本。
//
// 与 Stream 分开实现而不是给 Message.Content 加联合类型：
// 多模态 content 是数组，改公共结构会波及所有文本调用点，
// 而这里只需要一次性、非流式的「给图 → 要 JSON」。
func (c *Client) Vision(ctx context.Context, prompt string, images []ImagePart) (string, error) {
	if len(images) == 0 {
		return "", fmt.Errorf("没有图片可发送")
	}

	parts := make([]visionPart, 0, len(images)+1)
	parts = append(parts, visionPart{Type: "text", Text: prompt})
	for _, img := range images {
		mime := img.Mime
		if mime == "" {
			mime = "image/png"
		}
		parts = append(parts, visionPart{
			Type: "image_url",
			ImageURL: &visionImage{
				URL: "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(img.Data),
			},
		})
	}

	payload := struct {
		Model       string          `json:"model"`
		Messages    []visionMessage `json:"messages"`
		Temperature float64         `json:"temperature"`
	}{
		Model:       c.Model,
		Messages:    []visionMessage{{Role: "user", Content: parts}},
		Temperature: 0.2,
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 120 * time.Second}
	}

	url := c.endpoint()
	var raw []byte
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", "application/json")
		if c.APIKey != "" {
			req.Header.Set("Authorization", "Bearer "+c.APIKey)
		}

		resp, err := httpClient.Do(req)
		if err != nil {
			return "", fmt.Errorf("图片请求失败: %w", err)
		}
		raw, _ = io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		code := resp.StatusCode
		resp.Body.Close()

		// 502/503/504（引擎临时不可用）和 429（限流）都等一下再试，
		// 打标是几十张的批量任务，一张失败就整批报错太可惜。
		if retryableStatus(code) && attempt < maxRateLimitRetries {
			delay := retryAfter(resp, 3*time.Second)
			timer := time.NewTimer(delay)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return "", ctx.Err()
			}
			continue
		}
		if code >= 400 {
			return "", fmt.Errorf("模型服务返回 %d: %s", code, summarizeError(raw))
		}
		break
	}

	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", fmt.Errorf("返回不是合法 JSON: %w", err)
	}
	if len(out.Choices) == 0 {
		return "", fmt.Errorf("模型没有返回内容")
	}
	return out.Choices[0].Message.Content, nil
}
