package server

import (
	"encoding/json"
	"net/http"
	"strings"
)

// handleStickers 是 /api/stickers/* 的统一入口。
//
// 与 Go 1.21 的 ServeMux 限制一致：路径参数手工解析。
func (s *Server) handleStickers(w http.ResponseWriter, r *http.Request) {
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/stickers"), "/")
	if rest == "" {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "方法不允许")
			return
		}
		s.listStickers(w, r)
		return
	}

	parts := strings.Split(rest, "/")
	switch {
	case len(parts) == 1 && parts[0] == "sync" && r.Method == http.MethodPost:
		if err := s.svc.StartStickerSync(); err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, s.svc.StickerJob())

	case len(parts) == 1 && parts[0] == "classify" && r.Method == http.MethodPost:
		var in struct {
			ModelID string `json:"modelId"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in)
		if err := s.svc.StartStickerClassify(in.ModelID); err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, s.svc.StickerJob())

	case len(parts) == 1 && parts[0] == "job" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, s.svc.StickerJob())

	case len(parts) == 1 && parts[0] == "clear" && r.Method == http.MethodPost:
		// 换数据源或想重来一次时使用：清空库与图片缓存，不影响聊天归档。
		if err := s.svc.Stickers().Clear(); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})

	case len(parts) == 1 && parts[0] == "bulk" && r.Method == http.MethodPost:
		var in struct {
			Keys   []string `json:"keys"`
			Action string   `json:"action"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "请求体不是合法 JSON")
			return
		}
		n, err := s.svc.Stickers().Bulk(in.Keys, in.Action)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "count": n})

	case len(parts) == 2 && parts[1] == "image" && r.Method == http.MethodGet:
		s.stickerImage(w, r, parts[0])

	case len(parts) == 1 && r.Method == http.MethodPut:
		var in struct {
			Label  string   `json:"label"`
			Tags   []string `json:"tags"`
			Status string   `json:"status"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "请求体不是合法 JSON")
			return
		}
		if err := s.svc.Stickers().Update(parts[0], in.Label, in.Tags, in.Status); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})

	default:
		writeError(w, http.StatusNotFound, "未知的表情接口")
	}
}

func (s *Server) listStickers(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	limit := queryInt(r, "limit", 500)
	items, stats, err := s.svc.Stickers().List(status, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "stats": stats, "job": s.svc.StickerJob()})
}

func (s *Server) stickerImage(w http.ResponseWriter, r *http.Request, key string) {
	f, ext, _, err := s.svc.Stickers().OpenImage(key)
	if err != nil {
		writeError(w, http.StatusNotFound, "表情图片不存在")
		return
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取表情文件失败")
		return
	}

	w.Header().Set("Content-Type", contentTypeOf(ext))
	w.Header().Set("Cache-Control", "private, max-age=604800")
	http.ServeContent(w, r, key+ext, st.ModTime(), f)
}

func contentTypeOf(ext string) string {
	switch strings.ToLower(ext) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".bmp":
		return "image/bmp"
	default:
		return "image/png"
	}
}
