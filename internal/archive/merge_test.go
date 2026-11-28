package archive

import (
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/chenz/chat-analyze/internal/model"
)

// 按会话导出只能替换选中的会话：其它会话、消息、附件必须原样留在归档里。
func TestMergeWriterKeepsUnselectedSessions(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "wechat", "demo")
	at := time.Now().Add(-time.Hour)

	w, err := NewWriter(target, Manifest{Source: "wechat", Account: "demo", Full: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []model.Session{
		{ID: "s1", Name: "选中会话", LastAt: at},
		{ID: "s2", Name: "保留会话", LastAt: at},
	} {
		if err := w.WriteSession(s); err != nil {
			t.Fatal(err)
		}
	}
	// s1 的旧消息会被替换；s2 的消息与附件必须保留。
	if err := w.WriteMessage(model.Message{
		ID: "old-s1", SessionID: "s1", Seq: 1, SentAt: at, Kind: model.KindText, Text: "旧消息",
	}); err != nil {
		t.Fatal(err)
	}
	if err := w.WriteAttachmentBytes("attachments/files/aa/keep.txt", []byte("keep")); err != nil {
		t.Fatal(err)
	}
	if err := w.WriteMessage(model.Message{
		ID: "keep-s2", SessionID: "s2", Seq: 2, SentAt: at, Kind: model.KindFile,
		Attachments: []model.Attachment{{Type: "file", Path: "attachments/files/aa/keep.txt"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Commit(); err != nil {
		t.Fatal(err)
	}

	mw, err := NewMergeWriter(target, Manifest{Source: "wechat", Account: "demo"}, MergeOptions{
		Enabled:         true,
		ReplaceSessions: map[string]bool{"s1": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	// 构造时已经继承旧归档里未选中的会话/消息/附件。
	sessions, messages, attachments := mw.Counts()
	if sessions != 1 || messages != 1 || attachments != 1 {
		t.Fatalf("继承计数不符: sessions=%d messages=%d attachments=%d", sessions, messages, attachments)
	}

	if err := mw.WriteSession(model.Session{ID: "s1", Name: "选中会话", LastAt: at}); err != nil {
		t.Fatal(err)
	}
	if err := mw.WriteMessage(model.Message{
		ID: "new-s1", SessionID: "s1", Seq: 3, SentAt: at.Add(time.Minute), Kind: model.KindText, Text: "新消息",
	}); err != nil {
		t.Fatal(err)
	}
	final, err := mw.Commit()
	if err != nil {
		t.Fatal(err)
	}
	if final.Sessions != 2 || final.Messages != 2 || final.Attachments != 1 {
		t.Fatalf("合并后 manifest 计数不符: %+v", final)
	}

	rd, err := Open(target)
	if err != nil {
		t.Fatal(err)
	}
	list, err := rd.Sessions()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("会话数 = %d，期望 2", len(list))
	}

	var ids []string
	if err := rd.IterateMessages(func(m model.Message) error {
		ids = append(ids, m.ID)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 || ids[0] != "keep-s2" || ids[1] != "new-s1" {
		t.Fatalf("消息 = %v，期望保留 keep-s2 并写入 new-s1", ids)
	}

	f, _, err := rd.OpenAttachment("attachments/files/aa/keep.txt")
	if err != nil {
		t.Fatalf("保留会话的附件丢了: %v", err)
	}
	data, _ := io.ReadAll(f)
	f.Close()
	if string(data) != "keep" {
		t.Fatalf("附件内容 = %q", data)
	}
}

// 合并时附件是硬链接：中途写入同一路径再回滚，不能把旧归档的文件截断。
func TestMergeAbortKeepsOldAttachmentIntact(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "wechat", "demo")
	at := time.Now()

	w, err := NewWriter(target, Manifest{Source: "wechat", Account: "demo", Full: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.WriteSession(model.Session{ID: "s2", Name: "保留会话", LastAt: at}); err != nil {
		t.Fatal(err)
	}
	if err := w.WriteAttachmentBytes("attachments/files/aa/x.txt", []byte("old")); err != nil {
		t.Fatal(err)
	}
	if err := w.WriteMessage(model.Message{
		ID: "m1", SessionID: "s2", Seq: 1, SentAt: at, Kind: model.KindFile,
		Attachments: []model.Attachment{{Type: "file", Path: "attachments/files/aa/x.txt"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Commit(); err != nil {
		t.Fatal(err)
	}

	mw, err := NewMergeWriter(target, Manifest{Source: "wechat", Account: "demo"}, MergeOptions{
		Enabled:         true,
		ReplaceSessions: map[string]bool{"s1": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := mw.WriteAttachmentBytes("attachments/files/aa/x.txt", []byte("newer-and-longer")); err != nil {
		t.Fatal(err)
	}
	mw.Abort()

	rd, err := Open(target)
	if err != nil {
		t.Fatal(err)
	}
	f, _, err := rd.OpenAttachment("attachments/files/aa/x.txt")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(f)
	f.Close()
	if string(data) != "old" {
		t.Fatalf("回滚后旧归档附件被改写: %q", data)
	}
}

// 第一次按会话导出时目标目录还不存在：应退化为普通写入，不能报错。
func TestMergeWriterWithoutOldArchive(t *testing.T) {
	target := filepath.Join(t.TempDir(), "wechat", "fresh")
	w, err := NewMergeWriter(target, Manifest{Source: "wechat", Account: "fresh"}, MergeOptions{
		Enabled:         true,
		ReplaceSessions: map[string]bool{"s1": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.WriteSession(model.Session{ID: "s1", Name: "新会话"}); err != nil {
		t.Fatal(err)
	}
	if err := w.WriteMessage(model.Message{ID: "m1", SessionID: "s1", Seq: 1, Kind: model.KindText, Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	final, err := w.Commit()
	if err != nil {
		t.Fatal(err)
	}
	if final.Sessions != 1 || final.Messages != 1 {
		t.Fatalf("计数不符: %+v", final)
	}
}
