package media

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/chenz/chat-analyze/internal/model"
)

// countingSink 记录写入次数与内容，用来断言「同一源文件只写一次」。
type countingSink struct {
	mu     sync.Mutex
	writes int
	files  map[string][]byte
}

func newCountingSink() *countingSink {
	return &countingSink{files: map[string][]byte{}}
}

func (s *countingSink) WriteAttachmentBytes(rel string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.writes++
	s.files[rel] = append([]byte{}, data...)
	return nil
}

func (s *countingSink) CopyAttachment(string, string) error { return nil }

func (s *countingSink) written() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.writes
}

func writeTemp(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatalf("写临时文件: %v", err)
	}
	return path
}

// 延后转码：wxgf 原样落档，类型仍是 image（前端能显示、/media 会按需转码），
// 并且不能算进失败数。
func TestStoreDefersWxgfWithoutFFmpeg(t *testing.T) {
	src := writeTemp(t, "a.dat", append([]byte("wxgf"), make([]byte, 64)...))
	svc := &Service{FF: &FFmpeg{}, DeferImages: true}
	sink := newCountingSink()

	att, err := svc.Store(sink, src, "image")
	if err != nil {
		t.Fatalf("Store: %v", err)
	}
	if att.Type != "image" {
		t.Fatalf("type = %q，延后转码不能被标成未还原", att.Type)
	}
	if !strings.HasSuffix(att.Path, ".wxgf") {
		t.Fatalf("path = %q，应保留 .wxgf", att.Path)
	}
	if svc.DeferredCount() != 1 {
		t.Fatalf("DeferredCount = %d", svc.DeferredCount())
	}
	if svc.Failures() != 0 {
		t.Fatalf("延后转码不应计入失败，Failures = %d", svc.Failures())
	}
}

// 立即转码但 ffmpeg 不可用：退化为保留原始文件并计入失败（现状行为不能变）。
func TestStoreImmediateWxgfWithoutFFmpegFallsBackToRaw(t *testing.T) {
	src := writeTemp(t, "a.dat", append([]byte("wxgf"), make([]byte, 64)...))
	svc := &Service{FF: &FFmpeg{}}
	sink := newCountingSink()

	att, err := svc.Store(sink, src, "image")
	if err == nil {
		t.Fatal("缺少 ffmpeg 时应返回错误")
	}
	if att.Type != "image:raw" {
		t.Fatalf("type = %q，应标成 image:raw", att.Type)
	}
	if svc.Failures() != 1 {
		t.Fatalf("Failures = %d", svc.Failures())
	}
	if svc.DeferredCount() != 0 {
		t.Fatalf("DeferredCount = %d", svc.DeferredCount())
	}
}

// 同一源文件已经在途时，后到的调用必须等待并复用它的结果，
// 而不是再写一次同一个归档路径。
func TestStoreWaitsForInflightSameSource(t *testing.T) {
	plain := append([]byte{0xFF, 0xD8, 0xFF}, make([]byte, 128)...)
	src := writeTemp(t, "a.jpg", plain)
	svc := &Service{FF: &FFmpeg{}}
	sink := newCountingSink()

	key := "image\x00" + src
	call := &storeCall{ready: make(chan struct{})}
	svc.inflight = map[string]*storeCall{key: call}
	go func() {
		call.att = model.Attachment{Type: "image", Path: "attachments/images/aa/x.jpg", Size: int64(len(plain))}
		close(call.ready)
	}()

	att, err := svc.Store(sink, src, "image")
	if err != nil {
		t.Fatalf("Store: %v", err)
	}
	if att.Path != call.att.Path {
		t.Fatalf("应复用在途结果，得到 %q", att.Path)
	}
	if got := sink.written(); got != 0 {
		t.Fatalf("复用结果时不应再次写入，实际 %d 次", got)
	}
}

// 并发调用同一源文件时内容必须保持完整（写入不是原子的，必须避免两个
// goroutine 同时写同一个路径）。
func TestStoreConcurrentSameSourceKeepsContent(t *testing.T) {
	plain := append([]byte{0xFF, 0xD8, 0xFF}, []byte(strings.Repeat("chat-analyze", 64))...)
	src := writeTemp(t, "a.jpg", plain)
	svc := &Service{FF: &FFmpeg{}}
	sink := newCountingSink()

	const n = 8
	var wg sync.WaitGroup
	errs := make([]error, n)
	paths := make([]string, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			att, err := svc.Store(sink, src, "image")
			paths[i], errs[i] = att.Path, err
		}(i)
	}
	wg.Wait()

	for i := range errs {
		if errs[i] != nil {
			t.Fatalf("第 %d 次 Store: %v", i+1, errs[i])
		}
		if paths[i] != paths[0] {
			t.Fatalf("同一源文件应得到同一路径：%q vs %q", paths[0], paths[i])
		}
	}
	if !bytes.Equal(sink.files[paths[0]], plain) {
		t.Fatal("归档里的内容被并发写坏了")
	}
}
