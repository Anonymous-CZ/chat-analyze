package archive

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/chenz/chat-analyze/internal/model"
)

// MergeOptions 描述「只更新部分会话」的合并写入。
//
// 归档是整份重写的产物：全量导出会把账号目录整体替换。按会话导出如果也整份替换，
// 未选中的会话就会被当成「已删除」清掉。合并写入保留旧归档里的其它会话与消息，
// 只把 ReplaceSessions 里的会话整段换成本次导出的结果。
type MergeOptions struct {
	// Enabled 为 false 时行为与 NewWriter 完全相同。
	Enabled bool
	// ReplaceSessions 是本次要整段替换的会话 ID。
	ReplaceSessions map[string]bool
}

// NewMergeWriter 在旧归档基础上只替换指定会话，其余会话（及其附件）原样保留。
//
// 旧消息/附件通过「复制文本行 + 硬链接附件」搬到新目录：归档在同一个卷上，
// 硬链接几乎不占空间，也不会因为合并把几十万条历史消息重新写一遍。
func NewMergeWriter(target string, base Manifest, opt MergeOptions) (*Writer, error) {
	w, err := NewWriter(target, base)
	if err != nil {
		return nil, err
	}
	if !opt.Enabled {
		return w, nil
	}
	if err := w.importExisting(opt.ReplaceSessions); err != nil {
		w.Abort()
		return nil, err
	}
	return w, nil
}

func (w *Writer) importExisting(replace map[string]bool) error {
	if _, err := os.Stat(w.target); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	rd, err := Open(w.target)
	if err != nil {
		return fmt.Errorf("旧归档不可读，已停止合并: %w", err)
	}
	old := rd.Manifest()
	if old.Source != w.manifest.Source || old.Account != w.manifest.Account {
		return fmt.Errorf("旧归档来源/账号不一致：%s/%s", old.Source, old.Account)
	}
	if err := w.mergeSessions(replace); err != nil {
		return err
	}
	return w.mergeMessages(replace)
}

// mergeSessions 保留未被替换的会话行。
func (w *Writer) mergeSessions(replace map[string]bool) error {
	f, err := os.Open(filepath.Join(w.target, sessionsFile))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var s model.Session
		if err := json.Unmarshal(line, &s); err != nil {
			return fmt.Errorf("解析旧会话行失败: %w", err)
		}
		if replace[s.ID] {
			continue
		}
		if err := writeJSONLine(w.sessBuf, s); err != nil {
			return err
		}
		w.sessions++
	}
	return sc.Err()
}

// mergeMessages 保留未被替换会话的消息行，并把它们的附件硬链接到新目录。
//
// 直接复制原始 JSON 行而不是重新编码：历史消息字段可能被老版本写坏，
// 重新编码会把无法解析的部分丢掉；只需要读 sessionId 与附件路径。
func (w *Writer) mergeMessages(replace map[string]bool) error {
	f, err := os.Open(filepath.Join(w.target, messagesFile))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()

	links := map[string]bool{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 128<<10), 32<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var head struct {
			SessionID   string             `json:"sessionId"`
			Attachments []model.Attachment `json:"attachments"`
		}
		if err := json.Unmarshal(line, &head); err != nil {
			return fmt.Errorf("解析旧消息行失败: %w", err)
		}
		if replace[head.SessionID] {
			continue
		}
		if _, err := w.msgBuf.Write(line); err != nil {
			return err
		}
		if err := w.msgBuf.WriteByte('\n'); err != nil {
			return err
		}
		w.messages++
		w.attachments += len(head.Attachments)
		for _, a := range head.Attachments {
			links[a.Path] = true
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}

	for rel := range links {
		if err := linkOrCopy(w.target, w.tmp, rel); err != nil {
			return err
		}
	}
	return nil
}

// linkOrCopy 把旧归档里的附件搬到临时目录：优先硬链接，失败时退化为复制。
//
// 旧归档里的脏路径、remote/ 占位、已经搬过的文件都直接跳过——
// 附件缺失只影响预览，不应该让整次合并失败。
func linkOrCopy(oldRoot, newRoot, rel string) error {
	rel = strings.TrimSpace(filepath.ToSlash(rel))
	if rel == "" || strings.HasPrefix(rel, "remote/") {
		return nil
	}
	if err := SafeRel(rel); err != nil {
		return nil //nolint:nilerr // 旧归档里的脏路径直接跳过，不影响整次合并
	}
	src := filepath.Join(oldRoot, filepath.FromSlash(rel))
	dst := filepath.Join(newRoot, filepath.FromSlash(rel))
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	st, err := os.Stat(src)
	if err != nil || st.IsDir() {
		// 附件缺失只影响预览，不该让整次合并失败。
		return nil //nolint:nilerr // 同上
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	if err := os.Link(src, dst); err == nil {
		return nil
	}
	// 跨卷或文件系统不支持硬链接时退回复制（copyFile 会自己建目录）。
	return copyFile(src, dst)
}
