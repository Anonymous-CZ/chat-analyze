package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/chenz/chat-analyze/internal/ai"
)

func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"models": s.svc.Models()})
}

// handleModelByPath 处理 /api/ai/models/<id> 与 /api/ai/models/<id>/test。
//
// Go 1.21 的 ServeMux 没有路径参数，这里手工切分。
func (s *Server) handleModelByPath(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/ai/models/")
	rest = strings.Trim(rest, "/")
	if rest == "" {
		if r.Method == http.MethodPost {
			s.upsertModel(w, r, "")
			return
		}
		writeError(w, http.StatusBadRequest, "缺少模型 ID")
		return
	}

	parts := strings.Split(rest, "/")
	id := parts[0]

	switch {
	case len(parts) == 1 && (r.Method == http.MethodPut || r.Method == http.MethodPost):
		s.upsertModel(w, r, id)
	case len(parts) == 1 && r.Method == http.MethodDelete:
		s.deleteModel(w, id)
	case len(parts) == 2 && parts[1] == "test" && r.Method == http.MethodPost:
		s.testModel(w, r, id)
	default:
		writeError(w, http.StatusNotFound, "未知的模型接口")
	}
}

type modelInput struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	BaseURL       string `json:"baseUrl"`
	Model         string `json:"model"`
	APIKey        string `json:"apiKey"`
	ContextWindow int    `json:"contextWindow"`
	Reasoning     string `json:"reasoning"`
}

func (s *Server) upsertModel(w http.ResponseWriter, r *http.Request, id string) {
	var in modelInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	// 以路径参数为准，避免前端漏传 id 造成重复新增。
	if id != "" {
		in.ID = id
	}
	view, err := s.svc.Assistant().Store().Upsert(ai.Model{
		ID: in.ID, Name: in.Name, BaseURL: in.BaseURL, Model: in.Model,
		ContextWindow: in.ContextWindow, Reasoning: in.Reasoning,
	}, in.APIKey)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) deleteModel(w http.ResponseWriter, id string) {
	if err := s.svc.Assistant().Store().Delete(id); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// testModel 发一次最小请求确认配置可用。
func (s *Server) testModel(w http.ResponseWriter, r *http.Request, id string) {
	store := s.svc.Assistant().Store()
	m, ok := store.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "模型不存在")
		return
	}
	key, err := store.APIKey(m)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	if err := ai.NewClient(m, key).Probe(ctx); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleAnalyze 以 SSE 流式返回分析过程。
func (s *Server) handleAnalyze(w http.ResponseWriter, r *http.Request) {
	var req ai.AnalyzeRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "当前连接不支持流式输出")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	send := func(ev ai.Event) {
		data, err := json.Marshal(ev)
		if err != nil {
			return
		}
		fmt.Fprintf(w, "data: %s\n\n", data)
		flusher.Flush()
	}

	// 客户端断开时立即停止请求模型，避免继续烧 token。
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	if err := s.svc.Assistant().Analyze(ctx, req, send); err != nil {
		send(ai.Event{Type: "error", Text: err.Error()})
	}
}
