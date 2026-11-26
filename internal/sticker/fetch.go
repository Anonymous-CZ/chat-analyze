package sticker

import (
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// fetchClient 串行下载用的客户端。
//
// 刻意不并发：表情数量通常在几百内，串行对聊天软件的服务端更友好，
// 也不会因为瞬时并发被 CDN 限流。超时给足但有限，避免一个坏地址卡住整个任务。
var fetchClient = &http.Client{Timeout: 20 * time.Second}

// Fetch 按远端地址下载一张图，返回内容与推测的扩展名。
//
// 只接受 http/https；单张上限 8MB —— 超过这个体积的多半不是表情，而是照片。
func Fetch(url string) ([]byte, string, error) {
	url = strings.TrimSpace(url)
	if url == "" {
		return nil, "", fmt.Errorf("地址为空")
	}
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return nil, "", fmt.Errorf("不支持的地址协议")
	}

	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, "", err
	}
	// 部分 CDN 对空 UA 直接 403。
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) chat-analyze/0.1")
	req.Header.Set("Accept", "image/*,*/*;q=0.8")

	resp, err := fetchClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return nil, "", fmt.Errorf("下载失败：HTTP %d", resp.StatusCode)
	}

	const maxSize = 8 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) == 0 {
		return nil, "", fmt.Errorf("下载到空文件")
	}
	if len(data) > maxSize {
		return nil, "", fmt.Errorf("文件超过 8MB，跳过")
	}

	return data, extOf(resp.Header.Get("Content-Type"), url, data), nil
}

// extOf 依次用 Content-Type、URL 路径、文件头判断扩展名。
func extOf(contentType, url string, data []byte) string {
	ct := strings.ToLower(contentType)
	switch {
	case strings.Contains(ct, "gif"):
		return ".gif"
	case strings.Contains(ct, "webp"):
		return ".webp"
	case strings.Contains(ct, "jpeg"), strings.Contains(ct, "jpg"):
		return ".jpg"
	case strings.Contains(ct, "png"):
		return ".png"
	case strings.Contains(ct, "bmp"):
		return ".bmp"
	}

	lower := strings.ToLower(url)
	for _, ext := range []string{".gif", ".webp", ".png", ".jpg", ".jpeg", ".bmp"} {
		if strings.Contains(lower, ext) {
			return normalizeExt(ext)
		}
	}

	// 最后看文件头：GIF87a/GIF89a、PNG、JPEG、RIFF....WEBP。
	if len(data) >= 6 {
		switch {
		case string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a":
			return ".gif"
		case string(data[1:4]) == "PNG":
			return ".png"
		case data[0] == 0xFF && data[1] == 0xD8:
			return ".jpg"
		case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
			return ".webp"
		}
	}
	return ".png"
}

// LooksAnimated 按文件名/地址判断是不是动图。
// 用于「本地没有文件、只能凭 URL 猜」的场景。
func LooksAnimated(name, url string) bool {
	s := strings.ToLower(name + " " + url)
	return strings.Contains(s, ".gif") || strings.Contains(s, ".webp")
}

var sizeInURL = regexp.MustCompile(`(\d{2,4})x(\d{2,4})`)

// LooksStickerByURL 从地址里的尺寸规格判断是不是表情。
//
// 钉钉取图地址形如 .../xxx.png_720x720q90.jpg：表情是方形小图，
// 普通照片则是 1024x768 这种矩形。只看扩展名会把大量 jpg/png 表情漏掉。
func LooksStickerByURL(url string) bool {
	m := sizeInURL.FindStringSubmatch(url)
	if len(m) != 3 {
		return false
	}
	w, err1 := strconv.Atoi(m[1])
	h, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil {
		return false
	}
	return w == h && w <= 1024
}
