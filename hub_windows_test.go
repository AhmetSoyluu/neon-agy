package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func boundTestApp(t *testing.T) *App {
	t.Helper()
	a := testApp(t)
	for i := range slots {
		a.cfg.IDs[i] = fingerprint(fmt.Sprintf("slot%d@example.invalid", i))
	}
	mustApply(t, a.save())
	return a
}

func TestThreeSimultaneousHandoffs(t *testing.T) {
	a := boundTestApp(t)
	mustApply(t, a.savePrefs(Preferences{Refresh: 60, NoBalance: true}))
	// Let all three jobs reach each account before reporting exhaustion.
	var stages [slots]sync.WaitGroup
	for i := range stages {
		stages[i].Add(3)
	}
	var wg sync.WaitGroup
	for i := range 3 {
		worker := *a
		worker.cwd = filepath.Join(a.root, fmt.Sprintf("job%d", i))
		id := fmt.Sprintf("00000000-aaaa-4012-bbbb-%012d", i)
		mustApply(t, os.WriteFile(filepath.Join(a.data(1), "conversations", id+".db"), []byte(fmt.Sprintf("saved task %d", i)), 0600))
		wg.Go(func() {
			var seen []int
			err := worker.execute(Options{Print: true, Prompt: "original", Model: "gemini"}, func(n int, o Options) Outcome {
				seen = append(seen, n)
				stages[n-1].Done()
				stages[n-1].Wait()
				if n > 1 && (o.ID != id || o.Prompt != resumeMessage || !o.Pending) {
					t.Errorf("job %d lost its conversation", i)
				}
				return Outcome{ID: id, Input: true, Quota: n < 3, Finished: n == 3}
			}, available)
			if err != nil || !slices.Equal(seen, []int{1, 2, 3}) {
				t.Error(i, seen, err)
			}
			restored := Options{Continue: true}
			if err := worker.restore(&restored); err != nil || restored.ID != id || restored.Pending {
				t.Error(i, restored, err)
			}
			cp, body, err := worker.readBackup(id, true)
			if err != nil || cp.Project != worker.cwd || string(body) != fmt.Sprintf("saved task %d", i) {
				t.Error("wrong archive", i, err)
			}
		})
	}
	wg.Wait()
	if len(a.recoveryList()) != 3 {
		t.Fatal("missing parallel archives")
	}
}

func TestSharedResetOverridesEstimate(t *testing.T) {
	a := boundTestApp(t)
	a.markEmpty(1, "gemini", time.Time{})
	deadline := time.Now().Add(30 * time.Second)
	a.markEmpty(1, "gemini", deadline)
	a.markEmpty(1, "gemini", time.Time{})
	_, empty, err := a.liveView()
	mustApply(t, err)
	if empty[0][0] != deadline.UnixMilli() {
		t.Fatal("estimated cooldown overwrote reset")
	}
}

func TestConcurrentReservations(t *testing.T) {
	a := boundTestApp(t)
	const total = 12
	ready := make(chan int, total)
	release := make(chan struct{})
	var wg sync.WaitGroup
	for i := range total {
		worker := *a
		worker.cwd = filepath.Join(a.root, fmt.Sprintf("project-%d", i))
		wg.Go(func() {
			err := worker.execute(Options{Print: true, Prompt: "private user text"}, func(n int, o Options) Outcome {
				ready <- n
				<-release
				return Outcome{Finished: true}
			}, available)
			if err != nil {
				t.Error(err)
				ready <- 0
			}
		})
	}
	var distribution [slots + 1]int
	for range total {
		select {
		case n := <-ready:
			distribution[n]++
		case <-time.After(12 * time.Second):
			close(release)
			wg.Wait()
			t.Fatal("session start timed out")
		}
	}
	rows, _, err := a.liveView()
	raw, _ := os.ReadFile(filepath.Join(a.root, "hub.json"))
	close(release)
	wg.Wait()
	mustApply(t, err)
	if distribution != [4]int{0, 4, 4, 4} || len(rows) != total {
		t.Fatal(distribution, len(rows))
	}
	if strings.Contains(string(raw), "private user text") {
		t.Fatal("prompt exposed")
	}
	if len(a.state().Sessions) != 0 {
		t.Fatal("ghost jobs")
	}
	mustApply(t, a.load())
	if a.cfg.Active != 1 {
		t.Fatal("balance changed preference")
	}
}

func TestSharedQuotaGroupResetAndIdentity(t *testing.T) {
	a := boundTestApp(t)
	b := *a
	a.markEmpty(1, "gemini-4", time.Now().Add(time.Hour))
	start := func(model string, want int) {
		t.Helper()
		b.cfg.Active = 1
		e := b.execute(Options{Model: model}, func(n int, o Options) Outcome {
			if n != want {
				t.Errorf("picked %d want %d", n, want)
			}
			return Outcome{Finished: true}
		}, func(n int, m string) Account {
			if n != want {
				t.Errorf("inspected an unavailable account (%d)", n)
			}
			return available(n, m)
		})
		mustApply(t, e)
	}
	start("gemini", 2)
	start("claude", 1)
	b.cfg.IDs[0] = fingerprint("replacement@example.invalid")
	start("gemini", 1)
	b.cfg.IDs = a.cfg.IDs
	mustApply(t, a.hub(func(s *hubState) bool {
		s.Empty[a.quotaKey(1, "gemini")] = time.Now().Add(-1 * time.Minute).UnixMilli()
		s.Sessions[strings.Repeat("0", 32)] = LiveSession{Slot: 1}
		return true
	}))
	start("gemini", 1)
	rows, empty, err := a.liveView()
	mustApply(t, err)
	if len(rows) != 0 || empty[0][0] != 0 {
		t.Fatal("stale data survived")
	}
}

func TestConcurrentExhaustionDuringPreflight(t *testing.T) {
	a := boundTestApp(t)
	b := *a
	var seen []int
	mustApply(t, a.execute(Options{}, func(n int, o Options) Outcome {
		if n != 2 {
			t.Errorf("used exhausted slot %d", n)
		}
		return Outcome{Finished: true}
	}, func(n int, m string) Account {
		seen = append(seen, n)
		if n == 1 {
			b.markEmpty(n, m, time.Time{})
		}
		return available(n, m)
	}))
	if !slices.Equal(seen, []int{1, 2}) {
		t.Fatal(seen)
	}
}

func TestManualAndSequentialRouting(t *testing.T) {
	a := boundTestApp(t)
	run, err := a.startJob("terminal", "gemini")
	mustApply(t, err)
	defer run()
	p := a.accountPool()
	n, err := a.nextSlot(&p, "gemini", available)
	mustApply(t, err)
	if n != 1 {
		t.Fatal(n)
	}
	b := *a
	b.job = LiveSession{}
	for _, manual := range []bool{false, true} {
		b.cfg.Manual = manual
		mustApply(t, a.savePrefs(Preferences{Refresh: 60, NoBalance: !manual}))
		mustApply(t, b.execute(Options{}, func(n int, o Options) Outcome {
			if n != 1 {
				t.Errorf("routing option ignored %v", manual)
			}
			return Outcome{Finished: true}
		}, available))
	}
	a.markEmpty(1, "gemini", time.Time{})
	if err := b.execute(Options{}, func(int, Options) Outcome { t.Fatal("manual bypass"); return Outcome{} }, available); err == nil {
		t.Fatal("exhausted manual slot allowed")
	}
}

func TestSessionNoticesAndProgress(t *testing.T) {
	a := boundTestApp(t)
	stop, err := a.startJob("terminal", "gemini")
	mustApply(t, err)
	defer stop()
	a.job.Slot = 1
	var tr turnTracker
	e := Event{ID: testID, State: "tool_use"}
	tr.observe(a, e, Stop{}, false)
	if s := a.state().Sessions; len(s) != 1 || s[0].Phase != "tool" {
		t.Fatal(s)
	}
	e.State = "reviewing"
	tr.observe(a, e, Stop{}, false)
	if _, ok := a.takeNotice(); ok {
		t.Fatal("approval reported as done")
	}
	e.State = "idle"
	done := Stop{ID: testID, When: 101, Idle: true}
	tr.observe(a, e, done, true)
	tr.observe(a, e, done, true)
	tr.observe(a, e, Stop{ID: testID, When: 102, Idle: true, Canceled: true}, true)
	tr.observe(a, e, Stop{ID: testID, When: 103, Idle: true, Error: true, Quota: true}, true)
	tr.observe(a, e, Stop{ID: testID, When: 104, Idle: true, Error: true}, true)
	for _, want := range []string{"done", "error"} {
		n, ok := a.takeNotice()
		if !ok || n.Kind != want || n.Key != a.job.Key[:6] {
			t.Fatal(n)
		}
	}
	if _, ok := a.takeNotice(); ok {
		t.Fatal("duplicate/spurious notice")
	}
	mustApply(t, a.savePrefs(Preferences{Refresh: 60, Muted: true}))
	a.alert("done", 0)
	if _, ok := a.takeNotice(); ok {
		t.Fatal("mute ignored")
	}
}

func TestHandoffNoticeFailureAndUnavailable(t *testing.T) {
	a := boundTestApp(t)
	err := a.execute(Options{Model: "gemini", Print: true, Prompt: "secret"}, func(n int, o Options) Outcome {
		if n == 1 {
			return Outcome{ID: testID, Quota: true, Input: true}
		}
		if !o.Pending || o.Prompt != resumeMessage || o.ID != testID {
			t.Error("lost context")
		}
		return Outcome{Err: errors.New("private error")}
	}, available)
	if err == nil {
		t.Fatal("error swallowed")
	}
	n, ok := a.takeNotice()
	if !ok || n.Kind != "switched" || n.Previous != 1 || n.Slot != 2 {
		t.Fatal(n)
	}
	if n, ok = a.takeNotice(); !ok || n.Kind != "error" {
		t.Fatal(n)
	}
	for i := 1; i <= slots; i++ {
		a.markEmpty(i, "gemini", time.Now().Add(time.Hour))
	}
	err = a.execute(Options{Continue: true}, func(n int, o Options) Outcome { t.Fatal("ran on empty slot"); return Outcome{} }, available)
	if err == nil || !strings.Contains(err.Error(), "neon devam") {
		t.Fatal(err)
	}
	if len(a.recoveryList()) != 1 {
		t.Fatal("missing archive")
	}
	raw, _ := os.ReadFile(filepath.Join(a.root, "hub.json"))
	if strings.Contains(string(raw), "private error") || strings.Contains(string(raw), "secret") {
		t.Fatal("private info in hub")
	}
}

func TestQuotaAwareRouting(t *testing.T) {
	a := boundTestApp(t)
	mustApply(t, a.savePrefs(Preferences{Refresh: 60, PreferQuota: true}))
	low, mid, high := 0.15, 0.45, 0.90
	a.recordQuota(1, "gemini", Quota{Short: &Bucket{Fraction: &low}})
	a.recordQuota(2, "gemini", Quota{Short: &Bucket{Fraction: &mid}})
	a.recordQuota(3, "gemini", Quota{Short: &Bucket{Fraction: &high}})
	stop, err := a.startJob("terminal", "gemini")
	mustApply(t, err)
	defer stop()
	p := a.accountPool()
	got, err := a.reserve(&p, "gemini")
	mustApply(t, err)
	if got != 3 {
		t.Fatalf("expected highest quota slot 3, got %d", got)
	}
}

func TestEndingAJobTwiceCannotStopTheNextSession(t *testing.T) {
	a := testApp(t)
	first, e := a.startJob("terminal", "first")
	mustApply(t, e)
	first()
	second, e := a.startJob("terminal", "second")
	mustApply(t, e)
	defer second()
	key := a.job.Key
	first()
	a.progress("tool", "second")
	sessions, _, e := a.liveView()
	mustApply(t, e)
	if a.job.Key != key || len(sessions) != 1 || sessions[0].Key != key || sessions[0].Phase != "tool" {
		t.Fatalf("stale end hid a live session: current=%q live=%d", a.job.Key, len(sessions))
	}
}
