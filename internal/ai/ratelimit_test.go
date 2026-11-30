package ai

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// RPM 配在模型上：600 表示每 100ms 最多一次，两次调用应明显间隔。
func TestStoreWaitTurnUsesModelRPM(t *testing.T) {
	store, err := NewStore(filepath.Join(t.TempDir(), "ai.json"))
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	view, err := store.Upsert(Model{BaseURL: "http://127.0.0.1:1", Model: "m", RPM: 600}, "")
	if err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	start := time.Now()
	for i := 0; i < 2; i++ {
		if err := store.WaitTurn(context.Background(), view.ID); err != nil {
			t.Fatalf("WaitTurn: %v", err)
		}
	}
	if d := time.Since(start); d < 90*time.Millisecond {
		t.Fatalf("RPM 未生效，仅耗时 %v", d)
	}

	// RPM=0 表示不限：不应产生等待。
	if _, err := store.Upsert(Model{ID: view.ID, BaseURL: "http://127.0.0.1:1", Model: "m", RPM: 0}, ""); err != nil {
		t.Fatalf("Upsert: %v", err)
	}
	start = time.Now()
	if err := store.WaitTurn(context.Background(), view.ID); err != nil {
		t.Fatalf("WaitTurn: %v", err)
	}
	if d := time.Since(start); d > 50*time.Millisecond {
		t.Fatalf("RPM=0 不应限速，耗时 %v", d)
	}
}

func TestLimiterSpacesRequests(t *testing.T) {
	var l limiter
	start := time.Now()
	for i := 0; i < 3; i++ {
		if err := l.wait(context.Background(), 30*time.Millisecond); err != nil {
			t.Fatalf("wait: %v", err)
		}
	}
	// 第一次不等待，后两次各等 ~30ms，合计至少 ~55ms。
	if d := time.Since(start); d < 55*time.Millisecond {
		t.Fatalf("节流未生效，仅耗时 %v", d)
	}
}

func TestLimiterHonorsCancel(t *testing.T) {
	var l limiter
	// 先完成一次「不等待」的请求，让限速器记下上一次时间。
	if err := l.wait(context.Background(), 10*time.Millisecond); err != nil {
		t.Fatalf("首轮不应等待: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	err := l.wait(ctx, time.Second)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ctx 取消应立刻返回，得到 %v", err)
	}
}
