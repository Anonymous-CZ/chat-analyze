package app

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/media"
)

// Attachment 是原消息数组中的零基序号。Path 只用于核对旧页面，不能单独指定输入文件。
type ImageTarget struct {
	Source, Account, Session, Message, Path string
	Attachment                              int
}

type ImageResult struct {
	State  string `json:"state"`
	Code   string `json:"code,omitempty"`
	Reason string `json:"reason,omitempty"`
}

func imageError(code, reason string) ImageResult { return ImageResult{"failed", code, reason} }

// ImageTranscode 与批量任务分开记账。刷新后只查询，不重启已经结束的转换。
func (s *Service) ImageTranscode(t ImageTarget, check bool) ImageResult {
	s.activityMu.Lock()
	defer s.activityMu.Unlock()
	prev, ok := s.images[t]
	if check && !ok {
		return imageError("EXPIRED", "任务记录已失效，请重新补转码")
	}
	if check || prev.State == "running" {
		return prev
	}
	s.job.mu.Lock()
	exporting := s.job.running
	s.job.mu.Unlock()
	s.tjob.mu.Lock()
	batch := s.tjob.running
	s.tjob.mu.Unlock()
	if exporting || batch || s.activeImages >= 3 {
		return imageError("BUSY", "导出或转码正忙，请稍后重试")
	}
	if s.images == nil {
		s.images = make(map[ImageTarget]ImageResult)
	}
	if len(s.images) >= 128 {
		for k, v := range s.images {
			if v.State != "running" {
				delete(s.images, k)
				break
			}
		}
	}
	s.activeImages++
	running := ImageResult{State: "running"}
	s.images[t] = running
	go func() {
		result := s.convertImage(t)
		s.activityMu.Lock()
		defer s.activityMu.Unlock()
		s.activeImages--
		s.images[t] = result
	}()
	return running
}

func (s *Service) convertImage(t ImageTarget) ImageResult {
	invalid := imageError("STALE", "消息或附件不匹配，请刷新会话")
	for _, v := range []string{t.Source, t.Account} {
		if !filepath.IsLocal(v) || strings.ContainsAny(v, "/\\:") || v == "." {
			return invalid
		}
	}
	items, err := s.idx.MessageAttachments(t.Source, t.Account, t.Session, t.Message)
	if err != nil {
		return imageError("MESSAGE", "消息不存在或索引不可用")
	}
	if t.Attachment < 0 || t.Attachment >= len(items) {
		return invalid
	}
	a := items[t.Attachment]
	if !strings.HasPrefix(a.Type, "image") || a.Path != t.Path {
		return invalid
	}
	if a.Path == "" || strings.HasPrefix(filepath.ToSlash(a.Path), "remote/") {
		return imageError("REMOTE_ONLY", "未归档本地原图，无法补转码")
	}
	root := s.ArchiveDir(t.Source, t.Account)
	path, err := archive.Resolve(root, a.Path)
	if err != nil {
		return invalid
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return imageError("MISSING", "未找到本地原图或无权读取")
	}
	base, err := filepath.EvalSymlinks(root)
	if err != nil {
		return invalid
	}
	rel, err := filepath.Rel(base, real)
	if err != nil || !filepath.IsLocal(rel) {
		return invalid
	}
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return imageError("UNREADABLE", "本地原图为空或不可读取")
	}
	if !strings.EqualFold(filepath.Ext(path), ".wxgf") {
		f, err := os.Open(path)
		if err != nil {
			return imageError("READ", "无法读取本地图片")
		}
		defer f.Close()
		var head [512]byte
		n, _ := f.Read(head[:])
		switch http.DetectContentType(head[:n]) {
		case "image/jpeg", "image/png", "image/gif", "image/webp", "image/bmp":
			return ImageResult{State: "native"}
		}
		return imageError("FORMAT", "仅支持 WXGF 补转码，请检查原图格式")
	}
	_, err = s.media.WxgfJPEG(path)
	switch {
	case err == nil:
		return ImageResult{State: "done"}
	case errors.Is(err, media.ErrJPEGCache):
		return imageError("CACHE", "缓存写入失败，请检查目录权限及磁盘空间")
	case !s.media.FF.Available():
		return imageError("FFMPEG", "未找到 FFmpeg，请检查转码设置")
	default:
		return imageError("DECODE", "WXGF 解码失败，请检查原图和 FFmpeg 的 HEVC 支持")
	}
}
