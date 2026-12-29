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

// handleModels 处理 /api/ai/models：GET 返回列表，POST 新增（无 id）。
// 新增必须挂在集合路径上：前端就是向 /api/ai/models 发 POST，挂到带斜杠的
// 子资源路径会先被精确匹配拦住，变成 405「方法不允许」。
func (s *Server) handleModels(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		s.upsertModel(w, r, "")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"models": nonNil(s.svc.Models())})
}

// handleModelByPath 处理 /api/ai/models/<id>（PUT/DELETE）与 <id>/test、<id>/probe。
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
	case len(parts) == 2 && parts[1] == "probe" && r.Method == http.MethodPost:
		s.probeModelTools(w, r, id)
	default:
		writeError(w, http.StatusNotFound, "未知的模型接口")
	}
}

// handleDiscoverModels 让服务商自己报模型清单（OpenAI 兼容 GET /models）。
// 编辑已有模型时可以不传 Key，用已保存的那把；失败由前端降级成手动填写。
func (s *Server) handleDiscoverModels(w http.ResponseWriter, r *http.Request) {
	var in struct {
		BaseURL string `json:"baseUrl"`
		APIKey  string `json:"apiKey"`
		ModelID string `json:"modelId"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}

	store := s.svc.Assistant().Store()
	key := strings.TrimSpace(in.APIKey)
	if key == "" && in.ModelID != "" {
		if m, ok := store.Get(in.ModelID); ok {
			if k, err := store.APIKey(m); err == nil {
				key = k
			}
		}
	}
	if key == "" {
		writeError(w, http.StatusBadRequest, "没有可用的 API Key，请先填写")
		return
	}

	ids, err := ai.DiscoverModels(r.Context(), in.BaseURL, key)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "models": ids})
}

type modelInput struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	BaseURL       string `json:"baseUrl"`
	Model         string `json:"model"`
	APIKey        string `json:"apiKey"`
	ContextWindow int    `json:"contextWindow"`
	Reasoning     string `json:"reasoning"`
	RPM           int    `json:"rpm"`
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
		ContextWindow: in.ContextWindow, Reasoning: in.Reasoning, RPM: in.RPM,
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

// probeModelTools 探测 function calling 能力，决定「深度检索」能否安全开启。
// 只有拿到明确结论才落库；unknown（网络抖动、模型没遵循指令）不覆盖已有结论。
func (s *Server) probeModelTools(w http.ResponseWriter, r *http.Request, id string) {
	store := s.svc.Assistant().Store()
	m, ok := store.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "模型不存在")
		return
	}
	// 本地模型（Ollama / LM Studio）本来就没有 Key，不阻断探测。
	key, _ := store.APIKey(m)

	probe := ai.ProbeToolSupport(r.Context(), m, key)
	if probe.Verdict == "yes" || probe.Verdict == "no" {
		if err := store.SetToolProbe(id, probe.Verdict, time.Now().Format("2006-01-02 15:04")); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "probe": probe})
}

// handleAnalyze 以 SSE 流式返回分析过程。
func (s *Server) handleAnalyze(w http.ResponseWriter, r *http.Request) {
	var req ai.AnalyzeRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}

	if err := req.Normalize(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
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
