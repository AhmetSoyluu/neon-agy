package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestQuotaRecheckRequiresAllActiveLimits(t *testing.T) {
	left := 0.4
	known, missing, disabled := &Bucket{Fraction: &left}, &Bucket{}, &Bucket{Disabled: true}
	for _, tc := range []struct {
		short, week *Bucket
		verified    bool
	}{
		{known, nil, true}, {nil, known, true}, {disabled, known, true}, {missing, known, false}, {known, missing, false}, {nil, nil, false}, {disabled, disabled, false},
	} {
		result := verifiedUsage(func(n int, m string) Account {
			return Account{q: Quota{Short: tc.short, Weekly: tc.week}}
		})(1, "gemini")
		if (result.err == nil) != tc.verified {
			t.Errorf("verified=%v, want %v for %+v", result.err == nil, tc.verified, tc)
		}
	}
	zero := 0.0
	week := time.Now().Add(48 * time.Hour).UTC()
	q := Quota{Weekly: &Bucket{Fraction: &zero, Reset: week.Format(time.RFC3339Nano)}, Short: &Bucket{Fraction: &zero, Reset: "unknown"}}
	if hit, when := q.exhausted(); !hit || !when.Equal(week) {
		t.Errorf("forgot the known weekly lower bound %v %v", hit, when)
	}
}

func TestQuotaRecheckHandlesNetworkBlipWithoutSubmitting(t *testing.T) {
	a := boundTestApp(t)
	a.cfg.Manual = true
	deadline := time.Now().Add(450 * time.Millisecond)
	a.markEmpty(1, "gemini", deadline)
	var probes, calls int
	ctx, cancel := context.WithTimeout(context.Background(), 9*time.Second)
	defer cancel()
	err := a.execute(Options{waitQuota: true, interrupt: ctx.Done(), Model: "gemini", Print: true, Prompt: "sample"}, func(n int, o Options) Outcome {
		calls++
		if probes != 2 || n != 1 {
			t.Fatal("model called before fresh confirmation", probes, n)
		}
		return Outcome{Finished: true}
	}, func(n int, model string) Account {
		if time.Now().Before(deadline) {
			t.Fatal("queried too soon")
		}
		probes++
		if probes == 1 {
			return Account{slot: n, usageErr: errors.New("offline")}
		}
		return handoffReadout(n, 0.5, time.Now().Add(3*time.Hour))
	})
	if err != nil || calls != 1 || probes != 2 {
		t.Fatal("short outage stranded a waiting job", err, calls, probes)
	}
}

func TestQuotaRecheckNoRetryAndSignedOut(t *testing.T) {
	for _, signedOut := range []bool{true, false} {
		a := boundTestApp(t)
		a.cfg.Manual = true
		a.markEmpty(1, "gemini", time.Now().Add(350*time.Millisecond))
		probes := 0
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := a.execute(Options{waitQuota: true, noRetry: !signedOut, interrupt: ctx.Done(), Model: "gemini"}, func(int, Options) Outcome {
			t.Fatal("unverified account was used")
			return Outcome{}
		}, func(n int, m string) Account {
			probes++
			if signedOut {
				return Account{err: errSignedOut}
			}
			return Account{usageErr: errors.New("offline")}
		})
		cancel()
		if err == nil || errors.Is(err, context.Canceled) || probes != 1 {
			t.Fatal(err, probes)
		}
	}
}

func TestQuotaWaitingPublishesEarliestCheckAndCancels(t *testing.T) {
	a := boundTestApp(t)
	for n := 1; n <= slots; n++ {
		a.markEmpty(n, "gemini", time.Now().Add(time.Duration(n)*time.Hour))
	}
	_, deadlines, e := a.liveView()
	mustApply(t, e)
	ctx, cancel := context.WithCancel(context.Background())
	var probes atomic.Int32
	ended := make(chan error, 1)
	worker := *a
	go func() {
		ended <- worker.execute(Options{waitQuota: true, Model: "gemini", interrupt: ctx.Done()}, func(int, Options) Outcome {
			return Outcome{Err: errors.New("unexpected invocation")}
		}, func(n int, m string) Account { probes.Add(1); return available(n, m) })
	}()
	defer cancel()
	limit := time.Now().Add(4 * time.Second)
	for {
		rows, _, err := a.liveView()
		mustApply(t, err)
		if len(rows) == 1 && rows[0].Phase == "waiting" {
			data, e := json.Marshal(rows[0])
			mustApply(t, e)
			var details struct {
				WaitUntil     int64
				WaitEstimated bool
			}
			mustApply(t, json.Unmarshal(data, &details))
			if details.WaitUntil != deadlines[0][0] || details.WaitEstimated || rows[0].Slot != 0 {
				t.Errorf("wrong or missing wait hint %+v", details)
			}
			break
		}
		if time.Now().After(limit) {
			t.Error("job did not wait")
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	cancel()
	if err := <-ended; !errors.Is(err, context.Canceled) || probes.Load() != 0 {
		t.Fatal("cancel failed", err, probes.Load())
	}
	if rows, _, e := a.liveView(); e != nil || len(rows) > 0 {
		t.Fatal("leaked job", rows, e)
	}
}

func TestWaitingTrayShowsNextCheckNotUserData(t *testing.T) {
	a := boundTestApp(t)
	stop := markSession()
	defer stop()
	closed, err := a.startJob("terminal", "gemini")
	mustApply(t, err)
	defer closed()
	a.setProgress("waiting", "gemini", time.Now().Add(2*time.Hour).UnixMilli(), false)
	b := *a
	b.job = LiveSession{}
	closeJob, err := b.startJob("terminal", "gemini")
	mustApply(t, err)
	defer closeJob()
	sooner := time.Now().Add(40 * time.Minute)
	b.setProgress("rechecking", "gemini", sooner.UnixMilli(), true)
	s := a.monitor()
	if s.Dot != running || !strings.Contains(s.Headline, "2 oturum kota bekliyor") || !strings.Contains(s.Detail, sooner.Format("15:04")) || !strings.Contains(s.Detail, "Tahmini") || strings.Contains(s.Detail, a.cwd) {
		t.Fatalf("wait summary %+v", s)
	}
	b.progress("working", "gemini")
	s = a.monitor()
	if !strings.Contains(s.Headline, "1/2 oturum") || strings.Contains(s.Detail, "Tahmini") {
		t.Fatalf("mixed summary %+v", s)
	}
}
