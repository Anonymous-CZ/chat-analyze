package archive

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/chenz/chat-analyze/internal/model"
)

// Reader 只读地打开一份归档。
type Reader struct {
	dir      string
	manifest Manifest
}

// Open 打开归档目录并校验版本。
func Open(dir string) (*Reader, error) {
	data, err := os.ReadFile(filepath.Join(dir, manifestFile))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("不是有效归档（缺少 %s）: %s", manifestFile, dir)
		}
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("解析 %s 失败: %w", manifestFile, err)
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return &Reader{dir: dir, manifest: m}, nil
}

// Dir 返回归档根目录。
func (r *Reader) Dir() string { return r.dir }

// Manifest 返回归档元信息。
func (r *Reader) Manifest() Manifest { return r.manifest }

// Sessions 一次性读取全部会话。
//
// 会话数量级在万以下，直接全量读入内存；消息则必须流式。
func (r *Reader) Sessions() ([]model.Session, error) {
	f, err := os.Open(filepath.Join(r.dir, sessionsFile))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	out := make([]model.Session, 0, r.manifest.Sessions)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var s model.Session
		if err := json.Unmarshal(line, &s); err != nil {
			return nil, fmt.Errorf("解析会话行失败: %w", err)
		}
		if s.Source == "" {
			s.Source = r.manifest.Source
		}
		if s.Account == "" {
			s.Account = r.manifest.Account
		}
		out = append(out, s)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// IterateMessages 流式遍历全部消息，按文件内顺序（适配器已按 Seq 升序写出）。
//
// 先读来源数据，再读 imports/messages.jsonl 里的补充消息。
// 两者不保证全局有序，消费方（索引）本来就按 sent_at 排序，不受影响。
// fn 返回 error 时立即中断并把该错误原样返回。
func (r *Reader) IterateMessages(fn func(model.Message) error) error {
	for _, file := range []string{
		filepath.Join(r.dir, messagesFile),
		ImportsPath(r.dir),
	} {
		if err := r.iterateFile(file, fn); err != nil {
			return err
		}
	}
	return nil
}

func (r *Reader) iterateFile(name string, fn func(model.Message) error) error {
	f, err := os.Open(name)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 128<<10), 32<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var m model.Message
		if err := json.Unmarshal(line, &m); err != nil {
			return fmt.Errorf("解析消息行失败 (%s): %w", filepath.Base(name), err)
		}
		if m.Source == "" {
			m.Source = r.manifest.Source
		}
		if m.Account == "" {
			m.Account = r.manifest.Account
		}
		if err := fn(m); err != nil {
			return err
		}
	}
	return sc.Err()
}

// ResolveAttachment 把消息里的相对路径解析为绝对路径，并做越界校验。
func (r *Reader) ResolveAttachment(rel string) (string, error) {
	return Resolve(r.dir, rel)
}

// OpenAttachment 打开一个附件用于读取（供 /media 服务使用）。
func (r *Reader) OpenAttachment(rel string) (io.ReadSeekCloser, int64, error) {
	full, err := r.ResolveAttachment(rel)
	if err != nil {
		return nil, 0, err
	}
	st, err := os.Stat(full)
	if err != nil {
		return nil, 0, err
	}
	if st.IsDir() {
		return nil, 0, errors.New("附件路径指向目录")
	}
	f, err := os.Open(full)
	if err != nil {
		return nil, 0, err
	}
	return f, st.Size(), nil
}
