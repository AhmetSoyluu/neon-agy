package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Only the opt-in test below ever uses this runner. Prompts and outputs
// stay private. The normal CLI argument builder, stream parser, profile
// selection, lease, bookmark and recovery code handle the three turns.
func liveContextTurn(a *App, n int, step Options, cwd string) (Outcome, string) {
	ctx, cancel := context.WithTimeout(lifetime, 105*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, a.cli, step.cliArgs(`{"useG1Credits":false}`)...)
	cmd.Dir = cwd
	cmd.Env = a.env(n)
	hideConsole(cmd)
	pipe, e := cmd.StdoutPipe()
	if e != nil {
		return Outcome{Err: e}, ""
	}
	if e = cmd.Start(); e != nil {
		return Outcome{Err: e}, ""
	}
	release := trackWorker(ctx, cmd)
	defer release()
	var out bytes.Buffer
	var result string
	res := scanExpectedTurn(pipe, &out, io.Discard, step.ID, func(event turnEvent) error {
		if event.Event == "init" {
			if !conversationID.MatchString(event.ID) || step.ID != "" && step.ID != event.ID {
				return errors.New("unexpected conversation")
			}
			if e := step.lease.claim(event.ID); e != nil {
				return e
			}
		}
		if event.Step.Type == "tool" {
			return errors.New("unexpected tool use")
		}
		if event.Result != nil {
			result = event.Result.Response
		}
		return nil
	})
	if res.Err != nil {
		cancel()
		_ = pipe.Close()
	}
	err := cmd.Wait()
	if res.Err == nil {
		res = a.classifyResult(n, step.Model, res, err)
	}
	if result == "" {
		result = out.String()
	}
	return res, strings.TrimSpace(result)
}

// NEON_LIVE_CONTEXT=check reads only sign-in, model and usage metadata.
// NEON_LIVE_CONTEXT=three permits at most three agy print invocations.
// NEON_LIVE_CONTEXT=code uses three replies to type-check a small example,
// with a cold Neon restart between the first injected quota stop and resume.
// Cooldowns are injected into a temporary Neon root, never into real user
// state. This test does not change account preferences or install hooks.
func TestLiveTripleContext(t *testing.T) {
	mode := os.Getenv("NEON_LIVE_CONTEXT")
	if mode != "check" && mode != "three" && mode != "code" {
		t.Skip("requires three configured accounts and explicit live opt-in")
	}
	real, err := openApp()
	mustApply(t, err)
	done, err := real.sessionLock()
	mustApply(t, err)
	defer done()
	mustApply(t, real.load())
	configured := real.cfg
	real.cfg.Active = 1
	model := real.selectModelFor("three-turn context check", "medium")
	if !strings.HasPrefix(model, "gemini-") {
		t.Fatal("a named Gemini model is required")
	}
	t.Logf("model=%s; additional credits disabled", model)
	source := filepath.Join(real.data(1), "conversations")
	info, err := os.Stat(source)
	mustApply(t, err)
	known := map[string]bool{}
	var usage [slots]Quota
	ready := true
	for i, id := range real.cfg.IDs {
		n := i + 1
		who, identityErr := real.identity(n)
		verified := id != "" && !known[id] && identityErr == nil && fingerprint(who) == id
		known[id] = true
		s, err := os.Stat(filepath.Join(real.data(n), "conversations"))
		shared := err == nil && os.SameFile(info, s)
		q, err := real.quota(n, model)
		full, _ := q.exhausted()
		ok := verified && shared && err == nil && !full && q.confirmedPositive()
		ready = ready && ok
		usage[i] = q
		t.Logf("slot=%d verified=%t shared=%t quota_readable=%t available=%t", n, verified, shared, err == nil, ok)
	}
	if !ready {
		t.Fatal("all three profiles must be ready. No generation started")
	}
	if mode == "check" {
		return
	}

	tmp := t.TempDir()
	cwd := filepath.Join(tmp, "demo")
	mustApply(t, os.MkdirAll(cwd, 0700))
	core := &App{root: tmp, cwd: cwd, project: cwd, user: real.user, turnLog: io.Discard, cfg: Config{IDs: real.cfg.IDs, Active: 1}}
	mustApply(t, core.savePrefs(Preferences{NoBalance: true, Muted: true}))
	entries, err := os.ReadDir(source)
	mustApply(t, err)
	existing := make(map[string]bool, len(entries))
	for _, e := range entries {
		existing[strings.ToLower(e.Name())] = true
	}
	var id string
	// Only remove the unique synthetic conversation this test created, and
	// only when it is closed. Never touch a pre-existing entry or directory.
	defer func() {
		if !conversationID.MatchString(id) || conversationBusy(id) {
			return
		}
		for _, suffix := range []string{".db", ".pb", ".db-shm", ".db-wal", ".db-journal"} {
			file := filepath.Join(source, id+suffix)
			if existing[strings.ToLower(id+suffix)] {
				continue
			}
			if item, e := os.Lstat(file); e == nil && item.Mode().IsRegular() {
				if e = os.Remove(file); e != nil {
					t.Error("could not remove temporary test file")
				}
			}
		}
	}()
	var want [3]string
	for i := range want {
		var code [4]byte
		if _, err = rand.Read(code[:]); err != nil {
			t.Fatal(err)
		}
		want[i] = fmt.Sprintf("%X", code[:])
	}
	prompt := fmt.Sprintf("This is a three-turn integration test, one reply per turn. Do not use any tools, files, commands or network in any turn. On this turn reply with only %s. On the first Turkish continuation request about a quota interruption, reply with only %s. On the second such continuation request, reply with only %s. Do not add punctuation or Markdown. Keep the two continuation replies for later turns.", want[0], want[1], want[2])
	opt := Options{Print: true, Prompt: prompt, Model: model, noRetry: true, noWait: true, Args: []string{"--disable-slash-commands", "--sandbox", "--mode", "plan", "--print-timeout", "85s", "--log-file", filepath.Join(tmp, "agy-test.log")}}
	var sample *codingSample
	interrupt := make(chan struct{})
	if mode == "code" {
		sample = newCodingSample(want)
		opt.Prompt = sample.prompt
		opt.interrupt = interrupt
		mustApply(t, core.save())
	}
	calls := 0
	run := func(n int, step Options) Outcome {
		if calls >= 3 || n != calls+1 || step.Model != model {
			return Outcome{Err: errors.New("unexpected extra call or account")}
		}
		if n > 1 && (id == "" || step.ID != id || !step.Pending || step.Prompt != resumeMessage || strings.Contains(step.Prompt, want[n-1])) {
			return Outcome{Err: errors.New("handoff prompt or ID changed")}
		}
		if !step.noRetry || !step.bookmarkFor(step.ID, step.Model, false, Outcome{}).Plan || !step.bookmarkFor(step.ID, step.Model, false, Outcome{}).Sandbox {
			return Outcome{Err: errors.New("missing isolation or retry controls")}
		}
		calls++
		t.Logf("dispatch=%d slot=%d", calls, n)
		res, answer := liveContextTurn(real, n, step, cwd)
		if n == 1 && conversationID.MatchString(res.ID) && !existing[strings.ToLower(res.ID+".db")] && !existing[strings.ToLower(res.ID+".pb")] {
			id = res.ID
		}
		matches := answer == want[n-1]
		if sample != nil {
			matches = res.Err == nil && res.Finished && res.ID == id && !res.Tool
			if matches {
				if e := sample.accept(cwd, n, answer); e != nil {
					matches = false
					// Metadata only. Never log generated text, paths or credentials.
					t.Logf("sample mismatch, reply_bytes=%d lines=%d expected_name=%t expected_step=%d",
						len(answer), 1+strings.Count(answer, "\n"), strings.Contains(answer, want[n-1]), n)
				}
			}
		}
		t.Logf("slot=%d finished=%t same_id=%t saved=%t matches=%t tools=%t actual_quota_error=%t",
			n, res.Finished, id != "" && res.ID == id, core.saved(id), matches, res.Tool, res.Quota)
		if res.Err != nil || res.Quota || !res.Finished || !res.Input || id == "" || res.ID != id || !core.saved(id) || !matches || res.Tool {
			return Outcome{Err: errors.New("context verification failed. No automatic retry")}
		}
		if n < 3 {
			res.Finished = false
			res.Quota = quotaError("model quota exhausted", false)
		}
		if sample != nil && n == 1 {
			close(interrupt)
		}
		return res
	}
	probe := func(n int, _ string) Account { return Account{slot: n, q: usage[n-1]} }
	err = core.execute(opt, run, probe)
	if sample != nil {
		if !errors.Is(err, context.Canceled) || calls != 1 || conversationBusy(id) {
			t.Fatalf("unexpected first stop after %d calls", calls)
		}
		core = &App{root: tmp, cwd: cwd, project: cwd, user: real.user, turnLog: io.Discard}
		mustApply(t, core.load())
		record, e := core.selectBookmark(id)
		if e != nil || !record.Pending || record.NeedsCheck || record.ID != id || !record.Sandbox || !record.Plan || !record.NoRetry {
			t.Fatal("incomplete state before cold restart")
		}
		t.Log("fresh supervisor object loaded, resuming the exact pending ID from disk")
		resume := Options{Print: true, Continue: true, selector: id, noWait: true, Args: []string{"--disable-slash-commands", "--print-timeout", "85s", "--log-file", filepath.Join(tmp, "agy-test.log")}}
		err = core.execute(resume, run, probe)
		if sample.count != 3 {
			t.Fatalf("type-checked %d/3 Go functions, %d actual calls", sample.count, calls)
		}
		t.Log("all three linked declarations match and pass Go type checks")
	}
	if err != nil || calls != 3 {
		t.Fatalf("calls=%d: %v", calls, err)
	}
	saved, err := core.selectBookmark("")
	mustApply(t, err)
	if saved.ID != id || saved.Pending || saved.NeedsCheck || conversationBusy(id) || len(core.recoveryList()) == 0 {
		t.Fatal("context or backup did not finalize")
	}
	mustApply(t, real.load())
	if real.cfg != configured {
		t.Fatal("real profile preferences changed")
	}
	t.Log("three real replies, two simulated quota boundaries, stable ID and encrypted backup")
}
