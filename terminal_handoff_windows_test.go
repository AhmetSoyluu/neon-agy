package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"golang.org/x/term"
)

// The peer is this package's test executable inside an actual ConPTY.
// It supplies deterministic local hook messages and consumes the native
// exit gesture. It never starts a shell, contacts an account or uses AGY.
func TestTerminalFixturePeer(t *testing.T) {
	id := os.Getenv("NEON_CONPTY_FIXTURE")
	if !conversationID.MatchString(id) {
		return
	}
	cwd, err := os.Getwd()
	mustApply(t, err)
	if filepath.Base(cwd) != id {
		t.Fatal("isolated directory required")
	}
	mode, err := os.ReadFile("mode")
	mustApply(t, err)
	previous, err := term.MakeRaw(int(os.Stdin.Fd()))
	mustApply(t, err)
	defer term.Restore(int(os.Stdin.Fd()), previous)
	timer := time.AfterFunc(12*time.Second, func() { os.Exit(90) })
	defer timer.Stop()
	save := func(name string, data any) {
		buf, e := json.Marshal(data)
		mustApply(t, e)
		mustApply(t, atomicWrite(name+".json", buf))
	}
	state := func(label string) {
		save("_status", object{"conversation_id": id, "agent_state": label, "model": object{"id": "gemini"}, "cycle_mode": "plan", "sandbox": object{"enabled": true}, "observed": time.Now().UnixNano()})
	}
	signal := func() {
		s := Stop{ID: id, Idle: true, Error: true, Quota: true, Model: "gemini", When: time.Now().UnixNano()}
		save("_stop", s)
	}
	if string(mode) == "inspect-active" {
		state("working")
		time.Sleep(1250 * time.Millisecond)
	}
	state("idle")
	signal()
	if string(mode) == "stale" {
		time.Sleep(180 * time.Millisecond)
		state("working")
		time.Sleep(970 * time.Millisecond)
		state("idle")
	}
	gotExit := make(chan bool, 1)
	go func() {
		buf := make([]byte, 256)
		var read []byte
		for len(read) < 8192 {
			n, err := os.Stdin.Read(buf)
			if err != nil {
				break
			}
			read = append(read, buf[:n]...)
			if bytes.Contains(read, []byte("/exit\r")) {
				gotExit <- true
				return
			}
		}
		gotExit <- false
	}()
	switch string(mode) {
	case "stale", "inspect-idle":
		select {
		case <-gotExit:
			os.Exit(87)
		case <-time.After(2700 * time.Millisecond):
			return
		}
	case "quota", "ctrl", "bad-exit", "inspect-active":
		if !<-gotExit {
			os.Exit(89)
		}
		mustApply(t, os.WriteFile("exit-seen", []byte("yes"), 0600))
		if string(mode) == "ctrl" {
			os.Exit(3221225786)
		}
		if string(mode) == "bad-exit" {
			os.Exit(37)
		}
	default:
		t.Fatal("unknown peer mode")
	}
}

func watchFixture(t *testing.T, a *App, n int, o Options, id, mode string) Outcome {
	t.Helper()
	dir := filepath.Join(a.root, id)
	mustApply(t, os.MkdirAll(dir, 0700))
	mustApply(t, os.WriteFile(filepath.Join(dir, "mode"), []byte(mode), 0600))
	exe, e := os.Executable()
	mustApply(t, e)
	env := append(os.Environ(), "NEON_CONPTY_FIXTURE="+id, "GORACE=atexit_sleep_ms=0")
	p, e := spawnTerminal(exe, []string{"-test.run=^TestTerminalFixturePeer$"}, env, dir, io.Discard)
	mustApply(t, e)
	defer p.close()
	c := &Console{}
	c.attach(p.input)
	defer c.attach(nil)
	r := a.watch(c, p, n, o, dir)
	if mode != "stale" && mode != "inspect-idle" {
		if _, err := os.Stat(filepath.Join(dir, "exit-seen")); err != nil {
			t.Fatalf("peer did not receive /exit: %+v", r)
		}
	}
	return r
}

func TestTerminalNativeHandoff(t *testing.T) {
	for _, mode := range []string{"quota", "ctrl", "bad-exit", "stale"} {
		t.Run(mode, func(t *testing.T) {
			a := boundTestApp(t)
			id := randomConversation()
			writeDummyConversation(t, a, id)
			var seen []int
			err := a.execute(Options{Model: "gemini", Prompt: "sample"}, func(n int, o Options) Outcome {
				seen = append(seen, n)
				if n == 1 {
					return watchFixture(t, a, n, o, id, mode)
				}
				if n != 2 || o.ID != id || o.Prompt != resumeMessage || !o.Pending || !slices.Contains(o.Args, "--sandbox") || !slices.Contains(o.Args, "plan") {
					t.Fatalf("lost conversation, mode or state: %+v", o)
				}
				return Outcome{Finished: true, ID: id}
			}, available)
			switch mode {
			case "bad-exit":
				if err == nil || len(seen) != 1 {
					t.Fatal("unknown exit must keep pending work and stop", seen, err)
				}
				b, e := a.selectBookmark(id)
				if e != nil || !b.Pending {
					t.Fatal("lost pending work", b, e)
				}
				if _, _, e = a.readBackup(id, true); e != nil {
					t.Fatal("missing recovery archive", e)
				}
			case "stale":
				if err != nil || !slices.Equal(seen, []int{1}) {
					t.Fatal("stale hook interrupted a newer turn", seen, err)
				}
			default:
				if err != nil || !slices.Equal(seen, []int{1, 2}) {
					t.Fatal("native transfer", seen, err)
				}
			}
		})
	}
}

func TestHandoffRefusesUnexpectedTerminalStates(t *testing.T) {
	id := randomConversation()
	e := Event{ID: id, State: "starting_extension"}
	s := Stop{ID: id, Idle: true, Error: true, Quota: true, When: time.Now().UnixNano()}
	if shouldSwitch(e, s, true, true) {
		t.Error("unknown foreground status is not idle")
	}
	e.State = "idle"
	s.Canceled = true
	if shouldSwitch(e, s, true, true) {
		t.Error("canceled turn")
	}
	s.Canceled = false
	s.ID = fmt.Sprintf("invalid-%s", id)
	e.ID = ""
	if shouldSwitch(e, s, true, true) {
		t.Error("invalid ID")
	}
}

func TestInspectTerminalIgnoresOldStopUntilWorkStarts(t *testing.T) {
	for _, mode := range []string{"inspect-idle", "inspect-active"} {
		t.Run(mode, func(t *testing.T) {
			a := boundTestApp(t)
			a.turnLog = io.Discard
			id := randomConversation()
			writeDummyConversation(t, a, id)
			old := Bookmark{ID: id, Model: "gemini", Pending: true, Plan: true, Confirm: true}
			mustApply(t, a.bookmark(old))
			calls := 0
			err := a.execute(Options{Continue: true, selector: id, inspectOnly: true, noRetry: true}, func(n int, o Options) Outcome {
				calls++
				if calls == 1 {
					return watchFixture(t, a, n, o, id, mode)
				}
				if mode != "inspect-active" || n != 2 || o.Prompt != resumeMessage || !o.Pending || o.inspectOnly {
					t.Fatal("a stale quota signal sent a prompt or blocked a new turn", mode, calls)
				}
				return Outcome{ID: id, Finished: true}
			}, available)
			mustApply(t, err)
			s, e := a.selectBookmark(id)
			mustApply(t, e)
			if mode == "inspect-idle" && (calls != 1 || s != old || len(a.recoveryList()) != 0) {
				t.Fatal("inspection changed an idle conversation", calls, s)
			}
			if mode == "inspect-active" && (calls != 2 || s.Pending || s.NeedsCheck) {
				t.Fatal("new work was not transferred", calls, s)
			}
		})
	}
}
