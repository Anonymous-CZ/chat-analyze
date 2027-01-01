package app

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chenz/chat-analyze/internal/index"
)

func TestSingleImageScope(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "data")
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, source := range []string{"wechat", "dingtalk"} {
		dir := filepath.Join(data, source, "one")
		write(filepath.Join(dir, "manifest.json"), fmt.Sprintf(`{"schemaVersion":2,"source":"%s","account":"one","exportedAt":"2025-03-01T00:00:00Z","full":true,"sessions":1,"messages":1}`, source))
		write(filepath.Join(dir, "sessions.jsonl"), fmt.Sprintf(`{"source":"%s","account":"one","id":"room","name":"同名","type":"group","messages":1,"lastAt":"2025-02-01T00:00:00Z"}`, source))
		write(filepath.Join(dir, "messages.jsonl"), fmt.Sprintf(`{"source":"%s","account":"one","sessionId":"room","id":"m","kind":"image","sentAt":"2025-02-01T00:00:00Z","attachments":[{"type":"file","path":"doc"},{"type":"image","path":"a/p.png"},{"type":"image","path":"b/p.png"},{"type":"image","path":"remote/p","url":"https://example.invalid/?secret"},{"type":"image","path":"../bad.wxgf"}]}`, source))
		if source == "wechat" {
			write(filepath.Join(dir, "a/p.png"), "\x89PNG\r\n\x1a\n")
		}
		write(filepath.Join(dir, "b/p.png"), "bad")
	}
	idx, err := index.Open(filepath.Join(root, "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	s := &Service{idx: idx, cfg: Config{DataRoot: data}}
	if _, err = idx.Sync(data); err != nil {
		t.Fatal(err)
	}
	target := ImageTarget{"wechat", "one", "room", "m", "a/p.png", 1}
	if s.ImageTranscode(target, true).Code != "EXPIRED" {
		t.Fatal("查询不能启动任务")
	}
	for _, tc := range []struct {
		index      int
		path, code string
	}{
		{0, "doc", "STALE"}, {1, "b/p.png", "STALE"}, {2, "b/p.png", "FORMAT"}, {3, "remote/p", "REMOTE_ONLY"}, {4, "../bad.wxgf", "STALE"}, {-1, "", "STALE"},
	} {
		req := target
		req.Attachment, req.Path = tc.index, tc.path
		if got := s.convertImage(req); got.Code != tc.code {
			t.Fatalf("%+v: %+v", req, got)
		}
	}
	for _, key := range []string{"account", "session", "message", "source"} {
		req := target
		want := "MESSAGE"
		switch key {
		case "source":
			req.Source = "dingtalk"
			want = "MISSING"
		case "account":
			req.Account = "two"
		case "message":
			req.Message = "other"
		case "session":
			req.Session = "other"
		}
		if got := s.convertImage(req); got.Code != want {
			t.Fatalf("%s: %+v", key, got)
		}
	}
	s.tjob.running = true
	if got := s.ImageTranscode(target, false); got.Code != "BUSY" {
		t.Fatal(got)
	}
	s.tjob.running = false
	if got := s.ImageTranscode(target, false); got.State != "running" {
		t.Fatal(got)
	}
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		got := s.ImageTranscode(target, true)
		if got.State == "native" {
			return
		}
		if got.State != "running" {
			t.Fatal(got)
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("单张任务未结束")
}

func TestSingleImageDuplicateAtCapacity(t *testing.T) {
	target := ImageTarget{Message: "active"}
	s := &Service{activeImages: 3, images: map[ImageTarget]ImageResult{target: {State: "running"}}}
	for i := 0; i < 5; i++ {
		if got := s.ImageTranscode(target, false); got.State != "running" {
			t.Fatal(got)
		}
	}
	if got := s.ImageTranscode(ImageTarget{Message: "different"}, false); got.Code != "BUSY" || s.activeImages != 3 {
		t.Fatal(got)
	}
}
