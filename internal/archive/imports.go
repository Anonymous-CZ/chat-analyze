package archive

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/chenz/chat-analyze/internal/model"
)

// imports/ 存放「从归档外部补进来、但重导时不能丢」的消息。
//
// 为什么单独放一个目录，而不是直接写进 messages.jsonl：
//  1. 导出是整份重写（Commit 原子替换目标目录），手机端补导的消息如果混在
//     messages.jsonl 里，下一次 PC 端导出就全没了；
//  2. 补充数据与来源数据分开，重导时不需要任何合并逻辑，出问题也容易回滚。
//
// imports/messages.jsonl 由导入功能维护；导出器不需要知道它存在，
// 但 Writer.Commit 会在替换目录时把它原样保留下来。
const (
	importsDir          = "imports"
	importsFile         = "messages.jsonl"
	importsSessionsFile = "sessions.jsonl"

	// ImportRevisionKey 是 manifest.extra 里的导入版本号。
	//
	// 索引的增量指纹只看 manifest，而补充数据不改变导出时间，
	// 因此必须有一个显式的版本号，否则导入后索引不会重建。
	ImportRevisionKey = "import:rev"
)

// ImportsPath 返回归档内补充消息文件的绝对路径。
func ImportsPath(dir string) string {
	return filepath.Join(dir, importsDir, importsFile)
}

// ImportsSessionsPath 返回归档内「补充会话」文件的绝对路径。
//
// PC 端从未同步过的会话（尤其是手机端才有的）没有来源数据可挂靠，
// 只能由导入功能自己定义。它和补充消息一起放在 imports/ 下，重导时保留。
func ImportsSessionsPath(dir string) string {
	return filepath.Join(dir, importsDir, importsSessionsFile)
}

// AppendImports 把补充消息追加到 imports/messages.jsonl。
//
// 调用方负责去重与 ID 生成；这里只做格式与路径校验。
// 一次写入 + Sync，避免中途失败留下半行 JSON。
func AppendImports(dir string, msgs []model.Message) error {
	if len(msgs) == 0 {
		return nil
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	for _, m := range msgs {
		if m.ID == "" || m.SessionID == "" {
			return errors.New("补充消息缺少 ID 或 SessionID")
		}
		for i := range m.Attachments {
			if err := SafeRel(m.Attachments[i].Path); err != nil {
				return fmt.Errorf("消息 %s 附件路径非法: %w", m.ID, err)
			}
		}
		if err := enc.Encode(m); err != nil {
			return err
		}
	}

	target := ImportsPath(dir)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(buf.Bytes()); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// AppendImportedSessions 把补充会话追加到 imports/sessions.jsonl。
//
// 只收录「来源归档里根本不存在」的会话；能按名字对上的会话会直接复用来源的
// sessionId，不在这里重复定义。
func AppendImportedSessions(dir string, sessions []model.Session) error {
	if len(sessions) == 0 {
		return nil
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	for _, s := range sessions {
		if s.ID == "" || s.Name == "" {
			return errors.New("补充会话缺少 ID 或名称")
		}
		if err := enc.Encode(s); err != nil {
			return err
		}
	}

	target := ImportsSessionsPath(dir)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(buf.Bytes()); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// BumpImportRevision 递增 manifest 里的导入版本号，并原子写回。
//
// 只改 extra[import:rev]，不动其它字段：导出时间与计数仍然描述来源数据。
func BumpImportRevision(dir string) error {
	path := filepath.Join(dir, manifestFile)
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return fmt.Errorf("解析 %s 失败: %w", manifestFile, err)
	}
	if m.Extra == nil {
		m.Extra = map[string]string{}
	}
	rev, _ := strconv.Atoi(m.Extra[ImportRevisionKey])
	m.Extra[ImportRevisionKey] = strconv.Itoa(rev + 1)

	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o644); err != nil {
		return err
	}
	return replaceFile(tmp, path)
}

// replaceFile 把 tmp 改名成 dst。
//
// Windows 上 os.Rename 不能覆盖已存在文件，因此失败时删掉目标再试一次；
// manifest 很小，即便两步之间崩溃也只是丢失一次版本号，不影响消息数据。
func replaceFile(tmp, dst string) error {
	if err := os.Rename(tmp, dst); err == nil {
		return nil
	}
	if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.Rename(tmp, dst)
}

// cloneDir 把 src 目录树复制（优先硬链接）到 dst。
//
// 用在 Writer.Commit 保留 imports/：硬链接几乎不占空间，
// 且旧目录删除后新目录里的文件仍然完整。
func cloneDir(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s 不是目录", src)
	}
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if err := os.Link(p, target); err == nil {
			return nil
		}
		// 跨卷或文件系统不支持硬链接时退回复制。
		return copyFile(p, target)
	})
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	return out.Close()
}
