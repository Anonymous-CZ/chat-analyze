package server

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/chenz/chat-analyze/internal/app"
)

func (s *Server) handleTranscodeEnv(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.svc.TranscodeEnvInfo())
}

// handleTranscodeCache 修改按需转码的缓存目录并持久化。
func (s *Server) handleTranscodeCache(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Dir string `json:"dir"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	if _, err := s.svc.SetMediaCacheDir(req.Dir); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.svc.TranscodeEnvInfo())
}

func (s *Server) handleTranscodeStart(w http.ResponseWriter, r *http.Request) {
	var req app.TranscodeRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	if err := s.svc.StartTranscode(req); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.svc.TranscodeStatus())
}

func (s *Server) handleTranscodeEvents(w http.ResponseWriter, r *http.Request) {
	since := 0
	if v := r.URL.Query().Get("since"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			since = n
		}
	}
	events, snap := s.svc.TranscodeEvents(since)
	writeJSON(w, http.StatusOK, map[string]any{"events": nonNil(events), "snapshot": snap})
}

func (s *Server) handleTranscodeCancel(w http.ResponseWriter, r *http.Request) {
	s.svc.CancelTranscode()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleImageTranscode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		app.ImageTarget
		Check bool
	}
	req.Attachment = -1
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&req) != nil {
		writeError(w, 400, "无效的图片请求")
		return
	}
	writeJSON(w, 200, s.svc.ImageTranscode(req.ImageTarget, req.Check))
}
