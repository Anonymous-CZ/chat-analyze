package v4

import (
	"testing"

	"github.com/chenz/chat-analyze/internal/model"
)

// 4.1+ 的语音消息把转写放在 <voicetrans transtext="…">，不能丢，也不能进正文。
func TestParseVoiceKeepsTranscript(t *testing.T) {
	m := model.Message{
		Kind: model.KindVoice, SessionID: "wxid_peer", Extra: map[string]string{},
		Text: `<msg><voicemsg endflag="1" length="3200" voicelength="3200"/>` +
			`<voicetrans istransend="1" transtext="明天十点开会"/></msg>`,
	}
	parseContent(&m, nil, newTestReader(t))

	if m.Text != "" {
		t.Fatalf("语音正文必须为空（XML 不能泄漏），得到 %q", m.Text)
	}
	if m.VoiceText != "明天十点开会" {
		t.Fatalf("转写未解析: %q", m.VoiceText)
	}
	if got := m.Extra["wechat:voiceMs"]; got != "3200" {
		t.Fatalf("时长未解析: %q", got)
	}
}

// 没转过文字的语音：转写为空，但仍要有选择地解析时长。
func TestParseVoiceWithoutTranscript(t *testing.T) {
	m := model.Message{
		Kind: model.KindVoice, SessionID: "wxid_peer", Extra: map[string]string{},
		Text: `<msg><voicemsg length="1500"/></msg>`,
	}
	parseContent(&m, nil, newTestReader(t))

	if m.VoiceText != "" {
		t.Fatalf("没有 voicetrans 时不应产生转写: %q", m.VoiceText)
	}
	if m.Text != "" {
		t.Fatalf("语音正文必须为空，得到 %q", m.Text)
	}
	if got := m.Extra["wechat:voiceMs"]; got != "1500" {
		t.Fatalf("时长未解析: %q", got)
	}
}

// 空的 transtext 属性（转过但没结果）同样不能当正文。
func TestParseVoiceEmptyTranscript(t *testing.T) {
	m := model.Message{
		Kind: model.KindVoice, SessionID: "wxid_peer", Extra: map[string]string{},
		Text: `<msg><voicemsg length="800"/><voicetrans istransend="1" transtext=""/></msg>`,
	}
	parseContent(&m, nil, newTestReader(t))

	if m.VoiceText != "" || m.Text != "" {
		t.Fatalf("空转写不应写入任何字段: voiceText=%q text=%q", m.VoiceText, m.Text)
	}
}
