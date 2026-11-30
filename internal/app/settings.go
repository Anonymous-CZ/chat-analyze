package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Settings 是跨会话保留的用户偏好（目前只有缓存位置），
// 与归档无关，落在 %APPDATA%\chat-analyze\settings.json。
type Settings struct {
	// MediaCacheDir 是用户显式指定的缓存根目录；空串表示用默认位置
	// （数据根旁的 media-cache）。
	MediaCacheDir string `json:"mediaCacheDir,omitempty"`
}

// DefaultSettingsPath 返回设置文件路径：%APPDATA%\chat-analyze\settings.json。
func DefaultSettingsPath() string {
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "chat-analyze", "settings.json")
	}
	return "settings.json"
}

// DefaultMediaCacheDir 是默认缓存根目录：数据根的兄弟目录
// （<app>/data → <app>/media-cache），方便跟归档一起备份和清理。
func DefaultMediaCacheDir(dataRoot string) string {
	return filepath.Join(filepath.Dir(filepath.Clean(dataRoot)), "media-cache")
}

func loadSettings(path string) Settings {
	var s Settings
	data, err := os.ReadFile(path)
	if err != nil {
		return s
	}
	// 配置损坏时退回默认值，不阻塞启动（缓存位置错了最多重新转码）。
	_ = json.Unmarshal(data, &s)
	s.MediaCacheDir = strings.TrimSpace(s.MediaCacheDir)
	return s
}

// MediaCacheDir 返回当前实际生效的缓存根目录。
func (s *Service) MediaCacheDir() string { return s.media.CacheDir() }

// DefaultMediaCacheDirFor 返回当前数据根对应的默认缓存目录（界面提示用）。
func (s *Service) DefaultMediaCacheDirFor() string { return DefaultMediaCacheDir(s.cfg.DataRoot) }

// SetMediaCacheDir 修改缓存位置并持久化；传空串恢复默认。
// 只影响之后的转码，旧缓存不会自动搬走，删掉旧目录即可回收空间。
func (s *Service) SetMediaCacheDir(dir string) (string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		dir = DefaultMediaCacheDir(s.cfg.DataRoot)
	} else {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return "", fmt.Errorf("缓存目录不合法: %w", err)
		}
		dir = abs
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", fmt.Errorf("无法创建缓存目录 %s: %w", dir, err)
	}
	// 真写一次再删：只读目录、无权限的盘符要在这里就拒绝，别存进设置。
	probe, err := os.CreateTemp(dir, ".chat-analyze-*")
	if err != nil {
		return "", fmt.Errorf("缓存目录不可写 %s: %w", dir, err)
	}
	name := probe.Name()
	_ = probe.Close()
	_ = os.Remove(name)

	override := dir
	if strings.EqualFold(filepath.Clean(dir), filepath.Clean(DefaultMediaCacheDir(s.cfg.DataRoot))) {
		// 用户显式填了默认路径，等价于「没改」，不写覆盖值。
		override = ""
	}

	s.settingsMu.Lock()
	s.settings.MediaCacheDir = override
	err = saveSettings(s.settingsPath, s.settings)
	s.settingsMu.Unlock()
	if err != nil {
		return "", fmt.Errorf("保存设置失败: %w", err)
	}
	s.media.SetCacheDir(dir)
	return dir, nil
}

func saveSettings(path string, s Settings) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	// Windows 上 os.Rename 不能覆盖已存在文件：先删目标再改名。
	// 设置很小，这两步之间崩溃最多丢一次偏好，不影响任何归档数据。
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(path)
		if err := os.Rename(tmp, path); err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	return nil
}
