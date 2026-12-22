package main

import (
	"bytes"
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type capture struct {
	sync.Mutex
	b bytes.Buffer
}

func (c *capture) Write(p []byte) (int, error) {
	c.Lock()
	defer c.Unlock()
	return c.b.Write(p)
}
func (c *capture) text() string {
	c.Lock()
	defer c.Unlock()
	s := regexp.MustCompile("\x1b\\[[0-9:;?]*[ -/]*[@-~]").ReplaceAllString(c.b.String(), "")
	s = emailRE.ReplaceAllString(s, "<account>")
	s = regexp.MustCompile("https?://\\S+").ReplaceAllString(s, "<URL>")
	return s[max(0, len(s)-1150):]
}

// Run only when explicitly pointed to a disposable test conversation.
// NEON_LIVE_DIR must be an empty test directory, never a project.
func TestLiveConsole(t *testing.T) {
	d, id := os.Getenv("NEON_LIVE_DIR"), os.Getenv("NEON_LIVE_ID")
	if d == "" || !conversationID.MatchString(id) {
		t.Skip("no live sample")
	}
	files, err := os.ReadDir(d)
	if err != nil || len(files) != 0 {
		t.Fatal("test directory must be empty")
	}
	n, _ := strconv.Atoi(os.Getenv("NEON_LIVE_SLOT"))
	if n != 1 && n != 2 {
		t.Fatal("slot 1 or 2 required")
	}
	a, err := openApp()
	if err != nil {
		t.Fatal(err)
	}
	a.self = filepath.Join(a.cwd, "neon.exe")
	a.cwd = d
	unlock, err := a.lock()
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if err = a.load(); err != nil {
		t.Fatal(err)
	}
	if _, err = a.verify(n); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(a.root, "turn-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		for _, s := range []string{"_status.json", "_stop.json"} {
			_ = os.Remove(filepath.Join(dir, s))
		}
		_ = os.Remove(dir)
	}()
	restore, hook := a.installHook(n)
	defer restore()
	if !hook {
		t.Fatal("user hooks present, skipping live test")
	}
	o := Options{ID: id, Model: "gemini-4-hydrogen-medium", Args: []string{"--mode", "plan"}}
	if os.Getenv("NEON_LIVE_TURN") == "1" {
		o.Prompt = "Do not use any tools. Reply with only the previous test string."
	}
	env := append(a.env(n), "NEON_AGY_RUN="+dir, "NEON_AGY_EXE="+a.self, "NEON_AGY_SLOT="+strconv.Itoa(n))
	sink := &capture{}
	p, err := spawnTerminal(a.cli, o.cliArgs(liveSettings()), env, d, sink)
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	done := false
	defer func() {
		if !done {
			_ = windows.TerminateProcess(p.process, 2)
			<-p.wait
		}
	}()
	var prev string
	var saw bool
	start := time.Now()
	for time.Since(start) < 25*time.Second {
		time.Sleep(time.Second / 4)
		select {
		case e := <-p.wait:
			done = true
			t.Fatalf("early exit: %v / %s", e, sink.text())
		default:
		}
		v, ok := readEvent[Event](dir, "_status")
		s, stop := readEvent[Stop](dir, "_stop")
		curr := fmt.Sprintf("status=%t %s model=%s expected-id=%t stop=%t idle=%t", ok, v.State, v.Model.ID, v.ID == id, stop, s.Idle)
		if curr != prev {
			t.Log(curr)
			prev = curr
		}
		if ok && v.ID == id && v.State == "idle" && (o.Prompt == "" || (stop && s.ID == id && s.Idle && !s.Error)) {
			saw = true
			break
		}
		if time.Since(start) > 7*time.Second && (!ok || v.State == "initializing") {
			break
		}
	}
	if !saw {
		t.Errorf("missing events: %s", sink.text())
	}
	time.Sleep(600 * time.Millisecond)
	if err = p.requestExit(); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-p.wait:
		done = true
		if e != nil {
			t.Error(e)
		}
	case <-time.After(5 * time.Second):
		t.Error("exit timed out: ", sink.text())
	}
}

func TestConPTY(t *testing.T) {
	shell := filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
	b := &capture{}
	p, err := spawnTerminal(shell, []string{"/d", "/c", "echo NEON_CONSOLE_OK"}, os.Environ(), t.TempDir(), b)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-p.wait:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(8 * time.Second):
		windows.TerminateProcess(p.process, 1)
		t.Error("test terminal timed out")
	}
	p.close()
	if !strings.Contains(b.text(), "NEON_CONSOLE_OK") {
		t.Errorf("output: %q", b.text())
	}
}

// Drive the real print runner and two separate agy identities. Only the
// exhaustion signal is synthetic, so the test does not burn through a plan.
func TestLiveHandoff(t *testing.T) {
	if os.Getenv("NEON_LIVE_HANDOFF") != "1" {
		t.Skip("requires explicit live opt-in")
	}
	a, err := openApp()
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := a.lock()
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if err = a.load(); err != nil {
		t.Fatal(err)
	}
	original := a.cfg
	defer func() {
		a.cfg = original
		if err := a.save(); err != nil {
			t.Error(err)
		}
	}()
	a.cfg.Active = 1
	a.cwd = t.TempDir()
	for n := 1; n <= 2; n++ {
		if _, err := a.verify(n); err != nil {
			t.Fatal(err)
		}
	}
	if a.cfg.IDs[0] == a.cfg.IDs[1] {
		t.Fatal("same identity")
	}
	o := Options{Print: true, Model: "gemini-4-hydrogen-medium", Args: []string{"--mode", "plan"},
		Prompt: "This is a two-turn diagnostic. Do not access files or tools. Reply only STAGE1 now. If the next message asks to continue in Turkish, finish this task by replying only STAGE2."}
	var first string
	var count int
	err = a.execute(o, func(n int, step Options) Outcome {
		count++
		if n != count || n > 2 {
			t.Fatalf("unexpected profile %d", n)
		}
		if n == 2 && (step.ID != first || step.Prompt != resumeMessage) {
			t.Fatal("incorrect handoff")
		}
		res := a.headless(n, step)
		if res.Err != nil || !res.Finished || !res.Input || !a.saved(res.ID) {
			t.Fatalf("real CLI did not finish on slot %d: %+v", n, res)
		}
		if n == 1 {
			first = res.ID
			res.Finished = false
			res.Quota = quotaError("model quota exhausted", false)
		} else if res.ID != first {
			t.Fatal("different conversation")
		}
		return res
	}, a.inspect)
	if err != nil || count != 2 {
		t.Fatal(err, count)
	}
	_ = os.Remove(a.bookmarkFile())
}
