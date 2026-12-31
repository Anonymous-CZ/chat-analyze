package server

import (
	"encoding/json"
	"errors"
	"github.com/chenz/chat-analyze/internal/index"
	"net/http"
)

func (s *Server) handleGroupFilter(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodPost {
		var change index.GroupChoice
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384)).Decode(&change); err != nil {
			writeError(w, http.StatusBadRequest, "无法读取群聊设置")
			return
		}
		if err := s.svc.Index().SetGroupChoice(r.Context(), change); err != nil {
			if errors.Is(err, index.ErrGroupChoice) {
				writeError(w, http.StatusBadRequest, err.Error())
			} else {
				writeError(w, http.StatusInternalServerError, "无法保存群聊设置")
			}
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	report, err := s.svc.Index().GroupReport(r.Context(), filterOf(r), r.URL.Query().Get("details") == "1")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "无法读取群聊筛选结果")
		return
	}
	writeJSON(w, http.StatusOK, report)
}
