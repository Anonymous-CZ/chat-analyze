package media

import (
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/chenz/chat-analyze/internal/model"
)

// EmoticonLimit 是单张表情的下载上限（动图常见 1–2 MB，20 MB 足够且能挡住误抓的大文件）。
const EmoticonLimit = 20 << 20

var emoticonClient = &http.Client{Timeout: 25 * time.Second}

// DecryptEmoticon 解密微信 4.x 表情消息里的 encrypturl / externurl 内容。
//
// 实测：AES-128-CBC，key 与 IV 都等于消息 XML 里 aeskey（16 字节 hex 解码）；
// 填充是 PKCS7。明文可能是 GIF（动图）或 wxgf（HEVC 静帧），后者交给 ffmpeg。
func DecryptEmoticon(data, key []byte) ([]byte, error) {
	if len(key) != aes.BlockSize {
		return nil, fmt.Errorf("表情密钥长度 %d，需要 16", len(key))
	}
	if len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return nil, errors.New("表情密文长度不是块大小整数倍")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, key).CryptBlocks(out, data)
	return pkcs7Unpad(out), nil
}

// StoreRemote 下载一个远端表情、必要时解密转码，然后写入归档。
//
// rawURL 来自消息 XML（优先 encrypturl：动图；退而求其次 externurl：静帧）；
// name 用表情 md5，保证同一张表情只落一个文件；key 是 aeskey 解码后的 16 字节。
func (s *Service) StoreRemote(sink Sink, rawURL, name, kind string, key []byte) (model.Attachment, error) {
	data, err := downloadEmoticon(rawURL)
	if err != nil {
		return model.Attachment{}, err
	}
	if !hasImageHeader(data) {
		if len(key) != aes.BlockSize {
			return model.Attachment{}, errors.New("表情内容已加密，但没有可用的 aeskey")
		}
		plain, derr := DecryptEmoticon(data, key)
		if derr != nil {
			return model.Attachment{}, derr
		}
		data = plain
	}
	if IsWxgf(data) {
		jpg, jerr := s.FF.WxgfToJPEG(data)
		if jerr != nil {
			return model.Attachment{}, jerr
		}
		data = jpg
	}
	ext := DetectExt(data)
	if ext == "" || ext == ".wxgf" {
		return model.Attachment{}, errors.New("表情内容不是可识别的图片")
	}

	rel := AttachmentPath("images", "sticker:"+name, ext)
	if err := sink.WriteAttachmentBytes(rel, data); err != nil {
		return model.Attachment{}, err
	}
	return model.Attachment{
		Type:     kind,
		Path:     rel,
		Mime:     mimeOfExt(ext),
		Size:     int64(len(data)),
		FileName: name,
		URL:      rawURL,
	}, nil
}

func downloadEmoticon(rawURL string) ([]byte, error) {
	u := strings.TrimSpace(rawURL)
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		return nil, errors.New("不支持的地址协议")
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) chat-analyze/0.1")
	req.Header.Set("Accept", "image/*,*/*;q=0.8")

	resp, err := emoticonClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("下载表情失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("下载表情失败: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, EmoticonLimit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > EmoticonLimit {
		return nil, fmt.Errorf("表情超过 %d MB，跳过", EmoticonLimit>>20)
	}
	if len(data) == 0 {
		return nil, errors.New("下载到空文件")
	}
	return data, nil
}
