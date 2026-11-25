package dingtalk

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/chenz/chat-analyze/internal/model"

	_ "github.com/mattn/go-sqlite3"
)

func TestMessagesWithImageDoesNotDeadlock(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "dingtalk.db")
	setup, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	schema := `
create table tbuser_profile_v2(uid text, nick text, realName text, iconMediaId text);
create table tbmsg_000(cid text, mid text, contentType integer, content text, senderId text, creatorType integer, createdAt integer, recallStatus integer);
create table im_image_info(cid text, mid text, local_path text);
insert into tbmsg_000 values('c1', 'm1', 2, '{}', 'u1', 0, 1000, 0);
insert into im_image_info values('c1', 'm1', '/not/found.jpg');
`
	if _, err := setup.Exec(schema); err != nil {
		t.Fatal(err)
	}
	if err := setup.Close(); err != nil {
		t.Fatal(err)
	}

	r, err := Open(dbPath, "test", "u1")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	done := make(chan error, 1)
	go func() {
		count := 0
		err := r.Messages("c1", func(m model.Message) error {
			count++
			return nil
		})
		if err != nil {
			done <- err
			return
		}
		if count != 1 {
			done <- fmt.Errorf("got %d messages, want 1", count)
			return
		}
		done <- nil
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Messages deadlocked while loading image attachments")
	}
}

func TestConversationsUsePeerNameForPrivateChat(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "dingtalk.db")
	setup, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	schema := `
create table tbuser_profile_v2(uid integer, nick text, realName text, iconMediaId text);
create table tbconversation(cid text, type integer, title text, memberCount integer, lastModify integer, createAt integer, status integer, extension text);
insert into tbuser_profile_v2 values(698258546, '陈增', '', '');
insert into tbuser_profile_v2 values(1086046788, '徐广亮', '', '');
insert into tbuser_profile_v2 values(687044095, '文堂威', '', '');
insert into tbconversation values('698258546:1086046788', 1, '', 2, 1000, 0, 1, '');
insert into tbconversation values('687044095:698258546', 1, '687044095', 2, 1000, 0, 1, '');
`
	if _, err := setup.Exec(schema); err != nil {
		t.Fatal(err)
	}
	if err := setup.Close(); err != nil {
		t.Fatal(err)
	}

	r, err := Open(dbPath, "698258546_v2", "698258546")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	sessions, err := r.Conversations()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, s := range sessions {
		got[s.ID] = s.Name
	}
	want := map[string]string{
		"698258546:1086046788": "徐广亮",
		"687044095:698258546":  "文堂威",
	}
	for cid, name := range want {
		if got[cid] != name {
			t.Errorf("session %s name = %q, want %q", cid, got[cid], name)
		}
	}
}
