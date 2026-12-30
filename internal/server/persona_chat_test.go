package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/chenz/chat-analyze/internal/ai"
	"github.com/chenz/chat-analyze/internal/app"
	"github.com/chenz/chat-analyze/internal/index"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestChatMinimization(t *testing.T) {
	m := ai.Model{ID: "demo", Model: "demo", BaseURL: "https://example.invalid/v1"}
	card := personaCard{Version: 1, Scope: index.PersonaScope{Account: "privateAccount", End: "2020-01-01"}, Notes: index.PersonaNotes{Style: "电话 13800138000", Words: "电影", Events: "当期原句", Phrases: "秘密短句"}}
	req := chatRequest{Question: "电影", Quotes: true}
	p := index.PersonaPreview{Samples: []index.PersonaSample{
		{Text: "电影 a@b.com", Session: "secretID"}, {Text: "周末考试"}, {Text: "电影 13800138000"}, {Text: "电影"},
	}}
	hits := p.RelatedSamples(req.Question)
	if len(hits) != 2 {
		t.Fatal(hits)
	}
	plan, err := buildChatPlan(m, card, req, nil, hits)
	if err != nil || plan.Local || !strings.Contains(plan.Payload, "历史摘录") {
		t.Fatal(plan, err)
	}
	for _, v := range []string{"13800138000", "a@b.com", "privateAccount", "secretID", "当期原句", "秘密短句"} {
		if strings.Contains(plan.Payload, v) {
			t.Fatal(plan)
		}
	}
	req.Quotes = false
	turn := chatTurn{Model: m.ID, Version: 1, Provider: plan.Provider, Quotes: true, Answer: "secret"}
	plan, err = buildChatPlan(m, card, req, []chatTurn{turn}, nil)
	if err != nil || plan.Context != 0 || strings.Contains(plan.Payload, "secret") {
		t.Fatal(plan)
	}
	turn.Quotes = false
	plan, err = buildChatPlan(m, card, req, []chatTurn{turn, turn, turn, turn}, nil)
	if err != nil || plan.Context != 3 {
		t.Fatal(plan)
	}
	m.BaseURL = "http://example.invalid/v1"
	if _, err = buildChatPlan(m, card, req, nil, nil); err == nil {
		t.Fatal("insecure provider")
	}
}
func TestPersonaStream(t *testing.T) {
	root := t.TempDir()
	for _, k := range []string{"APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "HOME"} {
		t.Setenv(k, root)
	}
	svc, err := app.New(app.Config{DataRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	var calls atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		b, _ := io.ReadAll(r.Body)
		if bytes.Contains(b, []byte("tools")) || bytes.Contains(b, []byte("绝密原文")) {
			t.Error("context leak")
		}
		if bytes.Contains(b, []byte("失败")) {
			http.Error(w, "privateError", 503)
			return
		}
		if bytes.Contains(b, []byte("超时")) {
			<-r.Context().Done()
			return
		}
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"模拟回答\"}}]}\n\ndata: [DONE]\n\n")
	}))
	defer mock.Close()
	s := New(svc, nil)
	m := ai.Model{ID: "mock", Model: "test", BaseURL: mock.URL}
	if _, err := svc.Assistant().Store().Upsert(m, ""); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 32)
	if err := writePersonas(filepath.Join(root, ".personas.json"), []personaCard{{ID: id, Version: 1, Notes: index.PersonaNotes{Events: "绝密原文"}}}); err != nil {
		t.Fatal(err)
	}
	req := chatRequest{ID: id, Version: 1, Model: m.ID, Question: "问题"}
	post := func(action string, code int) string {
		t.Helper()
		req.Action = action
		b, _ := json.Marshal(req)
		r := httptest.NewRequest("POST", "/api/personas/chat", bytes.NewReader(b))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	prepare := func() {
		var plan chatPlan
		if err := json.Unmarshal([]byte(post("prepare", 200)), &plan); err != nil {
			t.Fatal(err)
		}
		req.Ticket = plan.Ticket
	}
	post("send", 409)
	prepare()
	req.Question = "不同内容"
	post("send", 409)
	if calls.Load() != 0 {
		t.Fatal("sent without consent")
	}
	prepare()
	if !strings.Contains(post("send", 200), "模拟回答") {
		t.Fatal("missing stream")
	}
	post("send", 409)
	req.Retry = true
	prepare()
	post("send", 200)
	if strings.Count(post("history", 200), "模拟回答") != 1 {
		t.Fatal("duplicated retry")
	}
	req.Retry = false
	req.Question = "失败"
	prepare()
	if out := post("send", 200); !strings.Contains(out, "error") || strings.Contains(out, "privateError") || calls.Load() != 3 {
		t.Fatal(out, calls.Load())
	}
	client := ai.NewClient(m, "")
	client.HTTP.Timeout = 100 * time.Millisecond
	r := httptest.NewRequest("POST", "/", nil)
	w := httptest.NewRecorder()
	s.streamPersona(w, r, client, req, nil, chatPlan{Payload: "超时"})
	if !strings.Contains(w.Body.String(), "超时") {
		t.Fatal(w.Body)
	}
	ctx, cancel := context.WithCancel(r.Context())
	cancel()
	s.streamPersona(httptest.NewRecorder(), r.WithContext(ctx), client, req, nil, chatPlan{})
	if strings.Count(post("history", 200), "模拟回答") != 1 {
		t.Fatal("lost history")
	}
	post("clear", 200)
	if _, err := os.Stat(s.chatPath(id)); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}
