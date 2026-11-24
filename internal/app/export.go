package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/chenz/chat-analyze/internal/model"
	"github.com/chenz/chat-analyze/internal/source"
)

// ExportAccount 是界面上可勾选的一个导出目标。
type ExportAccount struct {
	Source      string `json:"source"`
	ID          string `json:"id"`
	DisplayName string `json:"displayName,omitempty"`
	Version     string `json:"version,omitempty"`
	Available   bool   `json:"available"`
	Note        string `json:"note,omitempty"`
	// Exported 表示该账号已存在归档，界面据此提示「增量/全量」。
	Exported bool `json:"exported"`
}

// ExportRequest 是一次导出请求。
type ExportRequest struct {
	Accounts []string `json:"accounts"` // 形如 "wechat:wxid_xxx"
	// Dest 为空时用数据根目录。
	Dest string `json:"dest"`
	Full bool   `json:"full"`
	// WithMedia 默认 true；关掉可以只导文本，速度最快。
	WithMedia *bool `json:"withMedia"`
}

// ExportEvent 是进度流中的一条事件。
//
// 用自增 ID + 轮询而不是 SSE：导出可能持续十几分钟，轮询对
// 后台标签页、断线重连、多窗口同时打开都更稳。
type ExportEvent struct {
	ID       int            `json:"id"`
	At       time.Time      `json:"at"`
	Kind     string         `json:"kind"` // log / phase / error / done
	Account  string         `json:"account,omitempty"`
	Text     string         `json:"text,omitempty"`
	Progress model.Progress `json:"progress"`
}

// ExportSnapshot 是任务整体状态。
type ExportSnapshot struct {
	Running  bool      `json:"running"`
	Dest     string    `json:"dest"`
	Total    int       `json:"total"`
	Done     int       `json:"done"`
	Failed   int       `json:"failed"`
	Current  string    `json:"current,omitempty"`
	Phase    string    `json:"phase,omitempty"`
	Message  string    `json:"message,omitempty"`
	StartedAt time.Time `json:"startedAt,omitempty"`
	EndedAt  time.Time `json:"endedAt,omitempty"`
	NextID   int       `json:"nextId"`
}

const maxExportEvents = 400

type exportJob struct {
	mu      sync.Mutex
	running bool
	cancel  context.CancelFunc
	events  []ExportEvent
	nextID  int
	snap    ExportSnapshot
}

// ExportEnv 是导出页需要的环境信息。
type ExportEnv struct {
	Admin     bool   `json:"admin"`
	DataRoot  string `json:"dataRoot"`
	FFmpegOK  bool   `json:"ffmpegOk"`
	Platform  string `json:"platform"`
	Archives  int    `json:"archives"`
}

var errBusy = errors.New("已有导出任务在进行，请等它结束或先取消")

// ExportAccounts 探测本机可导出的账号，并标注哪些已经有归档。
func (s *Service) ExportAccounts(ctx context.Context) ([]ExportAccount, error) {
	var out []ExportAccount
	for _, src := range source.All() {
		accounts, err := src.Discover(ctx, source.DiscoverOptions{IncludeUnavailable: true})
		if err != nil {
			continue
		}
		for _, a := range accounts {
			item := ExportAccount{
				Source: src.ID(), ID: a.ID, DisplayName: a.DisplayName,
				Version: a.Version, Available: a.Available, Note: a.Note,
			}
			if _, err := os.Stat(filepath.Join(s.cfg.DataRoot, src.ID(), a.ID, "manifest.json")); err == nil {
				item.Exported = true
			}
			out = append(out, item)
		}
	}
	return out, nil
}

// StartExport 启动一个后台导出任务。
func (s *Service) StartExport(req ExportRequest) error {
	if len(req.Accounts) == 0 {
		return errors.New("没有选择任何账号")
	}

	s.job.mu.Lock()
	if s.job.running {
		s.job.mu.Unlock()
		return errBusy
	}
	dest := req.Dest
	if dest == "" {
		dest = s.cfg.DataRoot
	}
	if err := os.MkdirAll(dest, 0o755); err != nil {
		s.job.mu.Unlock()
		return fmt.Errorf("无法创建导出目录 %s: %w", dest, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	s.job.running = true
	s.job.cancel = cancel
	s.job.events = nil
	s.job.nextID = 0
	s.job.snap = ExportSnapshot{
		Running: true, Dest: dest, Total: len(req.Accounts), StartedAt: time.Now(),
	}
	s.job.mu.Unlock()

	go s.runExport(ctx, req, dest)
	return nil
}

// CancelExport 取消当前任务（已写入的文件保留）。
func (s *Service) CancelExport() {
	s.job.mu.Lock()
	cancel := s.job.cancel
	s.job.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// ExportSnapshot 返回当前状态。
func (s *Service) ExportSnapshot() ExportSnapshot {
	s.job.mu.Lock()
	defer s.job.mu.Unlock()
	snap := s.job.snap
	snap.NextID = s.job.nextID
	return snap
}

// ExportEvents 返回 ID 大于 since 的事件。
func (s *Service) ExportEvents(since int) ([]ExportEvent, ExportSnapshot) {
	s.job.mu.Lock()
	defer s.job.mu.Unlock()
	out := make([]ExportEvent, 0, len(s.job.events))
	for _, e := range s.job.events {
		if e.ID > since {
			out = append(out, e)
		}
	}
	snap := s.job.snap
	snap.NextID = s.job.nextID
	return out, snap
}

func (s *Service) emit(kind, account, text string, p model.Progress) {
	s.job.mu.Lock()
	defer s.job.mu.Unlock()
	s.job.nextID++
	ev := ExportEvent{
		ID: s.job.nextID, At: time.Now(), Kind: kind,
		Account: account, Text: text, Progress: p,
	}
	s.job.events = append(s.job.events, ev)
	if len(s.job.events) > maxExportEvents {
		s.job.events = s.job.events[len(s.job.events)-maxExportEvents:]
	}
}

func (s *Service) runExport(ctx context.Context, req ExportRequest, dest string) {
	defer func() {
		s.job.mu.Lock()
		s.job.running = false
		s.job.cancel = nil
		s.job.snap.Running = false
		s.job.snap.EndedAt = time.Now()
		s.job.snap.Phase = "done"
		snap := s.job.snap
		s.job.mu.Unlock()

		s.emit("done", "", fmt.Sprintf("导出结束：成功 %d / 失败 %d", snap.Done, snap.Failed), model.Progress{Phase: "done"})

		// 导出完成后自动增量同步索引，用户无需再点「重新扫描」。
		if _, err := s.Sync(context.Background()); err != nil {
			s.emit("error", "", "索引同步失败："+err.Error(), model.Progress{Phase: "index"})
		} else {
			s.emit("log", "", "索引已更新", model.Progress{Phase: "index"})
		}
	}()

	withMedia := true
	if req.WithMedia != nil {
		withMedia = *req.WithMedia
	}

	// 重新探测一次：ExportRequest 只带 ID，进程句柄不能跨请求复用。
	live := map[string]model.Account{}
	for _, src := range source.All() {
		accounts, err := src.Discover(ctx, source.DiscoverOptions{IncludeUnavailable: true})
		if err != nil {
			continue
		}
		for _, a := range accounts {
			live[src.ID()+":"+a.ID] = a
		}
	}

	for _, key := range req.Accounts {
		if ctx.Err() != nil {
			s.emit("log", key, "已取消", model.Progress{Phase: "cancel"})
			return
		}

		srcID, _, ok := splitKey(key)
		if !ok {
			s.countFailed(key, "账号标识不合法")
			continue
		}
		src, foundSrc := source.Get(srcID)
		if !foundSrc {
			s.countFailed(key, "未知来源："+srcID)
			continue
		}
		acc, found := live[key]
		if !found {
			s.countFailed(key, "账号已不可用，请确认聊天软件仍在运行")
			continue
		}
		if !acc.Available {
			s.countFailed(key, acc.Note)
			continue
		}

		s.job.mu.Lock()
		s.job.snap.Current = key
		s.job.mu.Unlock()
		s.emit("phase", key, fmt.Sprintf("开始导出 %s", acc.DisplayName), model.Progress{Phase: "start"})

		manifest, err := src.Export(ctx, acc, dest, model.ExportOptions{
			Full: req.Full, WithMedia: withMedia, FFmpegPath: s.cfg.FFmpegPath,
		}, func(p model.Progress) {
			kind := "phase"
			if p.Err != "" {
				kind = "error"
			}
			s.job.mu.Lock()
			s.job.snap.Phase = p.Phase
			s.job.snap.Message = p.Message
			s.job.mu.Unlock()
			s.emit(kind, key, p.Err, p)
		})

		if err != nil {
			s.countFailed(key, err.Error())
			continue
		}

		s.job.mu.Lock()
		s.job.snap.Done++
		s.job.mu.Unlock()
		s.emit("log", key, fmt.Sprintf("完成：%d 个会话 / %d 条消息 / %d 个附件",
			manifest.Sessions, manifest.Messages, manifest.Attachments),
			model.Progress{Phase: "done"})
	}
}

func (s *Service) countFailed(key, msg string) {
	s.job.mu.Lock()
	s.job.snap.Failed++
	s.job.mu.Unlock()
	if msg == "" {
		msg = "导出失败"
	}
	s.emit("error", key, msg, model.Progress{Phase: "error", Err: msg})
}

func splitKey(key string) (string, string, bool) {
	for i := 0; i < len(key); i++ {
		if key[i] == ':' {
			if i == 0 || i == len(key)-1 {
				return "", "", false
			}
			return key[:i], key[i+1:], true
		}
	}
	return "", "", false
}
