package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/model"
	"github.com/chenz/chat-analyze/internal/source"
)

type checkpointSource struct {
	source.Source
	ready, release chan struct{}
	processed      map[string]int
	fail           bool
}

func (*checkpointSource) ID() string { return "wechat" }
func (*checkpointSource) Discover(context.Context, source.DiscoverOptions) ([]model.Account, error) {
	return []model.Account{{ID: "a", Available: true}, {ID: "b", Available: true}}, nil
}
func (d *checkpointSource) Export(ctx context.Context, a model.Account, dest string, o model.ExportOptions, p source.ProgressFunc) (*archive.Manifest, error) {
	x := archive.SessionExport{Progress: p, Sessions: []model.Session{{ID: "s"}}, Read: func(id string, fn func(model.Message) error) error {
		for i := 0; i < 300; i++ {
			if err := fn(model.Message{ID: fmt.Sprint(i), SessionID: id}); err != nil {
				return err
			}
		}
		return nil
	}, Process: func(w *archive.Writer, b []model.Message) error {
		if a.ID == "b" && d.processed["b"] == 0 {
			close(d.ready)
			select {
			case <-d.release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if a.ID == "b" && d.fail && d.processed["b"] == 256 {
			return errors.New("模拟读取中断")
		}
		for _, m := range b {
			if err := w.WriteMessage(m); err != nil {
				return err
			}
		}
		d.processed[a.ID] += len(b)
		return nil
	}}
	return x.WriteSessions(ctx, filepath.Join(dest, "wechat", a.ID), archive.Manifest{Source: "wechat", Account: a.ID, ExportedAt: time.Now()}, archive.MergeOptions{}, o)
}

func awaitJob(t *testing.T, s *Service, want string) ExportSnapshot {
	t.Helper()
	select {
	case <-s.job.finished:
	case <-time.After(5 * time.Second):
		t.Fatal("deadline")
	}
	snap := s.ExportSnapshot()
	if snap.Running || snap.Status != want {
		t.Fatalf("want %s got %+v", want, snap)
	}
	return snap
}

func TestPauseRestartRetry(t *testing.T) {
	cfg := Config{DataRoot: t.TempDir()}
	s := &Service{cfg: cfg}
	d := &checkpointSource{ready: make(chan struct{}), release: make(chan struct{}), processed: map[string]int{}}
	sources := []source.Source{d}
	req := ExportRequest{Dest: t.TempDir(), Accounts: []string{"wechat:a", "wechat:b"}, Speed: "balanced", Full: true}
	if err := s.startExport(req, "", sources); err != nil {
		t.Fatal(err)
	}
	select {
	case <-d.ready:
	case <-time.After(5 * time.Second):
		t.Fatal("no batch")
	}
	id := s.ExportSnapshot().JobID
	if s.PauseExport("old") == nil || s.PauseExport(id) != nil || s.PauseExport(id) == nil {
		t.Fatal("pause")
	}
	if s.ExportSnapshot().Status != "pausing" {
		t.Fatal("must wait for boundary")
	}
	other := &Service{cfg: cfg}
	if err := other.restoreJob(); err != nil {
		t.Fatal(err)
	}
	if other.resumeExport(id, other.ExportSnapshot().Revision, sources) == nil {
		t.Fatal("concurrent writer")
	}
	close(d.release)
	paused := awaitJob(t, s, "paused")
	if paused.Done != 1 || paused.SavedMessages != 256 || s.startExport(req, id, sources) == nil {
		t.Fatal(paused)
	}

	restarted := &Service{cfg: cfg}
	if err := restarted.restoreJob(); err != nil {
		t.Fatal(err)
	}
	snap := restarted.ExportSnapshot()
	if snap.Status != "paused" || snap.Running || snap.Request.Speed != "balanced" || !snap.Request.Full || snap.Dest != req.Dest {
		t.Fatal(snap)
	}
	d.fail = true
	resume := func(rev int) error { return restarted.resumeExport(id, rev, sources) }
	if err := resume(snap.Revision); err != nil {
		t.Fatal(err)
	}
	if resume(snap.Revision) == nil {
		t.Fatal("accepted duplicate")
	}
	failed := awaitJob(t, restarted, "failed")
	if failed.Done != 1 || failed.Failed != 1 || resume(snap.Revision) == nil {
		t.Fatal(failed)
	}
	d.fail = false
	if err := resume(failed.Revision); err != nil {
		t.Fatal(err)
	}
	final := awaitJob(t, restarted, "succeeded")
	if final.Done != 2 || d.processed["a"] != 300 || d.processed["b"] != 300 {
		t.Fatal(final, d.processed)
	}
	if s.resumeExport(id, paused.Revision, sources) == nil {
		t.Fatal("stale process")
	}
}

func TestInterruptedJobRestoresCursorAndCanCancel(t *testing.T) {
	cfg := Config{DataRoot: t.TempDir()}
	s := &Service{cfg: cfg}
	dest := t.TempDir()
	d := &checkpointSource{ready: make(chan struct{}), release: make(chan struct{}), processed: map[string]int{}}
	if err := s.startExport(ExportRequest{Dest: dest, Accounts: []string{"wechat:b"}}, "", []source.Source{d}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-d.ready:
	case <-time.After(5 * time.Second):
		t.Fatal("timeout")
	}
	// 保存运行时的旧任务文件，模拟批次已写盘、进程未写终态。
	before, err := os.ReadFile(s.jobPath())
	if err != nil {
		t.Fatal(err)
	}
	id := s.ExportSnapshot().JobID
	if err = s.PauseExport(id); err != nil {
		t.Fatal(err)
	}
	close(d.release)
	awaitJob(t, s, "paused")
	if err = os.WriteFile(s.jobPath(), before, 0600); err != nil {
		t.Fatal(err)
	}
	fresh := &Service{cfg: cfg}
	if err = fresh.restoreJob(); err != nil {
		t.Fatal(err)
	}
	snap := fresh.ExportSnapshot()
	if snap.Status != "interrupted" || snap.SavedMessages != 256 || snap.Running {
		t.Fatal(snap)
	}
	if !fresh.CancelExport(id) || fresh.CancelExport(id) {
		t.Fatal("cancel")
	}
	if files, err := os.ReadDir(filepath.Join(dest, "wechat")); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
	another := &Service{cfg: cfg}
	if err = another.restoreJob(); err != nil || another.ExportSnapshot().Status != "cancelled" {
		t.Fatal(err, another.ExportSnapshot())
	}
}
