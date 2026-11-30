package media

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sync"
)

// 旧归档兼容：修复前导出的微信图片可能已经是解密后的 .wxgf 明文，
// 但当时没有 ffmpeg，原样存进了归档。为了让这些数据不用重导也能显示，
// /media 读取 .wxgf 时按需转成 JPEG，并缓存在本机（不改归档本身）。

var wxgfCacheMu sync.Mutex

// defaultCacheRoot 是未配置缓存目录时的兜底位置（应用层会显式配置成
// 数据根旁的 media-cache；这里只保证 media 包单独使用时也能工作）。
func defaultCacheRoot() string {
	if dir, err := os.UserCacheDir(); err == nil && dir != "" {
		return filepath.Join(dir, "chat-analyze", "media-cache")
	}
	return filepath.Join(os.TempDir(), "chat-analyze-media-cache")
}

func (s *Service) wxgfCacheDir() string {
	return filepath.Join(s.CacheDir(), "wxgf")
}

// WxgfJPEG 把归档里的 .wxgf 转成 JPEG，带磁盘缓存。
func (s *Service) WxgfJPEG(srcPath string) ([]byte, error) {
	if !s.FF.Available() {
		return nil, errors.New("ffmpeg 不可用")
	}
	st, err := os.Stat(srcPath)
	if err != nil {
		return nil, err
	}

	sum := md5.Sum([]byte(srcPath))
	cache := filepath.Join(s.wxgfCacheDir(), hex.EncodeToString(sum[:])+".jpg")
	if cst, err := os.Stat(cache); err == nil && cst.Size() > 0 && !cst.ModTime().Before(st.ModTime()) {
		return os.ReadFile(cache)
	}

	data, err := os.ReadFile(srcPath)
	if err != nil {
		return nil, err
	}
	jpg, err := s.FF.WxgfToJPEG(data)
	if err != nil {
		return nil, err
	}

	wxgfCacheMu.Lock()
	if err := os.MkdirAll(filepath.Dir(cache), 0o755); err == nil {
		_ = os.WriteFile(cache, jpg, 0o644)
	}
	wxgfCacheMu.Unlock()
	return jpg, nil
}
