package archive

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/chenz/chat-analyze/internal/model"
)

// Reader 只读地打开一份归档。
type Reader struct {
	dir      string
	manifest Manifest

	// alias 把「补充会话 ID」映射到来源归档里同名会话的 ID。
	//
	// 场景：手机端导入时 PC 归档里还没有这个会话，于是新建了一个 imports/ 会话；
	// 之后 PC 端重新导出，来源里也有同名会话了，如果直接展示会出现两条同名会话。
	// 读取时统一改挂到来源会话上，旧导入消息自动「归位」。
	aliasOnce sync.Once
	alias     map[string]string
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

// Sessions 一次性读取全部会话：来源会话 + imports/sessions.jsonl 里的补充会话。
//
// 补充会话与来源会话同名时只保留来源的，避免 PC 端重导后出现两条同名会话。
// 会话数量级在万以下，直接全量读入内存；消息则必须流式。
func (r *Reader) Sessions() ([]model.Session, error) {
	base, err := readSessionsFile(filepath.Join(r.dir, sessionsFile), r.manifest)
	if err != nil {
		return nil, err
	}
	overlay, err := readSessionsFile(ImportsSessionsPath(r.dir), r.manifest)
	if err != nil {
		return nil, err
	}
	if len(overlay) == 0 {
		return base, nil
	}

	known := make(map[string]bool, len(base)*2)
	for _, s := range base {
		for _, k := range sessionKeys(s) {
			known[k] = true
		}
	}
	for _, s := range overlay {
		duplicate := false
		for _, k := range sessionKeys(s) {
			if known[k] {
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}
		base = append(base, s)
	}
	return base, nil
}

func readSessionsFile(name string, manifest Manifest) ([]model.Session, error) {
	f, err := os.Open(name)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	out := make([]model.Session, 0, 64)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var s model.Session
		if err := json.Unmarshal(line, &s); err != nil {
			return nil, fmt.Errorf("解析会话行失败 (%s): %w", filepath.Base(name), err)
		}
		if s.Source == "" {
			s.Source = manifest.Source
		}
		if s.Account == "" {
			s.Account = manifest.Account
		}
		out = append(out, s)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// sessionKeys 返回会话的匹配键：展示名与原始名都算，备注改过也能对上。
func sessionKeys(s model.Session) []string {
	keys := make([]string, 0, 2)
	add := func(v string) {
		v = strings.ToLower(strings.TrimSpace(v))
		if v == "" {
			return
		}
		for _, k := range keys {
			if k == v {
				return
			}
		}
		keys = append(keys, v)
	}
	add(s.Title())
	add(s.Name)
	return keys
}

// sessionAliases 计算补充会话 ID → 来源会话 ID 的映射。
// 读取失败时返回空映射：宁可多显示一条会话，也不要让消息读不出来。
func (r *Reader) sessionAliases() map[string]string {
	r.aliasOnce.Do(func() {
		base, err := readSessionsFile(filepath.Join(r.dir, sessionsFile), r.manifest)
		if err != nil {
			return
		}
		overlay, err := readSessionsFile(ImportsSessionsPath(r.dir), r.manifest)
		if err != nil {
			return
		}
		byKey := make(map[string]string, len(base)*2)
		for _, s := range base {
			for _, k := range sessionKeys(s) {
				if _, exists := byKey[k]; !exists {
					byKey[k] = s.ID
				}
			}
		}
		alias := make(map[string]string)
		for _, s := range overlay {
			for _, k := range sessionKeys(s) {
				if id, ok := byKey[k]; ok && id != s.ID {
					alias[s.ID] = id
					break
				}
			}
		}
		r.alias = alias
	})
	return r.alias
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
		// PC 端重导后同名会话以来源 ID 为准，补充消息跟着改挂。
		if id, ok := r.sessionAliases()[m.SessionID]; ok {
			m.SessionID = id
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
