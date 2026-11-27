package app

import "testing"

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
