package index

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/model"
)

// 旧版 4.x 归档里同一个 id 可能对应两条不同消息（跨分片 local_id 相同）。
// 索引必须把它们都留下，否则界面会少消息。
func TestDuplicateMessageIDsAreKept(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "wechat", "demo")
	w, err := archive.NewWriter(target, archive.Manifest{
		Source: "wechat", Account: "demo", Full: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-time.Hour)
	if err := w.WriteSession(model.Session{
		ID: "s1", Source: "wechat", Account: "demo", Name: "张三", LastAt: at, Messages: 2,
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := w.WriteMessage(model.Message{
			ID: "Msg_dup-1", Source: "wechat", Account: "demo", SessionID: "s1",
			Seq: int64(i), SentAt: at.Add(time.Duration(i) * time.Minute),
			Kind: model.KindText, Text: fmt.Sprintf("第%d条", i),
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
	if _, err := idx.Sync(root); err != nil {
		t.Fatal(err)
	}

	msgs, err := idx.Messages(Filter{Source: "wechat", Account: "demo"}, "s1", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 2 {
		t.Fatalf("索引里有 %d 条消息，期望 2 条（不能互相覆盖）", len(msgs))
	}
	if msgs[0].ID == msgs[1].ID {
		t.Fatalf("重复 id 未去重: %q", msgs[0].ID)
	}
	if msgs[0].Text != "第0条" || msgs[1].Text != "第1条" {
		t.Fatalf("消息内容错乱: %+v", msgs)
	}
}
