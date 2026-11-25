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

	r, err := Open(dbPath, "test")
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
