package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/media"
	"github.com/chenz/chat-analyze/internal/model"
	"github.com/chenz/chat-analyze/internal/source"
)

// 每批的第一波并发工作由测试显式放行，测量实际进入处理函数的数量。
type speedSource struct {
	source.Source
	entered           chan int
	release           []chan struct{}
	calls, live, peak atomic.Int32
}

func (*speedSource) ID() string { return "dingtalk" }
func (*speedSource) Discover(context.Context, source.DiscoverOptions) ([]model.Account, error) {
	return []model.Account{{ID: "demo", Available: true}}, nil
}
func (d *speedSource) Export(ctx context.Context, a model.Account, dest string, o model.ExportOptions, p source.ProgressFunc) (*archive.Manifest, error) {
	d.calls.Add(1)
	x := archive.SessionExport{Sessions: []model.Session{{ID: "test"}}, Progress: p, Read: func(id string, emit func(model.Message) error) error {
		for i := 0; i < 256*len(d.release); i++ {
			if err := emit(model.Message{ID: fmt.Sprint(i), SessionID: id, Seq: int64(i)}); err != nil {
				return err
			}
		}
		return nil
	}, Process: func(w *archive.Writer, b []model.Message) error {
		n := int(b[0].Seq) / 256
		return source.ProcessMediaBatch(ctx, o, w, b, func(_ media.Sink, m *model.Message) {
			active := d.live.Add(1)
			defer d.live.Add(-1)
			for prev := d.peak.Load(); active > prev; prev = d.peak.Load() {
				if d.peak.CompareAndSwap(prev, active) {
					break
				}
			}
			select {
			case <-d.release[n]:
				return
			default:
			}
			d.entered <- n
			select {
			case <-d.release[n]:
			case <-ctx.Done():
			}
		}, w.WriteMessage)
	}}
	return x.WriteSessions(ctx, filepath.Join(dest, d.ID(), a.ID), archive.Manifest{Source: d.ID(), Account: a.ID, ExportedAt: time.Now()}, archive.MergeOptions{}, o)
}

func TestLiveSpeed(t *testing.T) {
	cfg := Config{DataRoot: t.TempDir()}
	s := &Service{cfg: cfg}
	d := &speedSource{entered: make(chan int, 16)}
	speeds := []string{"safe", "max", "balanced", "safe", "balanced", "max", "safe", "max"}
	for range speeds {
		d.release = append(d.release, make(chan struct{}))
	}
	sources := []source.Source{d}
	req := ExportRequest{Accounts: []string{"dingtalk:demo"}, Dest: t.TempDir(), Speed: speeds[0]}
	if err := s.startExport(req, "", sources); err != nil {
		t.Fatal(err)
	}
	defer func() { s.closeExport() }()
	id := s.ExportSnapshot().JobID
	for i, speed := range speeds {
		workers := SpeedWorkers(speed)
		for k := 0; k < workers; k++ {
			select {
			case got := <-d.entered:
				if got != i {
					t.Fatal("overlap", got, i)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("missing worker", i, k, s.ExportSnapshot())
			}
		}
		snap := s.ExportSnapshot()
		if !snap.BatchActive || snap.AppliedSpeed != speed || snap.AppliedWorkers != workers || int(d.live.Load()) != workers {
			t.Fatal(snap)
		}
		if i == 0 {
			if s.SetExportSpeed("other", 0, "max") == nil || s.SetExportSpeed(id, 0, "unknown") == nil {
				t.Fatal("invalid accepted")
			}
			// 模拟写盘失败，不得把未保存的设置展示为已选择。
			path := s.jobPath()
			if err := os.Rename(path, path+".saved"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(path, 0700); err != nil {
				t.Fatal(err)
			}
			if s.SetExportSpeed(id, 0, "max") == nil || s.ExportSnapshot().Request.Speed != "safe" {
				t.Fatal("lost rollback")
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(path+".saved", path); err != nil {
				t.Fatal(err)
			}
		}
		if i == 3 {
			if err := s.PauseExport(id); err != nil {
				t.Fatal(err)
			}
			close(d.release[i])
			paused := awaitJob(t, s, "paused")
			if paused.SavedMessages != 1024 || paused.BatchActive {
				t.Fatal(paused)
			}
			if err := s.SetExportSpeed(id, paused.SpeedRevision, speeds[i+1]); err != nil {
				t.Fatal(err)
			}
			s = &Service{cfg: cfg}
			if err := s.restoreJob(); err != nil {
				t.Fatal(err)
			}
			restored := s.ExportSnapshot()
			if restored.Running || restored.SelectedSpeed != speeds[i+1] || restored.AppliedSpeed != speed || restored.SavedMessages != 1024 {
				t.Fatal(restored)
			}
			if err := s.resumeExport(id, restored.Revision, sources); err != nil {
				t.Fatal(err)
			}
		} else {
			if i+1 < len(speeds) {
				next := speeds[i+1]
				if err := s.SetExportSpeed(id, snap.SpeedRevision, next); err != nil {
					t.Fatal(err)
				}
				if err := s.SetExportSpeed(id, snap.SpeedRevision, next); err != nil {
					t.Fatal(err)
				}
				if s.SetExportSpeed(id, snap.SpeedRevision, speed) == nil {
					t.Fatal("stale update")
				}
				changed := s.ExportSnapshot()
				if changed.AppliedSpeed != speed || changed.SelectedSpeed != next || snap.Request.Speed != speed || changed.SpeedRevision != snap.SpeedRevision+1 {
					t.Fatal(changed)
				}
			}
			close(d.release[i])
		}
	}
	end := awaitJob(t, s, "succeeded")
	if end.BatchActive || end.JobID != id || d.calls.Load() != 2 || d.live.Load() != 0 || d.peak.Load() > 6 || s.SetExportSpeed(id, end.SpeedRevision, "safe") == nil {
		t.Fatal(end, d.calls.Load(), d.peak.Load())
	}
	rd, err := archive.Open(filepath.Join(req.Dest, d.ID(), "demo"))
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	err = rd.IterateMessages(func(m model.Message) error {
		if m.ID != fmt.Sprint(count) {
			return fmt.Errorf("want %d got %s", count, m.ID)
		}
		count++
		return nil
	})
	if err != nil || count != len(speeds)*256 {
		t.Fatal(err, count)
	}
	t.Logf("messages=%d peak=%d export calls=%d", count, d.peak.Load(), d.calls.Load())
}
