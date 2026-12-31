package index

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/model"
)

type groupFixture struct {
	id, kind string
	n        int
}

func writeGroupFixture(t *testing.T, root, source, account, self string, version int, groups ...groupFixture) {
	t.Helper()
	w, err := archive.NewWriter(filepath.Join(root, source, account), archive.Manifest{Source: source, Account: account, SelfUID: self, ExportedAt: time.Unix(1700000000+int64(version), 0)})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Abort()
	for _, g := range groups {
		typ := model.SessionGroup
		if g.kind == "private" {
			typ = model.SessionPrivate
		}
		if err = w.WriteSession(model.Session{ID: g.id, Name: g.id, Type: typ}); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < g.n; i++ {
			m := model.Message{ID: fmt.Sprintf("%s-%d", g.id, i), SessionID: g.id, SenderID: "store", Kind: model.KindText,
				SentAt: time.Unix(1700000000+int64(i*3600), 0), Text: fmt.Sprintf("今日优惠券满%d减10，点击领券下单", i)}
			switch g.kind {
			case "normal":
				m.Text = "今天读书交流，大家下周再见"
			case "notice":
				m.Text = "重要通知：谨防优惠券诈骗，不要点击领券链接"
			case "self":
				if i >= g.n-1 {
					m.SenderID = self
				}
			case "active":
				if i < 8 {
					m.SenderID = self
				}
			case "empty":
				m.SenderID = ""
			case "once":
				if i == 0 {
					m.SenderID = self
				}
			case "varied":
				m.Text += string(rune(0x4e00 + i))
			case "system":
				m.Kind = model.KindSystem
			}
			if err = w.WriteMessage(m); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err = w.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestGroupFilterScopeAndOverrides(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	path := filepath.Join(root, "index", "test.db")
	open := func() *Index {
		x, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	x := open()
	defer func() { x.Close() }()
	writeGroupFixture(t, root, "wechat", "a", "me", 1, groupFixture{"同名", "once", 1700}, groupFixture{"私聊", "private", 240})
	writeGroupFixture(t, root, "wechat", "b", "self", 1, groupFixture{"同名", "normal", 240})
	writeGroupFixture(t, root, "dingtalk", "a", "", 1, groupFixture{"同名", "ad", 240})
	sync := func(skipped int) {
		st, err := x.Sync(root)
		if err != nil || st.Skipped != skipped {
			t.Fatal(st, err)
		}
	}
	sync(0)
	report := func() GroupReport {
		r, err := x.GroupReport(ctx, Filter{}, true)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := report()
	if r.Total != 3 || r.Hidden != 1 || r.HiddenMessages != 1700 || r.Include || !r.Automatic || r.Groups[0].Evidence.Self != 1 {
		t.Fatal(r)
	}
	for _, item := range r.Groups {
		if item.Session.Source == "dingtalk" && item.Evidence.Reliable {
			t.Fatal(item)
		}
	}
	check := func(messages int) {
		a, err := x.Insights(ctx, InsightsOptions{Scope: "all"})
		if err != nil || a.Messages != messages {
			t.Fatal(a.Messages, err)
		}
		ov, err := x.Overview(Filter{})
		if err != nil || ov.Messages != messages {
			t.Fatal(ov.Messages, err)
		}
		if messages == 720 && (ov.Sessions != 3 || len(ov.TopSessions) != 3) {
			t.Fatal(ov)
		}
	}
	check(720)
	sessions, err := x.Sessions(Filter{Source: "wechat", Account: "a"}, 1)
	if err != nil || len(sessions) != 1 || sessions[0].ID != "私聊" {
		t.Fatal(sessions, err)
	}
	mixed, err := x.Insights(ctx, InsightsOptions{Scope: "session", Source: "mix", SessionID: "同名"})
	if err != nil || mixed.Messages != 480 {
		t.Fatal(mixed.Messages, err)
	}
	direct, err := x.Insights(ctx, InsightsOptions{Scope: "session", Source: "wechat", Account: "a", SessionID: "同名"})
	if err != nil || direct.Messages != 1700 {
		t.Fatal(direct.Messages, err)
	}
	msgs, err := x.Messages(Filter{}, "同名", 0, 2000)
	if err != nil || len(msgs) != 480 {
		t.Fatal(len(msgs), err)
	}
	hits, err := x.Search(Filter{Source: "wechat", Account: "a"}, "优惠券", 10)
	if err != nil || len(hits) == 0 {
		t.Fatal(err)
	}
	change := func(c GroupChoice) {
		if err := x.SetGroupChoice(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	toggle := func(k string, on bool) { change(GroupChoice{Action: k, Enabled: &on}) }
	choose := func(k, account string) {
		change(GroupChoice{Source: "wechat", Account: account, ID: "同名", Action: k})
	}
	toggle("include", true)
	check(2420)
	if report().Hidden != 1 {
		t.Fatal("statistics affected list")
	}
	toggle("include", false)
	if err = x.SetGroupChoice(ctx, GroupChoice{Action: "hide", Source: "wechat", Account: "a", ID: "私聊"}); !errors.Is(err, ErrGroupChoice) {
		t.Fatal(err)
	}
	choose("keep", "a")
	check(2420)
	choose("hide", "b")
	toggle("automatic", false)
	check(2180)
	if err = x.Close(); err != nil {
		t.Fatal(err)
	}
	x = open()
	sync(3)
	if r = report(); r.Automatic || r.Hidden != 1 || r.Groups[0].Session.Account != "b" {
		t.Fatal(r)
	}
	toggle("automatic", true)
	check(2180)
	if err = x.Reset(); err != nil {
		t.Fatal(err)
	}
	sync(0)
	check(2180)
	choose("auto", "a")
	choose("auto", "b")
	check(720)
	writeGroupFixture(t, root, "wechat", "a", "me", 2, groupFixture{"同名", "normal", 240})
	sync(2)
	if report().Hidden != 0 {
		t.Fatal(report())
	}
	check(720)
}

func TestGroupFilterConservative(t *testing.T) {
	for _, s := range []string{"今天讨论优惠券", "周末大家去抢购", "本周限时购物计划"} {
		if adTemplate(s) != "" {
			t.Fatal("单个促销词不能同时充当购买线索", s)
		}
	}
	root := t.TempDir()
	x, err := Open(filepath.Join(root, "index", "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	writeGroupFixture(t, root, "wechat", "a", "me", 1,
		groupFixture{"优惠券福利群", "normal", 400}, groupFixture{"公告", "notice", 400}, groupFixture{"未知", "empty", 400},
		groupFixture{"小样本", "ad", 80}, groupFixture{"近期互动", "self", 400}, groupFixture{"常发言", "active", 400},
		groupFixture{"无重复", "varied", 400}, groupFixture{"系统", "system", 400}, groupFixture{"超市", "ad", 400})
	if _, err = x.Sync(root); err != nil {
		t.Fatal(err)
	}
	r, err := x.GroupReport(context.Background(), Filter{}, true)
	if err != nil || r.Total != 9 || r.Hidden != 1 || r.Groups[0].Session.ID != "超市" {
		t.Fatal(r, err)
	}
	// 旧索引首次升级补算，保留原始消息与 FTS。
	if _, err = x.db.Exec("delete from group_signal;delete from group_scan"); err != nil {
		t.Fatal(err)
	}
	st, err := x.Sync(root)
	if err != nil || st.Skipped != 1 || st.Messages != 0 {
		t.Fatal(st, err)
	}
	r, err = x.GroupReport(context.Background(), Filter{}, false)
	if err != nil || r.Hidden != 1 {
		t.Fatal(r, err)
	}
}
