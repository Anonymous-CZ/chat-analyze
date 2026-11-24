package v3

import (
	"strings"

	"google.golang.org/protobuf/encoding/protowire"
)

// BytesExtra 是 3.x 消息的附加信息，protobuf 结构：
//
//	MessageBytesExtra { repeated Message2 message2 = 1 }
//	Message2 { int32 field1 = 1; string key = 2; string value = 3 }
//
// 微信没有公开 field1 的语义，实测里 key/value 既可能是 wxid（群消息发送人），
// 也可能是 FileStorage 下的绝对/相对路径。这里按内容形态判断：
//   - 含分隔符且以 wxid_ / @chatroom / gh_ 开头 → 发送人
//   - 含 FileStorage 或以常见媒体后缀结尾 → 附件路径
//
// 所有判断都是「候选」，导出层还会用文件是否存在做最终确认，
// 不做任何会导致消息丢失的强假设。
type bytePair struct {
	Key   string
	Value string
}

func parseBytesExtra(b []byte) []bytePair {
	if len(b) == 0 {
		return nil
	}
	var out []bytePair
	rest := b
	for len(rest) > 0 {
		num, typ, n := protowire.ConsumeTag(rest)
		if n < 0 {
			return out
		}
		rest = rest[n:]
		if num == 1 && typ == protowire.BytesType {
			sub, m := protowire.ConsumeBytes(rest)
			if m < 0 {
				return out
			}
			rest = rest[m:]
			out = append(out, parseMessage2(sub))
			continue
		}
		m := protowire.ConsumeFieldValue(num, typ, rest)
		if m < 0 {
			return out
		}
		rest = rest[m:]
	}
	return out
}

func parseMessage2(b []byte) bytePair {
	var p bytePair
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return p
		}
		b = b[n:]
		switch {
		case num == 2 && typ == protowire.BytesType:
			if s, m := protowire.ConsumeString(b); m >= 0 {
				p.Key = s
				b = b[m:]
				continue
			}
		case num == 3 && typ == protowire.BytesType:
			if s, m := protowire.ConsumeString(b); m >= 0 {
				p.Value = s
				b = b[m:]
				continue
			}
		}
		m := protowire.ConsumeFieldValue(num, typ, b)
		if m < 0 {
			return p
		}
		b = b[m:]
	}
	return p
}

// bytesExtraSender 从附加信息里找出群消息发送人。
func bytesExtraSender(raw []byte) string {
	for _, p := range parseBytesExtra(raw) {
		v := strings.TrimSpace(p.Value)
		if v == "" || strings.Contains(v, "\\") || strings.Contains(v, "/") {
			continue
		}
		if strings.HasPrefix(v, "wxid_") || strings.HasPrefix(v, "gh_") {
			return v
		}
	}
	return ""
}

// bytesExtraPath 从附加信息里找出附件路径。
func bytesExtraPath(raw []byte) string {
	for _, p := range parseBytesExtra(raw) {
		v := strings.TrimSpace(p.Value)
		if v == "" {
			continue
		}
		if !strings.Contains(strings.ToLower(v), "filestorage") &&
			!strings.Contains(strings.ToLower(v), "msgattach") {
			continue
		}
		// 归一为相对账号目录的 POSIX 路径。
		lv := strings.ToLower(v)
		if i := strings.Index(lv, "filestorage"); i >= 0 {
			v = v[i:]
		}
		v = strings.ReplaceAll(v, "\\", "/")
		return strings.TrimPrefix(v, "/")
	}
	return ""
}
