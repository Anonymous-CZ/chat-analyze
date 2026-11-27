package v4

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/mattn/go-sqlite3"

	"github.com/chenz/chat-analyze/internal/model"
)

func newTestReader(t *testing.T) *Reader {
	t.Helper()
	root := t.TempDir()
	return &Reader{root: root, dbStorage: root, attachCache: map[string][]string{}}
}

func stickerMessage(text string) model.Message {
	return model.Message{Kind: model.KindSticker, SessionID: "wxid_test", Text: text}
}

// 4.x 收到的表情：md5 在 androidmd5 里，且带 aeskey 与加密地址，
// 导出层据此下载解密，不能再指望本地缓存（那是另一套密钥）。
func TestParseStickerCarriesRemoteMaterial(t *testing.T) {
	m := stickerMessage(`<msg><emoji fromusername="a" androidmd5="902130814e427f28961a1a0f9b644cbe" ` +
		`aeskey="a8ddaf3e5ed4432098ea8d7a02e97ea3" encrypturl="https://cdn/enc" externurl="https://cdn/ext"/></msg>`)
	parseContent(&m, nil, newTestReader(t))

	if len(m.Attachments) != 0 {
		t.Fatalf("带密钥的远程表情不应生成附件，得到 %d 个", len(m.Attachments))
	}
	if got := m.Extra["wechat:stickerUrl"]; got != "https://cdn/enc" {
		t.Fatalf("应优先使用 encrypturl（动图），得到 %q", got)
	}
	if got := m.Extra["wechat:stickerKey"]; got != "a8ddaf3e5ed4432098ea8d7a02e97ea3" {
		t.Fatalf("aeskey 未带上: %q", got)
	}
	if got := m.Extra["wechat:stickerMd5"]; got != "902130814e427f28961a1a0f9b644cbe" {
		t.Fatalf("md5 未带上: %q", got)
	}
}

func TestParseStickerFallsBackToExternURL(t *testing.T) {
	m := stickerMessage(`<msg><emoji md5="c6e94d0d24a833761cde6b432ff8faab" ` +
		`aeskey="dc3244d051b84942a23c7658ad3b43ac" externurl="https://cdn/ext"/></msg>`)
	parseContent(&m, nil, newTestReader(t))

	if got := m.Extra["wechat:stickerUrl"]; got != "https://cdn/ext" {
		t.Fatalf("没有 encrypturl 时应退回 externurl，得到 %q", got)
	}
}

// 没有密钥时退回「收藏表情」的 CDN 地址，挂 remote/ 占位附件。
func TestParseStickerFallsBackToCollectedURL(t *testing.T) {
	r := newTestReader(t)
	dbDir := filepath.Join(r.dbStorage, "emoticon")
	if err := os.MkdirAll(dbDir, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite3", filepath.Join(dbDir, "emoticon.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`create table kNonStoreEmoticonTable(md5 text, cdn_url text, thumb_url text)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`insert into kNonStoreEmoticonTable values('c6e94d0d24a833761cde6b432ff8faab','https://cdn/collected','')`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	m := stickerMessage(`<msg><emoji md5="c6e94d0d24a833761cde6b432ff8faab"/></msg>`)
	parseContent(&m, nil, r)

	if len(m.Attachments) != 1 {
		t.Fatalf("应生成 1 个占位附件，得到 %d", len(m.Attachments))
	}
	att := m.Attachments[0]
	if att.Type != "sticker" || att.URL != "https://cdn/collected" {
		t.Fatalf("占位附件不合法: %+v", att)
	}
	if !strings.HasPrefix(att.Path, "remote/") {
		t.Fatalf("占位路径应以 remote/ 开头，得到 %q", att.Path)
	}
}
