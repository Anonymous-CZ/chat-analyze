// Package dingtalk 是钉钉适配器。
//
// 源项目的钉钉支持是 Python（FastAPI + PyCryptodome），与 Go 侧通过
// 隐式的目录/JSON 契约耦合。本包把它整体重写为 Go：
//
//	discover  探测数据目录、uid、salt、版本
//	decrypt   AES-128-ECB 逐页解密（V2: md5(uid)；V3: PBKDF2+MD5）
//	reader    读取已解密库的会话与消息
//
// 不再需要 Python 运行时，也不再有两套解析实现。
package dingtalk

import (
	"crypto/aes"
	"crypto/md5"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"io"
	"os"

	"golang.org/x/crypto/pbkdf2"
)

const (
	// PageSize 钉钉按 4096 字节分页加密。
	PageSize = 4096
	// v3Salt PBKDF2 的盐，逆向得到的固定值（截断到 8 字节）。
	v3Salt = "666DingT"
	// v3Iter V3 的 PBKDF2 迭代次数。
	v3Iter = 1000
)

// KeyV2 由 md5(uid) 的前 16 位十六进制字符构成 AES-128 密钥。
func KeyV2(uid string) []byte {
	sum := md5.Sum([]byte(uid))
	return []byte(hex.EncodeToString(sum[:])[:16])
}

// KeyV3 由 PBKDF2(uid+salt) + MD5 推导 AES-128 密钥。
func KeyV3(uid, saltHex string) ([]byte, error) {
	if saltHex == "" {
		return nil, errors.New("缺少 V3 salt（应来自数据目录下的 user_config）")
	}
	dk := pbkdf2.Key([]byte(uid+saltHex), []byte(v3Salt), v3Iter, 32, sha1.New)
	sum := md5.Sum(dk)
	return []byte(hex.EncodeToString(sum[:])[:16]), nil
}

// Key 按版本选择推导方式。
func Key(uid string, version int, saltHex string) ([]byte, error) {
	if version >= 3 {
		return KeyV3(uid, saltHex)
	}
	return KeyV2(uid), nil
}

func decryptECB(key, data []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(data))
	// 只有完整的 4096 字节块被加密，末尾不足一页的部分原样保留。
	for off := 0; off+PageSize <= len(data); off += PageSize {
		page := data[off : off+PageSize]
		for i := 0; i < PageSize; i += aes.BlockSize {
			block.Decrypt(out[off+i:off+i+aes.BlockSize], page[i:i+aes.BlockSize])
		}
	}
	copy(out[(len(data)/PageSize)*PageSize:], data[(len(data)/PageSize)*PageSize:])
	return out, nil
}

// VerifyKey 用第一页判断密钥是否正确。
//
// 注意必须单独解密前 16 字节，不能复用整库的「按整页解密」逻辑：
// 后者对不足一页的输入会原样保留，导致这里永远判定失败。
func VerifyKey(key []byte, dbPath string) bool {
	f, err := os.Open(dbPath)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 16)
	if _, err := io.ReadFull(f, head); err != nil {
		return false
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return false
	}
	plain := make([]byte, 16)
	block.Decrypt(plain, head)
	return string(plain) == "SQLite format 3\x00"
}

// DecryptDatabase 把加密库解密到 dst，并处理同名 -wal。
func DecryptDatabase(src, dst string, key []byte) error {
	raw, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	plain, err := decryptECB(key, raw)
	if err != nil {
		return err
	}
	if len(plain) < 16 || string(plain[:16]) != "SQLite format 3\x00" {
		return errors.New("解密结果没有 SQLite 文件头，请检查 uid 与 salt")
	}
	if err := os.WriteFile(dst, plain, 0o644); err != nil {
		return err
	}
	// WAL 里是最近的消息，不能丢；处理失败不影响主库，只是少了最新部分。
	_ = decryptWAL(src+"-wal", dst+"-wal", key)
	return nil
}

var walMagics = [][]byte{{0x37, 0x7f, 0x06, 0x82}, {0x37, 0x7f, 0x06, 0x83}}

// decryptWAL 解密 WAL：只有 page body 被加密，32 字节头与 24 字节帧头是明文。
//
// 但帧校验和是对密文计算的，解密后必须重算并写回，否则 SQLite 会把
// 每一帧判定为损坏并静默丢弃——这正是「最近消息消失」的根因。
func decryptWAL(src, dst string, key []byte) error {
	raw, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if len(raw) < 32 {
		return errors.New("WAL 过小")
	}
	valid := false
	for _, m := range walMagics {
		if string(raw[:4]) == string(m) {
			valid = true
			break
		}
	}
	if !valid {
		return errors.New("WAL 头部不是明文 SQLite 格式，跳过")
	}

	pageSize := int(raw[8])<<24 | int(raw[9])<<16 | int(raw[10])<<8 | int(raw[11])
	if pageSize <= 0 || pageSize > 65536 {
		pageSize = PageSize
	}
	frameSize := 24 + pageSize
	s1 := uint32(raw[24])<<24 | uint32(raw[25])<<16 | uint32(raw[26])<<8 | uint32(raw[27])
	s2 := uint32(raw[28])<<24 | uint32(raw[29])<<16 | uint32(raw[30])<<8 | uint32(raw[31])

	block, err := aes.NewCipher(key)
	if err != nil {
		return err
	}

	encryptedPages := true
	if 32+frameSize <= len(raw) {
		first := append([]byte(nil), raw[56:32+frameSize]...)
		dec := make([]byte, pageSize)
		for i := 0; i+16 <= pageSize; i += 16 {
			block.Decrypt(dec[i:i+16], first[i:i+16])
		}
		if !looksLikePage(dec) && looksLikePage(first) {
			encryptedPages = false
		}
	}

	for off := 32; off+frameSize <= len(raw); off += frameSize {
		if !encryptedPages {
			break
		}
		pageStart := off + 24
		page := raw[pageStart : pageStart+pageSize]
		dec := make([]byte, pageSize)
		for i := 0; i+16 <= pageSize; i += 16 {
			block.Decrypt(dec[i:i+16], page[i:i+16])
		}
		copy(page, dec)

		// 重新计算滚动校验和：帧头前 8 字节 + 解密后的 page。
		sumData := append(append([]byte(nil), raw[off:off+8]...), dec...)
		s1, s2 = walChecksum(sumData, s1, s2)
		raw[off+16] = byte(s1 >> 24)
		raw[off+17] = byte(s1 >> 16)
		raw[off+18] = byte(s1 >> 8)
		raw[off+19] = byte(s1)
		raw[off+20] = byte(s2 >> 24)
		raw[off+21] = byte(s2 >> 16)
		raw[off+22] = byte(s2 >> 8)
		raw[off+23] = byte(s2)
	}
	return os.WriteFile(dst, raw, 0o644)
}

func walChecksum(data []byte, s1, s2 uint32) (uint32, uint32) {
	for i := 0; i+8 <= len(data); i += 8 {
		x := uint32(data[i]) | uint32(data[i+1])<<8 | uint32(data[i+2])<<16 | uint32(data[i+3])<<24
		y := uint32(data[i+4]) | uint32(data[i+5])<<8 | uint32(data[i+6])<<16 | uint32(data[i+7])<<24
		s1 += x + s2
		s2 += y + s1
	}
	return s1, s2
}

func looksLikePage(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	switch b[0] {
	case 0x02, 0x05, 0x0A, 0x0D:
		return true
	}
	return len(b) >= 16 && string(b[:16]) == "SQLite format 3\x00"
}
