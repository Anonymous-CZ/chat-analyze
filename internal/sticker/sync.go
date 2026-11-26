package sticker

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/chenz/chat-analyze/internal/index"
	"github.com/chenz/chat-analyze/internal/model"
)

// SyncResult 是一次扫描的结果。
type SyncResult struct {
	Scanned  int `json:"scanned"`  // 扫描到的表情引用条数
	Added    int `json:"added"`    // 新增（含下载）的图片数
	Updated  int `json:"updated"`  // 已存在、只累加引用次数
	Skipped  int `json:"skipped"`  // 文件缺失或无法读取
	Animated int `json:"animated"` // 其中动图数量
	Fetched  int `json:"fetched"`  // 通过远端地址补下载的数量
	Failed   int `json:"failed"`   // 下载/读取失败的条数
}

// Sync 从索引里找出表情图片并复制进表情库。
//
// 识别规则（顺序判断）：
//  1. 消息类型是 sticker —— 来源适配器明确判定过的，最可信；
//  2. 消息类型是 image 但附件是动图（.gif）—— 聊天里的表情包绝大多数是动图，
//     而手机/桌面端发的普通照片不会是 gif。这条兜底规则让「已导出的旧归档」
//     也能被收进来，不需要重新导出。
func (s *Store) Sync(idx *index.Index, root string) (SyncResult, error) {
	var res SyncResult
	seen := map[string]bool{}
	// urlKey 缓存「同一地址 → 已入库的 key」，避免对同一张图重复发起下载。
	// 群里一个表情被转几十次很常见，不缓存的话 400 条引用会变成 400 次请求。
	urlKey := map[string]string{}

	kinds := []struct {
		kind  string
		gifOK bool
	}{
		{string(model.KindSticker), true},
		{string(model.KindImage), true},
	}

	for _, k := range kinds {
		msgs, err := idx.KindMessages(k.kind, 0)
		if err != nil {
			return res, err
		}
		for _, m := range msgs {
			for _, a := range m.Attachments {
				if a.Type != "sticker" && a.Type != "image" {
					continue
				}
				// image 类型只有在「本地文件是动图」或「远端地址像动图」时才算表情；
				// sticker 类型一律收。
				animatedHint := isAnimated(a.Path) || LooksAnimated(a.FileName, a.URL)
				if k.kind == string(model.KindImage) && !animatedHint {
					continue
				}
				res.Scanned++

				rel := strings.TrimSpace(a.Path)
				var (
					data []byte
					ext  string
				)

				if rel != "" {
					full := filepath.Join(root, m.Source, m.Account, filepath.FromSlash(rel))
					if d, e := os.ReadFile(full); e == nil && len(d) > 0 {
						data, ext = d, normalizeExt(filepath.Ext(full))
					}
				}

				// 本地没有（或读不出）时，用消息里的 CDN 地址补下载。
				// 表情最常见的就是「客户端没点开过 → 没落盘 → 只有 URL」。
				if len(data) == 0 && a.URL != "" {
					if k, ok := urlKey[a.URL]; ok {
						// 这个地址已经下过且入库了，只累加引用次数。
						_ = s.Save(k, ext, nil, m.Source, a.URL)
						res.Updated++
						continue
					}
					d, e, ferr := Fetch(a.URL)
					if ferr != nil {
						res.Failed++
					} else {
						data, ext = d, e
						res.Fetched++
					}
				}
				if len(data) == 0 {
					res.Skipped++
					continue
				}

				key := HashKey(data)
				if a.URL != "" {
					urlKey[a.URL] = key
				}
				if seen[key] {
					continue
				}
				seen[key] = true

				if _, ok := s.Get(key); ok {
					_ = s.Save(key, ext, nil, m.Source, a.URL)
					res.Updated++
					continue
				}
				if err := s.Save(key, ext, data, m.Source, a.URL); err != nil {
					res.Skipped++
					continue
				}
				res.Added++
				if strings.HasSuffix(strings.ToLower(ext), ".gif") {
					res.Animated++
				}
			}
		}
	}
	return res, nil
}

func isAnimated(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".gif" || ext == ".webp"
}

// fileKey 读文件算 md5，并推断扩展名。
func fileKey(path string) (string, string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", err
	}
	ext := filepath.Ext(path)
	return HashKey(data), normalizeExt(ext), nil
}

// Clear 清空表情库（图片缓存一并删除）。
func (s *Store) Clear() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.db.Exec(`delete from sticker;`); err != nil {
		return err
	}
	entries, err := os.ReadDir(s.imgDir)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		_ = os.Remove(filepath.Join(s.imgDir, e.Name()))
	}
	return nil
}
