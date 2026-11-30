package ai

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// 429 是服务商限流的常态：应当按 Retry-After 等一下重试，而不是直接把
// 半程结果作废。这里用 1 秒的 Retry-After 验证重试一次后能正常出字。
func TestStreamRetriesOn429(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if hits == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = io.WriteString(w, `{"error":{"message":"rate limit"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	c := NewClient(Model{BaseURL: srv.URL, Model: "test-model"}, "k")
	reply, err := c.Stream(context.Background(), []Message{{Role: "user", Content: "x"}}, nil, nil)
	if err != nil {
		t.Fatalf("Stream: %v", err)
	}
	if reply.Content != "hi" {
		t.Fatalf("重试后的内容 = %q，期望 hi", reply.Content)
	}
	if hits != 2 {
		t.Fatalf("应重试 1 次，实际请求 %d 次", hits)
	}
}
