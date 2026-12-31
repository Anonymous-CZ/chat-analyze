package index

import (
	"context"
	"github.com/chenz/chat-analyze/internal/model"
	"path/filepath"
	"testing"
	"time"
)

func TestDayTargets(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	loc, _ := time.LoadLocation("America/New_York")
	spring := time.Date(2025, 3, 9, 0, 0, 0, 0, loc)
	fall := time.Date(2025, 11, 2, 0, 0, 0, 0, loc)
	for _, account := range []string{"a", "b"} {
		var msgs []model.Message
		for j, at := range []time.Time{spring, spring.Add(time.Minute), spring.Add(time.Minute), spring.Add(23*time.Hour - time.Millisecond), spring.Add(23 * time.Hour), fall.Add(24 * time.Hour), fall.Add(25 * time.Hour)} {
			k := model.KindText
			if j == 0 {
				k = model.KindSystem
			}
			msgs = append(msgs, model.Message{ID: string(rune('a' + j)), SessionID: "s", Seq: int64(10 - j), Kind: k, SentAt: at, Text: "demo"})
		}
		writeTestArchive(t, filepath.Join(root, "wechat", account), "wechat", account, []model.Session{{ID: "s", Name: "同名", Type: model.SessionGroup}}, msgs)
	}
	x, err := Open(filepath.Join(root, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	if _, err = x.Sync(root); err != nil {
		t.Fatal(err)
	}
	o := InsightsOptions{Scope: "all", Timezone: loc.String()}
	check := func(date string, n, count int, id string) {
		t.Helper()
		targets, err := x.DayTargets(ctx, o, date)
		if err != nil || len(targets) != n || n > 0 && (targets[0].ID != id || targets[0].Messages != count) {
			t.Fatal(date, targets, err)
		}
	}
	check("2025-03-09", 2, 4, "c")
	check("2025-11-02", 2, 1, "f")
	check("2025-03-07", 0, 0, "")
	check("2999-01-01", 0, 0, "")
	if _, err := x.DayTargets(ctx, o, "2025-02-30"); err == nil {
		t.Fatal("invalid date")
	}
	o.Scope = "session"
	o.Source = "mix"
	o.SessionID = "同名"
	check("2025-03-09", 2, 4, "c")
	o.Source = "wechat"
	o.Account = "b"
	o.SessionID = "s"
	o.To = spring.UnixMilli()
	check("2025-03-09", 1, 1, "")
	check("2025-11-02", 0, 0, "")
	o.To = 0
	o.From = spring.Add(time.Hour).UnixMilli()
	check("2025-03-09", 1, 1, "d")
	if err := x.SetGroupChoice(ctx, GroupChoice{Source: "wechat", Account: "b", ID: "s", Action: "hide"}); err != nil {
		t.Fatal(err)
	}
	o = InsightsOptions{Scope: "all", Timezone: loc.String()}
	check("2025-03-09", 1, 4, "c")
}
