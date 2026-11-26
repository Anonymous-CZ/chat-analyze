package server

import (
	"encoding/json"
	"net/http"

	"github.com/chenz/chat-analyze/internal/app"
)

// handleImport 接收一段外部导出的纯文本聊天记录，补进指定归档会话。
//
// 体积上限 32MB：两万条消息的文本通常只有几 MB，
// 留出余量给「一次性粘好几批」的用法，同时避免误传大文件把内存打满。
func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	var req app.ImportRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<20))
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "请求体不是合法 JSON，或内容超过 32MB")
		return
	}

	res, err := s.svc.ImportText(r.Context(), req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}
