package main

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func oldReceipt(t *testing.T, a *App, dir string) {
	t.Helper()
	a.trackPreviewOutput(dir)
	var m artifact
	path := a.artifactPath(dir)
	mustApply(t, loadPrivate(path, &m))
	if m.Dir == "" {
		t.Fatal("missing receipt", dir)
	}
	m.Closed = time.Now().Add(-30 * 24 * time.Hour)
	mustApply(t, savePrivate(path, &m))
}

func TestArtifactScopeAndOwnership(t *testing.T) {
	a := testApp(t)
	create := func() string {
		dir := filepath.Join(a.root, "previews", runID())
		mustApply(t, os.MkdirAll(dir, 0700))
		mustApply(t, os.WriteFile(filepath.Join(dir, "mobil.png"), []byte("original"), 0600))
		return dir
	}
	for _, mode := range []string{"modified", "extra", "copy", "new", "damaged", "active", "old"} {
		dir := create()
		if mode != "active" && mode != "new" {
			oldReceipt(t, a, dir)
		}
		switch mode {
		case "new":
			a.trackPreviewOutput(dir)
		case "modified":
			mustApply(t, os.WriteFile(filepath.Join(dir, "mobil.png"), []byte("modified"), 0600))
		case "extra":
			mustApply(t, os.WriteFile(filepath.Join(dir, "user.txt"), []byte("mine"), 0600))
		case "damaged":
			mustApply(t, os.WriteFile(a.artifactPath(dir), []byte("bad"), 0600))
		case "copy":
			other := create()
			b, e := os.ReadFile(a.artifactPath(dir))
			mustApply(t, e)
			mustApply(t, os.WriteFile(a.artifactPath(other), b, 0600))
			mustApply(t, os.Remove(a.artifactPath(dir)))
		}
		r, e := a.diskReport(14, false)
		mustApply(t, e)
		if mode == "old" && (r.Count != 1 || r.Bytes != 8) {
			t.Fatal(r)
		}
		if mode != "old" && r.Count != 0 {
			t.Fatal(mode, r)
		}
		if _, e := os.Stat(dir); e != nil {
			t.Fatal("preview mutated")
		}
		r, e = a.diskReport(14, true)
		mustApply(t, e)
		if _, e := os.Stat(dir); os.IsNotExist(e) != (mode == "old") {
			t.Fatal(mode, r, e)
		}
	}
	_, e := a.cleanup(false, true)
	mustApply(t, e)
	left, e := os.ReadDir(filepath.Join(a.root, "previews"))
	mustApply(t, e)
	if len(left) != 6 {
		t.Fatal("legacy cleanup removed a protected file", len(left))
	}
}

func TestArtifactRetentionAndParallelSweep(t *testing.T) {
	a := testApp(t)
	for _, v := range []int{-1, 366} {
		if a.setRetention(v) == nil {
			t.Fatal(v)
		}
	}
	if d, e := a.retentionDays(); e != nil || d != 0 {
		t.Fatal(d, e)
	}
	dir, e := os.MkdirTemp(a.root, "turn-")
	mustApply(t, e)
	mustApply(t, os.WriteFile(filepath.Join(dir, "_stop.json"), []byte("ok"), 0600))
	oldReceipt(t, a, dir)
	mustApply(t, a.sweepIfDue())
	if _, e = os.Stat(dir); e != nil {
		t.Fatal(e)
	}
	mustApply(t, a.setRetention(2))
	mustApply(t, a.sweepIfDue())
	if _, e = os.Stat(dir); !os.IsNotExist(e) {
		t.Fatal(e)
	}
	dir, e = os.MkdirTemp(a.root, "preview-")
	mustApply(t, e)
	mustApply(t, os.WriteFile(filepath.Join(dir, "mobil.png"), []byte("old"), 0600))
	oldReceipt(t, a, dir)
	mustApply(t, a.sweepIfDue())
	var count atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			r, e := a.diskReport(2, true)
			if e != nil {
				t.Error(e)
			}
			count.Add(int32(r.Count))
		})
	}
	wg.Wait()
	if count.Load() != 1 {
		t.Fatal(count.Load())
	}
	mustApply(t, a.setRetention(0))
	if e = a.diskCommand([]string{"sure", "foo"}); e == nil {
		t.Fatal("bad age")
	}
}
func TestArtifactLockedSecondFile(t *testing.T) {
	a := testApp(t)
	dir := filepath.Join(a.root, "previews", runID())
	mustApply(t, os.MkdirAll(dir, 0700))
	for _, name := range []string{"a.png", "b.png"} {
		mustApply(t, os.WriteFile(filepath.Join(dir, name), []byte("old"), 0600))
	}
	oldReceipt(t, a, dir)
	f, e := os.Open(filepath.Join(dir, "b.png"))
	mustApply(t, e)
	first, e := a.diskReport(7, true)
	f.Close()
	mustApply(t, e)
	if first.Protected != 1 || first.Bytes != 3 || first.Count != 0 {
		t.Fatal(first)
	}
	second, e := a.diskReport(7, true)
	mustApply(t, e)
	if second.Bytes != 3 || second.Count != 1 {
		t.Fatal(second)
	}
}
