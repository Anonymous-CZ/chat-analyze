package index

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/model"
)

func TestSearchPagesAndAround(t *testing.T) {
	root := t.TempDir()
	at := time.UnixMilli(1712345678901)
	for _, src := range []string{"wechat", "dingtalk"} {
		var msgs []model.Message
		for i := 0; i < 550; i++ {
			msgs = append(msgs, model.Message{ID: fmt.Sprintf("m%03d", i), SessionID: "s", Seq: int64(i), SentAt: at, Kind: model.KindText, Text: "发布计划 Test"})
		}
		msgs = append(msgs,
			model.Message{ID: "q", SessionID: "s", SentAt: at, Kind: model.KindQuote, Text: "收到", Quote: &model.Quote{Text: "<msg><title>引用内容</title></msg>"}},
			model.Message{ID: "v", SessionID: "s2", SentAt: at, Kind: model.KindVoice, VoiceText: "发布测试计划"})
		writeTestArchive(t, filepath.Join(root, src, "a"), src, "a", []model.Session{{ID: "s", Name: "群", Remark: "项目"}, {ID: "s2", Name: "项目", Remark: "私聊"}}, msgs)
	}
	idx, err := Open(filepath.Join(root, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer idx.Close()
	if _, err := idx.Sync(root); err != nil {
		t.Fatal(err)
	}
	o := SearchOptions{Query: `计划 test 发布"*`, Limit: 60}
	seen := map[string]bool{}
	for {
		hits, next, err := idx.SearchPage(context.Background(), o)
		if err != nil || len(hits) > 60 {
			t.Fatalf("page: %d, %v", len(hits), err)
		}
		for _, h := range hits {
			key := h.Source + h.Message.ID
			if seen[key] || h.SessionName != "项目" {
				t.Fatalf("unexpected hit %+v", h)
			}
			seen[key] = true
		}
		if next == "" {
			break
		}
		o.Cursor = next
	}
	if len(seen) != 1100 {
		t.Fatalf("got %d", len(seen))
	}
	f := Filter{Source: "wechat", Account: "a"}
	for _, test := range []struct {
		opts SearchOptions
		want int
	}{
		{SearchOptions{Query: "引用内容"}, 2},
		{SearchOptions{Query: "发布计划", Kind: "voice"}, 0},
		{SearchOptions{Query: "发布 计划", Kind: "voice", Filter: f, SessionID: "s2", From: at.UnixMilli(), To: at.UnixMilli()}, 1},
		{SearchOptions{Query: "发布", SessionID: "项目", Kind: "voice"}, 0},
		{SearchOptions{Query: "发布", From: at.UnixMilli() + 1}, 0},
		{SearchOptions{Query: "发布", To: at.UnixMilli() - 1}, 0},
	} {
		hits, _, err := idx.SearchPage(context.Background(), test.opts)
		if err != nil || len(hits) != test.want {
			t.Errorf("%+v: got %d, %v", test.opts, len(hits), err)
		}
	}
	if _, _, err := idx.SearchPage(context.Background(), SearchOptions{Query: "测试", Cursor: "!"}); err == nil {
		t.Fatal("invalid cursor accepted")
	}
	window, s, err := idx.MessagesAround(f, "s", "m072")
	if err != nil || len(window) != 101 || window[50].ID != "m072" || window[0].ID != "m022" || s.Remark != "项目" || s.Messages != 551 {
		t.Fatalf("window %d, session %+v, %v", len(window), s, err)
	}
	if _, _, err := idx.MessagesAround(f, "s2", "m072"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("wrong session: %v", err)
	}
	if err := os.Rename(filepath.Join(root, "wechat"), filepath.Join(root, ".removed")); err != nil {
		t.Fatal(err)
	}
	if _, err := idx.Sync(root); err != nil {
		t.Fatal(err)
	}
	if hits, err := idx.Search(Filter{}, "引用", 10); err != nil || len(hits) != 1 || hits[0].Source != "dingtalk" {
		t.Fatalf("stale hits %+v, %v", hits, err)
	}
}

func TestSearchSyncRollbackRetryAndUpgrade(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "wechat", "a")
	path := filepath.Join(root, "index.db")
	writeTestArchive(t, dir, "wechat", "a", []model.Session{{ID: "s", Name: "好友"}}, []model.Message{
		{ID: "first", SessionID: "s", Kind: model.KindText, Text: "旧消息", SentAt: time.Unix(100, 0)},
	})
	x, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if x != nil {
			x.Close()
		}
	}()
	if _, err := x.Sync(root); err != nil {
		t.Fatal(err)
	}
	if err := archive.AppendImports(dir, []model.Message{{ID: "second", SessionID: "s", Kind: model.KindQuote, Text: "回复", Quote: &model.Quote{Text: "新增引用"}, SentAt: time.Unix(200, 0)}}); err != nil {
		t.Fatal(err)
	}
	if err := archive.BumpImportRevision(dir); err != nil {
		t.Fatal(err)
	}
	// 在写入同步指纹时注入失败，验证消息和倒排索引也回滚。
	if _, err := x.db.Exec(`create trigger fail_sync before update on sync_state begin select raise(abort,'sync failed'); end`); err != nil {
		t.Fatal(err)
	}
	if _, err := x.Sync(root); err == nil {
		t.Fatal("failed sync reported success")
	}
	check := func(q string, want int) {
		t.Helper()
		hits, err := x.Search(Filter{}, q, 10)
		if err != nil || len(hits) != want {
			t.Fatalf("%q: got %d, want %d, %v", q, len(hits), want, err)
		}
	}
	check("旧消息", 1)
	check("新增引用", 0)
	if _, err := x.db.Exec(`drop trigger fail_sync`); err != nil {
		t.Fatal(err)
	}
	if st, err := x.Sync(root); err != nil || st.Messages != 2 {
		t.Fatalf("retry: %+v %v", st, err)
	}
	check("新增引用", 1)
	if _, err := x.db.Exec(`update meta set value='5' where key='schema_version'`); err != nil {
		t.Fatal(err)
	}
	if err := x.Close(); err != nil {
		t.Fatal(err)
	}
	x, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := x.Sync(root); err != nil || st.Messages != 2 {
		t.Fatalf("upgrade: %+v %v", st, err)
	}
	check("新增引用", 1)
	check("旧消息", 1)
	if st, err := x.Sync(root); err != nil || st.Skipped != 1 {
		t.Fatalf("repeat: %+v %v", st, err)
	}
}

func TestSessionBrowseMembersAndRank(t *testing.T) {
	root := t.TempDir()
	at := time.UnixMilli(1712345678901)
	for _, account := range []string{"a", "b"} {
		var msgs []model.Message
		for j, k := range []model.Kind{model.KindImage, model.KindVideo, model.KindText, model.KindFile, model.KindLink, model.KindMusic, model.KindMiniProgram, model.KindChannel} {
			msgs = append(msgs, model.Message{ID: fmt.Sprint(j), SessionID: "s", SenderID: fmt.Sprint(j % 2), SenderName: "同名", SentAt: at, Kind: k, Text: "项目计划"})
		}
		writeTestArchive(t, filepath.Join(root, "wechat", account), "wechat", account, []model.Session{{ID: "s", Name: "群", Type: model.SessionGroup}}, msgs)
	}
	x, err := Open(filepath.Join(root, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	if _, err = x.Sync(root); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	members, err := x.SearchMembers(ctx, Filter{}, "群")
	if err != nil || len(members) != 4 {
		t.Fatal(members, err)
	}
	o := SearchOptions{SessionID: "群", Kind: "visual", Member: &members[0], From: at.UnixMilli(), To: at.UnixMilli()}
	hits, _, err := x.SearchPage(ctx, o)
	if err != nil || len(hits) != 1 || hits[0].Total != 1 || hits[0].Message.Account != members[0].Account {
		t.Fatal(hits, err)
	}
	for _, order := range []string{"oldest", "rank", "recent"} {
		o = SearchOptions{SessionID: "群", Order: order, Limit: 3, Query: "项目"}
		seen := map[string]bool{}
		for {
			hits, next, err := x.SearchPage(ctx, o)
			if err != nil || len(hits) == 0 || o.Cursor == "" && hits[0].Total != 16 {
				t.Fatal(order, hits, err)
			}
			for _, h := range hits {
				k := h.Message.Account + h.Message.ID
				if seen[k] {
					t.Fatal(k)
				}
				seen[k] = true
			}
			if next == "" {
				break
			}
			o.Cursor = next
		}
		if len(seen) != 16 {
			t.Fatal(order, len(seen))
		}
	}
}
