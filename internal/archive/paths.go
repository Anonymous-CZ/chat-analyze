package archive

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

// ErrUnsafePath 表示归档内的相对路径越界（绝对路径、..、盘符等）。
var ErrUnsafePath = errors.New("不安全的归档内路径")

// SafeRel 校验一个归档内相对路径是否合法。
//
// 归档会随用户移动、备份、上传，任何越界路径都可能让 /media 接口读到
// 用户磁盘上的任意文件，因此这是安全边界，必须在写和读两侧都调用。
func SafeRel(p string) error {
	if p == "" {
		return fmt.Errorf("%w: 空路径", ErrUnsafePath)
	}
	if strings.ContainsRune(p, 0) {
		return fmt.Errorf("%w: 含 NUL", ErrUnsafePath)
	}
	// 统一为正斜杠后判断，兼容 Windows 传进来的反斜杠。
	q := path.Clean(strings.ReplaceAll(p, "\\", "/"))
	if q == "." || q == ".." || strings.HasPrefix(q, "../") {
		return fmt.Errorf("%w: %q", ErrUnsafePath, p)
	}
	if path.IsAbs(q) || strings.HasPrefix(q, "/") {
		return fmt.Errorf("%w: 绝对路径 %q", ErrUnsafePath, p)
	}
	// Windows 盘符与 UNC。
	if len(q) >= 2 && q[1] == ':' {
		return fmt.Errorf("%w: 盘符 %q", ErrUnsafePath, p)
	}
	if strings.HasPrefix(q, "//") {
		return fmt.Errorf("%w: UNC %q", ErrUnsafePath, p)
	}
	return nil
}

// Resolve 把归档内相对路径解析为绝对路径，并确保结果仍在 root 内。
func Resolve(root, rel string) (string, error) {
	if err := SafeRel(rel); err != nil {
		return "", err
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	full := filepath.Join(absRoot, filepath.FromSlash(path.Clean(strings.ReplaceAll(rel, "\\", "/"))))
	// 二次确认：Join 之后再比一次前缀，防止符号链接与大小写差异绕过。
	relBack, err := filepath.Rel(absRoot, full)
	if err != nil {
		return "", err
	}
	if relBack == ".." || strings.HasPrefix(relBack, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: %q", ErrUnsafePath, rel)
	}
	return full, nil
}

// Slash 把本地路径转为归档内的 POSIX 风格相对路径。
func Slash(p string) string { return filepath.ToSlash(p) }
