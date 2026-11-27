package v4

import (
	"crypto/md5"
	"database/sql"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/mattn/go-sqlite3"

	"github.com/chenz/chat-analyze/internal/model"
)

// 4.x 把同一张 Msg_ 表按时间拆到多个 message_N.db，local_id 在分片内从 1 开始。
// 消息 ID 必须带分片名，否则跨分片的相同 local_id 会互相覆盖（索引里少消息）。
func TestMessagesIDsUniqueAcrossShards(t *testing.T) {
	accountDir := prepareAccount(t, "wxid_demo_95d8", map[string][2]string{
		"wxid_demo": {"陈增", ""},
	})
	dbStorage := filepath.Join(accountDir, "db_storage")

	talker := "wxid_peer"
	sum := md5.Sum([]byte(talker))
	table := "Msg_" + hex.EncodeToString(sum[:])

	for i, createAt := range []int64{1700000000, 1700003600} {
		path := filepath.Join(dbStorage, "message", fmt.Sprintf("message_%d.db", i))
		db, err := sql.Open("sqlite3", path)
		if err != nil {
			t.Fatal(err)
		}
		stmts := []string{
			fmt.Sprintf(`create table [%s](
				local_id integer, sort_seq integer, server_id integer,
				local_type integer, real_sender_id integer, create_time integer,
				message_content blob, packed_info_data blob);`, table),
			`create table Name2Id(rowid integer primary key, user_name text);`,
		}
		for _, stmt := range stmts {
			if _, err := db.Exec(stmt); err != nil {
				db.Close()
				t.Fatal(err)
			}
		}
		// 每个分片都有 local_id=1，但其实是两条不同的消息。
		if _, err := db.Exec(fmt.Sprintf(
			`insert into [%s] values(1,?,0,1,0,?,?,null);`, table),
			createAt, createAt, []byte("分片消息")); err != nil {
			db.Close()
			t.Fatal(err)
		}
		db.Close()
	}

	r, err := Open(accountDir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	var ids []string
	if err := r.Messages(talker, func(m model.Message) error {
		ids = append(ids, m.ID)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 {
		t.Fatalf("读到 %d 条消息，期望 2 条（每个分片一条）", len(ids))
	}
	if ids[0] == ids[1] {
		t.Fatalf("跨分片消息 ID 重复: %q", ids[0])
	}
	if !strings.Contains(ids[0], "message_0") || !strings.Contains(ids[1], "message_1") {
		t.Fatalf("消息 ID 应带分片名，得到 %q / %q", ids[0], ids[1])
	}
}
