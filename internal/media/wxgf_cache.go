package media

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"image/jpeg"
	"os"
	"path/filepath"
	"sync"
)

// 旧归档兼容：修复前导出的微信图片可能已经是解密后的 .wxgf 明文，
// 但当时没有 ffmpeg，原样存进了归档。为了让这些数据不用重导也能显示，
// /media 读取 .wxgf 时按需转成 JPEG，并缓存在本机（不改归档本身）。

// 同一缓存文件的按需显示、批量和单张补转码共用一次转换。
type jpegCall struct {
	done chan struct{}
	data []byte
	err  error
}

var jpegCalls sync.Map
var ErrJPEGCache = errors.New("JPEG 缓存写入失败")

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
	sum := md5.Sum([]byte(srcPath))
	cache := filepath.Join(s.wxgfCacheDir(), hex.EncodeToString(sum[:])+".jpg")
	call := &jpegCall{done: make(chan struct{})}
	if other, loaded := jpegCalls.LoadOrStore(cache, call); loaded {
		pending := other.(*jpegCall)
		<-pending.done
		return pending.data, pending.err
	}
	defer jpegCalls.Delete(cache)
	defer close(call.done)
	call.data, call.err = s.convertJPEG(srcPath, cache)
	return call.data, call.err
}

func (s *Service) convertJPEG(srcPath, cache string) ([]byte, error) {
	st, err := os.Stat(srcPath)
	if err != nil {
		return nil, err
	}
	if cst, err := os.Stat(cache); err == nil && cst.Size() > 0 && !cst.ModTime().Before(st.ModTime()) {
		if data, err := os.ReadFile(cache); err == nil && bytes.HasSuffix(data, []byte{0xff, 0xd9}) {
			if _, err = jpeg.DecodeConfig(bytes.NewReader(data)); err == nil {
				return data, nil
			}
		}
	}

	if !s.FF.Available() {
		return nil, errors.New("ffmpeg 不可用")
	}
	data, err := os.ReadFile(srcPath)
	if err != nil {
		return nil, err
	}
	jpg, err := s.FF.WxgfToJPEG(data)
	if err != nil {
		return nil, err
	}

	if err := saveJPEG(cache, jpg); err != nil {
		return jpg, ErrJPEGCache
	}
	return jpg, nil
}

// 同目录临时文件写完后才替换，失败时保留旧结果。
func saveJPEG(cache string, jpg []byte) error {
	if err := os.MkdirAll(filepath.Dir(cache), 0755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(cache), ".jpeg-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(jpg)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), cache)
}
