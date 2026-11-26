package media

// 内置精简版 ffmpeg。
//
// 微信 4.x 的 wxgf 原图内部是 HEVC，纯 Go 无法解码，必须借助 ffmpeg。
// 这里把一份实测可用的精简版（约 7.7MB，含 hevc 解码/解封装、mjpeg 编码、
// pipe 协议）打进二进制，首次运行时释放到 %LOCALAPPDATA%\chat-analyze\bin，
// 避免用户机器上缺少 ffmpeg、或 PATH 里的 ffmpeg 没有 hevc 能力。
//
// 来源与校验：ffmpeg 9.1（MSYS2 mingw64 构建），sha256
// 6bcae291662b91a234b405ceb9979f2447d8f41870c3915f9eb62d2998463bc8。

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

//go:embed ffmpegbin
var ffmpegEmbedFS embed.FS

const ffmpegEmbedRoot = "ffmpegbin"

// embeddedFFmpeg 返回内置 ffmpeg 的文件名与内容。
// 允许嵌套目录（例如 ffmpegbin/ffmpeg-9.1/bin/ffmpeg.exe），只认 ffmpeg.exe。
func embeddedFFmpeg() (string, []byte, error) {
	var best string
	bestDepth := 1 << 30

	err := fs.WalkDir(ffmpegEmbedFS, ffmpegEmbedRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d == nil || d.IsDir() {
			return nil
		}
		if !strings.EqualFold(d.Name(), "ffmpeg.exe") {
			return nil
		}
		if depth := strings.Count(p, "/"); depth < bestDepth {
			best, bestDepth = p, depth
		}
		return nil
	})
	if err != nil {
		return "", nil, err
	}
	if best == "" {
		return "", nil, fs.ErrNotExist
	}
	data, err := ffmpegEmbedFS.ReadFile(best)
	if err != nil {
		return "", nil, err
	}
	return "ffmpeg.exe", data, nil
}

// managedFFmpegDir 返回托管目录，与表情库、密钥缓存同级。
func managedFFmpegDir() string {
	if dir, err := os.UserCacheDir(); err == nil && dir != "" {
		return filepath.Join(dir, "chat-analyze", "bin")
	}
	return filepath.Join(os.TempDir(), "chat-analyze-bin")
}

func managedFFmpegPath() string {
	return filepath.Join(managedFFmpegDir(), "ffmpeg.exe")
}

// ensureManagedFFmpeg 释放内置 ffmpeg 并做功能性校验。
//
// 先写 .tmp 再真跑一次；通过后才 rename，避免中断留下半截可执行文件。
func ensureManagedFFmpeg() (string, error) {
	name, data, err := embeddedFFmpeg()
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("未内置 ffmpeg")
		}
		return "", err
	}
	if len(data) == 0 {
		return "", fmt.Errorf("内置 ffmpeg 内容为空")
	}

	sum := sha256.Sum256(data)
	want := hex.EncodeToString(sum[:])

	dst := managedFFmpegPath()
	stamp := dst + ".sha256"

	if cur, err := os.ReadFile(stamp); err == nil && strings.TrimSpace(string(cur)) == want {
		if st, err := os.Stat(dst); err == nil && !st.IsDir() {
			return dst, nil
		}
	}

	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return "", fmt.Errorf("创建 ffmpeg 目录失败: %w", err)
	}

	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0o700); err != nil {
		return "", fmt.Errorf("释放 %s 失败: %w", name, err)
	}
	if err := probeFFmpeg(tmp); err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("内置 ffmpeg 校验失败: %w", err)
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("落盘 ffmpeg 失败: %w", err)
	}
	_ = os.WriteFile(stamp, []byte(want+"\n"), 0o600)
	return dst, nil
}

// probeFFmpeg 真跑一次，确认 wxgf 转码需要的能力都在。
// 只接受同时具备 hevc 解码、hevc 解封装、mjpeg 编码的构建。
func probeFFmpeg(path string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if out, err := runFFmpegCommand(ctx, path, "-hide_banner", "-version"); err != nil || len(out) == 0 {
		if err != nil {
			return fmt.Errorf("执行 -version 失败: %w", err)
		}
		return errors.New("执行 -version 无输出")
	}

	checks := []struct {
		name string
		args []string
	}{
		{"hevc 解码器", []string{"-hide_banner", "-decoders"}},
		{"hevc 解封装器", []string{"-hide_banner", "-demuxers"}},
		{"mjpeg 编码器", []string{"-hide_banner", "-encoders"}},
	}
	for _, c := range checks {
		out, err := runFFmpegCommand(ctx, path, c.args...)
		if err != nil {
			return fmt.Errorf("检查 %s 失败: %w", c.name, err)
		}
		want := "hevc"
		if strings.Contains(c.name, "mjpeg") {
			want = "mjpeg"
		}
		if !hasFFmpegEntry(out, want) {
			return fmt.Errorf("ffmpeg 缺少 %s", c.name)
		}
	}
	return nil
}

func runFFmpegCommand(ctx context.Context, path string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	applyHiddenProcess(cmd)
	out, err := cmd.CombinedOutput()
	return out, err
}

// hasFFmpegEntry 在 -decoders/-encoders/-demuxers 的列表行里查找名称。
//
// 行格式可能是 " V....D hevc ..." 或 "  hevc  raw HEVC video"，
// 因此首列或第二列匹配都算。
func hasFFmpegEntry(out []byte, name string) bool {
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if strings.EqualFold(fields[0], name) {
			return true
		}
		if len(fields) >= 2 && strings.EqualFold(fields[1], name) {
			return true
		}
	}
	return false
}
