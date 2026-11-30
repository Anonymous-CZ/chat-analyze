package v4

import (
	"bytes"
	"database/sql"
	"path/filepath"
	"strconv"
	"testing"

	_ "github.com/mattn/go-sqlite3"

	"github.com/chenz/chat-analyze/internal/model"
)

const testSession = "wxid_peer"

// newVoiceReader 造一个只含 media_0.db 的 Reader，用于验证语音索引与取值。
func newVoiceReader(t *testing.T, stmts []string, seed func(*sql.DB) error) *Reader {
	t.Helper()
	dir := t.TempDir()
	db, err := sql.Open("sqlite3", filepath.Join(dir, "media_0.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("建表失败: %v", err)
		}
	}
	if seed != nil {
		if err := seed(db); err != nil {
			t.Fatalf("写入样本失败: %v", err)
		}
	}
	return &Reader{mediaShards: []mediaShard{{db: db, name: "media_0.db"}}}
}

func voiceMsg(serverID, localID, createAt int64) model.Message {
	extra := map[string]string{"wechat:type": "34"}
	if serverID > 0 {
		extra["wechat:serverId"] = strconv.FormatInt(serverID, 10)
	}
	extra["wechat:localId"] = strconv.FormatInt(localID, 10)
	if createAt > 0 {
		extra["wechat:createTime"] = strconv.FormatInt(createAt, 10)
	}
	return model.Message{
		ID: "m1", SessionID: testSession, Kind: model.KindVoice, Extra: extra,
	}
}

func silkBytes() []byte {
	return []byte{0x02, '#', '!', 'S', 'I', 'L', 'K', '_', 'V', '3', 0x01, 0x02, 0x03}
}

func baseSchema(extra string) []string {
	return []string{
		`create table VoiceInfo(svr_id integer, chat_name_id integer, local_id integer,
		 create_time integer, data_index integer, voice_data blob` + extra + `);`,
		`create table Name2Id(rowid integer primary key, user_name text);`,
	}
}

func seedName2Id(db *sql.DB) error {
	_, err := db.Exec(`insert into Name2Id(rowid, user_name) values(1, ?);`, testSession)
	return err
}

// svr_id 命中：最可靠的关联路径。
func TestVoiceBytesBySvrID(t *testing.T) {
	want := silkBytes()
	r := newVoiceReader(t, baseSchema(""), func(db *sql.DB) error {
		if err := seedName2Id(db); err != nil {
			return err
		}
		_, err := db.Exec(`insert into VoiceInfo values(1001, 1, 5, 1700000000, 0, ?);`, want)
		return err
	})

	got, text, err := r.VoiceBytes(voiceMsg(1001, 5, 1700000000))
	if err != nil {
		t.Fatalf("应命中语音: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("语音字节不一致: %v", got)
	}
	if text != "" {
		t.Fatalf("该库没有转写列，不应返回文本: %q", text)
	}
}

// 没有 svr_id 时按「同会话同一秒」回退；同名键必须唯一。
func TestVoiceBytesFallbackByTime(t *testing.T) {
	want := silkBytes()
	r := newVoiceReader(t, baseSchema(""), func(db *sql.DB) error {
		if err := seedName2Id(db); err != nil {
			return err
		}
		_, err := db.Exec(`insert into VoiceInfo values(0, 1, 7, 1700000123, 0, ?);`, want)
		return err
	})

	got, _, err := r.VoiceBytes(voiceMsg(0, 7, 1700000123))
	if err != nil {
		t.Fatalf("应按时回退命中: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("语音字节不一致")
	}
}

// 同会话同一秒有多条时用 local_id 消歧；仍歧义就放弃，不能张冠李戴。
func TestVoiceBytesAmbiguousTime(t *testing.T) {
	r := newVoiceReader(t, baseSchema(""), func(db *sql.DB) error {
		if err := seedName2Id(db); err != nil {
			return err
		}
		if _, err := db.Exec(`insert into VoiceInfo values(0, 1, 7, 1700000123, 0, ?);`, silkBytes()); err != nil {
			return err
		}
		other := []byte{0x02, 'A', 'B'}
		_, err := db.Exec(`insert into VoiceInfo values(0, 1, 8, 1700000123, 0, ?);`, other)
		return err
	})

	if _, _, err := r.VoiceBytes(voiceMsg(0, 7, 1700000123)); err != nil {
		t.Fatalf("local_id 能消歧，应命中: %v", err)
	}
	if _, _, err := r.VoiceBytes(voiceMsg(0, 99, 1700000123)); err == nil {
		t.Fatal("无法消歧时必须返回未找到，而不是随便挑一条")
	}
}

// 有转写列时原样带回；voice_data 与文本严格分开。
func TestVoiceBytesCarriesTranscript(t *testing.T) {
	r := newVoiceReader(t, baseSchema(", voice_text text"), func(db *sql.DB) error {
		if err := seedName2Id(db); err != nil {
			return err
		}
		_, err := db.Exec(`insert into VoiceInfo values(2002, 1, 9, 1700000200, 0, ?, ?);`,
			silkBytes(), "  明天十点开会  ")
		return err
	})

	if _, _, err := r.VoiceBytes(voiceMsg(2002, 9, 1700000200)); err != nil {
		t.Fatalf("应命中: %v", err)
	}
	data, text, err := r.VoiceBytes(voiceMsg(2002, 9, 1700000200))
	if err != nil {
		t.Fatalf("应命中: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("音频字节丢失")
	}
	if text != "明天十点开会" {
		t.Fatalf("转写未去空白或未带回: %q", text)
	}
}

// 缺表、缺库时安静降级为「未找到」，不 panic、不误报。
func TestVoiceBytesMissingTable(t *testing.T) {
	r := newVoiceReader(t, []string{`create table Other(x integer);`}, nil)
	if _, _, err := r.VoiceBytes(voiceMsg(1, 1, 1)); err == nil {
		t.Fatal("没有语音表时应返回错误")
	}
}

// WITHOUT ROWID 的 VoiceInfo 走业务键定位，rowid 路径必须自动退回。
func TestVoiceBytesWithoutRowID(t *testing.T) {
	want := silkBytes()
	r := newVoiceReader(t, []string{
		`create table VoiceInfo(svr_id integer, chat_name_id integer, local_id integer,
		 create_time integer, data_index integer primary key, voice_data blob) without rowid;`,
		`create table Name2Id(rowid integer primary key, user_name text);`,
	}, func(db *sql.DB) error {
		if err := seedName2Id(db); err != nil {
			return err
		}
		_, err := db.Exec(`insert into VoiceInfo values(3003, 1, 11, 1700000300, 0, ?);`, want)
		return err
	})

	got, _, err := r.VoiceBytes(voiceMsg(3003, 11, 1700000300))
	if err != nil {
		t.Fatalf("无 rowid 时应能按业务键取到: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("语音字节不一致")
	}
}
