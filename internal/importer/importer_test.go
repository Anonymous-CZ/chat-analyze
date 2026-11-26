package importer

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/model"
)

func TestParseMultiSections(t *testing.T) {
	text := "\ufeff```text\n" +
		"#chat-analyze v1\n" +
		"#self\t陈增\n" +
		"#session: 测试会话\n" +
		"time\tsender\ttext\n" +
		"2026-11-20 09:00:00\t张三\t第一行\\n换行\\t制表\n" +
		"> 2026/11/20 09:01\t陈增\t[图片]\n" +
		"| 2026-11-20 09:02:00 | 系统 | 对方撤回了一条消息 |\n" +
		"| --- | --- | --- |\n" +
		"#session\t另一个会话\n" +
		"2026-11-21 10:00:00\t张三\t第二段\n" +
		"#session\t测试会话\n" +
		"2026-11-20 09:03:00\t张三\t同一会话续批\n" +
		"这一行不是消息\n" +
		"```\n"

	doc, err := Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Meta.Self != "陈增" {
		t.Fatalf("全局本人昵称解析错误: %+v", doc.Meta)
	}
	if len(doc.Sections) != 3 {
		t.Fatalf("分段数 %d，期望 3: %+v", len(doc.Sections), doc.Sections)
	}
	if doc.Sections[0].Meta.Session != "测试会话" || len(doc.Sections[0].Messages) != 3 {
		t.Fatalf("第一段解析错误: %+v", doc.Sections[0].Meta)
	}
	if doc.Sections[1].Meta.Session != "另一个会话" || len(doc.Sections[1].Messages) != 1 {
		t.Fatalf("第二段解析错误: %+v", doc.Sections[1].Meta)
	}
	if len(doc.BadLines) != 1 || doc.BadLines[0].Line != 14 || doc.BadLines[0].File != "" {
		t.Fatalf("坏行记录错误: %+v", doc.BadLines)
	}

	first := doc.Sections[0].Messages[0]
	if first.Text != "第一行\n换行\t制表" {
		t.Fatalf("转义未还原: %q", first.Text)
	}
	if doc.Sections[0].Messages[1].Kind != model.KindImage {
		t.Fatalf("占位符未映射为图片: %+v", doc.Sections[0].Messages[1])
	}
	if doc.Sections[0].Messages[2].Kind != model.KindSystem {
		t.Fatalf("系统消息类型错误: %+v", doc.Sections[0].Messages[2])
	}
}

func seedArchive(t *testing.T, dir string) {
	t.Helper()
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
	msgs := []model.Message{
		{ID: "dt-1", SessionID: "cid1", Seq: base.UnixMilli(), SentAt: base,
			SenderName: "张三", Kind: model.KindText, Text: "第一条消息"},
		{ID: "dt-2", SessionID: "cid1", Seq: base.Add(time.Minute).UnixMilli(),
			SentAt: base.Add(time.Minute), SenderName: "陈增", IsSelf: true,
			Kind: model.KindText, Text: "我的回复"},
	}
	for _, m := range msgs {
		if err := w.WriteMessage(m); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestMergeDedupAndSelf(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "dingtalk", "demo")
	seedArchive(t, dir)

	text := "#chat-analyze v1\n#session\t测试会话\n#self\t陈增\n" +
		"2026-11-20 09:00:00\t张三\t第一条消息\n" +
		"2026-11-21 10:00:00\t张三\t手机端才有的消息\n" +
		"2026-11-21 10:01:00\t陈增\t我回的\n"
	doc, err := Parse(text)
	if err != nil {
		t.Fatal(err)
	}

	res, err := Merge(Options{Dir: dir, SessionID: "cid1", Sections: doc.Sections})
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 2 || res.Skipped != 1 || res.Created != 0 || len(res.Sessions) != 1 {
		t.Fatalf("合并统计错误: %+v", res)
	}
	if res.Sessions[0].Total != 4 {
		t.Fatalf("会话总数错误: %+v", res.Sessions[0])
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
	res2, err := Merge(Options{Dir: dir, SessionID: "cid1", Sections: doc.Sections})
	if err != nil {
		t.Fatal(err)
	}
	if res2.Added != 0 || res2.Skipped != 3 {
		t.Fatalf("重复导入应全部跳过: %+v", res2)
	}
}

func TestMergeCreatesMissingSessions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "dingtalk", "demo")
	seedArchive(t, dir)

	text := "#chat-analyze v1\n#self\t陈增\n" +
		"#session\t测试会话\n" +
		"2026-11-21 10:00:00\t张三\t已有会话的新消息\n" +
		"#session\t手机端新会话\n" +
		"2026-11-22 08:00:00\t李四\tPC 端从没同步过\n" +
		"2026-11-22 08:01:00\t陈增\t我这边也是\n"
	doc, err := Parse(text)
	if err != nil {
		t.Fatal(err)
	}

	res, err := Merge(Options{Dir: dir, Sections: doc.Sections, CreateMissing: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.Added != 3 || res.Created != 1 || len(res.Sessions) != 2 {
		t.Fatalf("全量合并统计错误: %+v", res)
	}

	rd, err := archive.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := rd.Sessions()
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 2 {
		t.Fatalf("补充会话未出现: %+v", sessions)
	}
	var created *model.Session
	for i := range sessions {
		if sessions[i].Name == "手机端新会话" {
			created = &sessions[i]
		}
	}
	if created == nil || created.ID == "" {
		t.Fatalf("新建会话缺少 ID: %+v", sessions)
	}
	if created.LastText != "我这边也是" {
		t.Fatalf("新建会话摘要错误: %+v", created)
	}

	// 再来一次必须幂等。
	res2, err := Merge(Options{Dir: dir, Sections: doc.Sections, CreateMissing: true})
	if err != nil {
		t.Fatal(err)
	}
	if res2.Added != 0 || res2.Created != 0 {
		t.Fatalf("重复全量导入不幂等: %+v", res2)
	}
}

func TestOverlaySessionAliasesAfterReexport(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "dingtalk", "demo")
	seedArchive(t, dir)

	text := "#self\t陈增\n#session\t手机端新会话\n" +
		"2026-11-22 08:00:00\t李四\tPC 端从没同步过\n"
	doc, err := Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Merge(Options{Dir: dir, Sections: doc.Sections, CreateMissing: true}); err != nil {
		t.Fatal(err)
	}

	rd, err := archive.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := rd.Sessions()
	if err != nil {
		t.Fatal(err)
	}
	var overlayID string
	for _, s := range sessions {
		if s.Name == "手机端新会话" {
			overlayID = s.ID
		}
	}
	if overlayID == "" {
		t.Fatal("补充会话未写入")
	}

	// 模拟 PC 端重新导出：来源里现在也有同名会话，ID 与补充会话不同。
	base := time.Date(2026, 11, 20, 9, 0, 0, 0, time.Local)
	w, err := archive.NewWriter(dir, archive.Manifest{
		Source: "dingtalk", Account: "demo", Full: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []model.Session{
		{ID: "cid1", Name: "测试会话", Type: model.SessionPrivate, LastAt: base},
		{ID: "pc-new", Name: "手机端新会话", Type: model.SessionPrivate, LastAt: base},
	} {
		if err := w.WriteSession(s); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.WriteMessage(model.Message{
		ID: "dt-1", SessionID: "cid1", Seq: base.UnixMilli(), SentAt: base,
		Kind: model.KindText, Text: "第一条消息", SenderName: "张三",
	}); err != nil {
		t.Fatal(err)
	}
	if err := w.WriteMessage(model.Message{
		ID: "pc-1", SessionID: "pc-new", Seq: base.UnixMilli(), SentAt: base,
		Kind: model.KindText, Text: "PC 端补上的消息", SenderName: "李四",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Commit(); err != nil {
		t.Fatal(err)
	}

	rd2, err := archive.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	sessions, err = rd2.Sessions()
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 2 {
		t.Fatalf("重导后出现重复会话: %+v", sessions)
	}

	// 补充消息必须自动改挂到来源会话 ID 上，否则会变成孤儿消息。
	var remapped int
	err = rd2.IterateMessages(func(m model.Message) error {
		if m.SessionID == "pc-new" {
			remapped++
		}
		if m.SessionID == overlayID {
			t.Errorf("补充消息仍挂在旧会话 %s 上", overlayID)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if remapped != 2 {
		t.Fatalf("改挂后 pc-new 消息数 %d，期望 2", remapped)
	}
}

func TestMergeRequiresSelf(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "dingtalk", "demo")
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
		Dir: dir, SessionID: "cid1", CreateMissing: true,
		Sections: []Section{{Meta: Meta{Session: "匿名会话"}, Messages: []model.Message{
			{SentAt: time.Now(), SenderName: "张三", Text: "你好"},
		}}},
	})
	if err == nil {
		t.Fatal("无法判断「我」是谁时必须报错，避免整段导入方向错误")
	}
}
