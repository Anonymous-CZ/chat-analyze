package index

import (
	"path/filepath"
	"testing"
	"time"

	_ "github.com/mattn/go-sqlite3"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/model"
)

func TestSegmentKeepsHanCharsSeparated(t *testing.T) {
	got := Segment("项目排期v2群")
	for _, want := range []string{"项", "目", "排", "期", "v2", "群"} {
		if !contains(got, want) {
			t.Errorf("Segment(%q) = %q，缺少 %q", "项目排期v2群", got, want)
		}
	}
}

func TestFTSQueryQuotesAnds(t *testing.T) {
	q := FTSQuery("索引 体积")
	if q != `"索" AND "引" AND "体" AND "积"` {
		t.Fatalf("FTSQuery = %q", q)
	}
	if FTSQuery("   ") != "" {
		t.Fatal("空白输入应返回空查询")
	}
	// 语法字符必须被引号吞掉，否则 SQLite 会报语法错误。
	if got := FTSQuery(`a"b*`); contains(got, "*") != false {
		t.Fatalf("未清洗 FTS 语法字符: %q", got)
	}
}

func TestSyncAndSearch(t *testing.T) {
	root := t.TempDir()

	// 造一份最小归档：两个会话、三条消息，其中一条包含「索引」。
	target := filepath.Join(root, "wechat", "demo")
	w, err := archive.NewWriter(target, archive.Manifest{
		Source: "wechat", Account: "demo", Full: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-time.Hour)
	sessions := []model.Session{
		{ID: "s1", Source: "wechat", Account: "demo", Name: "张三", LastAt: at, Messages: 2},
		{ID: "s2", Source: "wechat", Account: "demo", Name: "李四", LastAt: at, Messages: 1},
	}
	for _, s := range sessions {
		if err := w.WriteSession(s); err != nil {
			t.Fatal(err)
		}
	}
	texts := []struct {
		sid  string
		text string
	}{{"s1", "这版方案没问题"}, {"s1", "索引体积不是问题"}, {"s2", "明天补测试用例"}}
	for i, item := range texts {
		if err := w.WriteMessage(model.Message{
			ID: "m" + string(rune('0'+i)), Source: "wechat", Account: "demo",
			SessionID: item.sid, Seq: int64(i), SentAt: at.Add(time.Duration(i) * time.Minute),
			Kind: model.KindText, Text: item.text, SenderName: "张三",
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.Commit(); err != nil {
		t.Fatal(err)
	}

	idx, err := Open(filepath.Join(root, "index", "test.fts.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()

	st, err := idx.Sync(root)
	if err != nil {
		t.Fatal(err)
	}
	if st.Archives != 1 || st.Messages != 3 {
		t.Fatalf("同步统计不符: %+v", st)
	}

	// 两字中文即可命中。
	hits, err := idx.Search(Filter{}, "索引", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 {
		t.Fatalf("检索命中 %d 条，期望 1", len(hits))
	}
	if hits[0].SessionName != "张三" {
		t.Fatalf("命中会话名错误: %q", hits[0].SessionName)
	}

	// 融合视图把两个会话都列出来。
	list, err := idx.Sessions(Filter{Source: "mix"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("融合会话 %d 个，期望 2", len(list))
	}

	// 再次同步应整段跳过（增量）。
	st2, err := idx.Sync(root)
	if err != nil {
		t.Fatal(err)
	}
	if st2.Skipped != 1 || st2.Messages != 0 {
		t.Fatalf("增量同步未跳过: %+v", st2)
	}

	ov, err := idx.Overview(Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if ov.Messages != 3 || ov.Sessions != 2 {
		t.Fatalf("概览统计错误: %+v", ov)
	}
}

func TestSyncIncludesImportedMessages(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "dingtalk", "demo")
	base := time.Date(2026, 11, 1, 9, 0, 0, 0, time.Local)

	w, err := archive.NewWriter(target, archive.Manifest{
		Source: "dingtalk", Account: "demo", Full: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.WriteSession(model.Session{
		ID: "s1", Name: "张三", LastAt: base, LastText: "PC 端消息", Messages: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if err := w.WriteMessage(model.Message{
		ID: "dt-1", SessionID: "s1", Seq: base.UnixMilli(), SentAt: base,
		Kind: model.KindText, Text: "PC 端消息", SenderName: "张三",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Commit(); err != nil {
		t.Fatal(err)
	}

	idx, err := Open(filepath.Join(root, "index", "test.fts.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	if _, err := idx.Sync(root); err != nil {
		t.Fatal(err)
	}

	later := base.Add(24 * time.Hour)
	if err := archive.AppendImports(target, []model.Message{{
		ID: "imp-1", SessionID: "s1", Seq: later.UnixMilli(), SentAt: later,
		Kind: model.KindText, Text: "手机端补的消息", SenderName: "张三",
	}}); err != nil {
		t.Fatal(err)
	}
	if err := archive.BumpImportRevision(target); err != nil {
		t.Fatal(err)
	}

	// 导入不改变导出时间，索引必须靠 import:rev 察觉并重建。
	st, err := idx.Sync(root)
	if err != nil {
		t.Fatal(err)
	}
	if st.Messages != 2 {
		t.Fatalf("导入后索引消息数 %d，期望 2", st.Messages)
	}
	hits, err := idx.Search(Filter{}, "手机端", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 {
		t.Fatalf("补充消息未进全文索引：命中 %d 条", len(hits))
	}

	list, err := idx.Sessions(Filter{Source: "dingtalk"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Messages != 2 || list[0].LastText != "手机端补的消息" {
		t.Fatalf("会话摘要未按补充消息回填: %+v", list)
	}
}

func TestSyncDerivesWeChatSelfUID(t *testing.T) {
	root := t.TempDir()
	account := "wxid_demo_95d8"
	target := filepath.Join(root, "wechat", account)
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.Local)

	w, err := archive.NewWriter(target, archive.Manifest{
		Source: "wechat", Account: account, Full: true,
		// 模拟旧归档：没有 selfUid，消息里的 isSelf 全是 false。
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.WriteSession(model.Session{ID: "peer", Name: "peer"}); err != nil {
		t.Fatal(err)
	}
	msgs := []model.Message{
		{ID: "mine", SessionID: "peer", Seq: 1, SentAt: at, SenderID: "wxid_demo",
			SenderName: "陈增", Kind: model.KindText, Text: "我发的"},
		{ID: "peer", SessionID: "peer", Seq: 2, SentAt: at.Add(time.Minute), SenderID: "wxid_peer",
			SenderName: "对方", Kind: model.KindText, Text: "对方发的"},
	}
	for _, m := range msgs {
		if err := w.WriteMessage(m); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.Commit(); err != nil {
		t.Fatal(err)
	}

	idx, err := Open(filepath.Join(root, "index", "test.fts.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	if _, err := idx.Sync(root); err != nil {
		t.Fatal(err)
	}

	list, err := idx.Messages(Filter{Source: "wechat", Account: account}, "peer", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, m := range list {
		got[m.ID] = m.IsSelf
	}
	if !got["mine"] {
		t.Fatal("微信 4.x 的本人消息未按账号目录名推断出的 selfUid 修正")
	}
	if got["peer"] {
		t.Fatal("对方消息被误判成本人")
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
