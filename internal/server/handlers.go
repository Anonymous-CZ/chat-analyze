package server

import (
	"bytes"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/index"
)

func filterOf(r *http.Request) index.Filter {
	q := r.URL.Query()
	return index.Filter{Source: q.Get("source"), Account: q.Get("account")}
}

// nonNil 把 nil 切片换成空切片再编码。
//
// 空数据目录下索引查询会返回 nil 切片，encoding/json 把它编成 null，
// 而前端类型把这些字段声明为数组，`data.accounts.length` 会直接抛错白屏。
// 「列表接口永远返回 []」是服务端契约，不指望每个页面都写一遍 `?? []`。
func nonNil[T any](v []T) []T {
	if v == nil {
		return []T{}
	}
	return v
}

// handleMeta 下发前端需要的全部静态元数据。
//
// 消息类型的中文名只在这里出现一次，前端不再维护第二份映射表。
func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"info":    s.svc.Info(),
		"kinds":   nonNil(s.svc.Kinds()),
		"sources": nonNil(s.svc.Sources()),
		"schema":  archive.SchemaVersion,
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	st, at := s.svc.LastSync()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"info":     s.svc.Info(),
		"lastSync": st,
		"syncedAt": at,
	})
}

func (s *Server) handleAccounts(w http.ResponseWriter, r *http.Request) {
	accounts, err := s.svc.Index().Accounts()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": nonNil(accounts)})
}

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 300)
	list := s.svc.Index().Sessions
	if r.URL.Query().Get("purpose") == "import" {
		list = s.svc.Index().ImportSessions
	}
	sessions, err := list(filterOf(r), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": nonNil(sessions), "count": len(sessions)})
}

func (s *Server) handleMessages(w http.ResponseWriter, r *http.Request) {
	sessionID := r.URL.Query().Get("session")
	if sessionID == "" {
		writeError(w, http.StatusBadRequest, "缺少 session 参数")
		return
	}
	if r.URL.Query().Has("aroundId") {
		f, id := filterOf(r), r.URL.Query().Get("aroundId")
		if f.Source == "" || f.Source == "mix" || f.Account == "" || id == "" {
			writeError(w, http.StatusBadRequest, "定位消息需要具体平台、账号、会话和消息 ID")
			return
		}
		msgs, session, err := s.svc.Index().MessagesAround(f, sessionID, id)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			writeError(w, http.StatusNotFound, "找不到目标消息，可能已删除，请重新检索")
		case err != nil:
			writeError(w, http.StatusInternalServerError, err.Error())
		default:
			writeJSON(w, http.StatusOK, map[string]any{"messages": nonNil(msgs), "count": len(msgs), "session": session})
		}
		return
	}
	before := queryInt64(r, "before", 0)
	limit := queryInt(r, "limit", 200)

	msgs, err := s.svc.Index().Messages(filterOf(r), sessionID, before, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": nonNil(msgs), "count": len(msgs)})
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	o := index.SearchOptions{
		Filter: filterOf(r), Query: strings.TrimSpace(q.Get("q")), SessionID: q.Get("session"),
		Order: q.Get("order"), Kind: q.Get("kind"), Cursor: q.Get("cursor"), Limit: queryInt(r, "limit", 100),
	}
	if q.Get("members") == "1" {
		users, err := s.svc.Index().SearchMembers(r.Context(), o.Filter, o.SessionID)
		if err != nil {
			writeError(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, users)
		return
	}
	if q.Has("senderSource") {
		o.Member = &index.MemberIdentity{Source: q.Get("senderSource"), Account: q.Get("senderAccount"), Sender: q.Get("sender"), Self: q.Get("self") == "1"}
	}
	for key, dest := range map[string]*int64{"from": &o.From, "to": &o.To} {
		if q.Has(key) {
			*dest = queryInt64(r, key, -1)
			if *dest < 0 {
				writeError(w, http.StatusBadRequest, "检索日期必须是非负毫秒时间戳")
				return
			}
		}
	}
	hits, next, err := s.svc.Index().SearchPage(r.Context(), o)
	if errors.Is(err, index.ErrSearchCursor) || errors.Is(err, index.ErrInvalidInsights) {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	total := 0
	if len(hits) > 0 {
		total = hits[0].Total
	}
	writeJSON(w, http.StatusOK, map[string]any{"total": total, "hits": nonNil(hits), "count": len(hits), "nextCursor": next})
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	ov, err := s.svc.Index().Overview(filterOf(r))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ov)
}

func (s *Server) handleSync(w http.ResponseWriter, r *http.Request) {
	rebuild := r.URL.Query().Get("rebuild") == "1"
	var (
		st  index.Stats
		err error
	)
	if rebuild {
		st, err = s.svc.Rebuild(r.Context())
	} else {
		st, err = s.svc.Sync(r.Context())
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// handleMedia 提供归档内的媒体文件，支持 Range（视频可拖动）。
func (s *Server) handleMedia(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/media/")
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) < 3 {
		writeError(w, http.StatusBadRequest, "路径格式应为 /media/<source>/<account>/<相对路径>")
		return
	}
	src, account, rel := parts[0], parts[1], parts[2]

	full, err := s.svc.ResolveMedia(src, account, rel)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	// 归档根下的相对路径必须合法，防止 ../ 穿越到用户磁盘任意位置。
	dir := s.svc.ArchiveDir(src, account)
	if _, err := archive.Resolve(dir, rel); err != nil {
		writeError(w, http.StatusForbidden, "非法的媒体路径")
		return
	}
	st, err := os.Stat(full)
	if err != nil || st.IsDir() {
		writeError(w, http.StatusNotFound, "文件不存在")
		return
	}

	// 旧归档里可能存在修复前导出的微信 wxgf 明文，浏览器无法直接显示。
	// 按需转成 JPEG 并缓存，不必等待用户重新导出整个账号。
	if strings.EqualFold(filepath.Ext(full), ".wxgf") {
		if jpg, cerr := s.svc.Media().WxgfJPEG(full); cerr == nil || len(jpg) > 0 {
			name := strings.TrimSuffix(filepath.Base(full), filepath.Ext(full)) + ".jpg"
			w.Header().Set("Content-Type", "image/jpeg")
			w.Header().Set("Cache-Control", "private, max-age=86400")
			http.ServeContent(w, r, name, st.ModTime(), bytes.NewReader(jpg))
			return
		}
	}

	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeFile(w, r, full)
}

func queryInt(r *http.Request, key string, def int) int {
	v := r.URL.Query().Get(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return def
	}
	return n
}

func queryInt64(r *http.Request, key string, def int64) int64 {
	v := r.URL.Query().Get(key)
	if v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return def
	}
	return n
}
