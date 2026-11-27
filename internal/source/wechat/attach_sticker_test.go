//go:build windows

package wechat

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/chenz/chat-analyze/internal/media"
	"github.com/chenz/chat-analyze/internal/model"
)

type stickerSink struct {
	files map[string][]byte
}

func (s *stickerSink) WriteAttachmentBytes(rel string, data []byte) error {
	if s.files == nil {
		s.files = map[string][]byte{}
	}
	s.files[rel] = append([]byte{}, data...)
	return nil
}

func (s *stickerSink) CopyAttachment(string, string) error { return nil }

// encryptSticker 复刻微信 4.x 表情的加密：AES-128-CBC，key 与 IV 都是 aeskey。
func encryptSticker(t *testing.T, plain, key []byte) []byte {
	t.Helper()
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatalf("cipher: %v", err)
	}
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	padded := append(append([]byte{}, plain...), bytes.Repeat([]byte{byte(pad)}, pad)...)
	out := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, key).CryptBlocks(out, padded)
	return out
}

func TestAttachStickerDownloadsOnce(t *testing.T) {
	key := []byte("0123456789abcdef")
	plain := []byte("GIF89a" + string(bytes.Repeat([]byte{0x22}, 64)) + ";")

	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write(encryptSticker(t, plain, key))
	}))
	defer srv.Close()

	extra := func() map[string]string {
		return map[string]string{
			"wechat:stickerUrl": srv.URL,
			"wechat:stickerKey": hex.EncodeToString(key),
			"wechat:stickerMd5": "902130814e427f28961a1a0f9b644cbe",
			"wechat:keep":       "1",
		}
	}

	src := &Source{}
	svc := &media.Service{}
	sink := &stickerSink{}
	cache := map[string]model.Attachment{}

	first := &model.Message{Kind: model.KindSticker, Extra: extra()}
	src.attachSticker(sink, svc, first, cache)

	if len(first.Attachments) != 1 {
		t.Fatalf("应写入 1 个附件，得到 %d", len(first.Attachments))
	}
	if first.Attachments[0].Mime != "image/gif" {
		t.Fatalf("mime = %q", first.Attachments[0].Mime)
	}
	if !bytes.Equal(sink.files[first.Attachments[0].Path], plain) {
		t.Fatal("归档里的内容不是解密后的 GIF")
	}
	if _, ok := first.Extra["wechat:stickerKey"]; ok {
		t.Fatal("密钥不能留在消息 Extra 里（会写进归档）")
	}
	if first.Extra["wechat:keep"] != "1" {
		t.Fatal("与表情无关的 Extra 不能被动到")
	}

	second := &model.Message{Kind: model.KindSticker, Extra: extra()}
	src.attachSticker(sink, svc, second, cache)
	if len(second.Attachments) != 1 || second.Attachments[0].Path != first.Attachments[0].Path {
		t.Fatal("同一张表情应复用缓存里的附件")
	}
	if hits != 1 {
		t.Fatalf("同一张表情只应下载一次，实际请求 %d 次", hits)
	}
}

func TestAttachStickerSkipsWithoutKey(t *testing.T) {
	src := &Source{}
	sink := &stickerSink{}
	m := &model.Message{Kind: model.KindSticker, Extra: map[string]string{
		"wechat:stickerUrl": "https://cdn/should-not-fetch",
		"wechat:stickerMd5": "902130814e427f28961a1a0f9b644cbe",
	}}
	src.attachSticker(sink, &media.Service{}, m, map[string]model.Attachment{})
	if len(m.Attachments) != 0 {
		t.Fatal("没有 aeskey 时不应产出附件")
	}
	if m.Extra != nil {
		t.Fatalf("表情相关的 Extra 应被清掉，得到 %v", m.Extra)
	}
}
