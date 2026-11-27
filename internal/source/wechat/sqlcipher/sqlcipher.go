// Package sqlcipher 实现 SQLCipher 页级解密。
//
// 微信 3.x 与 4.x 用的是同一套页结构，只有参数不同：
//
//	v3: key   = PBKDF2-HMAC-SHA1(password, salt, 64000, 32)
//	    macKey= PBKDF2-HMAC-SHA1(key, salt^0x3a, 2, 32)
//	    reserve = 48  (iv 16 + hmac 20 对齐到 16)
//	v4: key   = 进程内存里直接取到的 enc_key（已派生完成）
//	    macKey= PBKDF2-HMAC-SHA512(key, salt^0x3a, 2, 32)
//	    reserve = 80  (iv 16 + hmac 64)
//
// 页布局（page1）：
//
//	[0:16]                      salt（仅第一页有）
//	[16 : PageSize-reserve]     AES-256-CBC 密文
//	[.. : ..+16]                IV
//	[.. : PageSize]             HMAC（前 hmacLen 字节有效，其余为对齐填充）
//
// 校验通过是“密钥正确”的唯一判据；任何提取策略声称成功都必须过 CheckPage1。
package sqlcipher

import (
	"bufio"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha512"
	"fmt"
	"hash"
	"io"
	"os"

	"golang.org/x/crypto/pbkdf2"
)

const (
	// PageSize 微信把 SQLCipher 默认的 1024 改成了 4096。
	PageSize = 4096
	// SaltSize SQLCipher 盐长度。
	SaltSize = 16
	// IVSize AES-CBC 初始向量长度。
	IVSize = 16
	// KeySize 明文 key 长度（v3 的 password / v4 的 enc_key）。
	KeySize = 32
	// MACIter SQLCipher 派生 macKey 固定为 2 轮，这是规范不是可调参数。
	MACIter = 2
)

// Variant 描述某一代微信的 SQLCipher 参数。
type Variant struct {
	Name    string
	Iter    int
	NewHash func() hash.Hash
	HMACLen int
	Reserve int
	// DeriveKey 由 salt 推导 AES 密钥。v4 的 key 已是最终密钥，直接返回。
	DeriveKey func(key, salt []byte) []byte
}

// V3 微信 3.x（SQLCipher 3 参数）。
var V3 = Variant{
	Name:    "sqlcipher3",
	Iter:    64000,
	NewHash: sha1.New,
	HMACLen: sha1.Size,
	Reserve: 48,
	DeriveKey: func(password, salt []byte) []byte {
		return pbkdf2.Key(password, salt, 64000, KeySize, sha1.New)
	},
}

// V4 微信 4.x（SQLCipher 4 参数）。
var V4 = Variant{
	Name:      "sqlcipher4",
	Iter:      256000,
	NewHash:   sha512.New,
	HMACLen:   sha512.Size,
	Reserve:   80,
	DeriveKey: func(encKey, _ []byte) []byte { return encKey },
}

func (v Variant) macKey(aesKey, salt []byte) []byte {
	macSalt := make([]byte, len(salt))
	for i := range salt {
		macSalt[i] = salt[i] ^ 0x3a
	}
	return pbkdf2.Key(aesKey, macSalt, MACIter, KeySize, v.NewHash)
}

// CheckPage1 用已读入的第一页校验密钥是否正确。
func (v Variant) CheckPage1(page, key []byte) bool {
	if len(key) != KeySize || len(page) < PageSize {
		return false
	}
	salt := page[:SaltSize]
	aesKey := v.DeriveKey(key, salt)
	mk := v.macKey(aesKey, salt)

	bodyEnd := PageSize - v.Reserve
	body := page[SaltSize:bodyEnd]
	iv := page[bodyEnd : bodyEnd+IVSize]
	want := page[bodyEnd+IVSize : bodyEnd+IVSize+v.HMACLen]

	mac := hmac.New(v.NewHash, mk)
	mac.Write(body)
	mac.Write(iv)
	mac.Write([]byte{1, 0, 0, 0})
	return hmac.Equal(mac.Sum(nil), want)
}

// DecryptFile 把 path 解密写到 dst，先校验第一页再逐页解密。
func (v Variant) DecryptFile(path string, key []byte, dst string) error {
	if len(key) != KeySize {
		return fmt.Errorf("密钥长度 %d，需要 %d", len(key), KeySize)
	}
	src, err := os.Open(path)
	if err != nil {
		return err
	}
	defer src.Close()

	page1 := make([]byte, PageSize)
	if _, err := io.ReadFull(src, page1); err != nil {
		return fmt.Errorf("读取第一页失败: %w", err)
	}
	if !v.CheckPage1(page1, key) {
		return fmt.Errorf("密钥与数据库不匹配: %s", path)
	}

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	salt := page1[:SaltSize]
	aesKey := v.DeriveKey(key, salt)
	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return err
	}

	w := bufio.NewWriterSize(out, PageSize*16)
	// SQLite 文件头 16 字节替换掉第一页的 salt，其余页保持原长度。
	if _, err := w.Write([]byte("SQLite format 3\x00")); err != nil {
		return err
	}
	if err := v.decryptPage(block, w, page1, true); err != nil {
		return err
	}

	page := make([]byte, PageSize)
	for {
		n, err := io.ReadFull(src, page)
		if err != nil {
			if err == io.EOF || err == io.ErrUnexpectedEOF {
				break
			}
			return err
		}
		if n != PageSize {
			break
		}
		if err := v.decryptPage(block, w, page, false); err != nil {
			return err
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}
	return out.Sync()
}

// decryptPage 解密单页并写 body + iv + hmac 尾部（保持 SQLite 页大小不变）。
func (v Variant) decryptPage(block cipher.Block, w io.Writer, page []byte, first bool) error {
	bodyStart := 0
	if first {
		bodyStart = SaltSize
	}
	bodyEnd := PageSize - v.Reserve

	body := page[bodyStart:bodyEnd]
	iv := page[bodyEnd : bodyEnd+IVSize]
	tail := page[bodyEnd:]

	if len(body)%aes.BlockSize != 0 {
		return fmt.Errorf("页内密文长度 %d 不是 AES 块大小的整数倍", len(body))
	}
	dec := make([]byte, len(body))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(dec, body)

	if _, err := w.Write(dec); err != nil {
		return err
	}
	_, err := w.Write(tail)
	return err
}

// LoadPages 读取若干数据库文件的第一页，返回 相对路径 -> page1。
//
// 密钥提取会拿成百上千个候选 key 做校验，若每个候选都重新打开文件，
// 光是系统调用就会把提取拖到分钟级，因此统一预读进内存。
func LoadPages(paths map[string]string) (map[string][]byte, error) {
	out := make(map[string][]byte, len(paths))
	for rel, full := range paths {
		page, err := LoadPage(full)
		if err != nil {
			continue
		}
		out[rel] = page
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("没有可读取的数据库文件")
	}
	return out, nil
}

// LoadPage 读取单个数据库的第一页。
func LoadPage(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	page := make([]byte, PageSize)
	if _, err := io.ReadFull(f, page); err != nil {
		return nil, fmt.Errorf("读取 %s 第一页失败: %w", path, err)
	}
	return page, nil
}

// SaltHex 返回第一页里的 salt 十六进制串（用于把 key blob 与具体数据库对上）。
func SaltHex(page []byte) string {
	if len(page) < SaltSize {
		return ""
	}
	var b [SaltSize]byte
	copy(b[:], page[:SaltSize])
	return fmt.Sprintf("%x", b[:])
}

// PageSalt 返回 salt 的字节副本。
func PageSalt(page []byte) []byte {
	if len(page) < SaltSize {
		return nil
	}
	return append([]byte(nil), page[:SaltSize]...)
}
