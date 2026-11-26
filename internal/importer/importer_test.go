package importer

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/model"
)

func TestParseFormat(t *testing.T) {
	text := "\ufeff```text\n" +
		"#chat-analyze v1\n" +
		"#session: 测试会话\n" +
		"#self\t陈增\n" +
		"#more\n" +
		"time\tsender\ttext\n" +
		"2026-11-20 09:00:00\t张三\t第一行\\n换行\\t制表\n" +
		"> 2026/11/20 09:01\t陈增\t[图片]\n" +
		"| 2026-11-20 09:02:00 | 系统 | 对方撤回了一条消息 |\n" +
		"| --- | --- | --- |\n" +
		"这一行不是消息\n" +
		"```\n"

	parsed, err := Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Meta.Session != "测试会话" || parsed.Meta.Self != "陈增" {
		t.Fatalf("头部解析错误: %+v", parsed.Meta)
	}
	if len(parsed.Messages) != 3 {
		t.Fatalf("消息数 %d，期望 3", len(parsed.Messages))
	}
	if len(parsed.Skipped) != 1 || parsed.Skipped[0] != 11 {
		t.Fatalf("坏行记录错误: %+v", parsed.Skipped)
	}

	first := parsed.Messages[0]
	if first.Text != "第一行\n换行\t制表" {
		t.Fatalf("转义未还原: %q", first.Text)
	}
	if parsed.Messages[1].Kind != model.KindImage {
		t.Fatalf("占位符未映射为图片: %+v", parsed.Messages[1])
	}
	if parsed.Messages[2].Kind != model.KindSystem {
		t.Fatalf("系统消息类型错误: %+v", parsed.Messages[2])
	}
}

func TestMergeDedupAndSelf(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "dingtalk", "demo")

	base := time.Date(2026, 11, 20, 9, 0, 0, 0, time.Local)
	w, err := archive.NewWriter(dir, archive.Manifest{
		Source: "dingtalk", Account: "demo", DisplayName: "钉钉 demo", Full: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.WriteSession(model.Session{
		ID: "cid1", Name: "测试会话", Type: model.SessionPrivate,
		LastAt: base, Messages: 2,
	}); err != nil {
		t.Fatal(err)
	}
	baseMsgs := []model.Message{
		{ID: "dt-1", SessionID: "cid1", Seq: base.UnixMilli(), SentAt: base,
			SenderName: "张三", Kind: model.KindText, Text: "第一条消息"},
		{ID: "dt-2", SessionID: "cid1", Seq: base.Add(time.Minute).UnixMilli(),
			SentAt: base.Add(time.Minute), SenderName: "陈增", IsSelf: true,
			Kind: model.KindText, Text: "我的回复"},
	}
	for _, m := range baseMsgs {
		if err := w.WriteMessage(m); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.Commit(); err != nil {
		t.Fatal(err)
	}

	text := "#chat-analyze v1\n#session\t测试会话\n#self\t陈增\n" +
		"2026-11-20 09:00:00\t张三\t第一条消息\n" +
		"2026-11-21 10:00:00\t张三\t手机端才有的消息\n" +
		"2026-11-21 10:01:00\t陈增\t我回的\n"
	parsed, err := Parse(text)
	if err != nil {
		t.Fatal(err)
	}

	res, err := Merge(Options{Dir: dir, SessionID: "cid1", Messages: parsed.Messages})
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 2 || res.Skipped != 1 || res.SessionTotal != 4 {
		t.Fatalf("合并统计错误: %+v", res)
	}

	rd, err := archive.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if rev := rd.Manifest().Extra[archive.ImportRevisionKey]; rev != "1" {
		t.Fatalf("导入版本号未递增: %q", rev)
	}

	var total, selfCnt int
	err = rd.IterateMessages(func(m model.Message) error {
		total++
		if m.SenderName == "陈增" && m.IsSelf {
			selfCnt++
		}
		if m.Source != "dingtalk" || m.Account != "demo" {
			t.Errorf("字段未回填: %+v", m)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if total != 4 {
		t.Fatalf("合并后消息数 %d，期望 4", total)
	}
	if selfCnt != 2 {
		t.Fatalf("isSelf 标记错误：%d 条，期望 2", selfCnt)
	}

	// 重复导入必须幂等。
	res2, err := Merge(Options{Dir: dir, SessionID: "cid1", Messages: parsed.Messages})
	if err != nil {
		t.Fatal(err)
	}
	if res2.Added != 0 || res2.Skipped != 3 {
		t.Fatalf("重复导入应全部跳过: %+v", res2)
	}
}

func TestMergeRequiresSelf(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "dingtalk", "demo")
	w, err := archive.NewWriter(dir, archive.Manifest{Source: "dingtalk", Account: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.WriteSession(model.Session{ID: "cid1", Name: "匿名会话"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Commit(); err != nil {
		t.Fatal(err)
	}

	_, err = Merge(Options{
		Dir: dir, SessionID: "cid1",
		Messages: []model.Message{{SentAt: time.Now(), SenderName: "张三", Text: "你好"}},
	})
	if err == nil {
		t.Fatal("无法判断「我」是谁时必须报错，避免整段导入方向错误")
	}
}
