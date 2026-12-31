package v3

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var shardName = regexp.MustCompile(`(?i)^(media)?msg[0-9]*[.]db$`)

// DatabaseFiles 只认两个已知层级，保留相对路径。根目录优先，目录内按文件名固定顺序。
func DatabaseFiles(dir string) ([]string, error) {
	var files []string
	for _, sub := range []string{"", "Multi"} {
		entries, err := os.ReadDir(filepath.Join(dir, sub))
		if sub != "" && os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("枚举 Msg/%s 失败: %w", sub, err)
		}
		for _, e := range entries {
			if e.IsDir() || !(shardName.MatchString(e.Name()) || sub == "" && strings.EqualFold(e.Name(), "MicroMsg.db")) {
				continue
			}
			if e.Type()&os.ModeSymlink != 0 {
				return nil, fmt.Errorf("不支持链接分片 %s", e.Name())
			}
			files = append(files, filepath.Join(sub, e.Name()))
		}
	}
	return files, nil
}

func shardLabel(rel string) string { return "Msg/" + filepath.ToSlash(rel) }
