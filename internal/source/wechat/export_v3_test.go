//go:build windows

package wechat

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/model"
	"github.com/chenz/chat-analyze/internal/source/wechat/keyring"
	"github.com/chenz/chat-analyze/internal/source/wechat/v3"
	_ "github.com/mattn/go-sqlite3"
)

const shardDDL = `create table MSG(localId integer, MsgSvrID integer, Type integer, SubType integer, IsSender integer,
 CreateTime integer, Sequence integer, StrTalker text, StrContent text);`

func makeShard(t *testing.T, root, rel, stmt string) {
	t.Helper()
	path := filepath.Join(root, "Msg", rel)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(stmt); err != nil {
		t.Fatal(rel, err)
	}
}

func syntheticAccount(t *testing.T) model.Account {
	root := filepath.Join(t.TempDir(), "wxid_synthetic")
	makeShard(t, root, "MicroMsg.db", `create table Session(strUsrName text,nTime integer,strContent text,nMsgType integer);
 insert into Session values('recent',1710000000,'demo',1);`)
	return model.Account{ID: "wxid_synthetic", DataDir: root}
}

// 只使用合成明文 SQLite，直接走密钥解析之后的实际导出链路。
func syntheticExport(t *testing.T, a model.Account, dst string) (*archive.Manifest, error) {
	t.Helper()
	return (&Source{}).exportDatabases(context.Background(), a, dst, model.ExportOptions{Full: true}, func(model.Progress) {}, false, &keyring.Result{Keys: map[string][]byte{keyring.V3Rel: make([]byte, 32)}})
}

func TestV3MultiExport(t *testing.T) {
	a := syntheticAccount(t)
	for i := 0; i <= 10; i++ {
		makeShard(t, a.DataDir, fmt.Sprintf("Multi/MSG%d.db", i), shardDDL+fmt.Sprintf(`insert into MSG values(1,0,1,0,0,%d,1,'history','sample %d');`, 1577880000+i*31536000, i))
	}
	dst := t.TempDir()
	check := func(n int) []string {
		t.Helper()
		m, err := syntheticExport(t, a, dst)
		if err != nil {
			t.Fatal(err)
		}
		c := m.Extra["wechat:shardCoverage"]
		if m.Messages != n || m.Sessions != 2 || !strings.Contains(c, "Multi/MSG10.db") || !strings.Contains(c, "2020-") || !strings.Contains(c, "2029-") {
			t.Fatal(m, c)
		}
		rd, err := archive.Open(filepath.Join(dst, "wechat", a.ID))
		if err != nil {
			t.Fatal(err)
		}
		ids := []string{}
		seen := map[string]bool{}
		if err = rd.IterateMessages(func(m model.Message) error {
			if seen[m.ID] {
				return fmt.Errorf("duplicate %s", m.ID)
			}
			seen[m.ID] = true
			ids = append(ids, m.ID)
			return nil
		}); err != nil || len(ids) != n {
			t.Fatal(err, len(ids))
		}
		return ids
	}
	check(11)
	// 同名分片含重叠行和不同数据。跨分页边界存在相同 localId。
	makeShard(t, a.DataDir, "MSG0.db", shardDDL+`alter table MSG add column BytesExtra blob;
 insert into MSG values(1,0,1,0,0,1577880000,1,'history','sample 0',null);
 with recursive n(x) as (values(1) union all select x+1 from n where x<2003)
 insert into MSG select x/3,x,1,0,0,1700000000+x,x,'recent','demo',null from n;`)
	makeShard(t, a.DataDir, "Multi/msg11.DB", shardDDL+`insert into MSG values(55,1,1,0,0,1700000001,1,'recent','demo');
 insert into MSG values(0,9999,1,0,0,1672574400,1,'recent','history');`)
	makeShard(t, a.DataDir, "Multi/MSG_backup.db", "create table unrelated(x)")
	makeShard(t, a.DataDir, "Multi/nested/MSG1.db", "create table unrelated(x)")
	ids := check(2015)
	if !reflect.DeepEqual(ids, check(2015)) {
		t.Fatal("unstable IDs")
	}
	makeShard(t, a.DataDir, "Multi/MSG12.db", "create table unrelated(x)")
	if _, err := syntheticExport(t, a, dst); err == nil || !strings.Contains(err.Error(), "Multi/MSG12.db") {
		t.Fatal(err)
	}
	rd, err := archive.Open(filepath.Join(dst, "wechat", a.ID))
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	if err = rd.IterateMessages(func(model.Message) error { count++; return nil }); err != nil || count != 2015 {
		t.Fatal(err, count)
	}
}

func TestV3FlatAndVoice(t *testing.T) {
	a := syntheticAccount(t)
	makeShard(t, a.DataDir, "MSG1.db", shardDDL+`insert into MSG values(1,1,1,0,0,1700000000,1,'recent','demo');`)
	if m, err := syntheticExport(t, a, t.TempDir()); err != nil || m.Messages != 1 {
		t.Fatal(m, err)
	}
	makeShard(t, a.DataDir, "Multi/MSG3.db", shardDDL)
	if m, err := syntheticExport(t, a, t.TempDir()); err != nil || m.Extra["wechat:shardWarning"] == "" {
		t.Fatal(m, err)
	}
	for i, name := range []string{"MediaMSG0.db", "Multi/MediaMSG0.db"} {
		makeShard(t, a.DataDir, name, fmt.Sprintf("create table Media(Key text, Reserved0 integer, Buf blob); insert into Media values('k',%d,'audio%d')", i+1, i))
	}
	r, err := v3.Open(a.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		b, err := r.VoiceData(int64(i + 1))
		if err != nil || string(b) != fmt.Sprintf("audio%d", i) {
			t.Fatal(err, string(b))
		}
	}
	r.Close()
	makeShard(t, a.DataDir, "Multi/MediaMSG2.db", "create table unrelated(x)")
	if _, err := syntheticExport(t, a, t.TempDir()); err == nil || !strings.Contains(err.Error(), "Multi/MediaMSG2.db") {
		t.Fatal(err)
	}
}

func TestV3UnreadableShard(t *testing.T) {
	a := syntheticAccount(t)
	makeShard(t, a.DataDir, "Multi/MSG0.db", shardDDL)
	if err := os.WriteFile(filepath.Join(a.DataDir, "Msg", "Multi", "MSG1.db"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := syntheticExport(t, a, t.TempDir()); err == nil || !strings.Contains(err.Error(), "Multi/MSG1.db") {
		t.Fatal(err)
	}
}
