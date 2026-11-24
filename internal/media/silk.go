package media

import (
	"bytes"
	"errors"

	"github.com/git-jiadong/go-lame"
	"github.com/git-jiadong/go-silk"
)

// SilkToMP3 把微信语音（silk v3）解码为 PCM 再编码成 MP3。
//
// 采样率固定 24000Hz 单声道：这是微信语音的实际参数，改错会变调。
// 全部在内存完成，不产生临时文件。
func SilkToMP3(silkBuf []byte) ([]byte, error) {
	if len(silkBuf) == 0 {
		return nil, errors.New("语音数据为空")
	}

	var pcm bytes.Buffer
	sw := silk.NewWriter(&pcm)
	sw.Decoder.SetSampleRate(24000)
	if _, err := bytes.NewReader(silkBuf).WriteTo(sw); err != nil {
		return nil, err
	}
	if err := sw.Close(); err != nil {
		return nil, err
	}
	if pcm.Len() == 0 {
		return nil, errors.New("silk 解码结果为空")
	}

	var mp3 bytes.Buffer
	lw := lame.NewWriter(&mp3)
	lw.Encoder.SetInSamplerate(24000)
	lw.Encoder.SetOutSamplerate(24000)
	lw.Encoder.SetNumChannels(1)
	lw.Encoder.SetQuality(5)
	// InitParams 必须在写数据前调用，否则编码器参数不生效。
	lw.Encoder.InitParams()

	if _, err := pcm.WriteTo(lw); err != nil {
		return nil, err
	}
	if err := lw.Close(); err != nil {
		return nil, err
	}
	if mp3.Len() == 0 {
		return nil, errors.New("MP3 编码结果为空")
	}
	return mp3.Bytes(), nil
}
