package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	_ "github.com/mattn/go-sqlite3"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/index"
	"github.com/chenz/chat-analyze/internal/model"
)

func scopeFixture(t *testing.T, at time.Time) *index.Index {
	t.Helper()
	root := t.TempDir()
	for _, origin := range []struct{ source, account, text string }{
		{"wechat", "main", "授权"}, {"wechat", "second", "越界账号"}, {"dingtalk", "main", "越界平台"},
	} {
		w, err := archive.NewWriter(filepath.Join(root, origin.source, origin.account), archive.Manifest{
			Source: origin.source, Account: origin.account, Full: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range []model.Session{
			{ID: "s1", Name: "同名", LastAt: at, Messages: 2},
			{ID: "s2", Name: "越界会话", LastAt: at, Messages: 1},
		} {
			s.Source, s.Account = origin.source, origin.account
			if err := w.WriteSession(s); err != nil {
				t.Fatal(err)
			}
		}
		for i, item := range []struct {
			sid, text string
			when      time.Time
		}{
			{"s1", origin.text, at}, {"s1", "越界日期", at.Add(-time.Millisecond)}, {"s2", "越界会话", at},
		} {
			if err := w.WriteMessage(model.Message{
				ID: fmt.Sprint(i + 1), Source: origin.source, Account: origin.account, SessionID: item.sid,
				Kind: model.KindText, Text: "匹配" + item.text, SentAt: item.when,
			}); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := w.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	idx, err := index.Open(filepath.Join(root, "index", "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = idx.Close() })
	if _, err := idx.Sync(root); err != nil {
		t.Fatal(err)
	}
	return idx
}

func TestAgentEnforcesRequestScope(t *testing.T) {
	at := time.Date(2026, 1, 1, 23, 59, 59, 999000000, time.UTC)
	idx := scopeFixture(t, at)
	store, err := NewStore(filepath.Join(t.TempDir(), "models.json"))
	if err != nil {
		t.Fatal(err)
	}
	a := &Assistant{idx: idx, store: store}
	var req AnalyzeRequest
	if err := json.Unmarshal([]byte(`{"mode":"agent","scope":"session","timezone":"UTC","source":"wechat","account":"main","sessionId":"s1"}`), &req); err != nil {
		t.Fatal(err)
	}
	req.From, req.To = at.UnixMilli(), at.UnixMilli()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []Message `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if len(body.Messages) == 2 {
			if !strings.Contains(body.Messages[0].Content, "消息 1 条") {
				t.Error("首轮请求缺少范围内全量摘要")
			}
			for i, call := range []struct{ name, args string }{
				{"list_sessions", `{}`}, {"search_messages", `{"query":"匹配"}`},
				{"fetch_messages", `{"sessionId":"S1","from":"2025-12-01","to":"2026-01-01"}`},
				{"stats", `{}`}, {"fetch_messages", `{"sessionId":"s2"}`},
				{"search_messages", `{"query":"匹配","sessionId":"s2"}`},
			} {
				fmt.Fprintf(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":%d,"id":"c%d","function":{"name":%q,"arguments":%q}}]}}]}`+"\n\n", i, i, call.name, call.args)
			}
		} else {
			want := []string{"同名", "匹配授权", "匹配授权", "消息 1 条", "工具执行失败", "工具执行失败"}
			if len(body.Messages) != 3+len(want) {
				t.Errorf("收到 %d 条消息", len(body.Messages))
				return
			}
			for i, msg := range body.Messages[3:] {
				if strings.Contains(msg.Content, "越界") || !strings.Contains(msg.Content, want[i]) {
					t.Errorf("%s 请求范围错误: %s", msg.Name, msg.Content)
				}
			}
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\n")
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()
	client := NewClient(Model{BaseURL: srv.URL, Model: "test"}, "test")
	var answer string
	if err := a.runAgent(context.Background(), client, req, "test", func(e Event) {
		if e.Type == "delta" {
			answer += e.Text
		}
	}); err != nil {
		t.Fatal(err)
	}
	if answer != "ok" {
		t.Fatalf("未完成多轮对话: %q", answer)
	}
}

func TestAnalysisScope(t *testing.T) {
	for _, tc := range []struct {
		name         string
		req          AnalyzeRequest
		mode, source string
	}{
		{"legacy merged", AnalyzeRequest{SessionID: "同名"}, ModeContext, "mix"},
		{"legacy global", AnalyzeRequest{Mode: ModeAgent}, ModeAgent, ""},
		{"global default", AnalyzeRequest{Scope: "all"}, ModeAgent, ""},
		{"conflicting all", AnalyzeRequest{Scope: "all", SessionID: "s1"}, "", ""},
		{"missing account", AnalyzeRequest{Scope: "session", Source: "wechat", SessionID: "s1"}, "", ""},
		{"global context", AnalyzeRequest{Scope: "all", Mode: ModeContext}, "", ""},
		{"reversed dates", AnalyzeRequest{Scope: "all", From: 2, To: 1}, "", ""},
		{"invalid timezone", AnalyzeRequest{Scope: "all", Timezone: "not/a/timezone"}, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.req.Normalize()
			if tc.mode == "" {
				if err == nil {
					t.Fatal("应拒绝无效范围")
				}
				return
			}
			if err != nil || tc.req.Mode != tc.mode || tc.req.Source != tc.source {
				t.Fatalf("解析失败: %+v, %v", tc.req, err)
			}
		})
	}
}

func TestContextUsesExactScopeAndTimezone(t *testing.T) {
	at := time.Date(2026, 1, 1, 23, 59, 59, 999000000, time.UTC)
	idx := scopeFixture(t, at)
	for _, tc := range []struct {
		name     string
		request  AnalyzeRequest
		messages int
	}{
		{"legacy merged", AnalyzeRequest{SessionID: "同名"}, 3},
		{"real", AnalyzeRequest{Scope: "session", Source: "wechat", Account: "main", SessionID: "s1"}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := tc.request
			if err := r.Normalize(); err != nil {
				t.Fatal(err)
			}
			got, err := BuildContext(idx, ContextOptions{Source: r.Source, Account: r.Account, SessionID: r.SessionID,
				Location: time.UTC, From: at, To: at, Include: AllInclude()})
			if err != nil {
				t.Fatal(err)
			}
			if got.Messages != tc.messages || !strings.Contains(got.User, "2026-01-01 23:59") || !strings.Contains(got.User, "匹配授权") ||
				strings.Contains(got.User, "越界日期") || strings.Contains(got.User, "越界会话") {
				t.Fatalf("上下文不符: %s", got.User)
			}
		})
	}
}

func TestToolMessageIncludesMatchedQuote(t *testing.T) {
	tools := analysisTools{loc: time.UTC}
	m := model.Message{Text: "好的", Quote: &model.Quote{Text: "重要关键词"}}
	if got := tools.formatMessage(m, 200); !strings.Contains(got, "重要关键词") {
		t.Fatalf("缺少命中引用: %s", got)
	}
}

func TestToolScopesAcrossPlatforms(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	idx := scopeFixture(t, at)
	ctx := context.Background()
	for _, tc := range []struct {
		name     string
		req      AnalyzeRequest
		messages int
	}{
		{"global", AnalyzeRequest{Scope: "all"}, 6},
		{"source", AnalyzeRequest{Scope: "all", Source: "wechat"}, 4},
		{"account", AnalyzeRequest{Scope: "all", Source: "wechat", Account: "main"}, 2},
		{"merged", AnalyzeRequest{Scope: "session", Source: "mix", SessionID: "同名"}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.req.From, tc.req.To = at.UnixMilli(), at.UnixMilli()
			tc.req.Timezone = "Asia/Shanghai"
			tools, err := newAnalysisTools(ctx, idx, tc.req.insightsOptions())
			if err != nil {
				t.Fatal(err)
			}
			summary, err := tools.exec(ctx, "stats", `{}`)
			if err != nil || !strings.Contains(summary, fmt.Sprintf("消息 %d 条", tc.messages)) {
				t.Fatalf("统计不符 %q %v", summary, err)
			}
			text, err := tools.exec(ctx, "search_messages", `{"query":"匹配"}`)
			if err != nil || strings.Count(text, "匹配") != tc.messages || strings.Contains(text, "越界日期") {
				t.Fatalf("检索不符 %q %v", text, err)
			}
			one, err := tools.exec(ctx, "fetch_messages", `{"sessionId":"S1","from":"2026-01-01 08:00","to":"2026-01-01 08:00"}`)
			if err != nil || strings.Count(one, "匹配") != 1 || !strings.Contains(one, "08:00") {
				t.Fatalf("会话编号不唯一 %q %v", one, err)
			}
			for _, args := range []string{`{"sessionId":"S1","from":"bad"}`, `{"sessionId":"S1","to":"2025-12-30"}`, `{"sessionId":"unknown"}`} {
				if _, err := tools.exec(ctx, "fetch_messages", args); err == nil {
					t.Fatalf("无效范围应返回错误 %s", args)
				}
			}
		})
	}
}
