package media

import (
	"crypto/md5"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/chenz/chat-analyze/internal/model"
)

// Sink 是归档写入能力的最小集合，由 archive.Writer 实现。
//
// 用接口而不是直接依赖 *archive.Writer，是为了让 media 可以在测试里用内存实现，
// 同时保持 archive 与 media 之间没有反向依赖。
type Sink interface {
	WriteAttachmentBytes(rel string, data []byte) error
	CopyAttachment(src, rel string) error
}

// ImageKey 是 4.x 图片的 V2 解密密钥；3.x 不需要（单字节 XOR 自解析）。
type ImageKey struct {
	AES []byte
	XOR byte
	OK  bool
}

// Service 把来源侧的媒体文件转换并写入归档。
//
// 一个 Service 属于一次导出（app 层还有一个长驻实例供 /media 按需转码使用），
// Store 允许被多个 goroutine 同时调用：计数器用原子操作，同一源文件的并发
// 请求会被合并成一次转换，避免两个 worker 同时写同一个归档路径。
type Service struct {
	FF       *FFmpeg
	ImageKey ImageKey
	// DeferImages 为 true 时保留 wxgf 原图，不在导出阶段调用 ffmpeg。
	DeferImages bool

	failures atomic.Int64
	deferred atomic.Int64

	mu       sync.Mutex
	inflight map[string]*storeCall

	cacheMu  sync.RWMutex
	cacheDir string
}

// SetCacheDir 设置按需转码缓存的根目录（文件落在 <dir>/wxgf 下）。
// 传空串表示使用默认位置。
func (s *Service) SetCacheDir(dir string) {
	s.cacheMu.Lock()
	s.cacheDir = dir
	s.cacheMu.Unlock()
}

// CacheDir 返回缓存根目录；未配置时退回系统用户缓存目录。
func (s *Service) CacheDir() string {
	s.cacheMu.RLock()
	dir := s.cacheDir
	s.cacheMu.RUnlock()
	if dir != "" {
		return dir
	}
	return defaultCacheRoot()
}

// storeCall 是一次「同一源文件」转换的在途结果。
type storeCall struct {
	ready chan struct{}
	att   model.Attachment
	err   error
}

// NewService 构造媒体服务。
func NewService(ffmpegPath string, key ImageKey) *Service {
	return &Service{FF: SharedFFmpeg(ffmpegPath), ImageKey: key}
}

// Failures 返回无法还原的附件数量，供导出结束后给用户一个完整性结论。
func (s *Service) Failures() int { return int(s.failures.Load()) }

// Fail 记录一次附件还原失败（来源适配器自行处理失败时使用）。
func (s *Service) Fail() { s.failures.Add(1) }

// DeferredCount 返回因「稍后按需转码」而没有转成 JPEG 的图片数量。
func (s *Service) DeferredCount() int { return int(s.deferred.Load()) }

// Store 解密/转码 srcPath 并写入 sink，返回归档内的附件描述。
//
// kindHint 决定走哪条处理链：image / voice / video / file / sticker。
// 任何一步失败都不会中断导出：退化为原样复制，并在 Attachment.Type 后加
// ":raw" 标记，让前端能提示「该附件未还原」。
func (s *Service) Store(sink Sink, srcPath, kindHint string) (model.Attachment, error) {
	key := kindHint + "\x00" + srcPath

	s.mu.Lock()
	if s.inflight == nil {
		s.inflight = make(map[string]*storeCall)
	}
	if call, ok := s.inflight[key]; ok {
		s.mu.Unlock()
		<-call.ready
		return call.att, call.err
	}
	call := &storeCall{ready: make(chan struct{})}
	s.inflight[key] = call
	s.mu.Unlock()

	att, err := s.store(sink, srcPath, kindHint)
	call.att, call.err = att, err
	close(call.ready)

	// 只合并「同时发生」的请求，不在导出全程缓存结果：附件数量可达十万级，
	// 常驻 map 会白白吃掉几十 MB，而重复的源文件本来就很少见。
	s.mu.Lock()
	delete(s.inflight, key)
	s.mu.Unlock()
	return att, err
}

func (s *Service) store(sink Sink, srcPath, kindHint string) (model.Attachment, error) {
	st, err := os.Stat(srcPath)
	if err != nil {
		return model.Attachment{}, err
	}
	if st.IsDir() {
		return model.Attachment{}, errors.New("附件路径指向目录")
	}

	switch kindHint {
	case "image", "sticker":
		return s.storeImage(sink, srcPath, kindHint, st.Size())
	case "voice":
		return s.storeVoice(sink, srcPath, st.Size())
	default:
		return s.copyRaw(sink, srcPath, kindHint, st.Size())
	}
}

func (s *Service) storeImage(sink Sink, srcPath, kind string, size int64) (model.Attachment, error) {
	data, err := os.ReadFile(srcPath)
	if err != nil {
		return model.Attachment{}, err
	}

	out, ext := data, ""
	switch {
	case IsDatV2(data):
		if !s.ImageKey.OK {
			s.Fail()
			return s.writeRaw(sink, srcPath, data, kind, "dat", size,
				errors.New("缺少微信 4.x 图片解密密钥"))
		}
		plain, derr := DecryptDatV2(data, s.ImageKey.AES, s.ImageKey.XOR)
		if derr != nil {
			s.Fail()
			return s.writeRaw(sink, srcPath, data, kind, "dat", size, derr)
		}
		out, ext = plain, DetectExt(plain)
	case IsWxgf(data):
		// 明文 wxgf，交给下面的统一转码。
		out, ext = data, ".wxgf"
	case strings.EqualFold(filepath.Ext(srcPath), ".dat"):
		plain, dext, derr := DecryptXorDat(data)
		if derr != nil {
			s.Fail()
			return s.writeRaw(sink, srcPath, data, kind, "dat", size, derr)
		}
		out, ext = plain, dext
	}

	// 关键：4.x 的 V2 解密结果经常就是 wxgf，必须在解密之后再判断并转码，
	// 只看原始密文的文件头会漏掉这一整批（表现为归档里全是 .wxgf 打不开）。
	if IsWxgf(out) {
		if s.DeferImages {
			// 延后转码：保留 wxgf 明文（内容与密钥无关，可安全落档），
			// /media 首次读取时再调 ffmpeg 并把结果写进本机缓存。
			ext = ".wxgf"
			s.deferred.Add(1)
		} else {
			jpg, jerr := s.FF.WxgfToJPEG(out)
			if jerr != nil {
				s.Fail()
				return s.writeRaw(sink, srcPath, out, kind, "wxgf", size, jerr)
			}
			out, ext = jpg, ".jpg"
		}
	}
	if ext == "" {
		ext = DetectExt(out)
	}
	if ext == "" {
		ext = filepath.Ext(srcPath)
	}
	if ext == "" {
		ext = ".bin"
	}

	rel := AttachmentPath("images", srcPath, ext)
	if err := sink.WriteAttachmentBytes(rel, out); err != nil {
		return model.Attachment{}, err
	}
	return model.Attachment{
		Type:     kind,
		Path:     rel,
		Mime:     mimeOfExt(ext),
		Size:     int64(len(out)),
		Width:    0,
		Height:   0,
		FileName: filepath.Base(srcPath),
	}, nil
}

func (s *Service) storeVoice(sink Sink, srcPath string, size int64) (model.Attachment, error) {
	data, err := os.ReadFile(srcPath)
	if err != nil {
		return model.Attachment{}, err
	}
	// silk v3 常见两种头：0x02（带长度）或 "SILK" 魔数；无损音频文件则不是 silk。
	if isSilk(data) {
		if mp3, merr := SilkToMP3(data); merr == nil {
			rel := AttachmentPath("voices", srcPath, ".mp3")
			if err := sink.WriteAttachmentBytes(rel, mp3); err != nil {
				return model.Attachment{}, err
			}
			return model.Attachment{Type: "voice", Path: rel, Mime: "audio/mpeg", Size: int64(len(mp3))}, nil
		}
		s.Fail()
	}
	return s.copyRaw(sink, srcPath, "voice", size)
}

func isSilk(b []byte) bool {
	if len(b) < 4 {
		return false
	}
	if b[0] == 0x02 {
		return true
	}
	return string(b[:4]) == "SILK"
}

func (s *Service) copyRaw(sink Sink, srcPath, kind string, size int64) (model.Attachment, error) {
	ext := strings.ToLower(filepath.Ext(srcPath))
	if ext == "" {
		ext = ".bin"
	}
	rel := AttachmentPath(bucketFor(kind), srcPath, ext)
	if err := sink.CopyAttachment(srcPath, rel); err != nil {
		return model.Attachment{}, err
	}
	return model.Attachment{
		Type:     kind,
		Path:     rel,
		Mime:     mimeOfExt(ext),
		Size:     size,
		FileName: filepath.Base(srcPath),
	}, nil
}

func (s *Service) writeRaw(sink Sink, srcPath string, data []byte, kind, ext string, size int64, cause error) (model.Attachment, error) {
	rel := AttachmentPath(bucketFor(kind), srcPath, "."+ext)
	if err := sink.WriteAttachmentBytes(rel, data); err != nil {
		return model.Attachment{}, err
	}
	return model.Attachment{
		Type:     kind + ":raw",
		Path:     rel,
		Size:     size,
		FileName: filepath.Base(srcPath),
	}, fmt.Errorf("附件未还原（保留原始文件）: %w", cause)
}

func bucketFor(kind string) string {
	switch kind {
	case "image", "sticker":
		return "images"
	case "voice":
		return "voices"
	case "video":
		return "videos"
	default:
		return "files"
	}
}

// AttachmentPath 生成归档内的附件相对路径：attachments/<bucket>/<hash 前2位>/<hash><ext>。
//
// 用源路径的 md5 作为文件名，保证同一文件重复导出得到同一路径（幂等），
// 两级目录避免单目录堆积十万个文件。
func AttachmentPath(bucket, srcPath, ext string) string {
	sum := md5.Sum([]byte(filepath.ToSlash(srcPath)))
	h := hex.EncodeToString(sum[:])
	return path.Join("attachments", bucket, h[:2], h+ext)
}

func mimeOfExt(ext string) string {
	switch strings.ToLower(ext) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".mp3":
		return "audio/mpeg"
	case ".mp4":
		return "video/mp4"
	case ".pdf":
		return "application/pdf"
	case ".silk":
		return "application/octet-stream"
	}
	return ""
}

// CopyTo 把任意文件复制到 dst（导出层复制非转换类附件时使用）。
func CopyTo(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dst)
		return err
	}
	return out.Close()
}
