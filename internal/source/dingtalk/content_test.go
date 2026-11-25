package dingtalk

import (
	"testing"

	"github.com/chenz/chat-analyze/internal/model"
)

func TestRichImageDescExtractsText(t *testing.T) {
	content := parseContentJSON(`{"attachments":[{"extension":"{\"desc\":\"[图片][图片]数据还是不全啊\"}"}],"contentType":3100}`)

	got, ok := richImageDesc(content)
	if !ok {
		t.Fatal("richImageDesc did not detect image message")
	}
	if got != "数据还是不全啊" {
		t.Fatalf("richImageDesc = %q, want %q", got, "数据还是不全啊")
	}
}

func TestMessageKindTreatsRichImageAsImage(t *testing.T) {
	content := parseContentJSON(`{"attachments":[{"extension":"{\"desc\":\"[图片]你这边数据更新哈\"}"}],"contentType":3100}`)

	if got := messageKind(ctRichImage, content); got != model.KindImage {
		t.Fatalf("messageKind = %q, want %q", got, model.KindImage)
	}
}
