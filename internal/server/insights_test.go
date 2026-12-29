package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/chenz/chat-analyze/internal/app"
	"github.com/chenz/chat-analyze/internal/index"
	_ "github.com/mattn/go-sqlite3"
)

func TestInsightsEndpoint(t *testing.T) {
	root := t.TempDir()
	for _, key := range []string{"APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "HOME"} {
		t.Setenv(key, root)
	}
	svc, err := app.New(app.Config{DataRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	h := New(svc, nil).Handler()
	for _, tc := range []struct {
		query string
		code  int
	}{
		{"scope=all&timezone=Asia%2FShanghai", 200},
		{"scope=session&source=mix&session=test", 200},
		{"scope=all&account=abc", 400},
		{"scope=session&source=wechat&session=abc", 400},
		{"scope=all&from=abc", 400},
		{"scope=all&to=1&from=2", 400},
		{"scope=all&source=%zz", 400},
		{"scope=all&scope=session", 400},
	} {
		r := httptest.NewRequest(http.MethodGet, "/api/insights?"+tc.query, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Errorf("%s: %d %s", tc.query, w.Code, w.Body.String())
			continue
		}
		if w.Code == http.StatusOK {
			var got index.Insights
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.TopSessions == nil || got.Senders == nil || got.Daily == nil {
				t.Fatalf("空数据契约错误 %s, %v", w.Body.String(), err)
			}
		}
	}
}
