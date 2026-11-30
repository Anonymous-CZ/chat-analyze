package app

import (
	"testing"

	"github.com/chenz/chat-analyze/internal/model"
)

// 单会话导出不能在 parse 一开始就报 100%：会话进度是 1-based 的「第几个」。
func TestAccountProgressSingleSession(t *testing.T) {
	parse := accountProgress(model.Progress{Phase: "parse", Current: 1, Total: 1}, 1)
	if parse > 0.4 {
		t.Fatalf("单会话 parse 进度 = %.2f，不应接近 100%%", parse)
	}
	media := accountProgress(model.Progress{Phase: "media", Current: 600}, 1)
	if media <= parse || media >= 0.9 {
		t.Fatalf("单会话附件进度 = %.2f，应略高于会话起点且不到 90%%", media)
	}
	if done := accountProgress(model.Progress{Phase: "done"}, 1); done <= media {
		t.Fatalf("收尾进度 %.2f 应大于附件进度 %.2f", done, media)
	}
}

// 各阶段必须单调递增，否则进度条会往回跳。
func TestAccountProgressMonotonic(t *testing.T) {
	seq := []model.Progress{
		{Phase: "keys"},
		{Phase: "decrypt", Current: 1, Total: 4},
		{Phase: "decrypt", Current: 4, Total: 4},
		{Phase: "parse", Current: 1, Total: 4},
		{Phase: "parse", Current: 3, Total: 4},
		{Phase: "done"},
	}
	prev := 0.0
	for _, p := range seq {
		frac := accountProgress(p, 4)
		if frac < prev {
			t.Fatalf("%s %d/%d 的进度 %.2f 小于上一阶段 %.2f", p.Phase, p.Current, p.Total, frac, prev)
		}
		prev = frac
	}
	if prev >= 1 {
		t.Fatalf("账号完成前的进度不应到 100%%（%.2f）", prev)
	}
}

// 档位映射是导出页文案与后端并发之间的唯一契约，别让「极速」变成无上限。
func TestSpeedWorkers(t *testing.T) {
	cases := []struct {
		speed string
		want  int
	}{
		{"", 1},
		{"safe", 1},
		{"balanced", 2},
		{"whatever", 1},
	}
	for _, c := range cases {
		if got := SpeedWorkers(c.speed); got != c.want {
			t.Errorf("SpeedWorkers(%q) = %d，期望 %d", c.speed, got, c.want)
		}
	}
	if got := SpeedWorkers("max"); got < 1 || got > 6 {
		t.Fatalf("极速档并发 = %d，应落在 1..6", got)
	}
}
