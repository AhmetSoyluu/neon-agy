package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNightLocalDeadlineAndFailClosedFlags(t *testing.T) {
	now := time.Date(2026, 12, 28, 23, 37, 0, 0, time.FixedZone("TR", 3*3600))
	opt, e := parseNight([]string{"--bitis", "09:00", "--butce", "12", "örnek"}, now)
	if e != nil || opt.until.Sub(now) != 9*time.Hour+23*time.Minute || opt.limit != 12 || opt.task != "örnek" {
		t.Fatal(opt, e)
	}
	if tail, e := parseNight(strings.Fields("--bitis 09:00 iş --kuru"), now); e != nil || !tail.dry || tail.task != "iş" {
		t.Fatal(tail, e)
	}
	for _, bad := range []string{"--bitis 24:00", "--butce 0", "--butce -1", "--bitis 9:90", "--bitis 9:00", "--bitiz 09:00", "--bitis 08:00 --bitis 07:00", "--butce 201", "--butce", "--surdur --gorev", "--bitis 23:37"} {
		if _, e = parseNight(strings.Fields(bad), now); e == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}
func TestNightSharedCapAndDeadline(t *testing.T) {
	a := testApp(t)
	a.project = a.cwd
	id := runID()
	mustApply(t, a.alter(func(b *board) error { b.Tasks = []taskItem{{ID: id, Owner: "test"}}; return nil }))
	m := &nightMeter{limit: 9, until: time.Now().Add(time.Hour)}
	var wg sync.WaitGroup
	var ok atomic.Int32
	for range 60 {
		wg.Go(func() {
			if m.take() == nil {
				ok.Add(1)
			}
		})
	}
	wg.Wait()
	if ok.Load() != 9 || m.count.Load() != 9 {
		t.Fatal(ok.Load(), m.count.Load())
	}
	m.until = time.Now().Add(-time.Second)
	if m.gate() == nil {
		t.Fatal("expired")
	}
}
func TestNightReportSnapshotOnly(t *testing.T) {
	a := gitFixture(t)
	first, e := a.addTask("private-alpha")
	mustApply(t, e)
	second, e := a.addTask("second")
	mustApply(t, e)
	options := nightOptions{until: time.Now().Add(time.Hour), limit: 2}
	var got []string
	e = a.runNight(options, func(worker *App, item taskItem) error {
		got = append(got, item.ID)
		if !worker.nightMatch(item) {
			return errors.New("lost identity")
		}
		changed := item
		changed.Task += "!"
		if worker.nightMatch(changed) {
			return errors.New("accepted changed work")
		}
		if len(got) == 1 {
			_, e := a.addTask("late")
			if e != nil {
				return e
			}
		}
		if e := worker.nightReserve(); e != nil {
			return e
		}
		return a.update(item.ID, "tamamlandı", func(t *taskItem) { t.Phase = "tamamlandı"; t.Files = []string{"demo.go"} })
	})
	mustApply(t, e)
	if len(got) != 2 || got[0] != first || got[1] != second {
		t.Fatal(got)
	}
	s, e := a.nightSummary()
	mustApply(t, e)
	if !strings.Contains(s, "2/2") || !strings.Contains(s, first) || !strings.Contains(s, second) {
		t.Fatal(s)
	}
	raw, _ := os.ReadFile(a.nightFile())
	if strings.Contains(string(raw), first) {
		t.Fatal("report unprotected")
	}
	other := *a
	other.project += "x"
	if s, _ := other.nightSummary(); strings.Contains(s, first) {
		t.Fatal("leak")
	}
}
func TestNightCapLeavesRemainderAndDryRun(t *testing.T) {
	a := gitFixture(t)
	opts := nightOptions{until: time.Now().Add(time.Minute), limit: 1, dry: true, task: "new"}
	mustApply(t, a.runNight(opts, nil))
	if b, _ := a.view(); len(b.Tasks) != 0 {
		t.Fatal("dry run added task")
	}
	for _, s := range []string{"one", "two"} {
		_, e := a.addTask(s)
		mustApply(t, e)
	}
	opts.dry = false
	opts.task = ""
	n := 0
	e := a.runNight(opts, func(w *App, it taskItem) error { n++; return w.nightReserve() })
	if !errors.Is(e, errNightBudget) || n != 1 {
		t.Fatal(n, e)
	}
}
func TestRecoveryBatchOnlyOpensSafePending(t *testing.T) {
	a := boundTestApp(t)
	a.project = a.cwd
	for i := range 5 {
		id := fmt.Sprintf("ac%06x-bbbc-40aa-8abc-00000000000b", i)
		if i != 3 {
			writeDummyConversation(t, a, id)
		}
		mustApply(t, a.bookmark(Bookmark{ID: id, Pending: i != 2, NeedsCheck: i == 4}))
	}
	var opened []string
	launch := func(id string) error { opened = append(opened, id); return nil }
	mustApply(t, a.reopenBatch(false, launch))
	if len(opened) != 0 {
		t.Fatal("unexpected launch")
	}
	mustApply(t, a.reopenBatch(true, launch))
	if len(opened) != 2 {
		t.Fatal(opened)
	}
	for _, id := range opened {
		if !strings.HasPrefix(id, "ac000000") && !strings.HasPrefix(id, "ac000001") {
			t.Fatal(id)
		}
	}
}
