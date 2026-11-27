package v4

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "github.com/mattn/go-sqlite3"
)

// 4.x 的本地表情缓存是加密的，只有 emoticon.db 里的收藏表情带可下载地址。
// 这里锁定 md5 -> cdn_url 的读取规则（含 thumb_url 兜底与空值跳过）。
func TestLoadEmoticonURLs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "emoticon.db")
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := db.Exec(`create table kNonStoreEmoticonTable(md5 text, cdn_url text, thumb_url text)`); err != nil {
		t.Fatalf("create: %v", err)
	}
	_, err = db.Exec(`insert into kNonStoreEmoticonTable(md5, cdn_url, thumb_url) values
		('72fde3691c8bc326fd6d9daefd12a759', 'https://cdn/a.gif', 'https://cdn/a_thumb.gif'),
		('E02D2B43FD17335190363282C7DE6A68', '', 'https://cdn/b_thumb.gif'),
		('1843277b62769b2b731da34c3686212f', '', ''),
		('', 'https://cdn/none.gif', '')`)
	if err != nil {
		t.Fatalf("insert: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	got := loadEmoticonURLs(path)
	if len(got) != 2 {
		t.Fatalf("期望 2 条有效映射，得到 %d: %v", len(got), got)
	}
	if u := got["72fde3691c8bc326fd6d9daefd12a759"]; u != "https://cdn/a.gif" {
		t.Fatalf("cdn_url 优先失败: %q", u)
	}
	if u := got["e02d2b43fd17335190363282c7de6a68"]; u != "https://cdn/b_thumb.gif" {
		t.Fatalf("thumb_url 兜底或大小写归一失败: %q", u)
	}
}

func TestLoadEmoticonURLsMissingFile(t *testing.T) {
	got := loadEmoticonURLs(filepath.Join(t.TempDir(), "nope", "emoticon.db"))
	if len(got) != 0 {
		t.Fatalf("文件不存在时应返回空映射，得到 %v", got)
	}
}
