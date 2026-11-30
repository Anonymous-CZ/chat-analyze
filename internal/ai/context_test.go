package ai

import (
	"testing"
	"time"

	"github.com/chenz/chat-analyze/internal/model"
)

func TestMergeConsecutive(t *testing.T) {
	base := time.Date(2026, 11, 30, 10, 0, 0, 0, time.Local)
	in := []piece{
		{at: base, who: "A", body: "一"},
		{at: base.Add(time.Minute), who: "A", body: "二"},
		{at: base.Add(10 * time.Minute), who: "A", body: "三"},
		{at: base.Add(10 * time.Minute), who: "B", body: "四"},
	}
	out := mergeConsecutive(in, 3*time.Minute)
	if len(out) != 3 {
		t.Fatalf("合并后应有 3 段，得到 %d: %+v", len(out), out)
	}
	if out[0].body != "一 ⏎ 二" {
		t.Fatalf("同人连发未合并: %q", out[0].body)
	}
	if out[1].body != "三" || out[2].body != "四" {
		t.Fatalf("超时或换人不应合并: %q / %q", out[1].body, out[2].body)
	}
}

func TestKindIncluded(t *testing.T) {
	inc := Include{Image: true, Emoji: false, Video: false, File: true, Voice: false}
	cases := []struct {
		kind model.Kind
		want bool
	}{
		{model.KindImage, true},
		{model.KindSticker, false},
		{model.KindVideo, false},
		{model.KindFile, true},
		{model.KindVoice, false},
		// 文本类消息不受开关影响。
		{model.KindText, true},
		{model.KindQuote, true},
	}
	for _, c := range cases {
		if got := kindIncluded(c.kind, inc); got != c.want {
			t.Errorf("kindIncluded(%s) = %v，期望 %v", c.kind, got, c.want)
		}
	}
}
