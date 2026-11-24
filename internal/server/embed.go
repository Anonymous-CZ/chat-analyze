package server

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// webFS 是前端构建产物，由 web/ 的 vite build 直接输出到这里。
//
//go:embed all:webdist
var webFS embed.FS

// handleSPA 提供静态资源并做 history fallback（前端用真实路由，刷新不 404）。
func (s *Server) handleSPA(w http.ResponseWriter, r *http.Request) {
	sub, err := fs.Sub(webFS, "webdist")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "前端资源缺失")
		return
	}

	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name == "" || name == "." {
		name = "index.html"
	}
	file, err := sub.Open(name)
	if err != nil {
		// 非静态资源路径一律交给 SPA 路由处理。
		index, ierr := sub.Open("index.html")
		if ierr != nil {
			writeError(w, http.StatusNotFound, "前端尚未构建：请在 web/ 下执行 npm run build")
			return
		}
		defer index.Close()
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(mustReadAll(index))
		return
	}
	defer file.Close()

	if strings.HasSuffix(name, ".js") {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	} else if strings.HasSuffix(name, ".css") {
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	} else if strings.HasSuffix(name, ".svg") {
		w.Header().Set("Content-Type", "image/svg+xml")
	}
	if strings.HasPrefix(name, "assets/") {
		// 构建产物带内容哈希，可长期缓存。
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	_, _ = w.Write(mustReadAll(file))
}

func mustReadAll(f fs.File) []byte {
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	buf := make([]byte, st.Size())
	if _, err := f.Read(buf); err != nil && err.Error() != "EOF" {
		return nil
	}
	return buf
}
