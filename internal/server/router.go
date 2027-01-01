// Package server 提供本地 HTTP/SSE 服务与静态资源。
//
// 安全边界：只监听 127.0.0.1，CORS 只放行 localhost/127.0.0.1，
// /media 路径先校验再打开文件。这是本项目接触用户磁盘的唯一入口。
package server

import (
	"encoding/json"
	"log"
	"net/http"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/chenz/chat-analyze/internal/app"
)

// Server 组装路由。
type Server struct {
	personaMu      sync.Mutex
	personaTickets map[string]chatTicket
	personaBusy    map[string]bool
	svc            *app.Service
	mux            *http.ServeMux
	log            *log.Logger
}

// New 构造 HTTP 服务。
func New(svc *app.Service, logger *log.Logger) *Server {
	if logger == nil {
		logger = log.Default()
	}
	s := &Server{svc: svc, mux: http.NewServeMux(), log: logger}
	s.routes()
	return s
}

// Handler 返回带中间件的处理器。
func (s *Server) Handler() http.Handler {
	return s.withMiddleware(s.mux)
}

func (s *Server) routes() {
	// 目标 Go 版本是 1.21，标准库 ServeMux 还不支持 "GET /x/{id}" 语法，
	// 因此这里只注册路径，方法校验放在 methods 包装里，路径参数由 handler 自行解析。
	route := func(path string, h http.HandlerFunc, allowed ...string) {
		s.mux.HandleFunc(path, methods(h, allowed...))
	}

	route("/api/meta", s.handleMeta, http.MethodGet)
	route("/api/personas", s.handlePersonas, http.MethodGet, http.MethodPost)
	route("/api/personas/chat", s.handlePersonaChat, http.MethodPost)
	route("/api/personas/tea", s.handleTea, http.MethodPost)
	route("/api/health", s.handleHealth, http.MethodGet)
	route("/api/accounts", s.handleAccounts, http.MethodGet)
	route("/api/group-filter", s.handleGroupFilter, http.MethodGet, http.MethodPost)
	route("/api/sessions", s.handleSessions, http.MethodGet)
	route("/api/messages", s.handleMessages, http.MethodGet)
	route("/api/search/assist", s.handleSearchAssist, http.MethodPost)
	route("/api/search", s.handleSearch, http.MethodGet)
	route("/api/overview", s.handleOverview, http.MethodGet)
	route("/api/insights", s.handleInsights, http.MethodGet)
	route("/api/insights/day", s.handleInsights, http.MethodGet)
	route("/api/insights/footprint", s.handleInsights, http.MethodGet)
	route("/api/insights/footprint/changes", s.handleInsights, http.MethodGet)
	route("/api/insights/footprint/time", s.handleInsights, http.MethodGet)
	route("/api/insights/relationship", s.handleInsights, http.MethodGet)
	route("/api/insights/journey", s.handleInsights, http.MethodGet)
	route("/api/insights/types", s.handleInsights, http.MethodGet)
	route("/api/insights/time", s.handleInsights, http.MethodGet)
	route("/api/insights/topics", s.handleInsights, http.MethodGet)
	route("/api/insights/topics/messages", s.handleInsights, http.MethodGet)
	route("/api/sync", s.handleSync, http.MethodPost)
	route("/api/import", s.handleImport, http.MethodPost)

	// 表情库：GET /api/stickers 用精确路径，其余子资源走前缀。
	s.mux.HandleFunc("/api/stickers", methods(s.handleStickers, http.MethodGet))
	s.mux.HandleFunc("/api/stickers/", s.handleStickers)

	route("/api/export/env", s.handleExportEnv, http.MethodGet)
	route("/api/export/accounts", s.handleExportAccounts, http.MethodGet)
	route("/api/export/sessions", s.handleExportSessions, http.MethodGet)
	route("/api/export/start", s.handleExportStart, http.MethodPost)
	route("/api/export/events", s.handleExportEvents, http.MethodGet)
	route("/api/export/speed", s.handleExportSpeed, http.MethodPost)
	route("/api/export/pause", s.handleExportPause, http.MethodPost)
	route("/api/export/resume", s.handleExportResume, http.MethodPost)
	route("/api/export/cancel", s.handleExportCancel, http.MethodPost)
	route("/api/export/elevate", s.handleExportElevate, http.MethodPost)

	// 补转码：只写本机缓存，不改归档。
	route("/api/transcode/env", s.handleTranscodeEnv, http.MethodGet)
	route("/api/transcode/cache", s.handleTranscodeCache, http.MethodPost)
	route("/api/transcode/image", s.handleImageTranscode, http.MethodPost)
	route("/api/transcode/start", s.handleTranscodeStart, http.MethodPost)
	route("/api/transcode/events", s.handleTranscodeEvents, http.MethodGet)
	route("/api/transcode/cancel", s.handleTranscodeCancel, http.MethodPost)

	route("/api/ai/models", s.handleModels, http.MethodGet, http.MethodPost)
	route("/api/ai/models/", s.handleModelByPath, http.MethodPost, http.MethodPut, http.MethodDelete)
	route("/api/ai/discover", s.handleDiscoverModels, http.MethodPost)
	route("/api/ai/analyze", s.handleAnalyze, http.MethodPost)

	route("/media/", s.handleMedia, http.MethodGet)
	s.mux.HandleFunc("/", s.handleSPA)
}

// methods 校验 HTTP 方法，不匹配时返回 405 而不是落到 SPA。
func methods(h http.HandlerFunc, allowed ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		for _, m := range allowed {
			if r.Method == m {
				h(w, r)
				return
			}
		}
		w.Header().Set("Allow", strings.Join(allowed, ", "))
		writeError(w, http.StatusMethodNotAllowed, "方法不允许")
	}
}

func (s *Server) withMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		// 只放行本机来源：服务只监听回环，但浏览器仍会带 Origin。
		origin := r.Header.Get("Origin")
		if origin != "" && isLocalOrigin(origin) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET,POST,PUT,DELETE,OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")

		defer func() {
			if rec := recover(); rec != nil {
				// 必须带堆栈：只打印 panic 值等于让用户面对一个无法定位的「服务内部错误」。
				s.log.Printf("panic %s %s: %v\n%s", r.Method, r.URL.Path, rec, debug.Stack())
				writeError(w, http.StatusInternalServerError, "服务内部错误")
			}
			s.log.Printf("%s %s %d %s", r.Method, r.URL.Path, http.StatusOK, time.Since(start).Round(time.Millisecond))
		}()

		next.ServeHTTP(w, r)
	})
}

func isLocalOrigin(origin string) bool {
	o := strings.ToLower(origin)
	for _, allow := range []string{
		"http://localhost", "http://127.0.0.1", "http://[::1]",
	} {
		if strings.HasPrefix(o, allow) {
			// 允许带端口（如 http://localhost:5173），但拒绝 localhost.evil.com。
			rest := o[len(allow):]
			return rest == "" || strings.HasPrefix(rest, ":")
		}
	}
	return false
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}
