package app

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

func TestNeedsConfirmBoundaries(t *testing.T) {
	cases := []struct {
		messages int
		bytes    int64
		want     bool
	}{
		{0, 0, false},
		{200, 64 << 10, false},
		{largeImportMessages, largeImportBytes, false},
		{largeImportMessages + 1, 0, true},
		{0, largeImportBytes + 1, true},
		{86141, 6100000, true},
	}
	for _, c := range cases {
		if got := needsConfirm(c.messages, c.bytes); got != c.want {
			t.Errorf("needsConfirm(%d, %d) = %v，期望 %v", c.messages, c.bytes, got, c.want)
		}
	}
}

func TestParseImportPayloadPriority(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("施睿华.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("2026-11-20 09:00:00\t张三\tzip 消息\n")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	zipB64 := base64.StdEncoding.EncodeToString(buf.Bytes())

	// zip 优先于 text。
	doc, err := parseImportPayload(ImportRequest{
		ZipBase64: zipB64,
		Text:      "2026-11-20 09:00:00\t张三\t不该被用到\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	if doc.TotalMessages() != 1 || doc.Sections[0].Messages[0].Text != "zip 消息" {
		t.Fatalf("zip 优先级错误: %+v", doc.Sections)
	}

	// data URL 前缀也要兼容。
	if _, err := parseImportPayload(ImportRequest{
		ZipBase64: "data:application/zip;base64," + zipB64,
	}); err != nil {
		t.Fatalf("data URL 解析失败: %v", err)
	}

	// JSON 次之。
	jsonText := `{"format":"chat-analyze","version":1,"self":"陈增","sessions":[` +
		`{"name":"施睿华","messages":[{"time":"2026-11-20 09:00:00","sender":"陈增","text":"json 消息"}]}]}`
	doc, err = parseImportPayload(ImportRequest{JSONText: jsonText, Text: "not used"})
	if err != nil {
		t.Fatal(err)
	}
	if doc.TotalMessages() != 1 || doc.Meta.Self != "陈增" {
		t.Fatalf("JSON 解析错误: %+v", doc)
	}

	if _, err := parseImportPayload(ImportRequest{}); err == nil {
		t.Fatal("空请求必须报错")
	}
	if _, err := parseImportPayload(ImportRequest{ZipBase64: "not-base64!!"}); err == nil ||
		!strings.Contains(err.Error(), "base64") {
		t.Fatalf("非法 base64 应给出明确错误: %v", err)
	}
}

func TestNormalizeSelfPlaceholder(t *testing.T) {
	for _, s := range []string{"", "  ", "我的昵称", "（我的昵称）", "<我的昵称>", "昵称"} {
		if got := normalizeSelf(s); got != "" {
			t.Errorf("normalizeSelf(%q) = %q，期望空", s, got)
		}
	}
	if got := normalizeSelf(" 陈增 "); got != "陈增" {
		t.Errorf("normalizeSelf 应保留真实昵称，得到 %q", got)
	}
}
