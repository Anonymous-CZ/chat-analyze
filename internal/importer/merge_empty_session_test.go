package importer

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/model"
)

// 目标会话存在但一条消息都没有时，去重用的 map 不会被预填。
// 早期版本直接写 map，会 panic: assignment to entry in nil map。
func TestMergeIntoSessionWithoutMessages(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "wechat", "demo")

	w, err := archive.NewWriter(dir, archive.Manifest{
		Source: "wechat", Account: "demo", Full: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	// 两个会话：一个空壳、一个正常带消息。
	if err := w.WriteSession(model.Session{
		ID: "s-empty", Source: "wechat", Account: "demo", Name: "空会话", Type: model.SessionPrivate,
	}); err != nil {
		t.Fatal(err)
	}
	if err := w.WriteSession(model.Session{
		ID: "s1", Source: "wechat", Account: "demo", Name: "张三", Type: model.SessionPrivate,
	}); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.Local)
	if err := w.WriteMessage(model.Message{
		ID: "m1", Source: "wechat", Account: "demo", SessionID: "s1", Seq: 1,
		SentAt: at, SenderName: "张三", Kind: model.KindText, Text: "在吗",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Commit(); err != nil {
		t.Fatal(err)
	}

	res, err := Merge(Options{
		Dir:      dir,
		SelfName: "陈增",
		Sections: []Section{{
			Meta: Meta{Session: "空会话"},
			Messages: []model.Message{{
				SentAt: at.Add(time.Hour), SenderName: "张三", Kind: model.KindText, Text: "补一条",
			}},
		}},
	})
	if err != nil {
		t.Fatalf("导入失败: %v", err)
	}
	if res.Added != 1 {
		t.Fatalf("added=%d，期望 1", res.Added)
	}
	if len(res.Sessions) != 1 || res.Sessions[0].SessionID != "s-empty" {
		t.Fatalf("会话匹配错误: %+v", res.Sessions)
	}
}

// 同一段文本重复导入必须幂等：第二次一条都不新增。
func TestMergeIsIdempotent(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "wechat", "demo")

	w, err := archive.NewWriter(dir, archive.Manifest{Source: "wechat", Account: "demo", Full: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.WriteSession(model.Session{
		ID: "s1", Source: "wechat", Account: "demo", Name: "张三", Type: model.SessionPrivate,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Commit(); err != nil {
		t.Fatal(err)
	}

	at := time.Date(2026, 11, 20, 10, 0, 0, 0, time.Local)
	sections := []Section{{
		Meta: Meta{Session: "张三"},
		Messages: []model.Message{
			{SentAt: at, SenderName: "张三", Kind: model.KindText, Text: "第一条"},
			{SentAt: at.Add(time.Minute), SenderName: "陈增", Kind: model.KindText, Text: "第二条"},
		},
	}}

	first, err := Merge(Options{Dir: dir, SelfName: "陈增", Sections: sections})
	if err != nil {
		t.Fatal(err)
	}
	if first.Added != 2 {
		t.Fatalf("第一次 added=%d，期望 2", first.Added)
	}

	second, err := Merge(Options{Dir: dir, SelfName: "陈增", Sections: sections})
	if err != nil {
		t.Fatal(err)
	}
	if second.Added != 0 || second.Skipped != 2 {
		t.Fatalf("重复导入 added=%d skipped=%d，期望 0/2", second.Added, second.Skipped)
	}
}
