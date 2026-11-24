package media

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// FFmpeg 负责定位与调用外部 ffmpeg。
//
// 与源项目不同，这里不内嵌 ffmpeg（+70MB 体积）：
// 按「显式配置 → 程序同级 → PATH」顺序探测，缺失时降级为保留原始文件并给出提示。
type FFmpeg struct {
	path string
	sem  chan struct{}
}

var (
	ffOnce   sync.Once
	ffShared *FFmpeg
)

// SharedFFmpeg 返回进程级单例，并发上限固定为 CPU 核数（最多 4）。
func SharedFFmpeg(configured string) *FFmpeg {
	ffOnce.Do(func() {
		workers := runtime.NumCPU()
		if workers < 1 {
			workers = 1
		}
		if workers > 4 {
			workers = 4
		}
		ffShared = &FFmpeg{path: locateFFmpeg(configured), sem: make(chan struct{}, workers)}
	})
	return ffShared
}

// Path 返回探测到的 ffmpeg 路径，空串表示不可用。
func (f *FFmpeg) Path() string { return f.path }

// Available 判断 ffmpeg 是否可用。
func (f *FFmpeg) Available() bool { return f.path != "" }

func locateFFmpeg(configured string) string {
	if p := strings.TrimSpace(configured); p != "" {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	name := "ffmpeg"
	if runtime.GOOS == "windows" {
		name = "ffmpeg.exe"
	}
	if exe, err := os.Executable(); err == nil {
		candidates := []string{
			filepath.Join(filepath.Dir(exe), name),
			filepath.Join(filepath.Dir(exe), "bin", name),
		}
		for _, c := range candidates {
			if st, err := os.Stat(c); err == nil && !st.IsDir() {
				return c
			}
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return ""
}

// WxgfToJPEG 把微信自有格式 wxgf（内部 HEVC）转成 JPEG。
//
// 结构：'wxgf' + 1 字节 headerLen + 若干分区；
// 每个分区以 00 00 00 01 / 00 00 01 起始码定位，其前 4 字节为大端长度。
// 取占比最大的分区交给 ffmpeg（纯 Go 无法解 HEVC）。
func (f *FFmpeg) WxgfToJPEG(data []byte) ([]byte, error) {
	chunk, err := wxgfChunk(data)
	if err != nil {
		return nil, err
	}
	return f.hevcToJPEG(chunk)
}

func wxgfChunk(data []byte) ([]byte, error) {
	if len(data) < 15 || !IsWxgf(data) {
		return nil, errors.New("不是 wxgf 图片")
	}
	headerLen := int(data[4])
	if headerLen <= 0 || headerLen >= len(data) {
		return nil, fmt.Errorf("wxgf 头部长度异常: %d", headerLen)
	}

	type partition struct{ off, size int }
	var parts []partition
	for _, pat := range [][]byte{{0x00, 0x00, 0x00, 0x01}, {0x00, 0x00, 0x01}} {
		off := 0
		for {
			if headerLen+off >= len(data) {
				break
			}
			idx := bytes.Index(data[headerLen+off:], pat)
			if idx < 0 {
				break
			}
			abs := headerLen + off + idx
			if abs < 4 {
				off += idx + 1
				continue
			}
			length := int(data[abs-4])<<24 | int(data[abs-3])<<16 | int(data[abs-2])<<8 | int(data[abs-1])
			if length <= 0 || abs+length > len(data) {
				off += idx + 1
				continue
			}
			parts = append(parts, partition{abs, length})
			off += idx + length
		}
		if len(parts) > 0 {
			break
		}
	}
	if len(parts) == 0 {
		return nil, errors.New("wxgf 中没有可解码的分区")
	}
	best := parts[0]
	for _, p := range parts[1:] {
		if p.size > best.size {
			best = p
		}
	}
	return data[best.off : best.off+best.size], nil
}

func (f *FFmpeg) hevcToJPEG(chunk []byte) ([]byte, error) {
	if !f.Available() {
		return nil, errors.New("未找到 ffmpeg，无法把 wxgf 原图转成 JPEG")
	}
	f.sem <- struct{}{}
	defer func() { <-f.sem }()

	args := []string{
		"-hide_banner", "-loglevel", "error",
		"-f", "hevc", "-i", "pipe:0",
		"-vframes", "1", "-f", "mjpeg", "-q:v", "3",
		"pipe:1",
	}
	cmd := exec.Command(f.path, args...)
	cmd.Stdin = bytes.NewReader(chunk)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errBuf.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("ffmpeg 转换 wxgf 失败: %s", msg)
	}
	if out.Len() == 0 {
		return nil, errors.New("ffmpeg 输出为空")
	}
	return out.Bytes(), nil
}

// VideoThumb 从视频文件抽取一帧作为封面。
func (f *FFmpeg) VideoThumb(videoPath string) ([]byte, error) {
	if !f.Available() {
		return nil, errors.New("未找到 ffmpeg，无法生成视频封面")
	}
	f.sem <- struct{}{}
	defer func() { <-f.sem }()

	cmd := exec.Command(f.path,
		"-hide_banner", "-loglevel", "error",
		"-ss", "00:00:01", "-i", videoPath,
		"-vframes", "1", "-vf", "scale=480:-2",
		"-f", "mjpeg", "-q:v", "5", "pipe:1",
	)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg 抽帧失败: %s", strings.TrimSpace(errBuf.String()))
	}
	return out.Bytes(), nil
}

// Status 供 doctor 命令展示。
type Status struct {
	Path      string `json:"path"`
	Available bool   `json:"available"`
	Hint      string `json:"hint,omitempty"`
}

// Status 返回 ffmpeg 探测结果。
func (f *FFmpeg) Status() Status {
	s := Status{Path: f.path, Available: f.Available()}
	if !s.Available {
		s.Hint = "把 ffmpeg.exe 放到程序同级目录，或安装到 PATH；缺失时 wxgf 原图与视频封面会降级为保留原始文件"
	}
	return s
}
