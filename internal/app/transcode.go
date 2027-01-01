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

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/model"
	"github.com/chenz/chat-analyze/internal/source"
)

// TranscodeRequest 是一次「补转码」请求：只把归档里的 .wxgf 转成 JPEG 写进
// 本机缓存，绝不改写 messages.jsonl 或 manifest.json。
type TranscodeRequest struct {
	Source  string `json:"source"`
	Account string `json:"account"`
	// SessionID 为空表示整个账号。
	SessionID string `json:"sessionId,omitempty"`
}

// TranscodeEnv 是补转码面板需要的环境信息。
type TranscodeEnv struct {
	CacheDir string `json:"cacheDir"`
	// DefaultCacheDir 是数据根旁的默认位置，界面「恢复默认」用。
	DefaultCacheDir string `json:"defaultCacheDir"`
	FFmpegOK        bool   `json:"ffmpegOk"`
	Running         bool   `json:"running"`
}

// TranscodeEvent 是补转码进度流里的一条事件。
type TranscodeEvent struct {
	ID   int       `json:"id"`
	At   time.Time `json:"at"`
	Kind string    `json:"kind"` // log / phase / error / done
	Text string    `json:"text,omitempty"`
}

// TranscodeSnapshot 是补转码任务的整体状态。
type TranscodeSnapshot struct {
	Running   bool   `json:"running"`
	Source    string `json:"source,omitempty"`
	Account   string `json:"account,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
	Total     int    `json:"total"`
	Done      int    `json:"done"`
	Failed    int    `json:"failed"`
	Phase     string `json:"phase,omitempty"`
	Message   string `json:"message,omitempty"`
	// CacheDir 是转码结果的本机缓存目录，供界面展示「可随时删除」。
	CacheDir  string    `json:"cacheDir,omitempty"`
	StartedAt time.Time `json:"startedAt,omitempty"`
	EndedAt   time.Time `json:"endedAt,omitempty"`
	NextID    int       `json:"nextId"`
}

const maxTranscodeEvents = 200

// maxTranscodeWorkers 与 ffmpeg 的全局信号量一致：再多也只是排队。
const maxTranscodeWorkers = 4

type transcodeJob struct {
	mu      sync.Mutex
	running bool
	cancel  context.CancelFunc
	events  []TranscodeEvent
	nextID  int
	snap    TranscodeSnapshot
}

// TranscodeEnvInfo 返回缓存位置与 ffmpeg 可用性。
func (s *Service) TranscodeEnvInfo() TranscodeEnv {
	s.tjob.mu.Lock()
	running := s.tjob.running
	s.tjob.mu.Unlock()
	return TranscodeEnv{
		CacheDir:        s.MediaCacheDir(),
		DefaultCacheDir: s.DefaultMediaCacheDirFor(),
		FFmpegOK:        s.media.FF.Available(),
		Running:         running,
	}
}

// StartTranscode 启动一个后台补转码任务。
func (s *Service) StartTranscode(req TranscodeRequest) error {
	if req.Source == "" || req.Account == "" {
		return errors.New("缺少来源或账号")
	}
	if _, ok := source.Get(req.Source); !ok {
		return fmt.Errorf("未知来源：%s", req.Source)
	}
	if !s.media.FF.Available() {
		return errors.New("未找到 ffmpeg，无法把 wxgf 转成 JPEG")
	}
	// 归档不存在属于参数错误，同步返回比在事件流里报错更直观。
	if _, err := os.Stat(filepath.Join(s.cfg.DataRoot, req.Source, req.Account, "manifest.json")); err != nil {
		return fmt.Errorf("归档不存在：%s/%s，请先导出", req.Source, req.Account)
	}

	// activityMu 只保护「开始/结束互斥检查」，不覆盖整个任务：
	// 导出与补转码共用 ffmpeg 信号量，同时跑只会互相拖慢且难以解释。
	s.activityMu.Lock()
	defer s.activityMu.Unlock()

	s.job.mu.Lock()
	exporting := s.job.running
	s.job.mu.Unlock()
	if exporting {
		return errors.New("导出任务进行中，请等它结束再补转码")
	}

	s.tjob.mu.Lock()
	if s.tjob.running || s.activeImages>0 {
		s.tjob.mu.Unlock()
		return errors.New("已有补转码任务在进行")
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.tjob.running = true
	s.tjob.cancel = cancel
	s.tjob.events = nil
	s.tjob.nextID = 0
	s.tjob.snap = TranscodeSnapshot{
		Running:   true,
		Source:    req.Source,
		Account:   req.Account,
		SessionID: req.SessionID,
		Phase:     "scan",
		Message:   "正在查找未转码的图片…",
		CacheDir:  s.MediaCacheDir(),
		StartedAt: time.Now(),
	}
	s.tjob.mu.Unlock()

	go s.runTranscode(ctx, req)
	return nil
}

// CancelTranscode 取消当前补转码任务（已写入的缓存保留）。
func (s *Service) CancelTranscode() {
	s.tjob.mu.Lock()
	cancel := s.tjob.cancel
	s.tjob.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// TranscodeStatus 返回当前补转码状态。
func (s *Service) TranscodeStatus() TranscodeSnapshot {
	s.tjob.mu.Lock()
	defer s.tjob.mu.Unlock()
	snap := s.tjob.snap
	snap.NextID = s.tjob.nextID
	return snap
}

// TranscodeEvents 返回 ID 大于 since 的事件。
func (s *Service) TranscodeEvents(since int) ([]TranscodeEvent, TranscodeSnapshot) {
	s.tjob.mu.Lock()
	defer s.tjob.mu.Unlock()
	out := make([]TranscodeEvent, 0, len(s.tjob.events))
	for _, e := range s.tjob.events {
		if e.ID > since {
			out = append(out, e)
		}
	}
	snap := s.tjob.snap
	snap.NextID = s.tjob.nextID
	return out, snap
}

func (s *Service) transcodeEmit(kind, text string) {
	s.tjob.mu.Lock()
	defer s.tjob.mu.Unlock()
	s.tjob.nextID++
	s.tjob.events = append(s.tjob.events, TranscodeEvent{
		ID: s.tjob.nextID, At: time.Now(), Kind: kind, Text: text,
	})
	if len(s.tjob.events) > maxTranscodeEvents {
		s.tjob.events = s.tjob.events[len(s.tjob.events)-maxTranscodeEvents:]
	}
}

func (s *Service) runTranscode(ctx context.Context, req TranscodeRequest) {
	defer func() {
		s.tjob.mu.Lock()
		s.tjob.running = false
		s.tjob.cancel = nil
		s.tjob.snap.Running = false
		s.tjob.snap.EndedAt = time.Now()
		s.tjob.snap.Phase = "done"
		s.tjob.snap.Message = fmt.Sprintf("完成：成功 %d / 失败 %d", s.tjob.snap.Done, s.tjob.snap.Failed)
		snap := s.tjob.snap
		s.tjob.mu.Unlock()

		if ctx.Err() != nil {
			s.transcodeEmit("log", fmt.Sprintf("已取消：完成 %d / 失败 %d", snap.Done, snap.Failed))
			return
		}
		s.transcodeEmit("done", fmt.Sprintf("补转码完成：成功 %d / 失败 %d（只写缓存，归档未改动）",
			snap.Done, snap.Failed))
		if snap.Failed > 0 {
			s.transcodeEmit("log", fmt.Sprintf("%d 张转换失败，可能是 ffmpeg 缺少 HEVC 解码能力", snap.Failed))
		}
	}()

	targets, err := s.transcodeTargets(ctx, req)
	if err != nil {
		s.transcodeEmit("error", "查找未转码图片失败："+err.Error())
		return
	}
	if len(targets) == 0 {
		s.transcodeEmit("log", "没有需要转码的图片（归档里没有 .wxgf，或已全部转码）")
		return
	}

	s.tjob.mu.Lock()
	s.tjob.snap.Total = len(targets)
	s.tjob.snap.Phase = "convert"
	s.tjob.snap.Message = fmt.Sprintf("共 %d 张待转码", len(targets))
	s.tjob.mu.Unlock()
	s.transcodeEmit("phase", fmt.Sprintf("共 %d 张待转码", len(targets)))

	workers := runtime.NumCPU()
	if workers > maxTranscodeWorkers {
		workers = maxTranscodeWorkers
	}
	if workers < 1 {
		workers = 1
	}

	jobs := make(chan string)
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for path := range jobs {
				if ctx.Err() != nil {
					continue
				}
				s.convertOne(path)
			}
		}()
	}

feed:
	for _, path := range targets {
		select {
		case <-ctx.Done():
			break feed
		case jobs <- path:
		}
	}
	close(jobs)
	wg.Wait()
}

// convertOne 转一张图并更新计数，失败不中断任务。
func (s *Service) convertOne(path string) {
	_, err := s.media.WxgfJPEG(path)

	s.tjob.mu.Lock()
	if err != nil {
		s.tjob.snap.Failed++
	} else {
		s.tjob.snap.Done++
	}
	done, failed, total := s.tjob.snap.Done, s.tjob.snap.Failed, s.tjob.snap.Total
	every := total / 20
	if every < 1 {
		every = 1
	}
	report := (done+failed)%every == 0
	msg := ""
	if report {
		msg = fmt.Sprintf("已处理 %d / %d", done+failed, total)
		s.tjob.snap.Message = msg
	}
	s.tjob.mu.Unlock()

	if report && msg != "" {
		s.transcodeEmit("phase", msg)
	}
	if err != nil && failed <= 10 {
		// 只回传前 10 条失败原因：同一个 ffmpeg 缺能力的问题会重复几百次。
		s.transcodeEmit("error", fmt.Sprintf("%s：%v", filepath.Base(path), err))
	}
}

// transcodeTargets 收集待转码的 .wxgf 绝对路径（已去重）。
func (s *Service) transcodeTargets(ctx context.Context, req TranscodeRequest) ([]string, error) {
	dir := filepath.Join(s.cfg.DataRoot, req.Source, req.Account)
	if _, err := os.Stat(filepath.Join(dir, "manifest.json")); err != nil {
		return nil, fmt.Errorf("归档不存在：%s/%s", req.Source, req.Account)
	}

	seen := map[string]bool{}
	var out []string
	add := func(full string) {
		if full == "" || seen[full] {
			return
		}
		seen[full] = true
		out = append(out, full)
	}

	if req.SessionID == "" {
		root := filepath.Join(dir, "attachments")
		err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			// 没有 attachments/ 目录（纯文本归档）不是错误，等价于「没有待转码图片」。
			//nolint:nilerr // 目录不存在属于可预期的空结果
			if err != nil || d == nil || d.IsDir() {
				return nil
			}
			if strings.EqualFold(filepath.Ext(path), ".wxgf") {
				add(path)
			}
			return nil
		})
		return out, err
	}

	rd, err := archive.Open(dir)
	if err != nil {
		return nil, err
	}
	err = rd.IterateMessages(func(m model.Message) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if m.SessionID != req.SessionID {
			return nil
		}
		for _, a := range m.Attachments {
			if !strings.EqualFold(filepath.Ext(a.Path), ".wxgf") {
				continue
			}
			full, rerr := rd.ResolveAttachment(a.Path)
			if rerr != nil {
				continue
			}
			add(full)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
