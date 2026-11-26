package index

import (
	"testing"
	"time"

	"github.com/chenz/chat-analyze/internal/model"
)

func TestMergeSessionsKeepsRemarkAndSources(t *testing.T) {
	at := time.Date(2026, 11, 20, 9, 0, 0, 0, time.Local)
	list := []model.Session{
		{ID: "a", Source: "wechat", Name: "昵称", Remark: "备注", Messages: 2, LastAt: at},
		{ID: "b", Source: "dingtalk", Name: "备注", Messages: 3, LastAt: at.Add(time.Hour)},
	}

	out := MergeSessions(list)
	if len(out) != 1 {
		t.Fatalf("同名会话应合并为 1 条，得到 %d", len(out))
	}
	merged := out[0]
	// Remark 是备注名，不能被「微信 · 钉钉」覆盖，否则会话标题会变成来源列表。
	if merged.Remark != "备注" {
		t.Fatalf("备注被覆盖: %q", merged.Remark)
	}
	if len(merged.Sources) != 2 || merged.Sources[0] != "dingtalk" || merged.Sources[1] != "wechat" {
		t.Fatalf("来源列表错误: %v", merged.Sources)
	}
	if merged.Source != "mix" || merged.Messages != 5 {
		t.Fatalf("融合字段错误: %+v", merged)
	}
}
