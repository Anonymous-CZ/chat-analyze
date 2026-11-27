package media

import (
	"bytes"
	"crypto/aes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"testing"
)

// buildV2Dat 按微信 4.x V2 格式拼一份 dat：
//
//	magic(6) + aesSize(4, LE) + xorSize(4, LE) + pad(1) + AES密文 + 明文中段 + XOR尾段
//
// aesPlainLen 是头部记录的 AES 段「明文」长度，密文段按 PKCS7 补齐
// （明文长度是 16 的整数倍时会再多补满一整块，这正是对齐歧义的来源）。
func buildV2Dat(t *testing.T, plain []byte, aesPlainLen, xorTailLen int, key []byte, xorKey byte) []byte {
	t.Helper()
	if aesPlainLen <= 0 || xorTailLen <= 0 || aesPlainLen+xorTailLen > len(plain) {
		t.Fatalf("参数不合法: plain=%d aes=%d xor=%d", len(plain), aesPlainLen, xorTailLen)
	}
	aesPart := plain[:aesPlainLen]
	mid := plain[aesPlainLen : len(plain)-xorTailLen]
	tail := plain[len(plain)-xorTailLen:]

	padLen := aes.BlockSize - aesPlainLen%aes.BlockSize
	padded := append(append([]byte{}, aesPart...), bytes.Repeat([]byte{byte(padLen)}, padLen)...)

	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatalf("cipher: %v", err)
	}
	cipherText := make([]byte, len(padded))
	for i := 0; i < len(padded); i += aes.BlockSize {
		block.Encrypt(cipherText[i:i+aes.BlockSize], padded[i:i+aes.BlockSize])
	}

	body := append(append([]byte{}, cipherText...), mid...)
	for _, b := range tail {
		body = append(body, b^xorKey)
	}

	out := []byte{0x07, 0x08, 0x56, 0x32, 0x08, 0x07}
	var buf [4]byte
	binary.LittleEndian.PutUint32(buf[:], uint32(aesPlainLen))
	out = append(out, buf[:]...)
	binary.LittleEndian.PutUint32(buf[:], uint32(xorTailLen))
	out = append(out, buf[:]...)
	out = append(out, 0)
	return append(out, body...)
}

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	rng := rand.New(rand.NewSource(42))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{
				R: uint8(rng.Intn(256)),
				G: uint8(x * 3 % 256),
				B: uint8(y * 5 % 256),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png encode: %v", err)
	}
	return buf.Bytes()
}

// aesSize 是 16 的整数倍时，真正的密文段要多一个块。少读一个块的候选
// 仍然以 IEND 结尾，但 IDAT 只能解出前几行像素——以前会被误判成"完整"，
// 导出后浏览器只画出顶部一条。这里锁定必须选出像素完整的那个候选。
func TestDecryptDatV2PicksCompletePNGWhenAESAligned(t *testing.T) {
	plain := testPNG(t, 64, 40)
	key := []byte("0123456789abcdef")
	const xorKey = byte(0x5a)

	dat := buildV2Dat(t, plain, 512, 96, key, xorKey)
	got, err := DecryptDatV2(dat, key, xorKey)
	if err != nil {
		t.Fatalf("DecryptDatV2: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("解出的明文与原图不一致：got %d 字节，want %d 字节", len(got), len(plain))
	}
	if !pngPixelsComplete(got) {
		t.Fatal("解出的 PNG 像素数据不完整")
	}
}

// aesSize 不是块整数倍时，头部长度本身就要补齐到块边界，第一个候选即正确。
func TestDecryptDatV2HandlesUnalignedAESSize(t *testing.T) {
	plain := testPNG(t, 64, 40)
	key := []byte("0123456789abcdef")
	const xorKey = byte(0x3c)

	dat := buildV2Dat(t, plain, 500, 64, key, xorKey)
	got, err := DecryptDatV2(dat, key, xorKey)
	if err != nil {
		t.Fatalf("DecryptDatV2: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("解出的明文与原图不一致：got %d 字节，want %d 字节", len(got), len(plain))
	}
}
