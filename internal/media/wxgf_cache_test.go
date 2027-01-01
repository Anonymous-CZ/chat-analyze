package media

import (
	"bytes"
	"crypto/md5"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestJPEGCacheConcurrentAndFailedRefresh(t *testing.T) {
	root := t.TempDir()
	s := &Service{FF: &FFmpeg{}}
	s.SetCacheDir(root)
	src := filepath.Join(root, "sample.wxgf")
	if err := os.WriteFile(src, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2)), nil); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(root, "wxgf", fmt.Sprintf("%x.jpg", md5.Sum([]byte(src))))
	if err := saveJPEG(cache, buf.Bytes()); err != nil {
		t.Fatal(err)
	}
	// 已有有效缓存时不依赖 FFmpeg，所有读取者拿到完整的同一份 JPEG。
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := s.WxgfJPEG(src)
			if err != nil || !bytes.Equal(got, buf.Bytes()) {
				t.Errorf("缓存读取失败 %v", err)
			}
		}()
	}
	wg.Wait()
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(src, later, later); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WxgfJPEG(src); err == nil {
		t.Fatal("旧缓存不应冒充新结果")
	}
	for path, want := range map[string]string{src: "original", cache: buf.String()} {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatal("失败重试覆盖文件", err)
		}
	}
}
