package ai

import (
	"context"
	"sync"
	"time"
)

// limiter 保证同一模型的相邻请求至少间隔 interval。
//
// 服务商按分钟限流（RPM/TPM），而一次「深度检索」会连发好几个请求；
// 在客户端排队比撞 429 再重试更省时间，也不会白烧 token。
type limiter struct {
	mu   sync.Mutex
	last time.Time
}

func (l *limiter) wait(ctx context.Context, interval time.Duration) error {
	if interval <= 0 {
		return nil
	}
	// 睡在锁里：同一模型的并发调用会自然排队，而不是各睡各的。
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.last.IsZero() {
		if d := time.Until(l.last.Add(interval)); d > 0 {
			t := time.NewTimer(d)
			defer t.Stop()
			select {
			case <-t.C:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	l.last = time.Now()
	return nil
}

// WaitTurn 按模型的 RPM 配置节流；RPM<=0 表示不限速。
func (s *Store) WaitTurn(ctx context.Context, id string) error {
	m, ok := s.Get(id)
	if !ok || m.RPM <= 0 {
		return nil
	}
	interval := time.Minute / time.Duration(m.RPM)
	if interval <= 0 {
		interval = time.Millisecond
	}

	s.limitMu.Lock()
	l := s.limiters[id]
	if l == nil {
		l = &limiter{}
		s.limiters[id] = l
	}
	s.limitMu.Unlock()
	return l.wait(ctx, interval)
}
