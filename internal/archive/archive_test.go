package archive

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/chenz/chat-analyze/internal/model"
)

func TestSafeRelRejectsTraversal(t *testing.T) {
	bad := []string{
		"", "../etc/passwd", "..\\windows\\system32", "/etc/passwd",
		"C:\\Windows\\win.ini", "attachments/../../secret.txt", "a\x00b", "\\\\server\\share",
	}
	for _, p := range bad {
		if err := SafeRel(p); err == nil {
			t.Errorf("SafeRel(%q) 应该失败", p)
		}
	}

	good := []string{"attachments/images/ab/cd.jpg", "attachments\\files\\a.pdf", "manifest.json"}
	for _, p := range good {
		if err := SafeRel(p); err != nil {
			t.Errorf("SafeRel(%q) 不应失败: %v", p, err)
		}
	}
}

func TestResolveStaysInsideRoot(t *testing.T) {
	root := t.TempDir()
	if _, err := Resolve(root, "attachments/a.jpg"); err != nil {
		t.Fatalf("合法相对路径解析失败: %v", err)
	}
	if _, err := Resolve(root, "../../etc/passwd"); err == nil {
		t.Fatal("越界路径必须被拒绝")
	}
}

func TestWriterReaderRoundTrip(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "wechat", "demo")

	w, err := NewWriter(target, Manifest{
		Source: "wechat", Account: "demo", DisplayName: "演示", Full: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.Local)
	if err := w.WriteSession(model.Session{
		ID: "s1", Source: "wechat", Account: "demo", Name: "张三", LastAt: at, Messages: 2,
	}); err != nil {
		t.Fatal(err)
	}
	for i, text := range []string{"第一条消息", "第二条消息"} {
		if err := w.WriteMessage(model.Message{
			ID: "m" + string(rune('0'+i)), Source: "wechat", Account: "demo",
			SessionID: "s1", Seq: int64(i), SentAt: at.Add(time.Duration(i) * time.Minute),
			Kind: model.KindText, Text: text, SenderName: "张三",
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.WriteAttachmentBytes("attachments/images/ab/cd.png", []byte("png")); err != nil {
		t.Fatal(err)
	}

	manifest, err := w.Commit()
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Sessions != 1 || manifest.Messages != 2 {
		t.Fatalf("计数错误: %+v", manifest)
	}

	rd, err := Open(target)
	if err != nil {
		t.Fatal(err)
	}
	if rd.Manifest().SchemaVersion != SchemaVersion {
		t.Fatal("schemaVersion 未写入")
	}

	sessions, err := rd.Sessions()
	if err != nil || len(sessions) != 1 {
		t.Fatalf("会话读取失败: %v / %d", err, len(sessions))
	}

	var count int
	if err := rd.IterateMessages(func(m model.Message) error {
		count++
		if m.Source != "wechat" || m.Account != "demo" {
			t.Errorf("缺失字段未回填: %+v", m)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("消息数 %d，期望 2", count)
	}

	f, size, err := rd.OpenAttachment("attachments/images/ab/cd.png")
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if size != 3 {
		t.Fatalf("附件大小 %d，期望 3", size)
	}
}

func TestCommitPreservesImports(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "dingtalk", "demo")
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.Local)

	write := func(text string) {
		w, err := NewWriter(target, Manifest{Source: "dingtalk", Account: "demo", Full: true})
		if err != nil {
			t.Fatal(err)
		}
		if err := w.WriteSession(model.Session{ID: "s1", Name: "测试", LastAt: at}); err != nil {
			t.Fatal(err)
		}
		if err := w.WriteMessage(model.Message{
			ID: "dt-1", SessionID: "s1", Seq: at.UnixMilli(), SentAt: at,
			SenderName: "张三", Kind: model.KindText, Text: text,
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Commit(); err != nil {
			t.Fatal(err)
		}
	}

	write("PC 端消息")
	if err := AppendImports(target, []model.Message{{
		ID: "imp-1", SessionID: "s1", Seq: at.Add(time.Hour).UnixMilli(),
		SentAt: at.Add(time.Hour), SenderName: "张三", Kind: model.KindText,
		Text: "手机端补的消息",
	}}); err != nil {
		t.Fatal(err)
	}
	if err := BumpImportRevision(target); err != nil {
		t.Fatal(err)
	}

	// 模拟一次 PC 端重新导出：补充数据与版本号都必须保留。
	write("PC 端消息（重导）")

	rd, err := Open(target)
	if err != nil {
		t.Fatal(err)
	}
	if rev := rd.Manifest().Extra[ImportRevisionKey]; rev != "1" {
		t.Fatalf("重导后导入版本号丢失: %q", rev)
	}
	var texts []string
	if err := rd.IterateMessages(func(m model.Message) error {
		texts = append(texts, m.Text)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(texts) != 2 || texts[1] != "手机端补的消息" {
		t.Fatalf("重导后补充消息丢失: %v", texts)
	}
}

func TestManifestVersionGuard(t *testing.T) {
	future := Manifest{SchemaVersion: SchemaVersion + 5}
	if err := future.Validate(); err == nil {
		t.Fatal("未来版本必须被拒绝")
	}
	old := Manifest{SchemaVersion: SchemaVersion - 20}
	if err := old.Validate(); err == nil {
		t.Fatal("过旧版本必须被拒绝")
	}
	if err := (Manifest{SchemaVersion: SchemaVersion}).Validate(); err != nil {
		t.Fatalf("当前版本应通过: %v", err)
	}
}
