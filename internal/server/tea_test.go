package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/chenz/chat-analyze/internal/ai"
	"github.com/chenz/chat-analyze/internal/app"
	"github.com/chenz/chat-analyze/internal/index"
)

func TestTeaRound(t *testing.T) {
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
		b, _ := io.ReadAll(r.Body)
		n := calls.Add(1)
		if bytes.Contains(b, []byte("tools")) || bytes.Contains(b, []byte("privateSession")) {
			t.Error("data leak")
		}
		if n == 2 {
			http.Error(w, "error", 503)
			return
		}
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":\"reply%d\"}}]}\n\ndata: [DONE]\n\n", n)
	}))
	defer mock.Close()
	if _, err := svc.Assistant().Store().Upsert(ai.Model{ID: "mock", Model: "test", BaseURL: mock.URL}, ""); err != nil {
		t.Fatal(err)
	}
	a, b := strings.Repeat("a", 32), strings.Repeat("b", 32)
	cards := []personaCard{{ID: a, Version: 1, Scope: index.PersonaScope{Start: "2016-01-01", End: "2016-12-31"}, Notes: index.PersonaNotes{Style: "earlier"}}, {ID: b, Version: 1, Scope: index.PersonaScope{Start: "2024-01-01", End: "2024-12-31"}, Notes: index.PersonaNotes{Style: "later", Events: "privateSession"}}}
	if err := writePersonas(filepath.Join(root, ".personas.json"), cards); err != nil {
		t.Fatal(err)
	}
	s := New(svc, nil)
	post := func(req teaRequest, code int) string {
		t.Helper()
		data, _ := json.Marshal(req)
		r := httptest.NewRequest("POST", "/api/personas/tea", bytes.NewReader(data))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s unexpected %d %s", req.Action, w.Code, w.Body)
		}
		return w.Body.String()
	}
	var room teaRoom
	update := func(q teaRequest) {
		t.Helper()
		q.ID, q.Revision = room.ID, room.Revision
		if err := json.Unmarshal([]byte(post(q, 200)), &room); err != nil {
			t.Fatal(err)
		}
	}
	create := teaRequest{Action: "create", Topic: "主题", Members: []teaMember{{a, "mock"}, {a, "mock"}}}
	post(create, 400)
	create.Members[1].ID = b
	update(create)
	update(teaRequest{Action: "start", Question: "聊聊"})
	prepare := func(retry string) []teaPlan {
		var p []teaPlan
		if err := json.Unmarshal([]byte(post(teaRequest{Action: "prepare", ID: room.ID, Revision: room.Revision, All: true, Discuss: true, Retry: retry}, 200)), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	send := func(p teaPlan, retry string, code int) string {
		return post(teaRequest{Action: "send", ID: room.ID, Revision: p.Revision, Target: p.ID, Ticket: p.Ticket, Discuss: true, Retry: retry}, code)
	}
	plans := prepare("")
	if len(plans) != 2 || strings.Contains(plans[0].Payload, "later") || strings.Contains(plans[1].Payload, "earlier") {
		t.Fatal(plans)
	}
	send(plans[1], "", 409)
	send(plans[0], "", 200)
	send(plans[0], "", 409)
	if out := send(plans[1], "", 200); !strings.Contains(out, "error") {
		t.Fatal(out)
	}
	send(plans[1], "", 409)
	s = New(svc, nil)
	update(teaRequest{Action: "get"})
	if !room.active() || len(room.Rounds[0].Replies) != 1 {
		t.Fatal(room)
	}
	rest := prepare("")
	if len(rest) != 1 || rest[0].ID != b || strings.Contains(rest[0].Payload, "reply1") {
		t.Fatal(rest)
	}
	send(rest[0], "", 200)
	update(teaRequest{Action: "get"})
	if room.active() {
		t.Fatal("unbounded round")
	}
	update(teaRequest{Action: "start", Target: a, Question: "下一轮"})
	targeted := prepare("")
	if len(targeted) != 1 || !strings.Contains(targeted[0].Payload, "群内新交流") || !strings.Contains(targeted[0].Payload, "reply3") || strings.Contains(targeted[0].Payload, "later") {
		t.Fatal(targeted)
	}
	update(teaRequest{Action: "stop"})
	send(targeted[0], "", 409)
	retry := room.Rounds[0].Replies[0].At
	p := prepare(retry)[0]
	if strings.Contains(p.Payload, "下一轮") {
		t.Fatal(p)
	}
	send(p, retry, 200)
	update(teaRequest{Action: "get"})
	if len(room.Rounds[0].Replies) != 2 || room.Rounds[0].Replies[0].Answer != "reply4" || calls.Load() != 4 {
		t.Fatal(room)
	}
	post(teaRequest{Action: "delete", ID: room.ID, Revision: room.Revision}, 200)
	if _, err := os.Stat(s.teaPath(room.ID)); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}
