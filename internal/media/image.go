// Package media 负责媒体文件的解密与转码：图片 dat、wxgf(HEVC)、silk 语音、视频缩略图。
//
// 这一层只处理「字节 → 字节/文件」，不碰数据库，也不决定文件放在归档的哪里，
// 因此可以被任意来源适配器复用。
package media

import (
	"bytes"
	"crypto/aes"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// DatMagicV2 是微信 4.x 新版图片的魔数：
//
//	07 08 56 32 08 07 | aesSize(4B LE) | xorSize(4B LE) | pad(1B)
const datMagicV2Len = 6

var datMagicV2 = []byte{0x07, 0x08, 0x56, 0x32, 0x08, 0x07}

var codePattern = regexp.MustCompile(`^key_(\d+)_.+\.statistic$`)

var knownImageHeaders = [][]byte{
	{0xFF, 0xD8, 0xFF},       // JPEG
	{0x89, 0x50, 0x4E, 0x47}, // PNG
	{0x47, 0x49, 0x46},       // GIF
	{0x52, 0x49, 0x46, 0x46}, // RIFF / WebP
	{'w', 'x', 'g', 'f'},     // wxgf（内部是 HEVC）
}

// IsWxgf 判断字节流是否为微信自有图片格式。
func IsWxgf(b []byte) bool { return len(b) >= 4 && bytes.Equal(b[:4], []byte("wxgf")) }

// IsDatV2 判断字节流是否为 V2 加密的 dat。
func IsDatV2(b []byte) bool {
	return len(b) >= datMagicV2Len && bytes.Equal(b[:datMagicV2Len], datMagicV2)
}

func hasImageHeader(b []byte) bool {
	for _, h := range knownImageHeaders {
		if len(b) >= len(h) && bytes.Equal(b[:len(h)], h) {
			return true
		}
	}
	return false
}

// DetectExt 按内容判断图片扩展名，判断不出时返回空串。
func DetectExt(b []byte) string {
	if len(b) < 4 {
		return ""
	}
	switch {
	case b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF:
		return ".jpg"
	case b[0] == 0x89 && b[1] == 0x50 && b[2] == 0x4E && b[3] == 0x47:
		return ".png"
	case b[0] == 0x47 && b[1] == 0x49 && b[2] == 0x46:
		return ".gif"
	case b[0] == 0x52 && b[1] == 0x49 && b[2] == 0x46 && b[3] == 0x46:
		return ".webp"
	case IsWxgf(b):
		return ".wxgf"
	}
	return ""
}

// xorPrefixMap 是单字节 XOR 解码时用于反推 key 的文件头。
//
// 注意：不包含 BMP。BMP 头只有 2 字节（42 4D），任意 2 字节都可能满足
// XOR 一致性检验，会把 V2 加密数据误判成 BMP 并产出损坏图片。
var xorPrefixMap = map[string][]byte{
	".jpg":  {0xFF, 0xD8, 0xFF},
	".png":  {0x89, 0x50, 0x4E, 0x47},
	".gif":  {0x47, 0x49, 0x46},
	".webp": {0x52, 0x49, 0x46, 0x46},
}

// DecryptXorDat 用单字节 XOR 还原 3.x 图片，返回明文与推断出的扩展名。
func DecryptXorDat(data []byte) ([]byte, string, error) {
	if len(data) < 10 {
		return nil, "", errors.New("dat 文件过短")
	}
	head := data[:10]
	for ext, prefix := range xorPrefixMap {
		key := prefix[0] ^ head[0]
		ok := true
		for i, p := range prefix {
			if p^head[i] != key {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		out := make([]byte, len(data))
		for i := range data {
			out[i] = data[i] ^ key
		}
		return out, ext, nil
	}
	return nil, "", errors.New("无法从文件头推断 XOR 密钥")
}

// DeriveImageKey 由 kvcomm 的 code 与 wxid 推导 4.x 图片密钥。
//
//	xorKey = code & 0xFF
//	aesKey = hex(md5(itoa(code) + wxid))[:16]  （作为 16 字节 ASCII key 使用）
func DeriveImageKey(code int, accountID string) (aesKey []byte, xorKey byte) {
	xorKey = byte(code & 0xFF)
	sum := md5.Sum([]byte(strconv.Itoa(code) + normalizeAccountID(accountID)))
	h := hex.EncodeToString(sum[:])
	return []byte(h[:16]), xorKey
}

func normalizeAccountID(v string) string {
	v = strings.TrimSpace(v)
	if strings.HasPrefix(strings.ToLower(v), "wxid_") {
		if idx := strings.Index(v[5:], "_"); idx >= 0 {
			return v[:5+idx]
		}
	}
	return v
}

func aesECBDecrypt(data, key []byte) ([]byte, error) {
	if len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("AES 段长度 %d 不是块大小整数倍", len(data))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(data))
	for i := 0; i < len(data); i += aes.BlockSize {
		block.Decrypt(out[i:i+aes.BlockSize], data[i:i+aes.BlockSize])
	}
	return out, nil
}

func pkcs7Unpad(b []byte) []byte {
	if len(b) == 0 {
		return b
	}
	n := int(b[len(b)-1])
	if n <= 0 || n > aes.BlockSize || n > len(b) {
		return b
	}
	for i := len(b) - n; i < len(b); i++ {
		if int(b[i]) != n {
			return b
		}
	}
	return b[:len(b)-n]
}

// DecryptDatV2 解密 V2 dat。
//
// AES 段长度有两种对齐规则（不同批次文件不同），只按一种解会在部分文件上
// 少读一个块，导致后续明文段与 XOR 段整体错位，表现为原图缺一块、边缘绿条。
// 因此两种都尝试，用「结果是否头尾完整」判定。
func DecryptDatV2(data, aesKey []byte, xorKey byte) ([]byte, error) {
	if len(data) < 15 || !IsDatV2(data) {
		return nil, errors.New("不是 V2 格式的 dat")
	}
	aesSize := binary.LittleEndian.Uint32(data[6:10])
	xorSize := binary.LittleEndian.Uint32(data[10:14])
	body := data[15:]

	aligned := aesSize
	if mod := aesSize % aes.BlockSize; mod != 0 {
		aligned = aesSize + (aes.BlockSize - mod)
	}

	var headOnly, wxgfBest []byte
	for _, sz := range []uint32{aligned, aligned + aes.BlockSize} {
		out, err := tryV2Aligned(body, sz, xorSize, aesKey, xorKey)
		if err != nil {
			continue
		}
		if IsWxgf(out) {
			// wxgf 头部无法区分对齐方式，AES 段少读一块会截断 HEVC 流，
			// 解出来只有残缺低清帧，所以保留后一个（更完整）。
			wxgfBest = out
			continue
		}
		if imageComplete(out) {
			return out, nil
		}
		if hasImageHeader(out) && headOnly == nil {
			headOnly = out
		}
	}
	if wxgfBest != nil {
		return wxgfBest, nil
	}
	if headOnly != nil {
		return headOnly, nil
	}
	return nil, errors.New("V2 解密失败：两种对齐方式都无法恢复出完整图片")
}

func tryV2Aligned(fileData []byte, alignedAes, xorSize uint32, aesKey []byte, xorKey byte) ([]byte, error) {
	if uint32(len(fileData)) < alignedAes {
		return nil, errors.New("AES 段超出文件长度")
	}
	aesPart := fileData[:alignedAes]
	remaining := fileData[alignedAes:]
	if uint32(len(remaining)) < xorSize {
		return nil, errors.New("XOR 段超出文件长度")
	}
	rawLen := len(remaining) - int(xorSize)
	rawMid := remaining[:rawLen]
	xorTail := remaining[rawLen:]

	plain := make([]byte, 0, len(aesPart)+len(remaining))
	if len(aesPart) > 0 {
		dec, err := aesECBDecrypt(aesPart, aesKey)
		if err != nil {
			return nil, err
		}
		plain = append(plain, pkcs7Unpad(dec)...)
	}
	plain = append(plain, rawMid...)
	for _, b := range xorTail {
		plain = append(plain, b^xorKey)
	}
	return plain, nil
}

func imageComplete(b []byte) bool {
	if len(b) < 16 {
		return false
	}
	if b[0] == 0xFF && b[1] == 0xD8 {
		return b[len(b)-2] == 0xFF && b[len(b)-1] == 0xD9
	}
	if b[0] == 0x89 && b[1] == 0x50 {
		return bytes.HasSuffix(b, []byte{0x49, 0x45, 0x4E, 0x44, 0xAE, 0x42, 0x60, 0x82})
	}
	return hasImageHeader(b)
}

// imageCompleteLoose 是严格校验全部失败时的兜底：末尾附近有结束标记即可。
func imageCompleteLoose(b []byte) bool {
	if len(b) < 16 {
		return false
	}
	if b[0] == 0xFF && b[1] == 0xD8 {
		tail := b
		if len(tail) > 64 {
			tail = tail[len(tail)-64:]
		}
		return bytes.Contains(tail, []byte{0xFF, 0xD9})
	}
	return imageComplete(b)
}

// KvcommCodes 从本机微信的 kvcomm 目录收集候选 code（4.x 图片密钥的输入）。
func KvcommCodes() []int {
	seen := map[int]bool{}
	var codes []int
	scan := func(dir string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			m := codePattern.FindStringSubmatch(e.Name())
			if len(m) != 2 {
				continue
			}
			n, err := strconv.Atoi(m[1])
			if err != nil || n == 0 || seen[n] {
				continue
			}
			seen[n] = true
			codes = append(codes, n)
		}
	}
	for _, d := range kvcommDirs() {
		scan(d)
	}
	if home, err := os.UserHomeDir(); err == nil {
		base := filepath.Join(home, "AppData", "Roaming", "Tencent", "WeChat")
		if subs, e := os.ReadDir(base); e == nil {
			for _, s := range subs {
				if s.IsDir() {
					scan(filepath.Join(base, s.Name(), "kvcomm"))
				}
			}
		}
	}
	return codes
}

func kvcommDirs() []string {
	var out []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		base := filepath.Join(home, "AppData", "Roaming", "Tencent", "WeChat")
		for _, n := range []string{"1", "2", "3", "4"} {
			out = append(out, filepath.Join(base, n, "kvcomm"))
		}
		out = append(out, filepath.Join(home, "AppData", "Roaming", "Tencent", "xwechat_files", "app_data", "net", "kvcomm"))
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		out = append(out,
			filepath.Join(local, "Tencent", "xwechat_files", "app_data", "net", "kvcomm"),
			filepath.Join(local, "Tencent", "WeChat", "xwechat", "net", "kvcomm"),
		)
	}
	return out
}

// DetectImageKey 推导并验证 4.x 图片密钥。
//
// 账号目录下找一个 V2 dat 作为验真样本，逐个 code 尝试，用解出的头部是否
// 是合法图片头来判定，避免把错误密钥写进缓存。
func DetectImageKey(accountDir string) (aesKey []byte, xorKey byte, err error) {
	accountID := filepath.Base(filepath.Clean(accountDir))
	codes := KvcommCodes()
	if len(codes) == 0 {
		return nil, 0, errors.New("未找到 kvcomm 中的 key_<code> 文件")
	}
	sample := findV2Sample(accountDir)
	if sample == nil {
		return nil, 0, errors.New("账号目录下没有 V2 格式的 dat 样本可用于验真")
	}
	cipherText := sample[15:31]
	for _, code := range codes {
		ak, xk := DeriveImageKey(code, accountID)
		dec, derr := aesECBDecrypt(cipherText, ak)
		if derr != nil {
			continue
		}
		if hasImageHeader(dec) {
			return ak, xk, nil
		}
	}
	return nil, 0, fmt.Errorf("%d 个 code 均无法解出合法图片头", len(codes))
}

func findV2Sample(accountDir string) []byte {
	var found []byte
	cnt := 0
	filepath.Walk(filepath.Join(accountDir, "msg"), func(p string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		cnt++
		if cnt > 3000 || found != nil {
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(info.Name()), ".dat") || info.Size() < 31 {
			return nil
		}
		f, e := os.Open(p)
		if e != nil {
			return nil
		}
		head := make([]byte, 31)
		n, _ := f.Read(head)
		f.Close()
		if n == 31 && IsDatV2(head) {
			found = head
			return filepath.SkipAll
		}
		return nil
	})
	return found
}
