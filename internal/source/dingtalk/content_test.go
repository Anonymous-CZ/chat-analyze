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

func TestMessageKindTreatsQuoteAsQuote(t *testing.T) {
	// 3100 是「引用消息」，不是富文本图片：早期当成图片处理，
	// 结果引用内容丢失、图片下的文字也不显示。
	content := parseContentJSON(`{"attachments":[{"extension":"{\"desc\":\"[图片]你这边数据更新哈\"}"}],"contentType":3100}`)

	if got := messageKind(ctQuote, content); got != model.KindQuote {
		t.Fatalf("messageKind = %q, want %q", got, model.KindQuote)
	}
}

func TestQuoteOfNestedAndFlat(t *testing.T) {
	nested := parseContentJSON(`{"text":"收到","quote":{"senderName":"张三","text":"原来的话"}}`)
	if s, txt := quoteOf(nested); s != "张三" || txt != "原来的话" {
		t.Fatalf("nested quote = %q/%q", s, txt)
	}

	flat := parseContentJSON(`{"text":"收到","senderName":"李四","quoteText":"另一句"}`)
	if s, txt := quoteOf(flat); s != "李四" || txt != "另一句" {
		t.Fatalf("flat quote = %q/%q", s, txt)
	}
}
