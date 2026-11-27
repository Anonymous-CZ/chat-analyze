package media

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"net/http"
	"net/http/httptest"
	"testing"
)

var testStickerKey = []byte("0123456789abcdef")

func pkcs7Pad(b []byte, blockSize int) []byte {
	pad := blockSize - len(b)%blockSize
	return append(append([]byte{}, b...), bytes.Repeat([]byte{byte(pad)}, pad)...)
}

func encryptSticker(t *testing.T, plain, key []byte) []byte {
	t.Helper()
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatalf("cipher: %v", err)
	}
	padded := pkcs7Pad(plain, aes.BlockSize)
	out := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, key).CryptBlocks(out, padded)
	return out
}

type memSink struct {
	files map[string][]byte
}

func (m *memSink) WriteAttachmentBytes(rel string, data []byte) error {
	if m.files == nil {
		m.files = map[string][]byte{}
	}
	m.files[rel] = append([]byte{}, data...)
	return nil
}

func (m *memSink) CopyAttachment(string, string) error { return nil }

// 4.x 表情用 AES-128-CBC，key 与 IV 都等于消息里的 aeskey。
func TestDecryptEmoticon(t *testing.T) {
	plain := []byte("GIF89a\x01\x00\x01\x00\x80\x00\x00\x00\x00\x00\xff\xff\xff!\xf9\x04\x01\x00\x00\x00\x00,\x00\x00\x00\x00\x01\x00\x01\x00\x00\x02\x02D\x01\x00;")
	got, err := DecryptEmoticon(encryptSticker(t, plain, testStickerKey), testStickerKey)
	if err != nil {
		t.Fatalf("DecryptEmoticon: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("解出的内容与原图不一致: % x", got)
	}

	if _, err := DecryptEmoticon([]byte("short"), testStickerKey); err == nil {
		t.Fatal("长度不是块整数倍时必须报错")
	}
	if _, err := DecryptEmoticon(make([]byte, 16), []byte("short")); err == nil {
		t.Fatal("密钥长度不是 16 时必须报错")
	}
}

// StoreRemote 负责下载 → 解密 → 写归档；明文 GIF 直接落地，密文按 key 解。
func TestStoreRemoteDecryptsDownload(t *testing.T) {
	plain := []byte("GIF89a" + string(bytes.Repeat([]byte{0x11}, 40)) + ";")
	cipherText := encryptSticker(t, plain, testStickerKey)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(cipherText)
	}))
	defer srv.Close()

	sink := &memSink{}
	svc := &Service{}
	att, err := svc.StoreRemote(sink, srv.URL, "902130814e427f28961a1a0f9b644cbe", "sticker", testStickerKey)
	if err != nil {
		t.Fatalf("StoreRemote: %v", err)
	}
	if att.Mime != "image/gif" {
		t.Fatalf("mime = %q，期望 image/gif", att.Mime)
	}
	want := AttachmentPath("images", "sticker:902130814e427f28961a1a0f9b644cbe", ".gif")
	if att.Path != want {
		t.Fatalf("path = %q，期望 %q", att.Path, want)
	}
	if !bytes.Equal(sink.files[want], plain) {
		t.Fatal("写入归档的内容不是解密后的 GIF")
	}
	if att.URL != srv.URL {
		t.Fatalf("附件应保留来源地址，得到 %q", att.URL)
	}
}
