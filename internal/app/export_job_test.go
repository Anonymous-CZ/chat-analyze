package app

import (
	"context"
	"testing"
	"time"

	"github.com/chenz/chat-analyze/internal/archive"
	"github.com/chenz/chat-analyze/internal/model"
	"github.com/chenz/chat-analyze/internal/source"
)

type demoExport struct {
	source.Source
	ready   chan model.ExportOptions
	resume  chan struct{}
	warning bool
}

func (d *demoExport) ID() string { return "wechat" }
func (d *demoExport) Discover(context.Context, source.DiscoverOptions) ([]model.Account, error) {
	return []model.Account{{ID: "a", Available: true}}, nil
}
func (d *demoExport) Export(ctx context.Context, _ model.Account, _ string, opts model.ExportOptions, emit source.ProgressFunc) (*archive.Manifest, error) {
	emit(model.Progress{Phase: "parse", Current: 2, Total: 4})
	d.ready <- opts
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-d.resume:
		if d.warning {
			emit(model.Progress{Phase: "media", Err: "附件失败"})
		}
		return &archive.Manifest{}, nil
	}
}

func TestExportLifecycle(t *testing.T) {
	s := &Service{cfg: Config{DataRoot: t.TempDir()}}
	req := ExportRequest{Accounts: []string{"wechat:a", "wechat:missing"}, Dest: t.TempDir(), Speed: "balanced"}
	prev := ""
	for _, status := range []string{"failed", "cancelled", "warning", "succeeded"} {
		if prev != "" {
			req.Accounts = req.Accounts[:1]
			req.Sessions = []string{"one"}
		}
		d := &demoExport{ready: make(chan model.ExportOptions, 1), resume: make(chan struct{}), warning: status == "warning"}
		start := func(id string) error { return s.startExport(req, id, []source.Source{d}) }
		if prev != "" && start("") == nil {
			t.Fatal("accepted stale start")
		}
		if err := start(prev); err != nil {
			t.Fatal(err)
		}
		select {
		case opts := <-d.ready:
			if opts.MediaWorkers != 2 || opts.Full || len(opts.Sessions) != len(req.Sessions) {
				t.Fatal(opts)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("no progress")
		}
		ev, snap := s.ExportEvents(400, prev)
		if !snap.Running || snap.JobID == prev || snap.Step != 2 || snap.Steps != 4 || snap.Request.Speed != "balanced" || len(ev) != 2 {
			t.Fatal(snap)
		}
		if ev, _ := s.ExportEvents(snap.NextID, snap.JobID); len(ev) != 0 {
			t.Fatal(ev)
		}
		if start(snap.JobID) != errBusy || s.CancelExport(prev) {
			t.Fatal("duplicate start or stale cancel")
		}
		if status == "cancelled" {
			if !s.CancelExport(snap.JobID) || s.CancelExport(snap.JobID) {
				t.Fatal("bad cancel")
			}
		} else {
			close(d.resume)
		}
		deadline := time.Now().Add(3 * time.Second)
		for s.ExportSnapshot().Running && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		events, end := s.ExportEvents(snap.NextID, snap.JobID)
		if end.Running || end.Status != status || len(events) == 0 || events[len(events)-1].Kind != "done" {
			t.Fatal(end)
		}
		if status == "failed" && (end.Done != 1 || end.Failed != 1 || len(end.Problems) != 1) {
			t.Fatal(end)
		}
		if status == "succeeded" && (!end.Partial || end.Request.Dest == end.Dest) {
			t.Fatal(end)
		}
		if status == "failed" && !s.CancelExport(end.JobID) {
			t.Fatal("discard failed job")
		}
		prev = end.JobID
	}
}
