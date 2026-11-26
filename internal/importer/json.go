package importer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/chenz/chat-analyze/internal/model"
)

// JSONFormat / JSONVersion 是固定 schema 的标识。
//
// 为什么自定义而不是猜千问的结构：它的导出格式随时可能变，
// 固定 schema 可以在提示词里给出样例，解析行为也可预期。
const (
	JSONFormat  = "chat-analyze"
	JSONVersion = 1
)

type jsonDocument struct {
	Format   string        `json:"format"`
	Version  int           `json:"version"`
	Platform string        `json:"platform"`
	Self     string        `json:"self"`
	Sessions []jsonSession `json:"sessions"`
}

type jsonSession struct {
	Name     string            `json:"name"`
	Title    string            `json:"title,omitempty"`
	Messages []json.RawMessage `json:"messages"`
}

type jsonMessage struct {
	Time   string `json:"time"`
	SentAt string `json:"sentAt,omitempty"`
	Sender string `json:"sender"`
	Text   string `json:"text"`
	Kind   string `json:"kind,omitempty"`
}

// ParseJSON 解析固定 schema 的 JSON。
func ParseJSON(data []byte) (Document, error) {
	return parseJSON(data, "")
}

// parseJSON 的 file 用于坏消息定位（zip 内的文件名）。
func parseJSON(data []byte, file string) (Document, error) {
	var doc Document

	raw := bytes.TrimSpace(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}))
	if len(raw) == 0 {
		return doc, fmt.Errorf("JSON 内容为空")
	}

	var src jsonDocument
	if err := json.Unmarshal(raw, &src); err != nil {
		return doc, fmt.Errorf("JSON 解析失败: %w", err)
	}
	if src.Format != "" && src.Format != JSONFormat {
		return doc, fmt.Errorf("不是 %s 导出的 JSON（format=%q）", JSONFormat, src.Format)
	}
	if src.Version > JSONVersion {
		return doc, fmt.Errorf("JSON 版本 %d 高于当前程序支持的 %d，请升级 chat-analyze", src.Version, JSONVersion)
	}
	if len(src.Sessions) == 0 {
		return doc, fmt.Errorf("JSON 里没有 sessions")
	}

	doc.Meta.Self = strings.TrimSpace(src.Self)
	doc.Meta.Platform = strings.ToLower(strings.TrimSpace(src.Platform))

	for _, js := range src.Sessions {
		name := strings.TrimSpace(js.Name)
		if name == "" {
			name = strings.TrimSpace(js.Title)
		}
		if name == "" || len(js.Messages) == 0 {
			continue
		}

		sec := Section{Meta: Meta{
			Session:  name,
			Self:     doc.Meta.Self,
			Platform: doc.Meta.Platform,
		}}
		for i, rawMsg := range js.Messages {
			at, sender, text, kind, ok := parseJSONMessage(rawMsg)
			if !ok {
				doc.BadLines = append(doc.BadLines, BadLine{File: file, Line: i + 1})
				continue
			}
			if kind.IsZero() {
				kind = inferKind(sender, text)
			}
			sec.Messages = append(sec.Messages, model.Message{
				SentAt: at, SenderName: sender, Text: text, Kind: kind,
			})
			doc.Bytes += int64(len(text))
			if sec.FirstAt.IsZero() || at.Before(sec.FirstAt) {
				sec.FirstAt = at
			}
			if sec.LastAt.IsZero() || at.After(sec.LastAt) {
				sec.LastAt = at
			}
		}
		doc.DataLines += len(js.Messages)
		if len(sec.Messages) > 0 {
			doc.Sections = append(doc.Sections, sec)
		}
	}

	if doc.TotalMessages() == 0 {
		return doc, fmt.Errorf("JSON 里没有解析到任何消息")
	}
	return doc, nil
}

// parseJSONMessage 兼容两种写法：
//
//	{"time":"...","sender":"...","text":"...","kind":"text"}
//	["2022-04-08 14:43:05","陈增","消息正文","text"]
func parseJSONMessage(raw json.RawMessage) (at time.Time, sender, text string, kind model.Kind, ok bool) {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 {
		return
	}

	switch b[0] {
	case '{':
		var m jsonMessage
		if err := json.Unmarshal(b, &m); err != nil {
			return time.Time{}, "", "", "", false
		}
		t, valid := parseTime(firstNonEmpty(m.Time, m.SentAt))
		if !valid {
			return time.Time{}, "", "", "", false
		}
		sender = strings.TrimSpace(m.Sender)
		if sender == "" {
			return time.Time{}, "", "", "", false
		}
		// JSON 已经解过转义，这里不再 unescape，避免破坏正文里的反斜杠。
		text = m.Text
		kind = model.Kind(strings.TrimSpace(m.Kind))
		return t, sender, text, kind, true

	case '[':
		var arr []string
		if err := json.Unmarshal(b, &arr); err != nil || len(arr) < 3 {
			return time.Time{}, "", "", "", false
		}
		t, valid := parseTime(arr[0])
		if !valid {
			return time.Time{}, "", "", "", false
		}
		sender = strings.TrimSpace(arr[1])
		if sender == "" {
			return time.Time{}, "", "", "", false
		}
		text = arr[2]
		if len(arr) >= 4 {
			kind = model.Kind(strings.TrimSpace(arr[3]))
		}
		return t, sender, text, kind, true
	}
	return time.Time{}, "", "", "", false
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
