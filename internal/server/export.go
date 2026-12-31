package server

import (
	"encoding/json"
	"net/http"
	"runtime"
	"strconv"

	"github.com/chenz/chat-analyze/internal/app"
	"github.com/chenz/chat-analyze/internal/platform"
)

func (s *Server) handleExportEnv(w http.ResponseWriter, r *http.Request) {
	st, _ := s.svc.LastSync()
	writeJSON(w, http.StatusOK, app.ExportEnv{
		Admin:    platform.IsAdmin(),
		DataRoot: s.svc.Info().DataRoot,
		FFmpegOK: s.svc.Info().FFmpegOK,
		Platform: runtime.GOOS,
		Archives: st.Archives,
	})
}

func (s *Server) handleExportAccounts(w http.ResponseWriter, r *http.Request) {
	accounts, err := s.svc.ExportAccounts(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": nonNil(accounts), "count": len(accounts)})
}

// handleExportSessions 返回某个账号的会话清单，供「按会话导出」勾选。
func (s *Server) handleExportSessions(w http.ResponseWriter, r *http.Request) {
	account := r.URL.Query().Get("account")
	if account == "" {
		writeError(w, http.StatusBadRequest, "缺少 account 参数（形如 wechat:wxid_xxx）")
		return
	}
	list, err := s.svc.ExportSessions(r.Context(), account)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleExportStart(w http.ResponseWriter, r *http.Request) {
	var req app.ExportRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	if err := s.svc.StartExport(req, r.URL.Query().Get("expected")); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.svc.ExportSnapshot())
}

func (s *Server) handleExportEvents(w http.ResponseWriter, r *http.Request) {
	since := 0
	if v := r.URL.Query().Get("since"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			since = n
		}
	}
	events, snap := s.svc.ExportEvents(since, r.URL.Query().Get("jobId"))
	// 档位随快照单独返回，避免每次轮询重复传输整份会话清单。
	if snap.JobID == r.URL.Query().Get("jobId") {
		snap.Request = nil
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"events": nonNil(events), "snapshot": snap})
}

func (s *Server) handleExportSpeed(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	version, err := strconv.Atoi(q.Get("speedRevision"))
	if err != nil || version < 0 {
		writeError(w, http.StatusBadRequest, "缺少有效的档位版本")
		return
	}
	if err := s.svc.SetExportSpeed(q.Get("jobId"), version, q.Get("speed")); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleExportPause(w http.ResponseWriter, r *http.Request) {
	if err := s.svc.PauseExport(r.URL.Query().Get("jobId")); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.svc.ExportSnapshot())
}
func (s *Server) handleExportResume(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	revision, err := strconv.Atoi(q.Get("revision"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "缺少断点版本")
		return
	}
	if err := s.svc.ResumeExport(q.Get("jobId"), revision); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.svc.ExportSnapshot())
}

func (s *Server) handleExportCancel(w http.ResponseWriter, r *http.Request) {
	if !s.svc.CancelExport(r.URL.Query().Get("jobId")) {
		writeError(w, http.StatusConflict, "任务已变化或断点被占用，未取消")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleExportElevate 以管理员身份重启自己。
//
// 微信 4.x 需要读进程内存取密钥，普通权限下会失败。
// 提权成功后当前进程立即退出，避免两个实例抢端口。
func (s *Server) handleExportElevate(w http.ResponseWriter, r *http.Request) {
	if platform.IsAdmin() {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "already": true})
		return
	}
	args := []string{"up", "-data", s.svc.Info().DataRoot}
	if err := platform.RelaunchAsAdmin(args); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
