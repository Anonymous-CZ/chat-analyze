package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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
	// DownloadStickers 导出完成后立刻把表情图抓下来。
	//
	// 表情图的 CDN 地址带签名、会过期，隔几天再扫就只剩 401。
	// 所以「导出完马上抓」是唯一可靠的时机，默认开启。
	DownloadStickers bool `json:"downloadStickers"`
	// Sessions 非空时只导出这些会话（片段快照），一次只能选一个账号。
	Sessions []string `json:"sessions,omitempty"`
	// Speed 是媒体处理档位：safe（默认，1 路）/ balanced（2 路）/ max（最多 6 路）。
	Speed string `json:"speed,omitempty"`
	// DeferImages 为 true 时保留 wxgf 原图，查看时按需转码（最快）。
	DeferImages bool `json:"deferImages,omitempty"`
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
	Running bool   `json:"running"`
	Dest    string `json:"dest"`
	// Total/Done/Failed 是账号维度的计数。
	Total   int    `json:"total"`
	Done    int    `json:"done"`
	Failed  int    `json:"failed"`
	Current string `json:"current,omitempty"`
	// Step/Steps 是「当前账号」内部的会话进度（第几个会话 / 共几个）。
	// 只导出 1~2 个账号时，光看账号计数会长时间停在同一个百分比，
	// 前端用这两个值把进度条做细；阶段不是 parse 时保持 0。
	Step  int `json:"step,omitempty"`
	Steps int `json:"steps,omitempty"`
	// AccountProgress 是当前账号的完成度 0..1，按「密钥 / 解密 / 会话 / 提交」
	// 加权折算。不能直接拿 Step 当完成度：parse 事件是在会话开始时发出的
	// （Current 是 1-based），单会话导出会一上来就 100%。
	AccountProgress float64   `json:"accountProgress,omitempty"`
	Phase           string    `json:"phase,omitempty"`
	Message         string    `json:"message,omitempty"`
	StartedAt       time.Time `json:"startedAt,omitempty"`
	EndedAt         time.Time `json:"endedAt,omitempty"`
	NextID          int       `json:"nextId"`
	// Partial 表示本次是「按会话导出」产生的片段快照，不并入主索引。
	Partial bool `json:"partial,omitempty"`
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
	Admin    bool   `json:"admin"`
	DataRoot string `json:"dataRoot"`
	FFmpegOK bool   `json:"ffmpegOk"`
	Platform string `json:"platform"`
	Archives int    `json:"archives"`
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
	partial := len(req.Sessions) > 0
	if partial && len(req.Accounts) != 1 {
		return errors.New("按会话导出一次只能选择一个账号")
	}
	if partial {
		srcID, _, ok := splitKey(req.Accounts[0])
		if !ok {
			return errors.New("账号标识不合法")
		}
		// 会话过滤只有微信实现了；钉钉若静默忽略会比报错更糟（用户以为只导了片段）。
		if srcID != "wechat" {
			return errors.New("按会话导出目前只支持微信，钉钉请整账号导出")
		}
	}

	s.activityMu.Lock()
	defer s.activityMu.Unlock()

	s.tjob.mu.Lock()
	transcoding := s.tjob.running
	s.tjob.mu.Unlock()
	if transcoding {
		return errors.New("补转码任务进行中，请等它结束或先取消")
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
	// 导出到当前数据根 = 合并进主归档（只替换勾选的会话）；
	// 导出到别处没有可合并的旧归档，写成独立快照，避免误覆盖别人的归档。
	snapshot := partial && !SamePath(dest, s.cfg.DataRoot)
	if snapshot {
		dest = filepath.Join(dest, "partial-"+time.Now().Format("20060102-150405"))
	}

	ctx, cancel := context.WithCancel(context.Background())
	s.job.running = true
	s.job.cancel = cancel
	s.job.events = nil
	s.job.nextID = 0
	s.job.snap = ExportSnapshot{
		Running: true, Dest: dest, Total: len(req.Accounts), StartedAt: time.Now(),
		Partial: snapshot,
	}
	s.job.mu.Unlock()

	go s.runExport(ctx, req, dest, snapshot)
	return nil
}

// accountProgress 把单账号的导出阶段折算成 0..1 的完成度。
//
// 不能直接拿「第几个会话」当完成度：parse 事件在会话开始时发出（Current 是
// 1-based），单会话导出会一上来就 100%，然后提交阶段又掉回 0，进度条来回跳。
// 这里给各阶段固定权重：密钥 2% / 解密到 32% / 会话到 92% / 收尾 98%，
// 账号真正完成时由上层把 done 计入总分。
func accountProgress(p model.Progress, steps int) float64 {
	switch p.Phase {
	case "keys":
		return 0.02
	case "decrypt":
		if p.Total > 0 {
			return 0.03 + 0.29*float64(p.Current)/float64(p.Total)
		}
		return 0.20
	case "parse":
		if p.Total > 0 {
			done := p.Current - 1
			if done < 0 {
				done = 0
			}
			return 0.32 + 0.60*float64(done)/float64(p.Total)
		}
		return 0.32
	case "media":
		// 附件事件只带累计数量、没有总数。单会话导出时没有「第几个会话」
		// 可以推进，就用附件数做一条渐近曲线给点反馈（最多到 87%）。
		if steps == 1 && p.Current > 0 {
			return 0.32 + 0.55*(1-1/(1+float64(p.Current)/300))
		}
		return 0.32
	case "done":
		return 0.98
	}
	return 0
}

// SpeedWorkers 把界面档位映射成媒体并发数。
//
// 上限低于界面上的「极速」预期：ffmpeg 进程本身还有 min(NumCPU,4) 的
// 全局信号量，再多也只是排队，反而增加内存与磁盘抖动。
func SpeedWorkers(speed string) int {
	switch speed {
	case "balanced":
		return 2
	case "max":
		n := runtime.NumCPU()
		if n > 6 {
			n = 6
		}
		if n < 1 {
			n = 1
		}
		return n
	default:
		return 1
	}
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

func (s *Service) runExport(ctx context.Context, req ExportRequest, dest string, snapshot bool) {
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

		if snapshot {
			// 导出到别的目录时没有可合并的旧归档，产物是独立快照，不能并入索引。
			s.emit("log", "", "片段快照："+dest, model.Progress{Phase: "partial"})
			s.emit("log", "", "主归档与索引未改动；用 chat-analyze.exe up -data "+dest+" 打开这份快照",
				model.Progress{Phase: "partial"})
			return
		}

		// 导出完成后自动增量同步索引，用户无需再点「重新扫描」。
		if _, err := s.Sync(context.Background()); err != nil {
			s.emit("error", "", "索引同步失败："+err.Error(), model.Progress{Phase: "index"})
			return
		}
		s.emit("log", "", "索引已更新", model.Progress{Phase: "index"})

		// 表情图必须在导出后立刻抓：CDN 地址带签名，隔几天就失效。
		if req.DownloadStickers {
			s.fetchStickersAfterExport(dest)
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
		// 换账号时清空上一个账号的会话进度，否则进度条会从 100% 往回掉。
		s.job.snap.Step, s.job.snap.Steps = 0, 0
		s.job.snap.AccountProgress = 0
		s.job.snap.Phase = "start"
		s.job.snap.Message = fmt.Sprintf("开始导出 %s", acc.DisplayName)
		s.job.mu.Unlock()
		s.emit("phase", key, fmt.Sprintf("开始导出 %s", acc.DisplayName), model.Progress{Phase: "start"})

		manifest, err := src.Export(ctx, acc, dest, model.ExportOptions{
			Full:         req.Full,
			WithMedia:    withMedia,
			FFmpegPath:   s.cfg.FFmpegPath,
			MediaWorkers: SpeedWorkers(req.Speed),
			DeferImages:  req.DeferImages,
			Sessions:     req.Sessions,
		}, func(p model.Progress) {
			kind := "phase"
			if p.Err != "" {
				kind = "error"
			}
			s.job.mu.Lock()
			s.job.snap.Phase = p.Phase
			s.job.snap.Message = p.Message
			// 会话级进度只在解析阶段有意义：解密阶段的 current/total 是库文件数，
			// 换算成账号完成度会给出错误的比例。
			if p.Phase == "parse" && p.Total > 0 {
				s.job.snap.Step = p.Current
				s.job.snap.Steps = p.Total
			}
			if frac := accountProgress(p, s.job.snap.Steps); frac > s.job.snap.AccountProgress {
				s.job.snap.AccountProgress = frac
			}
			s.job.mu.Unlock()
			s.emit(kind, key, p.Err, p)
		})

		if err != nil {
			s.countFailed(key, err.Error())
			continue
		}

		s.job.mu.Lock()
		s.job.snap.Done++
		// 账号已完成，账号内进度归零，避免前端把它重复加到整体百分比里。
		s.job.snap.Step, s.job.snap.Steps = 0, 0
		s.job.snap.AccountProgress = 0
		s.job.mu.Unlock()
		msg := fmt.Sprintf("完成：%d 个会话 / %d 条消息 / %d 个附件",
			manifest.Sessions, manifest.Messages, manifest.Attachments)
		if len(req.Sessions) > 0 && !snapshot {
			msg = fmt.Sprintf("合并完成：本次更新 %d 个会话，其它会话保持不变；归档共 %d 个会话 / %d 条消息 / %d 个附件",
				len(req.Sessions), manifest.Sessions, manifest.Messages, manifest.Attachments)
		}
		if v := manifest.Extra["wechat:mediaDeferred"]; v != "" {
			msg += fmt.Sprintf("；%s 张图未转码（查看时按需转码）", v)
		}
		if v := manifest.Extra["wechat:mediaFailed"]; v != "" {
			msg += fmt.Sprintf("；%s 个附件未还原", v)
		}
		s.emit("log", key, msg, model.Progress{Phase: "done"})
	}
}

func (s *Service) countFailed(key, msg string) {
	s.job.mu.Lock()
	s.job.snap.Failed++
	s.job.snap.Step, s.job.snap.Steps = 0, 0
	s.job.snap.AccountProgress = 0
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

// SamePath 比较两个目录是否指向同一位置。
//
// 必须转绝对路径再比：接口可能传 ".\dist\data" 这样的相对路径，
// 而数据根是启动时算好的绝对路径，直接字符串比较会误判成「不同目录」。
func SamePath(a, b string) bool {
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	// Windows 路径大小写不敏感。
	return strings.EqualFold(filepath.Clean(absA), filepath.Clean(absB))
}

// fetchStickersAfterExport 在导出结束后立刻把表情抓下来。
//
// 前提：导出目录就是当前数据根。若用户导到别处，索引里没有那批消息，
// 扫描只会得到 0 —— 与其让人误解为「没表情」，不如明确说明。
func (s *Service) fetchStickersAfterExport(dest string) {
	if !SamePath(dest, s.cfg.DataRoot) {
		s.emit("log", "", "导出目录不是当前数据根，已跳过表情下载（用 -data 指向该目录后再扫描）",
			model.Progress{Phase: "stickers"})
		return
	}

	s.emit("phase", "", "正在下载表情包…（地址有时效，越早越好）", model.Progress{Phase: "stickers"})
	res, err := s.stickers.Sync(s.idx, dest)
	if err != nil {
		s.emit("error", "", "表情下载失败："+err.Error(), model.Progress{Phase: "stickers", Err: err.Error()})
		return
	}

	switch {
	case res.Scanned == 0:
		s.emit("log", "", "没有发现表情消息", model.Progress{Phase: "stickers"})
	case res.Added == 0 && res.Fetched == 0:
		s.emit("log", "", fmt.Sprintf("表情已是最新（%d 张在库中）", res.Updated),
			model.Progress{Phase: "stickers"})
	default:
		msg := fmt.Sprintf("表情：新增 %d 张", res.Added)
		if res.Fetched > 0 {
			msg += fmt.Sprintf("，其中 %d 张按地址下载", res.Fetched)
		}
		if res.Failed > 0 {
			msg += fmt.Sprintf("，%d 张地址已过期", res.Failed)
		}
		s.emit("log", "", msg, model.Progress{Phase: "stickers"})
	}
}
