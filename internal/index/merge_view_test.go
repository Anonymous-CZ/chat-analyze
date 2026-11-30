package index

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/model"
)

// 融合视图的会话 ID 是 Title()（备注优先）。消息查询必须按「备注或会话名」反查，
// 否则有备注的微信会话（很常见）点进去会一条消息都没有。
func TestMergedViewFindsSessionsByRemark(t *testing.T) {
	root := t.TempDir()
	at := time.Now().Add(-time.Hour)

	writeTestArchive(t, filepath.Join(root, "wechat", "wxid_demo"), "wechat", "wxid_demo", []model.Session{
		{ID: "wxid_mom", Name: "王秀兰", Remark: "妈", LastAt: at},
	}, []model.Message{
		{ID: "w1", SessionID: "wxid_mom", Seq: 1, SentAt: at, Kind: model.KindText, Text: "微信消息"},
	})

	writeTestArchive(t, filepath.Join(root, "dingtalk", "demo_uid"), "dingtalk", "demo_uid", []model.Session{
		{ID: "dt-mom", Name: "老妈", Remark: "妈", LastAt: at},
	}, []model.Message{
		{ID: "d1", SessionID: "dt-mom", Seq: 1, SentAt: at, Kind: model.KindText, Text: "钉钉消息"},
	})

	idx, err := Open(filepath.Join(root, "index", "test.fts.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	if _, err := idx.Sync(root); err != nil {
		t.Fatal(err)
	}

	list, err := idx.Sessions(Filter{Source: "mix"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	var mom *model.Session
	for i := range list {
		if list[i].ID == "妈" {
			mom = &list[i]
		}
	}
	if mom == nil {
		t.Fatalf("融合列表里没有「妈」: %+v", list)
	}
	if mom.Messages != 2 {
		t.Fatalf("融合会话消息数 = %d，期望 2", mom.Messages)
	}

	msgs, err := idx.Messages(Filter{Source: "mix"}, "妈", 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 {
		t.Fatalf("融合视图按备注查到 %d 条消息，期望 2（微信 + 钉钉）", len(msgs))
	}

	// AI 上下文/VoiceText 走 RangeMessages，同样要能按备注反查。
	ranged, err := idx.RangeMessages(Filter{Source: "mix"}, "妈", 0, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(ranged) != 2 {
		t.Fatalf("RangeMessages 查到 %d 条，期望 2", len(ranged))
	}

	if got := idx.SessionTitle(Filter{Source: "mix"}, "妈"); got != "妈" {
		t.Fatalf("融合视图标题 = %q", got)
	}
}

// 只有一个来源的微信会话，在「全部」视图里也不能因为备注而消失。
func TestMergedViewSingleSourceRemark(t *testing.T) {
	root := t.TempDir()
	at := time.Now().Add(-time.Hour)
	writeTestArchive(t, filepath.Join(root, "wechat", "wxid_demo"), "wechat", "wxid_demo", []model.Session{
		{ID: "wxid_boss", Name: "李四", Remark: "老板", LastAt: at},
	}, []model.Message{
		{ID: "w1", SessionID: "wxid_boss", Seq: 1, SentAt: at, Kind: model.KindText, Text: "收到"},
	})

	idx, err := Open(filepath.Join(root, "index", "test.fts.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	if _, err := idx.Sync(root); err != nil {
		t.Fatal(err)
	}

	list, err := idx.Sessions(Filter{Source: "mix"}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != "老板" {
		t.Fatalf("融合列表 = %+v，期望 1 条 ID=老板", list)
	}
	msgs, err := idx.Messages(Filter{Source: "mix"}, "老板", 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 {
		t.Fatalf("按备注查到 %d 条消息，期望 1", len(msgs))
	}
}

func writeTestArchive(t *testing.T, target, source, account string, sessions []model.Session, messages []model.Message) {
	t.Helper()
	w, err := archive.NewWriter(target, archive.Manifest{Source: source, Account: account, Full: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sessions {
		if err := w.WriteSession(s); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range messages {
		if err := w.WriteMessage(m); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.Commit(); err != nil {
		t.Fatal(err)
	}
}
