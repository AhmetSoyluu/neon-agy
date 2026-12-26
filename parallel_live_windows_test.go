package main

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Opt-in, starts the installed executable in private ConPTYs. No prompt,
// trust action, or account login is sent. Only these child handles are closed.
func TestLiveParallelStartup(t *testing.T) {
	if os.Getenv("NEON_LIVE_PARALLEL") != "1" {
		t.Skip("requires idle local installation")
	}
	a, err := openApp()
	mustApply(t, err)
	if a.inUse() {
		t.Fatal("close test sessions first")
	}
	exe := filepath.Join(a.user, ".local", "bin", "neon.exe")
	one, two := t.TempDir(), t.TempDir()
	var children []*childTerm
	closed := map[*childTerm]bool{}
	for _, dir := range []string{one, two, one} {
		p, err := spawnTerminal(exe, []string{"--onayli"}, os.Environ(), dir, io.Discard)
		mustApply(t, err)
		p.job = childJob(p.process)
		children = append(children, p)
		defer func() {
			if !closed[p] {
				p.shutdown()
			}
			p.close()
		}()
	}
	ready := false
	for deadline := time.Now().Add(65 * time.Second); time.Now().Before(deadline); {
		time.Sleep(350 * time.Millisecond)
		rows, _, e := a.liveView()
		mustApply(t, e)
		ready = len(rows) == 3
		for _, row := range rows {
			if row.Slot == 0 || row.Phase == "checking" {
				ready = false
			}
		}
		for _, p := range children {
			state, e := windows.WaitForSingleObject(p.process, 0)
			if e != nil || state == windows.WAIT_OBJECT_0 {
				t.Fatal("early exit")
			}
		}
		if ready {
			break
		}
	}
	if !ready {
		t.Fatal("startup timed out")
	}
	time.Sleep(2 * time.Second)
	for i, p := range children {
		rows, _, e := a.liveView()
		mustApply(t, e)
		if len(rows) != 3-i || !sessionRunning() || a.editing() {
			t.Fatal("status mismatch", len(rows))
		}
		for _, r := range rows {
			t.Log("session", r.Key[:6], "slot", r.Slot, "state", r.Phase)
		}
		p.shutdown()
		closed[p] = true
		time.Sleep(500 * time.Millisecond)
	}
	rows, _, e := a.liveView()
	mustApply(t, e)
	if len(rows) != 0 || sessionRunning() || a.inUse() {
		t.Fatal("session leaked")
	}
}
