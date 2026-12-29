package server

import (
	"github.com/chenz/chat-analyze/internal/app"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPersonaManagement(t *testing.T) {
	root := t.TempDir()
	for _, key := range []string{"APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "HOME"} {
		t.Setenv(key, root)
	}
	svc, err := app.New(app.Config{DataRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	path := filepath.Join(root, ".personas.json")
	if err := writePersonas(path, []personaCard{{ID: "1", Name: "old", Version: 1}, {ID: "2", Name: "another", Version: 1}}); err != nil {
		t.Fatal(err)
	}
	post := func(body string, status int) string {
		r := httptest.NewRequest("POST", "/api/personas", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		New(svc, nil).Handler().ServeHTTP(w, r)
		if w.Code != status {
			t.Fatal(w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	post(`{"action":"preview","card":{"scope":{"source":"..","account":"bad"}}}`, 400)
	post(`{"action":"edit","card":{"id":"1","version":1,"name":"updated"}}`, 200)
	post(`{"action":"delete","card":{"id":"1","version":1}}`, 409)
	post(`{"action":"delete","card":{"id":"1","version":2}}`, 200)
	b, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(b), "another") || strings.Contains(string(b), "updated") {
		t.Fatal(string(b), err)
	}
}
