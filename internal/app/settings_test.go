package app

import (
	"path/filepath"
	"testing"

	"github.com/chenz/chat-analyze/internal/media"
)

func TestSaveLoadSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := saveSettings(path, Settings{MediaCacheDir: `D:\chat-cache`}); err != nil {
		t.Fatal(err)
	}
	if got := loadSettings(path).MediaCacheDir; got != `D:\chat-cache` {
		t.Fatalf("读回的缓存目录 = %q", got)
	}
}

func TestLoadSettingsMissingFile(t *testing.T) {
	if got := loadSettings(filepath.Join(t.TempDir(), "nope.json")); got.MediaCacheDir != "" {
		t.Fatalf("缺失的设置文件应返回空配置，得到 %+v", got)
	}
}

// 默认缓存位置在数据根旁边，便于跟归档一起备份/清理。
func TestDefaultMediaCacheDirBesideData(t *testing.T) {
	root := filepath.Join(t.TempDir(), "data")
	got := DefaultMediaCacheDir(root)
	want := filepath.Join(filepath.Dir(root), "media-cache")
	if got != want {
		t.Fatalf("默认缓存目录 = %q，期望 %q", got, want)
	}
}

func TestSetMediaCacheDirPersistsAndResets(t *testing.T) {
	root := t.TempDir()
	dataRoot := filepath.Join(root, "data")
	settingsPath := filepath.Join(root, "settings.json")
	svc := &Service{
		cfg:          Config{DataRoot: dataRoot},
		media:        media.NewService("", media.ImageKey{}),
		settingsPath: settingsPath,
	}

	custom := filepath.Join(root, "my-cache")
	got, err := svc.SetMediaCacheDir(custom)
	if err != nil {
		t.Fatal(err)
	}
	if got != custom || svc.MediaCacheDir() != custom {
		t.Fatalf("缓存目录未生效: got=%q media=%q", got, svc.MediaCacheDir())
	}
	if loadSettings(settingsPath).MediaCacheDir == "" {
		t.Fatal("自定义缓存目录没有持久化")
	}

	if _, err := svc.SetMediaCacheDir(""); err != nil {
		t.Fatal(err)
	}
	if want := DefaultMediaCacheDir(dataRoot); svc.MediaCacheDir() != want {
		t.Fatalf("恢复默认后 = %q，期望 %q", svc.MediaCacheDir(), want)
	}
	if loadSettings(settingsPath).MediaCacheDir != "" {
		t.Fatal("恢复默认后仍残留覆盖值")
	}
}
