//go:build integration

package index

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/model"
)

// CHAT_ANALYZE_WORKLOAD=1 go test -tags sqlite_fts5,integration ./internal/index -run '^TestMillionMessages$' -count=1 -v
// 冷查询重开 SQLite 连接，不清系统文件缓存。耗时仅供比较，正确性断言不依赖机器速度。
func TestMillionMessages(t *testing.T) {
	if os.Getenv("CHAT_ANALYZE_WORKLOAD") != "1" {
		t.Skip("设置 CHAT_ANALYZE_WORKLOAD=1 以生成百万条临时消息")
	}
	root := t.TempDir()
	for _, source := range []string{"wechat", "dingtalk"} {
		for _, account := range []string{"a", "b"} {
			writeWorkloadArchive(t, root, source, account)
		}
	}
	path := filepath.Join(root, "index", "workload.db")
	withIndex := func(run func(*Index)) {
		t.Helper()
		x, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := x.Close(); err != nil {
				t.Error(err)
			}
		}()
		run(x)
	}
	start := time.Now()
	withIndex(func(x *Index) {
		st, err := x.Sync(root)
		if err != nil || st.Messages != 1_000_000 || st.Sessions != 500 {
			t.Fatalf("同步结果 %+v, err=%v", st, err)
		}
	})
	elapsed := time.Since(start)
	file, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("建库（含 WAL 写回）%s，SQLite 文件 %.1f MiB", elapsed, float64(file.Size())/(1<<20))

	measure := func(name string, query func(*Index)) {
		t.Helper()
		withIndex(func(x *Index) {
			for _, mode := range []string{"冷", "暖"} {
				start := time.Now()
				query(x)
				t.Logf("%s（%s）%s", name, mode, time.Since(start))
			}
		})
	}
	ctx := context.Background()
	opts := SearchOptions{Query: "排期", Limit: 60}
	var cursor string
	for _, name := range []string{"检索首页", "检索第二页"} {
		opts.Cursor = cursor
		measure(name, func(x *Index) {
			hits, next, err := x.SearchPage(ctx, opts)
			if err != nil || len(hits) != opts.Limit || next == "" || next == opts.Cursor {
				t.Fatalf("%s 返回 %d 条，游标 %q，err=%v", name, len(hits), next, err)
			}
			cursor = next
		})
	}
	measure("全量洞察", func(x *Index) {
		stats, err := x.Insights(ctx, InsightsOptions{Scope: "all", Timezone: "UTC"})
		if err != nil || stats.Messages != 1_000_000 || stats.Sessions != 500 ||
			stats.Sources["wechat"] != 500_000 || stats.Sources["dingtalk"] != 500_000 {
			t.Fatalf("洞察消息 %d，会话 %d，平台 %v，err=%v", stats.Messages, stats.Sessions, stats.Sources, err)
		}
	})

	withIndex(func(x *Index) {
		query, args, err := x.searchSQL(opts)
		if err != nil {
			t.Fatal(err)
		}
		logWorkloadPlan(t, x, query, args...)
		for _, account := range []string{"", "a"} {
			where, args, err := x.insightsWhere(InsightsOptions{Scope: "all", Source: "wechat", Account: account,
				From: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()})
			if err != nil {
				t.Fatal(err)
			}
			logWorkloadPlan(t, x, `select min(m.sent_at),count(*) from msg m where `+where+` group by m.sent_at/?`, append(args, 3_600_000)...)
		}
	})
}

func writeWorkloadArchive(t *testing.T, root, source, account string) {
	t.Helper()
	w, err := archive.NewWriter(filepath.Join(root, source, account), archive.Manifest{Source: source, Account: account, Full: true})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Abort()
	// 平台间重复使用账号、会话名、消息 ID 与时间，检验复合键聚合。
	for i := 0; i < 125; i++ {
		id := strconv.Itoa(i)
		if err := w.WriteSession(model.Session{ID: id, Name: "会话" + id, Type: "private"}); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 250_000; i++ {
		text := "今天的工作已经完成"
		if i%100 == 0 { // 1% 命中率，四个归档共 10,000 条。
			text = "请确认项目排期"
		}
		if err := w.WriteMessage(model.Message{
			ID: strconv.Itoa(i), SessionID: strconv.Itoa(i % 125), Seq: int64(i),
			SentAt: start.Add(time.Duration(i) * 3 * time.Minute), IsSelf: i%2 == 0,
			Kind: model.KindText, Text: text,
		}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.Commit(); err != nil {
		t.Fatal(err)
	}
}

func logWorkloadPlan(t *testing.T, x *Index, query string, args ...any) {
	t.Helper()
	rows, err := x.db.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		t.Log(detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}
