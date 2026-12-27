package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func gitFixture(t *testing.T) *App {
	t.Helper()
	a := boundTestApp(t)
	a.project = a.cwd
	mustApply(t, os.MkdirAll(a.cwd, 0700))
	_, err := gitText(a.cwd, "init", "-q")
	mustApply(t, err)
	mustApply(t, os.WriteFile(filepath.Join(a.cwd, "base.txt"), []byte("original\n"), 0600))
	_, err = gitText(a.cwd, "add", "base.txt")
	mustApply(t, err)
	_, err = gitText(a.cwd, "commit", "-qm", "initial")
	mustApply(t, err)
	return a
}

func TestCheckpointUnstagedAndIndex(t *testing.T) {
	a := gitFixture(t)
	f := filepath.Join(a.cwd, "base.txt")
	mustApply(t, os.WriteFile(f, []byte("index\n"), 0600))
	_, err := gitText(a.cwd, "add", "base.txt")
	mustApply(t, err)
	mustApply(t, os.WriteFile(f, []byte("working\n"), 0600))
	id, base, err := a.checkpoint()
	mustApply(t, err)
	if !checkpointID.MatchString(id) {
		t.Fatal(id)
	}
	for _, test := range [][2]string{{"HEAD:base.txt", "original"}, {":base.txt", "index"}, {base + ":base.txt", "working"}} {
		got, e := gitText(a.cwd, "show", test[0])
		if e != nil || got != test[1] {
			t.Fatal(got, e)
		}
	}
	got, err := os.ReadFile(f)
	if err != nil || string(got) != "working\n" {
		t.Fatal(err, string(got))
	}
	mustApply(t, a.checkpointCommand([]string{"ac", id}))
	list, _ := filepath.Glob(filepath.Join(a.root, "restore", "*", "base.txt"))
	if len(list) != 1 {
		t.Fatal(list)
	}
	if b, e := os.ReadFile(list[0]); e != nil || strings.TrimSpace(string(b)) != "working" {
		t.Fatal(string(b), e)
	}
	if a.checkpointCommand([]string{"ac", "HEAD"}) == nil {
		t.Fatal("invalid ref accepted")
	}
}

func TestProjectMemoryAndLock(t *testing.T) {
	a := boundTestApp(t)
	a.project = a.cwd
	mustApply(t, os.MkdirAll(a.cwd, 0700))
	mustApply(t, a.memoryCommand([]string{"karar", "private-project-decision"}))
	mustApply(t, a.memoryCommand([]string{"gorev", "test"}))
	mustApply(t, a.memoryCommand([]string{"bitti", "2"}))
	b, err := os.ReadFile(a.memoryPath())
	mustApply(t, err)
	if bytes.Contains(b, []byte("private-project-decision")) {
		t.Fatal("plaintext retained")
	}
	event, _ := json.Marshal(a.projectEvent("_memory", nil))
	if !strings.Contains(string(event), "private-project-decision") || !strings.Contains(string(event), "tamamlandı") {
		t.Fatal(string(event))
	}
	other := *a
	other.project = filepath.Join(a.cwd, "other")
	if notes, err := other.readNotes(); err != nil || len(notes) != 0 {
		t.Fatal("cross project")
	}
	stop, err := a.startJob("terminal", "gemini")
	mustApply(t, err)
	finish, err := other.startJob("terminal", "gemini")
	mustApply(t, err)
	defer finish()
	if err := a.claimFile("Test.txt"); err != nil {
		t.Fatal(err)
	}
	decision := func() string {
		return other.projectEvent("_write", strings.NewReader(`{"toolCall":{"name":"edit_file","args":{"Path":"test.txt"}}}`)).(map[string]string)["decision"]
	}
	if decision() != "deny" {
		t.Error("collision")
	}
	if e := other.claimFile("other.txt"); e != nil {
		t.Error(e)
	}
	stop()
	if decision() != "allow" {
		t.Fatal("lock leaked")
	}
	mustApply(t, a.memoryCommand([]string{"sil", "2"}))
	if a.memoryCommand([]string{"sil", "2"}) == nil {
		t.Fatal("unknown note")
	}
}

func TestWaitThenRecheck(t *testing.T) {
	a := boundTestApp(t)
	for i := 1; i <= 3; i++ {
		a.markEmpty(i, "gemini", time.Now().Add(600*time.Millisecond))
	}
	o, err := options([]string{"--bekle", "-p", "test"})
	mustApply(t, err)
	start := time.Now()
	calls := 0
	err = a.execute(o, func(n int, o Options) Outcome { calls++; return Outcome{Finished: true} }, func(n int, m string) Account {
		if time.Since(start) < 500*time.Millisecond {
			t.Error("did not wait")
		}
		left := 0.8
		return Account{q: Quota{Short: &Bucket{Fraction: &left}}}
	})
	if err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
	for i := 1; i <= 3; i++ {
		a.markEmpty(i, "gemini", time.Now().Add(time.Hour))
	}
	interrupt := make(chan struct{})
	close(interrupt)
	o.interrupt = interrupt
	err = a.execute(o, func(n int, o Options) Outcome { t.Fatal("ignored cancellation"); return Outcome{} }, available)
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, e := options([]string{"--bekle", "--bekleme"}); e == nil {
		t.Fatal("both modes")
	}
}

func TestTransientAndCrash(t *testing.T) {
	a := boundTestApp(t)
	if transientFailure("401 connection reset") || !transientFailure("connection reset by peer") {
		t.Fatal("misclassified")
	}
	for _, kind := range []string{"transient", "crash", "tool", "no-record", "opt-out"} {
		tries := 0
		got := a.runRecoverable(1, Options{Print: kind == "tool", noRetry: kind == "opt-out", Prompt: "initial"}, func(n int, o Options) Outcome {
			tries++
			if tries == 1 {
				id := testID
				if kind == "no-record" {
					id = otherID
				}
				return Outcome{ID: id, Crash: kind == "crash", Transient: kind != "crash", Tool: kind == "tool", Err: errors.New("network")}
			}
			if o.ID != testID || o.Prompt == "initial" || kind == "crash" && o.Prompt != "" {
				t.Fatal("unsafe replay", o)
			}
			return Outcome{ID: testID, Finished: true}
		})
		if kind == "crash" || kind == "transient" {
			if !got.Finished || tries != 2 {
				t.Fatal(kind, got)
			}
		} else if got.Err == nil || tries != 1 {
			t.Fatal("unsafe retry", kind)
		}
	}
}

func TestSwarmIntegration(t *testing.T) {
	for _, kind := range []string{"ok", "collision", "test-failure", "new-user-edit", "agent-failure", "locked-file"} {
		t.Run(kind, func(t *testing.T) {
			a := gitFixture(t)
			if kind == "locked-file" {
				owner := *a
				done, e := owner.startJob("terminal", "")
				mustApply(t, e)
				defer done()
				mustApply(t, owner.claimFile("agent-1.txt"))
			}
			var barrier sync.WaitGroup
			barrier.Add(3)
			run := func(w *App, role, task string) (string, error) {
				if role == "plan" {
					return `{"tasks":["one","two","three"]}`, nil
				}
				if w.cwd == a.cwd || w.project != a.project {
					return "", errors.New("bad isolation")
				}
				barrier.Done()
				barrier.Wait()
				name := filepath.Base(w.cwd) + ".txt"
				if kind == "collision" {
					name = "shared.txt"
				}
				if kind == "agent-failure" {
					return "", errors.New("fixture failure")
				}
				return "ok", os.WriteFile(filepath.Join(w.cwd, name), []byte("done\n"), 0600)
			}
			checked := false
			check := func(dir string) error {
				checked = true
				for n := 1; n <= 3; n++ {
					if _, e := os.Stat(filepath.Join(dir, fmt.Sprintf("agent-%d.txt", n))); e != nil {
						t.Error(e)
					}
				}
				if kind == "test-failure" {
					return errors.New("test failed")
				}
				if kind == "new-user-edit" {
					mustApply(t, os.WriteFile(filepath.Join(a.cwd, "base.txt"), []byte("keep me\n"), 0600))
				}
				return nil
			}
			err := a.swarm([]string{"demo"}, run, check)
			_, e := os.Stat(filepath.Join(a.cwd, "agent-1.txt"))
			if kind == "ok" {
				if err != nil || !checked || e != nil {
					t.Fatal(err, e)
				}
				list, _ := gitText(a.cwd, "worktree", "list", "--porcelain")
				if strings.Count(list, "worktree ") != 1 {
					t.Fatal("worktree leak", list)
				}
			} else if err == nil || !errors.Is(e, os.ErrNotExist) {
				t.Fatal(kind, err, e)
			}
			if kind == "collision" && !strings.Contains(err.Error(), "çakışması") {
				t.Fatal(err)
			}
			if kind == "new-user-edit" {
				b, _ := os.ReadFile(filepath.Join(a.cwd, "base.txt"))
				if string(b) != "keep me\n" {
					t.Fatal("overwrote concurrent edit")
				}
			}
		})
	}
}
