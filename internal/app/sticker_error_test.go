package app

import (
	"errors"
	"strings"
	"testing"
)

// 打标必须联网调模型；把「域名解析失败」翻译成能照做的提示，
// 免得用户以为本地缓存坏了。
func TestExplainVisionErrorDNS(t *testing.T) {
	raw := errors.New(`Post "https://token.sensenova.cn/v1/chat/completions": dial tcp: lookup token.sensenova.cn: no such host`)
	err := explainVisionError(raw)
	if !strings.Contains(err.Error(), "域名解析失败") {
		t.Fatalf("应提示 DNS 问题: %v", err)
	}
	if !strings.Contains(err.Error(), "本地") {
		t.Fatalf("应说明图片已在本地: %v", err)
	}
}

func TestExplainVisionErrorKeepsOtherErrors(t *testing.T) {
	raw := errors.New("模型返回 400")
	if got := explainVisionError(raw); !errors.Is(got, raw) || got.Error() != raw.Error() {
		t.Fatalf("非网络错误应原样返回，得到 %v", got)
	}
	if got := explainVisionError(nil); got != nil {
		t.Fatalf("nil 应保持 nil，得到 %v", got)
	}
}
