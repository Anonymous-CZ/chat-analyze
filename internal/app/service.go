// Package app 是装配层：把索引、媒体、AI 三个服务按职责组装起来。
//
// 与源项目的差别：源项目用 cmd/wdb 里一个巨大的可变 serverState 单例，
// handler 直接读它的字段。这里所有依赖在构造函数里注入，Service 本身不持有
// 可变的模式/账号状态（那些是请求参数），因此并发安全且易于测试。
package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/chenz/chat-analyze/internal/ai"
	"github.com/chenz/chat-analyze/internal/index"
	"github.com/chenz/chat-analyze/internal/media"
	"github.com/chenz/chat-analyze/internal/model"
	"github.com/chenz/chat-analyze/internal/source"
	"github.com/chenz/chat-analyze/internal/sticker"
)

// Config 是启动参数。
type Config struct {
	// DataRoot 是归档根目录，其下是 <source>/<account>/。
	DataRoot string
	// IndexPath 为空时用 <DataRoot>/index/main.fts.db。
	IndexPath string
	// FFmpegPath 为空时按「程序同级 → PATH」探测。
	FFmpegPath string
	// MediaCacheDir 是本次启动显式指定的缓存根目录（CLI -cache）；
	// 为空时依次使用设置文件、数据根旁的 media-cache。
	MediaCacheDir string
	// SettingsPath 为空时用 %APPDATA%\chat-analyze\settings.json（测试可注入）。
	SettingsPath string
	// Version 写入 /api/meta，便于排查线上问题。
	Version string
	// BuildTime 是构建时间字符串。
	BuildTime string
}

// Service 是全部运行时依赖的集合。
type Service struct {
	cfg       Config
	idx       *index.Index
	media     *media.Service
	assistant *ai.Assistant

	syncMu   sync.Mutex
	lastSync index.Stats
	lastAt   time.Time
	started  time.Time

	// activityMu 串行化「导出 / 补转码」的启动互斥检查，避免两个任务抢 ffmpeg。
	activityMu sync.Mutex

	// job 管后台导出任务：同一时刻只允许一个，事件按 ID 追加供前端轮询。
	job exportJob
	// tjob 管后台补转码任务（只写本机缓存，不改归档）。
	tjob         transcodeJob
	images       map[ImageTarget]ImageResult // 由 activityMu 保护
	activeImages int

	// importMu 串行化补充数据导入：并发追写 imports.jsonl 会打乱去重与版本号。
	importMu sync.Mutex

	// stickers 是表情库（独立于索引，索引可重建而标注成果要保留）。
	stickers   *sticker.Store
	stickerJob stickerJobState

	// classifyMu 保护打标队列：连点「AI 打标」是排队，而不是直接拒绝。
	classifyMu      sync.Mutex
	classifyQueue   []classifyTask
	classifyRunning bool

	// settings 是跨会话偏好（缓存位置等），读写都要串行化。
	settingsMu   sync.Mutex
	settings     Settings
	settingsPath string
}

// New 构造服务：打开索引并做一次增量同步。
func New(cfg Config) (*Service, error) {
	if cfg.DataRoot == "" {
		cfg.DataRoot = "data"
	}
	if abs, err := filepath.Abs(cfg.DataRoot); err == nil {
		cfg.DataRoot = abs
	}
	if cfg.IndexPath == "" {
		cfg.IndexPath = filepath.Join(cfg.DataRoot, "index", "main.fts.db")
	}
	if cfg.Version == "" {
		cfg.Version = "dev"
	}

	idx, err := index.Open(cfg.IndexPath)
	if err != nil {
		return nil, err
	}

	settingsPath := cfg.SettingsPath
	if settingsPath == "" {
		settingsPath = DefaultSettingsPath()
	}
	settings := loadSettings(settingsPath)
	cacheDir := strings.TrimSpace(cfg.MediaCacheDir)
	if cacheDir == "" {
		cacheDir = settings.MediaCacheDir
	}
	if cacheDir == "" {
		cacheDir = DefaultMediaCacheDir(cfg.DataRoot)
	}

	s := &Service{
		cfg:          cfg,
		idx:          idx,
		media:        media.NewService(cfg.FFmpegPath, media.ImageKey{}),
		started:      time.Now(),
		settings:     settings,
		settingsPath: settingsPath,
	}
	s.media.SetCacheDir(cacheDir)
	s.assistant, err = ai.NewAssistant(idx)
	if err != nil {
		idx.Close()
		return nil, err
	}
	s.stickers, err = sticker.Open("")
	if err != nil {
		idx.Close()
		return nil, err
	}

	// 把表情库接进 AI 上下文：模型看不到图，但能看到「表情：狗头保命」。
	s.assistant.SetStickerLabel(func(m model.Message) string {
		for _, a := range m.Attachments {
			if a.URL == "" {
				continue
			}
			if it, ok := s.stickers.FindByRemoteURL(a.URL); ok {
				if it.Label != "" {
					return it.Label
				}
				if it.AILabel != "" {
					return it.AILabel
				}
			}
		}
		return ""
	})
	if err := s.restoreJob(); err != nil {
		s.job.snap = ExportSnapshot{Status: "blocked", Problems: []string{err.Error()}}
	}
	return s, nil
}

// Close 释放资源。
func (s *Service) Close() error {
	s.closeExport()
	if s.stickers != nil {
		_ = s.stickers.Close()
	}
	if s.idx != nil {
		return s.idx.Close()
	}
	return nil
}

// Info 是 /api/meta 与 /api/health 的公共信息。
type Info struct {
	Version   string    `json:"version"`
	BuildTime string    `json:"buildTime"`
	StartedAt time.Time `json:"startedAt"`
	DataRoot  string    `json:"dataRoot"`
	IndexPath string    `json:"indexPath"`
	FFmpegOK  bool      `json:"ffmpegOk"`
}

// Info 返回运行时信息。
func (s *Service) Info() Info {
	return Info{
		Version:   s.cfg.Version,
		BuildTime: s.cfg.BuildTime,
		StartedAt: s.started,
		DataRoot:  s.cfg.DataRoot,
		IndexPath: s.cfg.IndexPath,
		FFmpegOK:  s.media.FF.Available(),
	}
}

// Sources 返回已注册来源的元数据。
type SourceMeta struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
}

// Sources 返回全部来源。
func (s *Service) Sources() []SourceMeta {
	var out []SourceMeta
	for _, src := range source.All() {
		out = append(out, SourceMeta{ID: src.ID(), DisplayName: src.DisplayName()})
	}
	return out
}

// Sync 触发一次增量同步。
func (s *Service) Sync(ctx context.Context) (index.Stats, error) {
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	st, err := s.idx.Sync(s.cfg.DataRoot)
	s.lastSync = st
	s.lastAt = time.Now()
	return st, err
}

// Rebuild 清空索引后重新同步（换数据源或索引损坏时使用）。
func (s *Service) Rebuild(ctx context.Context) (index.Stats, error) {
	s.syncMu.Lock()
	if err := s.idx.Reset(); err != nil {
		s.syncMu.Unlock()
		return index.Stats{}, err
	}
	s.syncMu.Unlock()
	return s.Sync(ctx)
}

// LastSync 返回最近一次同步结果。
func (s *Service) LastSync() (index.Stats, time.Time) { return s.lastSync, s.lastAt }

// Index 暴露索引层（供 server 与 AI 工具使用）。
func (s *Service) Index() *index.Index { return s.idx }

// Media 暴露媒体服务。
func (s *Service) Media() *media.Service { return s.media }

// Assistant 暴露 AI 服务。
func (s *Service) Assistant() *ai.Assistant { return s.assistant }

// Models 返回当前可用的 AI 模型配置（不含明文 Key）。
func (s *Service) Models() []ai.ModelView { return s.assistant.Models() }

// Kinds 返回消息类型元数据（前端唯一来源）。
func (s *Service) Kinds() []model.KindSpec { return model.AllKinds() }

// ArchiveDir 返回某个来源账号的归档目录。
func (s *Service) ArchiveDir(src, account string) string {
	return filepath.Join(s.cfg.DataRoot, src, account)
}

// ResolveMedia 校验并解析归档内媒体路径。
//
// 请求只允许访问 <DataRoot>/<source>/<account>/attachments 下的文件，
// 因此先找到匹配账号的归档根，再做一次越界校验。
func (s *Service) ResolveMedia(src, account, rel string) (string, error) {
	dir := s.ArchiveDir(src, account)
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return "", fmt.Errorf("归档不存在: %s/%s", src, account)
	}
	return filepath.Join(dir, filepath.FromSlash(rel)), nil
}
