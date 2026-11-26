package v4

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	_ "github.com/mattn/go-sqlite3"
)

func prepareAccount(t *testing.T, account string, contacts map[string][2]string) string {
	t.Helper()
	root := t.TempDir()
	dbStorage := filepath.Join(root, account, "db_storage")
	for _, d := range []string{"session", "contact", "message"} {
		if err := os.MkdirAll(filepath.Join(dbStorage, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	contactPath := filepath.Join(dbStorage, "contact", "contact.db")
	db, err := sql.Open("sqlite3", contactPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`create table contact(
		username text, alias text, remark text, nick_name text,
		small_head_url text, big_head_url text);`); err != nil {
		t.Fatal(err)
	}
	for name, info := range contacts {
		if _, err := db.Exec(
			`insert into contact(username, alias, remark, nick_name, small_head_url, big_head_url)
			 values(?,?,?,?,?,?);`, name, "", info[1], info[0], "", ""); err != nil {
			t.Fatal(err)
		}
	}

	sessionPath := filepath.Join(dbStorage, "session", "session.db")
	sdb, err := sql.Open("sqlite3", sessionPath)
	if err != nil {
		t.Fatal(err)
	}
	// SQLite 是惰性建库：不执行一条语句就不会真正创建文件。
	if _, err := sdb.Exec(`create table if not exists _dummy(x);`); err != nil {
		t.Fatal(err)
	}
	sdb.Close()

	return filepath.Join(root, account)
}

func TestResolveSelfStripsV4Suffix(t *testing.T) {
	accountDir := prepareAccount(t, "wxid_demo_95d8", map[string][2]string{
		// nickname, remark
		"wxid_demo": {"陈增", "我自己"},
	})

	r, err := Open(accountDir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	self := r.Self()
	if self.ID != "wxid_demo" {
		t.Fatalf("self.ID = %q，期望去掉 4 位后缀的 wxid_demo", self.ID)
	}
	if self.Name != "陈增" || self.Remark != "我自己" || !self.IsSelf {
		t.Fatalf("self 信息错误: %+v", self)
	}
}

func TestResolveSelfFallsBackToRealWxID(t *testing.T) {
	accountDir := prepareAccount(t, "wxid_alone_95d8", nil)

	r, err := Open(accountDir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	self := r.Self()
	if self.ID != "wxid_alone" {
		t.Fatalf("没有联系人记录时也必须使用真实 wxid，得到 %q", self.ID)
	}
}
