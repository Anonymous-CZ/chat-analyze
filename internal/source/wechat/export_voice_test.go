//go:build windows

package wechat

import (
	"testing"

	"github.com/chenz/chat-analyze/internal/media"
	"github.com/chenz/chat-analyze/internal/model"
)

// 语音转 MP3 后附件已经是归档内路径；attachMedia 的后处理不能再把它当源文件丢掉。
// 历史上这里会 stat 失败后 continue，表现为「MP3 在盘上但消息里没有语音」。
func TestAttachMediaKeepsArchiveRelativeVoice(t *testing.T) {
	s := &Source{}
	att := model.Attachment{Type: "voice", Path: "attachments/voices/ab/cd.mp3", Mime: "audio/mpeg", Duration: 3}
	m := &model.Message{Kind: model.KindVoice, Attachments: []model.Attachment{att}}

	s.attachMedia(fakeSink{}, &media.Service{}, fakeReader{root: t.TempDir()}, m, newStickerCache(), &voiceStats{})

	if len(m.Attachments) != 1 {
		t.Fatalf("语音附件被丢弃: %+v", m.Attachments)
	}
	if m.Attachments[0].Path != att.Path || m.Attachments[0].Duration != 3 {
		t.Fatalf("语音附件被改写: %+v", m.Attachments[0])
	}
}

func TestVoiceKeyStable(t *testing.T) {
	withSvr := model.Message{
		Source: "wechat", Account: "acc", ID: "msg3-1-2",
		Extra: map[string]string{"wechat:svrId": "1001"},
	}
	if got := voiceKey(withSvr); got != "acc:1001" {
		t.Fatalf("3.x 路径种子变化会破坏既有归档路径: %q", got)
	}
	noSvr := model.Message{Source: "wechat", Account: "acc", ID: "message_0-7"}
	if got := voiceKey(noSvr); got != "wechat|acc|message_0-7" {
		t.Fatalf("4.x 路径种子应为消息 ID: %q", got)
	}
}

func TestVoiceDurationMs(t *testing.T) {
	cases := []struct {
		raw  string
		want int
	}{
		{"", 0},
		{"abc", 0},
		{"-5", 0},
		{"3200", 3200},
	}
	for _, c := range cases {
		m := model.Message{Extra: map[string]string{"wechat:voiceMs": c.raw}}
		if got := voiceDurationMs(m); got != c.want {
			t.Errorf("voiceDurationMs(%q) = %d，期望 %d", c.raw, got, c.want)
		}
	}
}

type fakeSink struct{}

func (fakeSink) WriteAttachmentBytes(string, []byte) error { return nil }
func (fakeSink) CopyAttachment(string, string) error       { return nil }

// fakeReader 只实现 reader 接口；不实现 voiceProvider，用来验证附件保留逻辑本身。
type fakeReader struct{ root string }

func (r fakeReader) Root() string                                     { return r.root }
func (r fakeReader) Account() string                                  { return "acc" }
func (r fakeReader) Self() model.Member                               { return model.Member{} }
func (r fakeReader) Sessions() ([]model.Session, error)               { return nil, nil }
func (r fakeReader) Messages(string, func(model.Message) error) error { return nil }
func (r fakeReader) Members(string) ([]model.Member, error)           { return nil, nil }
func (r fakeReader) Close() error                                     { return nil }
