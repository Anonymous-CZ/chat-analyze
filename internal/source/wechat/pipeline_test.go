//go:build windows

package wechat

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/chenz/chat-analyze/internal/model"
)

// 附件处理的耗时不可能一致；写入顺序必须仍然是「读库顺序」，
// 否则消息流会出现前后颠倒。
func TestRunMediaPipelineKeepsOrder(t *testing.T) {
	const total = 60
	feed := func(emit func(model.Message) error) error {
		for i := 0; i < total; i++ {
			m := model.Message{ID: strconv.Itoa(i)}
			if err := emit(m); err != nil {
				return err
			}
		}
		return nil
	}
	process := func(m *model.Message) {
		n, _ := strconv.Atoi(m.ID)
		if n%3 == 0 {
			time.Sleep(2 * time.Millisecond)
		}
	}

	var mu sync.Mutex
	var got []string
	write := func(m model.Message) error {
		mu.Lock()
		got = append(got, m.ID)
		mu.Unlock()
		return nil
	}

	if err := runMediaPipeline(context.Background(), 4, feed, process, write); err != nil {
		t.Fatalf("runMediaPipeline: %v", err)
	}
	if len(got) != total {
		t.Fatalf("写入 %d 条，期望 %d 条", len(got), total)
	}
	for i, id := range got {
		if id != strconv.Itoa(i) {
			t.Fatalf("第 %d 条顺序错误：%q", i, id)
		}
	}
}

// 取消后函数必须尽快返回，且返回 context.Canceled；
// 卡住说明 producer / worker / collector 之间有死锁。
func TestRunMediaPipelineCancelReturns(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	feed := func(emit func(model.Message) error) error {
		for i := 0; i < 100000; i++ {
			if err := emit(model.Message{ID: strconv.Itoa(i)}); err != nil {
				return err
			}
		}
		return nil
	}

	done := make(chan error, 1)
	go func() {
		done <- runMediaPipeline(ctx, 3, feed,
			func(*model.Message) { time.Sleep(time.Millisecond) },
			func(model.Message) error { return nil })
	}()

	// 让管线跑起来再取消，确保取消发生在投递与处理过程中。
	time.Sleep(20 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v，期望 context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("取消后管线没有返回，疑似 goroutine 泄漏或死锁")
	}
}

// feed 自身的错误（例如分页查询失败）必须被返回，而不是被吞掉。
func TestRunMediaPipelinePropagatesFeedError(t *testing.T) {
	want := fmt.Errorf("查询会话失败")
	feed := func(emit func(model.Message) error) error {
		if err := emit(model.Message{ID: "1"}); err != nil {
			return err
		}
		return want
	}
	var written []string
	err := runMediaPipeline(context.Background(), 2, feed,
		func(*model.Message) {},
		func(m model.Message) error {
			written = append(written, m.ID)
			return nil
		})
	if !errors.Is(err, want) {
		t.Fatalf("err = %v，期望 %v", err, want)
	}
	if len(written) != 1 {
		t.Fatalf("已投递的消息仍应落盘，实际写了 %d 条", len(written))
	}
}
