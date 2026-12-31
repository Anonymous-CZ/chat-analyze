package archive

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/chenz/chat-analyze/internal/model"
)

const (
	sessionsFile  = "sessions.jsonl"
	messagesFile  = "messages.jsonl"
	manifestFile  = "manifest.json"
	attachmentsDN = "attachments"
)

// Writer 以流式方式写出一份归档。
//
// 生命周期：New → WriteSession/WriteMessage/CopyAttachment → Commit 或 Abort。
// 写入过程中全部落在 <target>.tmp-<ts> 目录，Commit 时才原子替换目标目录，
// 中途崩溃不会破坏上一次的可用归档。
type Writer struct {
	backup string
	root   string
	target string
	tmp    string

	manifest Manifest

	sessFile *os.File
	msgFile  *os.File
	sessBuf  *bufio.Writer
	msgBuf   *bufio.Writer

	sessions    int
	messages    int
	attachments int
	committed   bool
	closed      bool
}

// NewWriter 准备一个归档写入器。target 是最终目录（通常 <root>/<source>/<account>）。
func NewWriter(target string, base Manifest) (*Writer, error) {
	return newWriterAt(target, target+".tmp-"+time.Now().Format("20060102-150405.000"), base)
}
func newWriterAt(target, tmp string, base Manifest) (*Writer, error) {
	if err := SafeRel(filepath.ToSlash(base.Source)); err != nil {
		return nil, fmt.Errorf("来源标识非法: %w", err)
	}
	if err := SafeRel(filepath.ToSlash(base.Account)); err != nil {
		return nil, fmt.Errorf("账号标识非法: %w", err)
	}

	if err := os.MkdirAll(tmp, 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(tmp, attachmentsDN), 0o755); err != nil {
		return nil, err
	}

	sf, err := os.Create(filepath.Join(tmp, sessionsFile))
	if err != nil {
		return nil, err
	}
	mf, err := os.Create(filepath.Join(tmp, messagesFile))
	if err != nil {
		sf.Close()
		return nil, err
	}

	base.SchemaVersion = SchemaVersion
	base.Tool = ToolName
	if base.ToolVersion == "" {
		base.ToolVersion = "dev"
	}
	if base.ExportedAt.IsZero() {
		base.ExportedAt = time.Now()
	}

	return &Writer{
		root:     path.Dir(filepath.ToSlash(target)),
		target:   target,
		tmp:      tmp,
		manifest: base,
		sessFile: sf,
		msgFile:  mf,
		sessBuf:  bufio.NewWriterSize(sf, 64<<10),
		msgBuf:   bufio.NewWriterSize(mf, 256<<10),
	}, nil
}

// WriteSession 追加一个会话。
func (w *Writer) WriteSession(s model.Session) error {
	if s.ID == "" {
		return errors.New("会话缺少 ID")
	}
	if s.Source == "" || s.Account == "" {
		s.Source, s.Account = w.manifest.Source, w.manifest.Account
	}
	if err := writeJSONLine(w.sessBuf, s); err != nil {
		return err
	}
	w.sessions++
	return nil
}

// WriteMessage 追加一条消息，并同步维护 manifest 计数。
func (w *Writer) WriteMessage(m model.Message) error {
	if m.ID == "" || m.SessionID == "" {
		return fmt.Errorf("消息缺少 ID 或 SessionID: %+v", m.ID)
	}
	if m.Source == "" {
		m.Source = w.manifest.Source
	}
	if m.Account == "" {
		m.Account = w.manifest.Account
	}
	if m.Kind.IsZero() {
		m.Kind = model.KindOther
	}
	for i := range m.Attachments {
		if err := SafeRel(m.Attachments[i].Path); err != nil {
			return fmt.Errorf("消息 %s 附件路径非法: %w", m.ID, err)
		}
	}
	if err := writeJSONLine(w.msgBuf, m); err != nil {
		return err
	}
	w.messages++
	w.attachments += len(m.Attachments)
	return nil
}

// CopyAttachment 把来源侧的一个文件复制进归档，返回归档内相对路径。
//
// dest 应当形如 "attachments/images/ab/cd.jpg"；调用方负责分桶，避免单目录文件过多。
func (w *Writer) CopyAttachment(src, dest string) error {
	if err := SafeRel(dest); err != nil {
		return err
	}
	if !strings.HasPrefix(path.Clean(filepath.ToSlash(dest)), attachmentsDN+"/") {
		return fmt.Errorf("附件必须放在 %s/ 下: %q", attachmentsDN, dest)
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	return w.writeFileAtomic(dest, func(out *os.File) error {
		_, err := io.Copy(out, in)
		return err
	})
}

// WriteAttachmentBytes 直接用字节写入附件（媒体转码产物走这条路）。
func (w *Writer) WriteAttachmentBytes(dest string, data []byte) error {
	if err := SafeRel(dest); err != nil {
		return err
	}
	return w.writeFileAtomic(dest, func(out *os.File) error {
		_, err := out.Write(data)
		return err
	})
}

// writeFileAtomic 先写同目录临时文件，再改名覆盖目标。
//
// 合并导出会把旧附件硬链接进新目录：直接 os.Create / os.WriteFile 会截断共享的
// inode，中途失败回滚时旧归档里的附件也会被写坏。改名只替换目录项，
// 旧归档那一份仍然完整；顺带也让单个附件的写入具备原子性。
func (w *Writer) writeFileAtomic(dest string, fill func(*os.File) error) error {
	full := filepath.Join(w.tmp, filepath.FromSlash(dest))
	dir := filepath.Dir(full)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	// 未完成的附件不能随归档目录一起发布。
	if w.backup != "" {
		dir = w.tmp + ".media"
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	tmp, err := os.CreateTemp(dir, "media-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	if err := fill(tmp); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return err
	}
	if w.backup != "" {
		if err := tmp.Sync(); err != nil {
			tmp.Close()
			os.Remove(name)
			return err
		}
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, full); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}

// Dir 返回临时目录，适配器需要自行落盘时可使用。
func (w *Writer) Dir() string { return w.tmp }

// AttachmentsDir 返回临时附件根目录。
func (w *Writer) AttachmentsDir() string { return filepath.Join(w.tmp, attachmentsDN) }

// Counts 返回当前已写入的计数。
func (w *Writer) Counts() (sessions, messages, attachments int) {
	return w.sessions, w.messages, w.attachments
}

// Commit 落盘 manifest 并原子替换目标目录。
func (w *Writer) Commit() (Manifest, error) {
	if w.committed {
		return w.manifest, errors.New("归档已提交，不能重复提交")
	}
	if err := w.flushAndClose(); err != nil {
		return w.manifest, err
	}

	w.manifest.Sessions = w.sessions
	w.manifest.Messages = w.messages
	w.manifest.Attachments = w.attachments

	// 补充导入的数据不属于本次导出，必须原样带到新目录，否则重导即丢失。
	if err := w.preserveImports(); err != nil {
		return w.manifest, fmt.Errorf("保留导入数据失败: %w", err)
	}

	data, err := json.MarshalIndent(w.manifest, "", "  ")
	if err != nil {
		return w.manifest, err
	}
	if err := AtomicFile(filepath.Join(w.tmp, manifestFile), data, 0o644); err != nil {
		return w.manifest, err
	}

	if err := os.MkdirAll(filepath.Dir(w.target), 0o755); err != nil {
		return w.manifest, err
	}
	// 旧归档先挪走，替换成功后再删，避免中途失败丢数据。
	old := w.target + ".old"
	if w.backup != "" {
		old = w.backup
	}
	_ = os.RemoveAll(old)
	if _, statErr := os.Stat(w.target); statErr == nil {
		if err := os.Rename(w.target, old); err != nil {
			return w.manifest, fmt.Errorf("无法替换旧归档: %w", err)
		}
	}
	if err := os.Rename(w.tmp, w.target); err != nil {
		// 回滚：把旧归档放回去。
		_ = os.Rename(old, w.target)
		return w.manifest, fmt.Errorf("归档落盘失败: %w", err)
	}
	_ = os.RemoveAll(old)

	w.committed = true
	return w.manifest, nil
}

// Abort 丢弃本次写入（幂等）。
func (w *Writer) Abort() {
	if w.committed {
		return
	}
	_ = w.flushAndClose()
	_ = os.RemoveAll(w.tmp)
}

func (w *Writer) flushAndClose() error {
	if w.closed {
		return nil
	}
	w.closed = true
	var errs []string
	if err := w.sessBuf.Flush(); err != nil {
		errs = append(errs, err.Error())
	}
	if err := w.msgBuf.Flush(); err != nil {
		errs = append(errs, err.Error())
	}
	if err := w.sessFile.Sync(); err != nil {
		errs = append(errs, err.Error())
	}
	if err := w.msgFile.Sync(); err != nil {
		errs = append(errs, err.Error())
	}
	if err := w.sessFile.Close(); err != nil {
		errs = append(errs, err.Error())
	}
	if err := w.msgFile.Close(); err != nil {
		errs = append(errs, err.Error())
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func writeJSONLine(buf *bufio.Writer, v any) error {
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

// preserveImports 把旧归档里的 imports/ 带到本次导出的临时目录。
//
// 同时保留导入版本号：manifest 的计数仍然只描述来源数据，
// 但索引需要知道「这份归档还有补充消息」，否则导入后不会重建。
func (w *Writer) preserveImports() error {
	if data, err := os.ReadFile(filepath.Join(w.target, manifestFile)); err == nil {
		var old Manifest
		if json.Unmarshal(data, &old) == nil {
			if rev := old.Extra[ImportRevisionKey]; rev != "" {
				if w.manifest.Extra == nil {
					w.manifest.Extra = map[string]string{}
				}
				w.manifest.Extra[ImportRevisionKey] = rev
			}
		}
	}
	// 上次可能在创建硬链接后、发布目录前中断。先移除临时链接，
	// 防止复制回退路径中的 Create 截断与正式归档共享的文件。
	if w.backup != "" {
		if err := os.RemoveAll(filepath.Join(w.tmp, importsDir)); err != nil {
			return err
		}
	}
	return cloneDir(filepath.Join(w.target, importsDir), filepath.Join(w.tmp, importsDir))
}
