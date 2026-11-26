package importer

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"path"
	"strings"
	"unicode/utf16"
)

// zip 导入的安全限额：zip 只在内存里解，不落盘，但仍要防 zip bomb。
const (
	zipMaxEntries    = 500
	zipMaxEntryBytes = 16 << 20 // 单个文件解压后上限 16MB
	zipMaxTotalBytes = 64 << 20 // 全部文件解压后上限 64MB
)

var zipTextExt = map[string]bool{
	".txt": true,
	".md":  true,
	".tsv": true,
	".csv": true,
}

// ParseZip 解析一个 zip 压缩包。
//
// 包内可以是：
//   - 每个会话一个 txt/md/tsv/csv（沿用 Tab 分隔格式，文件名可当会话名）；
//   - 一个或多个按固定 schema 的 json（见 ParseJSON）；
//   - 两者混合（去重交给 Merge）。
//
// 不支持的文件（图片、csv 清单、metadata.json 等）会被跳过并记入 Ignored，
// 只有整个包都解析不出消息时才报错。
func ParseZip(data []byte) (Document, error) {
	var doc Document

	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return doc, fmt.Errorf("不是有效的 zip 压缩包: %w", err)
	}
	if len(zr.File) > zipMaxEntries {
		return doc, fmt.Errorf("压缩包里文件太多（%d 个，上限 %d）", len(zr.File), zipMaxEntries)
	}

	var total int64
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		name := strings.ReplaceAll(f.Name, "\\", "/")
		base := path.Base(name)
		if base == "" || strings.HasPrefix(base, ".") || strings.HasPrefix(base, "~$") ||
			strings.HasPrefix(name, "__MACOSX/") {
			continue
		}
		clean := path.Clean(name)
		if clean == ".." || strings.HasPrefix(clean, "../") || path.IsAbs(clean) ||
			(len(clean) >= 2 && clean[1] == ':') {
			doc.Ignored = append(doc.Ignored, base+"（路径非法）")
			continue
		}

		ext := strings.ToLower(path.Ext(base))
		if ext != ".json" && !zipTextExt[ext] {
			doc.Ignored = append(doc.Ignored, base+"（不支持的类型）")
			continue
		}
		// 加密条目无法读取；直接跳过并告知，避免整包失败。
		if f.Flags&0x1 != 0 {
			doc.Ignored = append(doc.Ignored, base+"（已加密）")
			continue
		}
		if f.UncompressedSize64 > zipMaxEntryBytes {
			doc.Ignored = append(doc.Ignored, base+"（单个文件超过 16MB）")
			continue
		}

		rc, err := f.Open()
		if err != nil {
			doc.Ignored = append(doc.Ignored, base+"（无法读取）")
			continue
		}
		// 再套一层 LimitReader：UncompressedSize64 可能不可信。
		raw, readErr := io.ReadAll(io.LimitReader(rc, zipMaxEntryBytes+1))
		_ = rc.Close()
		if readErr != nil {
			doc.Ignored = append(doc.Ignored, base+"（解压失败）")
			continue
		}
		if len(raw) > zipMaxEntryBytes {
			doc.Ignored = append(doc.Ignored, base+"（单文件超过 16MB）")
			continue
		}
		total += int64(len(raw))
		if total > zipMaxTotalBytes {
			return doc, fmt.Errorf("压缩包解压后超过 %dMB，请拆分后再导入", zipMaxTotalBytes>>20)
		}

		content := decodeText(raw)
		var parsed Document
		if ext == ".json" {
			parsed, err = parseJSON([]byte(content), base)
		} else {
			parsed, err = parseText(content, base, sessionFromFilename(base))
		}
		if err != nil {
			doc.Ignored = append(doc.Ignored, base+"（"+err.Error()+"）")
			continue
		}
		parsed.Files = []string{base}
		mergeDocuments(&doc, parsed)
	}

	if doc.TotalMessages() == 0 {
		detail := ""
		if len(doc.Ignored) > 0 {
			shown := doc.Ignored
			if len(shown) > 5 {
				shown = shown[:5]
			}
			detail = "；已忽略：" + strings.Join(shown, "、")
		}
		return doc, fmt.Errorf("压缩包里没有可导入的消息%s", detail)
	}
	return doc, nil
}

// sessionFromFilename 在没有 #session 头部时，用文件名兜底。
// 明显是导出器默认名的（messages.txt / data.txt）不兜底，避免造出假会话。
func sessionFromFilename(base string) string {
	name := strings.TrimSpace(strings.TrimSuffix(base, path.Ext(base)))
	switch strings.ToLower(name) {
	case "", "messages", "chat", "export", "data", "text", "聊天记录", "聊天记录导出":
		return ""
	}
	return name
}

// decodeText 处理常见的 Windows 编码：UTF-8 BOM / UTF-16 LE / UTF-16 BE。
func decodeText(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}):
		return string(b[3:])
	case bytes.HasPrefix(b, []byte{0xFF, 0xFE}):
		return decodeUTF16(b[2:], binary.LittleEndian)
	case bytes.HasPrefix(b, []byte{0xFE, 0xFF}):
		return decodeUTF16(b[2:], binary.BigEndian)
	}
	return string(b)
}

func decodeUTF16(b []byte, order binary.ByteOrder) string {
	units := make([]uint16, 0, len(b)/2)
	for i := 0; i+1 < len(b); i += 2 {
		units = append(units, order.Uint16(b[i:i+2]))
	}
	return string(utf16.Decode(units))
}
