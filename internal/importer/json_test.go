package importer

import (
	"strings"
	"testing"

	"github.com/chenz/chat-analyze/internal/model"
)

func TestParseJSONObjectAndArrayMessages(t *testing.T) {
	data := []byte(`{
	  "format": "chat-analyze",
	  "version": 1,
	  "platform": "dingtalk",
	  "self": "陈增",
	  "sessions": [
	    {"name": "施睿华", "messages": [
	      {"time": "2022-04-08 14:43:05", "sender": "陈增", "text": "[图片] 你好"},
	      {"sentAt": "2022-04-08 14:44:05", "sender": "施睿华", "text": "收到"}
	    ]},
	    {"name": "项目群", "messages": [
	      ["2022-04-08 15:00:00", "李四", "数组形式"],
	      ["不是时间", "李四", "坏时间"]
	    ]}
	  ]
	}`)

	doc, err := ParseJSON(data)
	if err != nil {
		t.Fatal(err)
	}
	if doc.TotalMessages() != 3 {
		t.Fatalf("消息数 %d，期望 3", doc.TotalMessages())
	}
	if doc.Meta.Self != "陈增" || doc.Meta.Platform != "dingtalk" {
		t.Fatalf("元信息解析错误: %+v", doc.Meta)
	}
	if len(doc.BadLines) != 1 || doc.BadLines[0].Line != 2 {
		t.Fatalf("坏消息定位错误: %+v", doc.BadLines)
	}
	if len(doc.Sections) != 2 {
		t.Fatalf("会话数 %d，期望 2", len(doc.Sections))
	}
	if doc.Sections[0].Messages[0].Kind != model.KindImage {
		t.Fatalf("占位符未映射为图片: %+v", doc.Sections[0].Messages[0])
	}
	if doc.Sections[1].Meta.Session != "项目群" {
		t.Fatalf("数组形式会话名错误: %+v", doc.Sections[1].Meta)
	}
	if doc.Bytes == 0 {
		t.Fatal("字节数未统计")
	}
}

func TestParseJSONRejectsFutureVersion(t *testing.T) {
	data := []byte(`{"format":"chat-analyze","version":2,"sessions":[{"name":"x","messages":[]}]}`)
	_, err := ParseJSON(data)
	if err == nil || !strings.Contains(err.Error(), "版本") {
		t.Fatalf("未来版本必须拒绝: %v", err)
	}
}

func TestParseJSONRejectsEmpty(t *testing.T) {
	if _, err := ParseJSON([]byte(`{"format":"chat-analyze","version":1,"sessions":[]}`)); err == nil {
		t.Fatal("空 sessions 必须报错")
	}
	if _, err := ParseJSON([]byte(`{not json`)); err == nil {
		t.Fatal("非法 JSON 必须报错")
	}
	if _, err := ParseJSON([]byte(`{"format":"other","version":1,"sessions":[{"name":"x","messages":[]}]}`)); err == nil {
		t.Fatal("未知 format 必须报错")
	}
}
