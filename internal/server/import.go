package server

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/chenz/chat-analyze/internal/app"
)

// handleImport 接收补充聊天记录：直接粘贴的文本、固定 schema 的 JSON，
// 或手机端全量导出后打包的 zip（base64 传输）。
//
// 体积上限 64MB：全量 8.6 万条消息约 6MB 文本，zip 后通常 1–3MB，
// base64 会膨胀 33%；留足余量，同时避免误传大文件把内存打满。
func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	var req app.ImportRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<20))
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "请求体不是合法 JSON，或内容超过 64MB")
		return
	}

	res, err := s.svc.ImportText(r.Context(), req)
	if err != nil {
		// 超大数据量不是错误，而是需要用户确认；用 409 让前端弹出确认框后重试。
		var large *app.LargeImportError
		if errors.As(err, &large) {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":  large.Error(),
				"code":   "confirm_large",
				"parsed": large.Parsed,
				"bytes":  large.Bytes,
			})
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}
