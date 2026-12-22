package main

import (
	"encoding/json"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Run explicitly on an existing throwaway conversation only. The real
// interactive CLI is left alone until it reports an idle foreground task.
func TestRealTerminalTransfer(t *testing.T) {
	if os.Getenv("NEON_LIVE_RELAY") != "1" {
		t.Skip("requires explicit local consent")
	}
	d, id := os.Getenv("NEON_LIVE_DIR"), os.Getenv("NEON_LIVE_ID")
	if d == "" || !conversationID.MatchString(id) {
		t.Fatal("no fixture")
	}
	files, err := os.ReadDir(d)
	if err != nil || len(files) != 0 {
		t.Fatal("expected an empty fixture directory")
	}
	a, err := openApp()
	if err != nil {
		t.Fatal(err)
	}
	if err = a.load(); err != nil {
		t.Fatal(err)
	}
	if a.cfg.Active != 1 || a.cfg.IDs[1] == "" {
		t.Fatal("need slots 1 and 2")
	}
	exe := filepath.Join(a.cwd, "neon.exe")
	a.cwd = d
	if !a.trustedHere(1) {
		t.Fatal("use previously approved test directory")
	}
	before, _ := filepath.Glob(filepath.Join(a.root, "turn-*"))
	if len(before) > 0 {
		t.Fatal("an active instance or stale state exists")
	}
	sink := &capture{}
	p, err := spawnTerminal(exe, []string{"--conversation", id, "--mode", "plan", "--model", "gemini-4-hydrogen-medium"}, os.Environ(), d, sink)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	done := false
	defer func() {
		if !done {
			for i := 0; i < 2; i++ {
				_, _ = p.input.Write([]byte{4})
				time.Sleep(350 * time.Millisecond)
			}
			select {
			case <-p.wait:
			case <-time.After(time.Second * 5):
				windows.TerminateProcess(p.process, 1)
				<-p.wait
			}
		}
		if a.cfg.Active != 1 {
			a.cfg.Active = 1
			if err := a.save(); err != nil {
				t.Error(err)
			}
		}
	}()
	started := time.Now()
	var previous, first string
	var success, signal bool
	var signalTime time.Time
	for time.Since(started) < 55*time.Second {
		time.Sleep(300 * time.Millisecond)
		select {
		case err := <-p.wait:
			done = true
			t.Fatalf("early exit: %v, %s", err, sink.text())
		default:
		}
		dirs, _ := filepath.Glob(filepath.Join(a.root, "turn-*"))
		if len(dirs) != 1 {
			continue
		}
		dir := dirs[0]
		e, ok := readEvent[Event](dir, "_status")
		if !ok {
			continue
		}
		if err = a.load(); err != nil {
			t.Fatal(err)
		}
		s, stop := readEvent[Stop](dir, "_stop")
		label := e.State + " " + e.Model.ID
		if label != previous {
			t.Log("slot", a.cfg.Active, label)
			previous = label
		}
		if signal && dir == first && time.Since(signalTime) > 14*time.Second {
			t.Fatalf("first session did not exit: %s", sink.text())
		}
		if !signal && e.ID == id && e.State == "idle" && e.Model.ID != "" && a.cfg.Active == 1 {
			first = dir
			// This is the only simulated event.
			raw, err := parseStop(strings.NewReader(`{"conversationId":"` + id + `","terminationReason":"ERROR","error":"Model quota exhausted","fullyIdle":true}`))
			if err != nil {
				t.Fatal(err)
			}
			b, _ := json.Marshal(raw)
			if err = atomicWrite(filepath.Join(dir, "_stop.json"), b); err != nil {
				t.Fatal(err)
			}
			signal = true
			signalTime = time.Now()
			t.Log("quota signal for slot 1")
		}
		if signal && dir != first && a.cfg.Active == 2 && stop && s.ID == id && e.ID == id && s.Idle && !s.Error && e.State == "idle" {
			success = true
			t.Log("slot 2 resumed and finished the same conversation")
			break
		}
	}
	if !success {
		t.Fatalf("transfer not verified: %s", sink.text())
	}
	p.requestExit()
	select {
	case err := <-p.wait:
		done = true
		if err != nil {
			t.Error(err)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("manual exit failed")
	}
}
