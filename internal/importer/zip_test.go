package importer

import (
	"archive/zip"
	"bytes"
	"fmt"
	"strings"
	"testing"
	"unicode/utf16"
)

func makeZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, data := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestParseZipMultipleTextFiles(t *testing.T) {
	zipData := makeZip(t, map[string][]byte{
		// 没有 #session：用文件名兜底。
		"施睿华.txt": []byte("2026-11-20 09:00:00\t张三\tzip 里的消息\n" +
			"坏行没有制表符\n"),
		"项目群.md": []byte("#chat-analyze v1\n#session\t项目群\n#self\t陈增\n" +
			"time\tsender\ttext\n2026-11-20 09:01:00\t李四\thello\n"),
		"image.png": []byte("not an image"),
	})

	doc, err := ParseZip(zipData)
	if err != nil {
		t.Fatal(err)
	}
	if doc.TotalMessages() != 2 {
		t.Fatalf("消息数 %d，期望 2", doc.TotalMessages())
	}
	if len(doc.Files) != 2 {
		t.Fatalf("成功文件数 %d，期望 2: %v", len(doc.Files), doc.Files)
	}
	if len(doc.Ignored) != 1 || !strings.Contains(doc.Ignored[0], "image.png") {
		t.Fatalf("忽略列表错误: %v", doc.Ignored)
	}
	if len(doc.BadLines) != 1 || doc.BadLines[0].File != "施睿华.txt" || doc.BadLines[0].Line != 2 {
		t.Fatalf("坏行定位错误: %+v", doc.BadLines)
	}

	names := map[string]bool{}
	for _, s := range doc.Sections {
		names[s.Meta.Session] = true
	}
	if !names["施睿华"] || !names["项目群"] {
		t.Fatalf("会话名未按预期解析: %+v", names)
	}
	if doc.Meta.Self != "陈增" {
		t.Fatalf("本人昵称丢失: %+v", doc.Meta)
	}
}

func TestParseZipJSONAndText(t *testing.T) {
	jsonData := []byte(`{
	  "format": "chat-analyze",
	  "version": 1,
	  "platform": "dingtalk",
	  "self": "陈增",
	  "sessions": [
	    {"name": "施睿华", "messages": [
	      {"time": "2026-11-20 09:00:00", "sender": "陈增", "text": "JSON 消息"}
	    ]}
	  ]
	}`)
	zipData := makeZip(t, map[string][]byte{
		"chat-analyze.json": jsonData,
		"项目群.txt":          []byte("2026-11-20 09:01:00\t李四\t文本消息\n"),
	})

	doc, err := ParseZip(zipData)
	if err != nil {
		t.Fatal(err)
	}
	if doc.TotalMessages() != 2 {
		t.Fatalf("消息数 %d，期望 2", doc.TotalMessages())
	}
	if doc.Meta.Self != "陈增" || doc.Meta.Platform != "dingtalk" {
		t.Fatalf("JSON 元信息丢失: %+v", doc.Meta)
	}
}

func TestParseZipSkipsUnsafeAndJunkEntries(t *testing.T) {
	zipData := makeZip(t, map[string][]byte{
		"../evil.txt":     []byte("2026-11-20 09:00:00\t张三\t越界\n"),
		"__MACOSX/a.txt":  []byte("2026-11-20 09:00:00\t张三\t垃圾\n"),
		".hidden.txt":     []byte("2026-11-20 09:00:00\t张三\t隐藏\n"),
		"readme.txt":      []byte("这不是消息格式\n"),
	})

	_, err := ParseZip(zipData)
	if err == nil {
		t.Fatal("全部条目都不可用时必须报错")
	}
	if !strings.Contains(err.Error(), "没有可导入") {
		t.Fatalf("错误信息不清晰: %v", err)
	}
}

func TestParseZipLimits(t *testing.T) {
	// 单文件超过 16MB：应被忽略而不是把内存打满。
	big := []byte("2026-11-20 09:00:00\t张三\t" + strings.Repeat("a", 17<<20))
	zipData := makeZip(t, map[string][]byte{"big.txt": big})
	if _, err := ParseZip(zipData); err == nil {
		t.Fatal("超大单文件必须被拒绝")
	}

	// 条目数超过 500：直接拒绝。
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for i := 0; i < zipMaxEntries+1; i++ {
		w, err := zw.Create(fmt.Sprintf("f%03d.txt", i))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte("2026-11-20 09:00:00\t张三\tx\n")); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseZip(buf.Bytes()); err == nil {
		t.Fatal("条目过多的 zip 必须被拒绝")
	}
}

func TestParseZipUTF16Text(t *testing.T) {
	content := "#session\t编码测试\n2026-11-20 09:00:00\t张三\tUTF-16 消息\n"
	units := utf16.Encode([]rune(content))
	var buf bytes.Buffer
	buf.Write([]byte{0xFF, 0xFE})
	for _, u := range units {
		buf.WriteByte(byte(u))
		buf.WriteByte(byte(u >> 8))
	}
	doc, err := ParseZip(makeZip(t, map[string][]byte{"utf16.txt": buf.Bytes()}))
	if err != nil {
		t.Fatal(err)
	}
	if doc.TotalMessages() != 1 || doc.Sections[0].Meta.Session != "编码测试" {
		t.Fatalf("UTF-16 解码失败: %+v", doc.Sections)
	}
}
