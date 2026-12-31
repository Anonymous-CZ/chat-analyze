package archive

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chenz/chat-analyze/internal/model"
)

func TestBatchRestartAndMerge(t *testing.T) {
	target := filepath.Join(t.TempDir(), "wechat", "demo")
	base := Manifest{Source: "wechat", Account: "demo", ExportedAt: time.Now()}
	old, err := NewWriter(target, base)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"keep", "long"} {
		if err := old.WriteSession(model.Session{ID: id}); err != nil {
			t.Fatal(err)
		}
		if err := old.WriteMessage(model.Message{ID: "old-" + id, SessionID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = old.Commit(); err != nil {
		t.Fatal(err)
	}
	stopped := errors.New("pause")
	opts := model.ExportOptions{JobID: "0123456789abcdef0123456789abcdef", Boundary: func(n, total, offset int) error {
		if n == 1 && offset == 256 {
			return stopped
		}
		return nil
	}}
	merge := MergeOptions{Enabled: true, ReplaceSessions: map[string]bool{"long": true, "short": true}}
	writes, shortReads := 0, 0
	changed := false
	x := SessionExport{Sessions: []model.Session{{ID: "short"}, {ID: "long"}}, Progress: func(model.Progress) {},
		Read: func(id string, emit func(model.Message) error) error {
			n := 600
			if id == "short" {
				shortReads++
				n = 1
			}
			for i := 0; i < n; i++ {
				key := fmt.Sprint(id, i)
				if changed && i == 1 {
					key = "different"
				}
				if err := emit(model.Message{ID: key, SessionID: id}); err != nil {
					return err
				}
			}
			return nil
		}, Process: func(w *Writer, b []model.Message) error {
			for _, m := range b {
				writes++
				if err := w.WriteMessage(m); err != nil {
					return err
				}
			}
			return nil
		}}
	run := func() (*Manifest, error) { return x.WriteSessions(context.Background(), target, base, merge, opts) }
	if _, err := run(); !errors.Is(err, stopped) || writes != 257 {
		t.Fatal(err, writes)
	}
	r, err := Open(target)
	if err != nil || r.Manifest().Messages != 2 {
		t.Fatal(err)
	}
	// 模拟崩溃发生在写入下一批之后、游标提交之前。
	stage := target + ".tmp-" + opts.JobID
	if err := os.MkdirAll(stage+".media", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage+".media", "partial.tmp"), []byte("half"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(stage, messagesFile), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString("incomplete"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	changed = true
	opts.Boundary = nil
	if _, err = run(); err == nil || writes != 257 {
		t.Fatal("accepted changed prefix")
	}
	changed = false
	// 崩溃前已克隆过补充导入目录，再次提交不得截断正式文件。
	if err = os.MkdirAll(filepath.Join(target, importsDir), 0700); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(target, importsDir, "demo.txt")
	if err = os.WriteFile(note, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = cloneDir(filepath.Join(target, importsDir), filepath.Join(stage, importsDir)); err != nil {
		t.Fatal(err)
	}
	x.Sessions[0], x.Sessions[1] = x.Sessions[1], x.Sessions[0]
	final, err := run()
	if err != nil || final.Messages != 602 || final.Sessions != 3 || writes != 601 || shortReads != 1 {
		t.Fatal(err, final, writes, shortReads)
	}
	if b, err := os.ReadFile(note); err != nil || string(b) != "preserve" {
		t.Fatal(err, string(b))
	}
	r, err = Open(target)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	err = r.IterateMessages(func(m model.Message) error {
		if ids[m.ID] {
			t.Fatal("duplicate", m.ID)
		}
		ids[m.ID] = true
		return nil
	})
	if err != nil || len(ids) != 602 || !ids["old-keep"] || ids["old-long"] {
		t.Fatal(err, len(ids))
	}
	if _, err := os.Stat(stage + ".media"); !os.IsNotExist(err) {
		t.Fatal("temporary media leaked", err)
	}
	if ok, err := RecoverAccount(target, opts.JobID); err != nil || !ok {
		t.Fatal(ok, err)
	}
}

func TestRestoreInterruptedSwap(t *testing.T) {
	target := filepath.Join(t.TempDir(), "account")
	id := "11111111111111111111111111111111"
	if err := os.Mkdir(target+".tmp-"+id+".old", 0700); err != nil {
		t.Fatal(err)
	}
	if ok, err := RecoverAccount(target, id); ok || err != nil {
		t.Fatal(ok, err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatal(err)
	}
}
