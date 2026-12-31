package source

import (
	"context"
	"sync"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/media"
	"github.com/chenz/chat-analyze/internal/model"
)

// maxMediaWorkers 是媒体处理的并发上限。
//
// ffmpeg 子进程由 media.SharedFFmpeg 自己的信号量限制在 min(NumCPU,4)，
// 这里再留一点余量给解密、拷贝和表情下载，避免「极速」档把整机拖死。
const maxMediaWorkers = 6

type messageJob struct {
	seq int
	msg model.Message
}

type messageResult struct {
	seq int
	msg model.Message
}

// ProcessMediaBatch 只在批次间换档。上一批的 worker、顺序写入和附件写入都已结束。
func ProcessMediaBatch(ctx context.Context, o model.ExportOptions, w *archive.Writer, batch []model.Message,
	process func(media.Sink, *model.Message), write func(model.Message) error) error {
	if len(batch) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	workers := o.MediaWorkers
	if o.BeginMediaBatch != nil {
		n, end, err := o.BeginMediaBatch()
		if err != nil {
			return err
		}
		defer end()
		workers = n
	}
	sink := &lockedSink{w: w}
	return runMediaPipeline(ctx, workers, func(emit func(model.Message) error) error {
		for _, m := range batch {
			if err := emit(m); err != nil {
				return err
			}
		}
		return nil
	}, func(m *model.Message) { process(sink, m) }, write)
}

// runMediaPipeline 在一个会话内并行处理附件，同时保证消息按原始顺序落盘。
//
// 改造前的瓶颈是「在 rd.Messages 的分页回调里同步转码」：每张 wxgf 都要起一个
// ffmpeg 子进程，分页因此长时间停住，媒体并发从来用不上。这里拆成三段：
//
//	producer（分页读库） → 有界 jobs → N 个 worker（附件处理） → collector（按 seq 重排写入）
//
// 只有 collector 会调用 write，因此 messages.jsonl 的顺序与串行导出一致；
// worker 写附件时通过 lockedSink 串行化，避免同一路径被同时写。
//
// ctx 取消时：producer 停止投递并 close(jobs)，worker 丢弃剩余任务，
// collector 收到 close(results) 后返回 ctx.Err()，不会留下悬挂 goroutine。
func runMediaPipeline(ctx context.Context, workers int,
	feed func(func(model.Message) error) error,
	process func(*model.Message),
	write func(model.Message) error,
) error {
	if workers < 1 {
		workers = 1
	}
	if workers > maxMediaWorkers {
		workers = maxMediaWorkers
	}

	jobs := make(chan messageJob, workers*2)
	results := make(chan messageResult, workers*2)

	// feed 的错误（分页查询失败 / 取消）必须在所有 worker 退出后才能返回，
	// 用一个带缓冲的通道收口，避免 producer goroutine 泄漏。
	feedErrCh := make(chan error, 1)
	go func() {
		defer close(jobs)
		seq := 0
		feedErrCh <- feed(func(m model.Message) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case jobs <- messageJob{seq: seq, msg: m}:
				seq++
				return nil
			}
		})
	}()

	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func() {
			defer wg.Done()
			for job := range jobs {
				if ctx.Err() != nil {
					continue
				}
				process(&job.msg)
				select {
				case results <- messageResult(job):
				case <-ctx.Done():
				}
			}
		}()
	}
	go func() {
		wg.Wait()
		close(results)
	}()

	next := 0
	pending := make(map[int]model.Message)
	var writeErr error
	for res := range results {
		pending[res.seq] = res.msg
		for {
			msg, ok := pending[next]
			if !ok {
				break
			}
			delete(pending, next)
			next++
			if writeErr != nil {
				continue
			}
			if err := write(msg); err != nil {
				writeErr = err
			}
		}
	}

	feedErr := <-feedErrCh
	if writeErr != nil {
		return writeErr
	}
	if feedErr != nil {
		return feedErr
	}
	return ctx.Err()
}

// lockedSink 串行化归档附件写入。
//
// archive.Writer 只保证 Commit/Rollback 的原子性，附件写入本身不是并发安全的：
// 两个 worker 同时写同一个 rel 路径（同一源文件被多条消息引用）会互相截断。
type lockedSink struct {
	mu sync.Mutex
	w  *archive.Writer
}

func (s *lockedSink) WriteAttachmentBytes(rel string, data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.WriteAttachmentBytes(rel, data)
}

func (s *lockedSink) CopyAttachment(src, rel string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.CopyAttachment(src, rel)
}
