package index

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	_ "github.com/mattn/go-sqlite3"
)

// 旧版本升级只 delete 行、不重建表时，新增列不会出现在已有表上，
// 后续插入会报 "table msg has no column named voice_text"。
// 这里模拟这种旧索引：版本号落后且表结构缺列，Open 必须删表重建。
func TestOpenRebuildsLegacySchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.fts.db")
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	stmts := []string{
		`create table meta(key text primary key, value text not null);`,
		fmt.Sprintf(`insert into meta values('schema_version', '%d');`, SchemaVersion-1),
		`create table msg(source text, account text, id text, session_id text, seq integer,
			sent_at integer, sender_id text, sender_name text, is_self integer, kind text,
			text text, quote_sender text, quote_text text, attachments text, extra text);`,
		`insert into msg values('wechat','demo','m1','s1',0,0,'','','', 'text','旧数据','','','','');`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			db.Close()
			t.Fatalf("构造旧索引失败: %v", err)
		}
	}
	db.Close()

	idx, err := Open(path)
	if err != nil {
		t.Fatalf("旧索引升级失败: %v", err)
	}
	defer idx.Close()

	var cols int
	if err := idx.db.QueryRow(`select count(*) from pragma_table_info('msg') where name='voice_text';`).
		Scan(&cols); err != nil {
		t.Fatal(err)
	}
	if cols != 1 {
		t.Fatal("升级后 msg 表仍缺 voice_text 列")
	}

	var rows int
	if err := idx.db.QueryRow(`select count(*) from msg;`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Fatalf("升级应清空旧数据，实际剩 %d 行", rows)
	}
}
