package archive

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/chenz/chat-analyze/internal/model"
)

// AtomicFile 先同步临时文件，再在同一目录替换唯一可见版本。
func AtomicFile(path string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".checkpoint-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(mode); err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func AccountDir(id string) string {
	return strings.Trim(strings.Map(func(r rune) rune {
		if strings.ContainsRune(`<>:"/\|?*`, r) || r < 32 {
			return '_'
		}
		return r
	}, id), ". ")
}

func stageName(target, id string) (string, error) {
	if _, err := hex.DecodeString(id); err != nil || len(id) != 32 {
		return "", errors.New("无效的任务编号")
	}
	return target + ".tmp-" + id, nil
}

// Replace 可能在旧目录改名和发布新目录之间中断。只回滚本任务的备份。
func RecoverAccount(target, id string) (bool, error) {
	stage, err := stageName(target, id)
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(target); os.IsNotExist(err) {
		if _, err := os.Stat(stage + ".old"); err == nil {
			if err = os.Rename(stage+".old", target); err != nil {
				return false, err
			}
		} else if !os.IsNotExist(err) {
			return false, err
		}
	} else if err != nil {
		return false, err
	}
	data, err := os.ReadFile(filepath.Join(target, manifestFile))
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var m Manifest
	if err = json.Unmarshal(data, &m); err != nil {
		return false, err
	}
	if m.Extra["export:job"] != id {
		return false, nil
	}
	_ = os.RemoveAll(stage + ".old")
	discard(stage)
	return true, nil
}

func DiscardCheckpoint(target, id string) error {
	stage, err := stageName(target, id)
	if err != nil {
		return err
	}
	if _, err = RecoverAccount(target, id); err != nil {
		return err
	}
	return discard(stage)
}

// SavedProgress 读取同一批次的真实游标，任务文件可能只更新到了上一个账号。
func SavedProgress(target, id string) (sessions, offset int, err error) {
	stage, err := stageName(target, id)
	if err != nil {
		return 0, 0, err
	}
	data, err := os.ReadFile(stage + ".cursor")
	if os.IsNotExist(err) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, err
	}
	var c cursor
	if err = json.Unmarshal(data, &c); err != nil {
		return 0, 0, err
	}
	return c.Next, c.Offset, nil
}

func discard(stage string) error {
	if err := os.RemoveAll(stage + ".media"); err != nil {
		return err
	}
	if err := os.RemoveAll(stage); err != nil {
		return err
	}
	for _, suffix := range []string{".cursor", ".plan"} {
		if err := os.Remove(stage + suffix); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

type cursor struct {
	Owner                           string
	Base, Plan, Prefix              string
	SessionBytes, MessageBytes      int64
	Sessions, Messages, Attachments int
	Next, Offset                    int
	Extra                           map[string]string
}

func digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func baseDigest(target string) (string, error) {
	b, err := os.ReadFile(filepath.Join(target, manifestFile))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return digest(b), nil
}

func (c *cursor) save(w *Writer) error {
	if err := w.sessBuf.Flush(); err != nil {
		return err
	}
	if err := w.msgBuf.Flush(); err != nil {
		return err
	}
	for _, f := range []*os.File{w.sessFile, w.msgFile} {
		if err := f.Sync(); err != nil {
			return err
		}
	}
	var err error
	if c.SessionBytes, err = w.sessFile.Seek(0, io.SeekCurrent); err != nil {
		return err
	}
	if c.MessageBytes, err = w.msgFile.Seek(0, io.SeekCurrent); err != nil {
		return err
	}
	c.Sessions, c.Messages, c.Attachments = w.Counts()
	c.Extra = w.manifest.Extra
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return AtomicFile(w.tmp+".cursor", b, 0600)
}

func reopen(path string, n int64) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err == nil && (n < 0 || info.Size() < n) {
		err = errors.New("断点文件不完整")
	}
	if err == nil {
		err = f.Truncate(n)
	}
	if err == nil {
		_, err = f.Seek(n, io.SeekStart)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// 固定会话清单。只在恢复时重读当前会话的前缀，校验通过前不会追加消息。
func resumeWriter(target string, base Manifest, merge MergeOptions, id string, ids []string) (*Writer, cursor, []string, error) {
	var c cursor
	if id == "" {
		w, err := NewMergeWriter(target, base, merge)
		return w, c, ids, err
	}
	stage, err := stageName(target, id)
	if err != nil {
		return nil, c, nil, err
	}
	fingerprint, err := baseDigest(target)
	if err != nil {
		return nil, c, nil, err
	}
	b, err := os.ReadFile(stage + ".cursor")
	if os.IsNotExist(err) {
		if err = discard(stage); err != nil {
			return nil, c, nil, err
		}
		base.Extra["export:job"] = id
		w, err := newWriterAt(target, stage, base)
		if err != nil {
			return nil, c, nil, err
		}
		w.backup = stage + ".old"
		if merge.Enabled {
			if err = w.importExisting(merge.ReplaceSessions); err != nil {
				w.Abort()
				return nil, c, nil, err
			}
		}
		plan, err := json.Marshal(ids)
		if err == nil {
			err = AtomicFile(stage+".plan", plan, 0600)
		}
		if err == nil {
			c.Base, c.Plan = fingerprint, digest(plan)
			c.Owner = base.Source + "\x00" + base.Account + "\x00" + base.SelfUID
			err = c.save(w)
		}
		if err != nil {
			w.Abort()
			return nil, c, nil, err
		}
		return w, c, ids, nil
	}
	if err != nil {
		return nil, c, nil, err
	}
	if err = json.Unmarshal(b, &c); err != nil {
		return nil, c, nil, err
	}
	plan, err := os.ReadFile(stage + ".plan")
	if err != nil {
		return nil, c, nil, err
	}
	if c.Owner != base.Source+"\x00"+base.Account+"\x00"+base.SelfUID || c.Base != fingerprint || digest(plan) != c.Plan || json.Unmarshal(plan, &ids) != nil || c.Next < 0 || c.Next > len(ids) || c.Offset < 0 {
		return nil, c, nil, errors.New("原归档或断点已变化，停止覆盖，请取消后重新导出")
	}
	for k, v := range c.Extra {
		base.Extra[k] = v
	}
	base.SchemaVersion = SchemaVersion
	base.Tool = ToolName
	base.Extra["export:job"] = id
	sf, err := reopen(filepath.Join(stage, sessionsFile), c.SessionBytes)
	if err != nil {
		return nil, c, nil, err
	}
	mf, err := reopen(filepath.Join(stage, messagesFile), c.MessageBytes)
	if err != nil {
		sf.Close()
		return nil, c, nil, err
	}
	w := &Writer{
		target: target, tmp: stage, backup: stage + ".old", manifest: base,
		sessions: c.Sessions, messages: c.Messages, attachments: c.Attachments,
		sessFile: sf, msgFile: mf,
		sessBuf: bufio.NewWriterSize(sf, 64<<10), msgBuf: bufio.NewWriterSize(mf, 256<<10),
	}
	if err = c.save(w); err != nil {
		w.flushAndClose()
		return nil, c, nil, err
	}
	return w, c, ids, nil
}

const checkpointBatch = 256

type SessionExport struct {
	Sessions []model.Session
	Read     func(string, func(model.Message) error) error
	Process  func(*Writer, []model.Message) error
	Progress func(model.Progress)
}

// WriteSessions 只在整批附件和有序消息全部写完后推进游标。未提交的尾部在重开时截断。
func (x SessionExport) WriteSessions(ctx context.Context, target string, base Manifest, merge MergeOptions, o model.ExportOptions) (*Manifest, error) {
	ids := make([]string, 0, len(x.Sessions))
	byID := make(map[string]model.Session, len(x.Sessions))
	for _, s := range x.Sessions {
		if _, ok := byID[s.ID]; ok {
			return nil, errors.New("会话编号重复")
		}
		ids = append(ids, s.ID)
		byID[s.ID] = s
	}
	if base.Extra == nil {
		base.Extra = map[string]string{}
	}
	w, c, ids, err := resumeWriter(target, base, merge, o.JobID, ids)
	if err != nil {
		return nil, err
	}
	defer func() {
		if o.JobID == "" {
			w.Abort()
		} else {
			_ = w.flushAndClose()
		}
	}()
	boundary := func(save bool) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if save && o.JobID != "" {
			if err := c.save(w); err != nil {
				return err
			}
		}
		if o.Boundary != nil {
			return o.Boundary(c.Next, len(ids), c.Offset)
		}
		return nil
	}
	if err = boundary(false); err != nil {
		return nil, err
	}
	batch := make([]model.Message, 0, checkpointBatch)
	for c.Next < len(ids) {
		id := ids[c.Next]
		ses, ok := byID[id]
		if !ok {
			return nil, fmt.Errorf("原会话 %s 已不可用，保留断点", id)
		}
		x.Progress(model.Progress{Phase: "parse", Current: c.Next + 1, Total: len(ids), Message: ses.Title()})
		hash := sha256.New()
		enc := json.NewEncoder(hash)
		seen := 0
		flush := func() error {
			if len(batch) == 0 {
				return nil
			}
			if err := boundary(false); err != nil {
				return err
			}
			if err := x.Process(w, batch); err != nil {
				return err
			}
			batch = batch[:0]
			return nil
		}
		err = x.Read(id, func(m model.Message) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if m.SessionID != id {
				return errors.New("消息会话与断点不一致")
			}
			if err := enc.Encode(m); err != nil {
				return err
			}
			seen++
			if seen <= c.Offset {
				if seen%checkpointBatch == 0 {
					if err := boundary(false); err != nil {
						return err
					}
				}
				if seen == c.Offset && hex.EncodeToString(hash.Sum(nil)) != c.Prefix {
					return errors.New("已导消息顺序或内容变化，无法安全续写，请取消后重新导出")
				}
				return nil
			}
			batch = append(batch, m)
			if len(batch) < checkpointBatch {
				return nil
			}
			if err := flush(); err != nil {
				return err
			}
			c.Offset = seen
			c.Prefix = hex.EncodeToString(hash.Sum(nil))
			return boundary(true)
		})
		if err != nil {
			return nil, err
		}
		if seen < c.Offset {
			return nil, errors.New("会话消息减少，不能安全续写")
		}
		if err = flush(); err != nil {
			return nil, err
		}
		if err = w.WriteSession(ses); err != nil {
			return nil, err
		}
		c.Next++
		c.Offset = 0
		c.Prefix = ""
		if err = boundary(true); err != nil {
			return nil, err
		}
	}
	if o.JobID != "" {
		current, err := baseDigest(target)
		if err != nil {
			return nil, err
		}
		if current != c.Base {
			return nil, errors.New("原归档在导出期间有变化，已停止提交")
		}
	}
	if o.CommitLock != nil {
		o.CommitLock.Lock()
		defer o.CommitLock.Unlock()
	}
	final, err := w.Commit()
	if err != nil {
		return nil, err
	}
	if o.JobID != "" {
		_ = discard(w.tmp)
	}
	return &final, nil
}
