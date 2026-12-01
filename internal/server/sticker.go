package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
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
			Status  string `json:"status"`
			MinHits int    `json:"minHits"`
			MaxHits int    `json:"maxHits"`
			// Keys 非空时只处理手动勾选的表情，忽略筛选条件。
			Keys   []string `json:"keys"`
			Source string   `json:"source"`
			// Model 是供应商模型清单里选的具体模型，覆盖配置里的默认值。
			Model string `json:"model"`
			// WithContext 为 true 时把表情出现处的聊天记录一并送给模型。
			WithContext bool `json:"withContext"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in)
		// 打标范围与页面筛选一致：只处理当前状态 / 引用次数 / 来源下的表情。
		if err := s.svc.StartStickerClassify(in.ModelID, in.Status, in.MinHits, in.MaxHits, in.Source, in.Model, in.Keys, in.WithContext); err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, s.svc.StickerJob())

	case len(parts) == 1 && parts[0] == "job" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, s.svc.StickerJob())

	case len(parts) == 2 && parts[0] == "job" && parts[1] == "dismiss" && r.Method == http.MethodPost:
		// 前端红条上的「关闭」：错误提示是服务端快照，不接口化清不掉。
		s.svc.DismissStickerJobError()
		writeJSON(w, http.StatusOK, s.svc.StickerJob())

	case len(parts) == 1 && parts[0] == "lookup" && r.Method == http.MethodGet:
		// 用消息里的 CDN 地址反查本地缓存：聊天流里只有地址的图片也能显示。
		s.stickerLookup(w, r)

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

	case len(parts) == 2 && parts[1] == "classify" && r.Method == http.MethodPost:
		// 单张打标：页面上悬浮到某个表情点「AI 打标」。同步返回结果，
		// 不占批量任务的进度条，也不和批量任务抢模型配额（有任务在跑时直接拒绝）。
		var in struct {
			ModelID     string `json:"modelId"`
			Model       string `json:"model"`
			WithContext bool   `json:"withContext"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in)
		item, err := s.svc.ClassifySticker(r.Context(), in.ModelID, in.Model, parts[0], in.WithContext)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item": item})

	case len(parts) == 2 && parts[1] == "image" && r.Method == http.MethodGet:
		s.stickerImage(w, r, parts[0])

	case len(parts) == 2 && parts[1] == "download" && r.Method == http.MethodGet:
		s.stickerDownload(w, r, parts[0])

	case len(parts) == 1 && parts[0] == "export" && r.Method == http.MethodPost:
		s.stickerExport(w, r)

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
	minHits := queryInt(r, "minHits", 0)
	maxHits := queryInt(r, "maxHits", 0)
	source := r.URL.Query().Get("source")
	limit := queryInt(r, "limit", 500)
	items, stats, err := s.svc.Stickers().List(status, minHits, maxHits, source, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nonNil(items), "stats": stats, "job": s.svc.StickerJob()})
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

// stickerLookup 按远端地址回查本地表情缓存，命中则直接返回图片。
func (s *Server) stickerLookup(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("url")
	it, ok := s.svc.Stickers().FindByRemoteURL(raw)
	if !ok {
		writeError(w, http.StatusNotFound, "本地没有缓存这张图")
		return
	}
	f, ext, _, err := s.svc.Stickers().OpenImage(it.Key)
	if err != nil {
		writeError(w, http.StatusNotFound, "缓存文件缺失")
		return
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取失败")
		return
	}
	w.Header().Set("Content-Type", contentTypeOf(ext))
	w.Header().Set("Cache-Control", "private, max-age=604800")
	http.ServeContent(w, r, it.Key+ext, st.ModTime(), f)
}

// stickerDownload 单张下载：带 Content-Disposition，浏览器直接存盘。
func (s *Server) stickerDownload(w http.ResponseWriter, r *http.Request, key string) {
	f, ext, _, err := s.svc.Stickers().OpenImage(key)
	if err != nil {
		writeError(w, http.StatusNotFound, "表情图片不存在")
		return
	}
	defer f.Close()

	name := key[:8]
	if it, ok := s.svc.Stickers().Get(key); ok {
		if it.Label != "" {
			name = it.Label
		} else if it.AILabel != "" {
			name = it.AILabel
		}
	}
	w.Header().Set("Content-Type", contentTypeOf(ext))
	w.Header().Set("Content-Disposition", contentDisposition(name+ext))
	// 没有 ModTime 时 ServeContent 会跳过 Range 支持，这里直接拷贝足够。
	if _, err := io.Copy(w, f); err != nil {
		return
	}
}

// stickerExport 批量导出 zip。keys 为空表示全部。
func (s *Server) stickerExport(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Keys []string `json:"keys"`
	}
	if r.ContentLength > 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "请求体不是合法 JSON")
			return
		}
	}

	// 先写临时文件再整体发送：zip 是流式的，中途失败时已经发出的头无法撤回。
	tmp, err := os.CreateTemp("", "stickers-*.zip")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "无法创建临时文件")
		return
	}
	defer func() {
		tmp.Close()
		os.Remove(tmp.Name())
	}()

	count, err := s.svc.Stickers().Export(tmp, in.Keys)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		writeError(w, http.StatusInternalServerError, "读取导出文件失败")
		return
	}
	st, err := tmp.Stat()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "读取导出文件失败")
		return
	}

	name := fmt.Sprintf("stickers-%s.zip", time.Now().Format("20060102-1504"))
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", contentDisposition(name))
	w.Header().Set("X-Sticker-Count", fmt.Sprint(count))
	http.ServeContent(w, r, name, st.ModTime(), tmp)
}

// contentDisposition 同时给出 ASCII 兜底名与 UTF-8 名：
// 只写 filename 时中文在部分浏览器里会变成乱码或直接丢弃。
func contentDisposition(name string) string {
	ascii := make([]rune, 0, len(name))
	for _, r := range name {
		if r < 128 && r != '"' && r != '\\' {
			ascii = append(ascii, r)
		} else {
			ascii = append(ascii, '_')
		}
	}
	fallback := strings.Trim(string(ascii), "_")
	if fallback == "" {
		fallback = "files.zip"
	}
	return fmt.Sprintf(`attachment; filename="%s"; filename*=UTF-8''%s`,
		fallback, url.PathEscape(name))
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
