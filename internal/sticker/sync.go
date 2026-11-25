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
	Scanned int `json:"scanned"` // 扫描到的表情引用条数
	Added   int `json:"added"`   // 新入库的图片数
	Updated int `json:"updated"` // 已存在、只累加引用次数
	Skipped int `json:"skipped"` // 文件缺失或无法读取
}

// Sync 从索引里找出所有表情消息，把图片复制进表情库。
//
// 只处理 kind=sticker 的消息：这个类型由各来源适配器在解析阶段判定，
// 索引层不参与语义判断。
func (s *Store) Sync(idx *index.Index, root string) (SyncResult, error) {
	var res SyncResult

	msgs, err := idx.KindMessages(string(model.KindSticker), 0)
	if err != nil {
		return res, err
	}

	seen := map[string]bool{}
	for _, m := range msgs {
		for _, a := range m.Attachments {
			if a.Type != "sticker" && a.Type != "image" {
				continue
			}
			res.Scanned++
			rel := strings.TrimSpace(a.Path)
			if rel == "" {
				res.Skipped++
				continue
			}

			full := filepath.Join(root, m.Source, m.Account, filepath.FromSlash(rel))
			key, ext, err := fileKey(full)
			if err != nil {
				res.Skipped++
				continue
			}
			if seen[key] {
				continue
			}
			seen[key] = true

			if _, ok := s.Get(key); ok {
				// 已入库：只累加引用次数，让「用得多的表情」排在前面。
				_ = s.Save(key, ext, nil, m.Source)
				res.Updated++
				continue
			}

			data, err := os.ReadFile(full)
			if err != nil || len(data) == 0 {
				res.Skipped++
				continue
			}
			if err := s.Save(key, ext, data, m.Source); err != nil {
				res.Skipped++
				continue
			}
			res.Added++
		}
	}
	return res, nil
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
