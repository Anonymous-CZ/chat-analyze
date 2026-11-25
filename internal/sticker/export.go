package sticker

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func modTime(it Item) (t time.Time) {
	if ts, err := time.Parse(time.RFC3339, it.UpdatedAt); err == nil {
		return ts
	}
	return time.Now()
}

// Export 把选中的表情打包成 zip 写到 w，返回写入的图片数。
//
// keys 为空表示导出全部。文件名优先用语义标签（「狗头保命.gif」比
// 「6d7cd70b.gif」有用得多），无标签时退回 key 前缀，保证可读且唯一。
func (s *Store) Export(w io.Writer, keys []string) (int, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	items, err := s.itemsLocked(keys)
	if err != nil {
		return 0, err
	}
	if len(items) == 0 {
		return 0, fmt.Errorf("没有可导出的表情")
	}

	zw := zip.NewWriter(w)
	used := map[string]bool{}
	count := 0

	for _, it := range items {
		path := filepath.Join(s.imgDir, it.Key+it.Ext)
		f, err := os.Open(path)
		if err != nil {
			continue
		}

		hdr := &zip.FileHeader{Name: fileSafeName(it), Method: zip.Deflate}
		hdr.SetModTime(modTime(it))
		fw, err := zw.CreateHeader(hdr)
		if err != nil {
			f.Close()
			return count, err
		}
		if _, err := io.Copy(fw, f); err != nil {
			f.Close()
			return count, err
		}
		f.Close()
		count++
		used[it.Key] = true
	}

	if err := zw.Close(); err != nil {
		return count, err
	}
	if count == 0 {
		return 0, fmt.Errorf("图片文件缺失，未能导出")
	}
	return count, nil
}

// itemsLocked 取要导出的条目；调用方必须已持读锁。
func (s *Store) itemsLocked(keys []string) ([]Item, error) {
	if len(keys) == 0 {
		rows, err := s.db.Query(selectCols + ` order by hits desc;`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []Item
		for rows.Next() {
			it, err := scanItem(rows)
			if err != nil {
				return nil, err
			}
			out = append(out, it)
		}
		return out, rows.Err()
	}

	out := make([]Item, 0, len(keys))
	for _, key := range keys {
		row := s.db.QueryRow(selectCols+` where key = ?;`, key)
		it, err := scanItem(row)
		if err != nil {
			continue
		}
		out = append(out, it)
	}
	return out, nil
}

func fileSafeName(it Item) string {
	base := strings.TrimSpace(it.Label)
	if base == "" {
		base = strings.TrimSpace(it.AILabel)
	}
	if base == "" {
		base = it.Key[:8]
	}
	base = sanitize(base)
	if base == "" {
		base = it.Key[:8]
	}
	// 加 key 前缀避免同名覆盖：标签可能重复，但内容 md5 不会。
	return fmt.Sprintf("%s-%s%s", base, it.Key[:6], it.Ext)
}

// sanitize 去掉 Windows 文件名非法字符，并限制长度。
func sanitize(s string) string {
	repl := strings.NewReplacer(
		"\\", "-", "/", "-", ":", "-", "*", "-", "?", "-",
		"\"", "-", "<", "-", ">", "-", "|", "-", "\n", " ", "\r", " ", "\t", " ",
	)
	s = repl.Replace(s)
	s = strings.TrimSpace(s)
	// 按 rune 截断，避免把中文切成半个字。
	r := []rune(s)
	if len(r) > 40 {
		s = string(r[:40])
	}
	return strings.Trim(s, ". ")
}
