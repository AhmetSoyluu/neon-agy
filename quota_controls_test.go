package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestQuotaControlsPolicy(t *testing.T) {
	a := boundTestApp(t)
	var out bytes.Buffer
	mustApply(t, a.quotaPolicyCommand([]string{"--json"}, &out))
	if !strings.Contains(out.String(), `"reserves":[0,0,0]`) || !strings.Contains(out.String(), `"priority":false`) {
		t.Fatal(out.String())
	}
	for _, args := range [][]string{{"rezerv", "0", "10"}, {"rezerv", "4", "10"}, {"rezerv", "2", "-1"}, {"rezerv", "2", "101"}, {"oncelik", "1"}, {"oncelik", "ac", "more"}, {"rezerv"}, {"--json", "--json"}} {
		if a.quotaPolicyCommand(args, &out) == nil {
			t.Fatal("accepted", args)
		}
	}
	var wg sync.WaitGroup
	for _, args := range [][]string{{"rezerv", "1", "40"}, {"rezerv", "3", "23"}, {"oncelik", "ac"}} {
		wg.Go(func() {
			var status bytes.Buffer
			if err := a.quotaPolicyCommand(args, &status); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	b := *a
	b.cfg.IDs[0], b.cfg.IDs[1] = b.cfg.IDs[1], b.cfg.IDs[0]
	b.cfg.IDs[2] = fingerprint("different@example.invalid")
	out.Reset()
	mustApply(t, b.quotaPolicyCommand([]string{"--json"}, &out))
	if !strings.Contains(out.String(), `"reserves":[0,40,0]`) || !strings.Contains(out.String(), `"priority":true`) || strings.Contains(out.String(), a.cfg.IDs[0]) {
		t.Fatal(out.String())
	}
	plan, e := a.previewRoute("gemini", nil)
	if e != nil || !plan.Priority || plan.Slots[2].ReservePct != 23 || plan.Slots[0].ReservePct != 40 {
		t.Fatal(e, plan)
	}
	mustApply(t, a.setQuotaPriority(false))
	mustApply(t, a.setQuotaReserve(1, 0))
	a.cfg.IDs[0] = ""
	if a.setQuotaReserve(1, 20) == nil {
		t.Fatal("unbound account")
	}
}

func TestQuotaControlsProtectShortAndWeekly(t *testing.T) {
	for _, kind := range []string{"terminal", "print", "plan", "worker", "review", "media"} {
		t.Run(kind, func(t *testing.T) {
			a := boundTestApp(t)
			for n := 1; n <= 3; n++ {
				mustApply(t, a.setQuotaReserve(n, 20))
			}
			until := time.Now().Add(time.Hour)
			check := func(n int, m string) Account {
				acc := handoffReadout(n, .2001, until)
				if n == 1 {
					acc.q.Weekly = &Bucket{Fraction: new(.2), Reset: until.Format(time.RFC3339Nano)}
				}
				if n == 2 {
					acc.usageErr = errors.New("unknown")
				}
				return acc
			}
			var seen []int
			if kind == "media" {
				_, err := a.mediaPool("gemini", check, func(n int) (mediaReply, Outcome) {
					seen = append(seen, n)
					return mediaReply{Read: true, Response: "fixture"}, Outcome{Finished: true}
				})
				mustApply(t, err)
			} else {
				o := Options{Model: "gemini", Prompt: "test", Print: kind != "terminal"}
				if kind != "terminal" && kind != "print" {
					o.role = kind
				}
				mustApply(t, a.execute(o, func(n int, o Options) Outcome { seen = append(seen, n); return Outcome{Finished: true} }, check))
			}
			want := 3
			if kind == "terminal" {
				want = 1
			}
			if !slices.Equal(seen, []int{want}) {
				t.Fatal("unprotected provider dispatch", seen)
			}
			_, empty, err := a.liveView()
			if err != nil || empty != [slots][2]int64{} {
				t.Fatal("reserve changed foreground cooldown", err, empty)
			}
		})
	}
}

func TestQuotaControlsUnknownReserveAndCancellation(t *testing.T) {
	a := boundTestApp(t)
	a.cfg.Manual = true
	mustApply(t, a.setQuotaReserve(1, 20))
	never := func(int, Options) Outcome { t.Error("protected slot was used"); return Outcome{} }
	for _, read := range []Account{{}, {usageErr: errors.New("offline")}, {q: Quota{Short: &Bucket{Fraction: new(.7)}, Weekly: &Bucket{}}}, handoffReadout(1, .15, time.Time{})} {
		err := a.execute(Options{Print: true, role: "review", waitQuota: true}, never, func(int, string) Account { return read })
		if err == nil || !strings.Contains(err.Error(), "rezerv") {
			t.Fatal("no reserve error", err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 450*time.Millisecond)
	defer cancel()
	calls := 0
	err := a.execute(Options{Print: true, waitQuota: true, role: "review", interrupt: ctx.Done()}, never, func(n int, m string) Account { calls++; return handoffReadout(n, .15, time.Now().Add(time.Hour)) })
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatal("reserve wait not interruptible", err, calls)
	}
	mustApply(t, a.setQuotaReserve(1, 100))
	if err = a.execute(Options{Print: true, waitQuota: true, role: "plan"}, never, func(n int, m string) Account {
		t.Error("100% reserved account was probed")
		return handoffReadout(n, 1, time.Now().Add(time.Hour))
	}); err == nil || !strings.Contains(err.Error(), "rezerv") {
		t.Fatal(err)
	}
}

func TestQuotaControlsCorruptPolicy(t *testing.T) {
	a := boundTestApp(t)
	mustApply(t, os.WriteFile(a.quotaRulesPath(), []byte("broken"), 0600))
	issued := 0
	run := func(int, Options) Outcome {
		issued++
		return Outcome{Finished: true}
	}
	check := func(n int, m string) Account { return handoffReadout(n, .7, time.Now().Add(time.Hour)) }
	if err := a.execute(Options{Print: true, role: "worker"}, run, check); err == nil || issued != 0 {
		t.Fatal("background call with unknown policy", err, issued)
	}
	mustApply(t, a.execute(Options{}, run, check))
	if issued != 1 {
		t.Fatal("foreground inaccessible")
	}
}

func TestQuotaControlsGateCancellationAndRecovery(t *testing.T) {
	a := boundTestApp(t)
	b := *a
	stopA, e := a.startJob("terminal", "gemini")
	mustApply(t, e)
	defer stopA()
	stopB, e := b.startJob("worker", "gemini")
	mustApply(t, e)
	defer stopB()
	deadline := time.Now().Add(-time.Second).UnixMilli()
	a.setProgress("waiting", "gemini", deadline, false)
	b.setProgress("waiting", "gemini", deadline, false)
	release, e := a.awaitQuotaTurn("gemini", nil)
	mustApply(t, e)
	defer release()
	cancel := make(chan struct{})
	close(cancel)
	if _, err := b.awaitQuotaTurn("gemini", cancel); !errors.Is(err, context.Canceled) {
		t.Fatal("queued background job could not stop", err)
	}
	stopA()
	mustApply(t, b.hub(func(h *hubState) bool {
		if len(h.Renewal) != 0 {
			t.Error("dead owner leaked", h.Renewal)
		}
		return false
	}))
	release()
	next, e := b.awaitQuotaTurn("gemini", nil)
	mustApply(t, e)
	next()
}

func TestQuotaControlsExhaustionInvalidatesCachedForecast(t *testing.T) {
	now := time.Now()
	m := &quotaLedger{Rows: readings{}, Days: map[string]map[string]*usageDeltas{}}
	for i := range 3 {
		q := Quota{Short: &Bucket{Fraction: new(.8 - .1*float64(i))}, Weekly: &Bucket{Fraction: new(.75)}}
		m.observe("id", "gemini", q, now.Add(time.Duration(i-2)*3*time.Minute).UnixMilli())
	}
	if m.forecast("id", "gemini", now.UnixMilli(), nil) == nil {
		t.Fatal("missing valid projection")
	}
	q := Quota{Short: &Bucket{Fraction: new(.6)}, Weekly: &Bucket{Fraction: new(0.)}}
	m.observe("id", "gemini", q, now.Add(time.Minute).UnixMilli())
	if m.forecast("id", "gemini", now.Add(time.Minute).UnixMilli(), nil) != nil {
		t.Fatal("forecast suggests usage after a weekly stop")
	}
}

func TestQuotaControlsRapidSamplingAndStaleness(t *testing.T) {
	now := time.Date(2026, 8, 25, 12, 0, 0, 0, time.Local)
	m := &quotaLedger{Rows: readings{}, Days: map[string]map[string]*usageDeltas{}}
	q := Quota{Short: &Bucket{Reset: now.Add(2 * time.Hour).Format(time.RFC3339)}}
	for i := range 73 {
		q.Short.Fraction = new(.80 - float64(i)*.002)
		m.observe("id", "gemini", q, now.Add(time.Duration(i)*5*time.Second).UnixMilli())
	}
	last := now.Add(6 * time.Minute)
	f := m.forecast("id", "gemini", last.UnixMilli(), &q)
	if f == nil || f.Minutes != 28 || f.Samples > 16 {
		t.Fatal("frequent updates distorted measurement", f, len(m.Rows["id/gemini-5h"]))
	}
	if m.forecast("id", "gemini", last.Add(quotaFreshness).UnixMilli(), nil) != nil {
		t.Fatal("cached reading expired")
	}
	for i := range 16 {
		m.observe("id", "gemini", q, last.Add(time.Duration(i+1)*time.Minute).UnixMilli())
	}
	if m.forecast("id", "gemini", last.Add(16*time.Minute).UnixMilli(), &q) != nil {
		t.Fatal("inactive series")
	}
	q.Short.Reset = now.Add(23 * time.Minute).Format(time.RFC3339)
	for i := range 3 {
		q.Short.Fraction = new(.60 - float64(i)*.04)
		m.observe("id", "gemini", q, last.Add(time.Duration(17+i*3)*time.Minute).UnixMilli())
	}
	if m.forecast("id", "gemini", last.Add(23*time.Minute).UnixMilli(), nil) != nil {
		t.Fatal("prediction crosses reset")
	}
}

func TestQuotaControlsDailyRetention(t *testing.T) {
	m := &quotaLedger{Rows: readings{}, Days: map[string]map[string]*usageDeltas{}}
	now := time.Date(2026, 8, 25, 0, 0, 0, 0, time.Local)
	observe := func(i int, remaining float64) {
		m.observe("id", "3p", Quota{Weekly: &Bucket{Fraction: &remaining}}, now.Add(time.Duration(i)*time.Minute).UnixMilli())
	}
	observe(-1, 1)
	observe(0, .75)
	if len(m.Days) != 0 {
		t.Fatal("cross-midnight charges were invented")
	}
	observe(1, .25)
	observe(2, 1)
	observe(3, .25)
	m.addDelta("stale", "gemini", now.UnixMilli(), .1)
	m.addDelta("id", "gemini", now.AddDate(0, 0, -89).UnixMilli(), 0)
	m.addDelta("id", "gemini", now.AddDate(0, 0, -90).UnixMilli(), .4)
	m.prune([slots]string{"id"}, now.Add(4*time.Minute).UnixMilli())
	day := m.Days["2026-08-25"]
	if len(m.Days) != 2 || len(day) != 1 || day["id"] == nil || day["id"].Gemini != nil || day["id"].Other == nil || *day["id"].Other != 125 {
		t.Fatal("retention or rollover", m.Days)
	}
}

func TestQuotaControlsReserveAfterProbeAndMixedReset(t *testing.T) {
	a := boundTestApp(t)
	// The wait starts with the first probe. A slow computer can need more than
	// that to get there.
	var until time.Time
	a.markEmpty(2, "gemini", time.Now().Add(time.Hour))
	a.markEmpty(3, "gemini", time.Now().Add(time.Hour))
	probes, dispatches := 0, 0
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err := a.execute(Options{Model: "gemini", role: "worker", Print: true, waitQuota: true, interrupt: ctx.Done()},
		func(n int, o Options) Outcome {
			if n != 1 || time.Now().Before(until) {
				t.Fatal("early", n)
			}
			dispatches++
			return Outcome{Finished: true}
		}, func(n int, m string) Account {
			probes++
			if probes == 1 {
				mustApply(t, a.setQuotaReserve(1, 20))
				until = time.Now().Add(500 * time.Millisecond)
				return handoffReadout(n, .199, until)
			}
			return handoffReadout(n, .9, time.Now().Add(4*time.Hour))
		})
	if err != nil || probes != 2 || dispatches != 1 {
		t.Fatal(err, probes, dispatches)
	}
}

func TestQuotaControlsPriorityAcrossSessions(t *testing.T) {
	a := boundTestApp(t)
	a.cfg.Manual = true
	mustApply(t, a.setQuotaPriority(true))
	until := time.Now().Add(1050 * time.Millisecond)
	a.markEmpty(1, "gemini", until)
	var wg sync.WaitGroup
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	type observation struct {
		kind string
		at   time.Time
	}
	events := make(chan observation, 6)
	for _, role := range []string{"worker", "review", ""} {
		b := *a
		wg.Go(func() {
			err := b.execute(Options{role: role, Print: role != "", waitQuota: true, Model: "gemini", interrupt: ctx.Done()}, func(int, Options) Outcome {
				events <- observation{role, time.Now()}
				return Outcome{Finished: true}
			}, func(n int, m string) Account {
				if time.Now().Before(until) {
					t.Error("early status probe")
				}
				if role == "" {
					time.Sleep(550 * time.Millisecond)
				}
				return handoffReadout(n, .85, time.Now().Add(time.Hour))
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	deadline := time.Now().Add(850 * time.Millisecond)
	for {
		r, e := a.previewRoute("gemini", nil)
		mustApply(t, e)
		if len(r.Waiting) == 3 {
			if r.Waiting[0].Kind != "terminal" || r.Waiting[0].Position != 1 || r.Waiting[2].Kind != "background" {
				t.Errorf("queue %+v", r.Waiting)
			}
			other, e := a.previewRoute("gpt", nil)
			mustApply(t, e)
			if len(other.Waiting) != 0 {
				t.Error("wrong model")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Error("wait queue not exposed")
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	wg.Wait()
	if len(events) != 3 {
		t.Fatal(len(events))
	}
	prev := <-events
	if prev.kind != "" {
		t.Fatal("first dispatch was", prev.kind)
	}
	for range 2 {
		next := <-events
		if next.at.Sub(prev.at) < 200*time.Millisecond {
			t.Fatal("burst", prev, next)
		}
		prev = next
	}
}

func TestQuotaControlsHistoryForecast(t *testing.T) {
	a := boundTestApp(t)
	var cards [slots]PanelAccount
	now := time.Now()
	var short, week float64
	q := Quota{Short: &Bucket{ID: "gemini-5h", Fraction: &short, Reset: now.Add(4 * time.Hour).Format(time.RFC3339)}, Weekly: &Bucket{ID: "gemini-weekly", Fraction: &week, Reset: now.Add(time.Hour).Format(time.RFC3339)}}
	cards[1] = PanelAccount{Ready: true, Slot: 2, Gemini: q}
	for i := range 3 {
		short, week = .9-.05*float64(i), .4-.1*float64(i)
		a.meter(cards, now.Add(time.Duration(i-2)*3*time.Minute).UnixMilli())
	}
	p, e := a.previewRoute("gemini", nil)
	mustApply(t, e)
	f := p.Slots[1].Forecast
	if f == nil || f.Window != "weekly" || f.Samples != 3 || f.Minutes != 6 || f.MeasuredAt != now.UnixMilli() {
		t.Fatal("forecast", f)
	}
	raw, e := json.Marshal(p)
	mustApply(t, e)
	if bytes.Contains(raw, []byte(a.cfg.IDs[1])) {
		t.Fatal("identity leaked")
	}
	var out bytes.Buffer
	mustApply(t, p.printRoute(&out))
	if !strings.Contains(out.String(), "6 dk") {
		t.Fatal(out.String())
	}
	days := a.quotaHistory()
	if now.Hour() != 0 || now.Minute() >= 6 {
		if len(days) != 1 || days[0].Slot != 2 || days[0].Gemini == nil || *days[0].Gemini != 10 || days[0].Other != nil {
			t.Fatalf("bad history %+v", days)
		}
	}
	a.markEmpty(2, "gemini", now.Add(time.Hour))
	p, e = a.previewRoute("gemini", nil)
	mustApply(t, e)
	if p.Slots[1].Forecast != nil {
		t.Fatal("stale cooldown forecast")
	}
	a.cfg.IDs[1] = fingerprint("replaced@example.invalid")
	if len(a.quotaHistory()) != 0 {
		t.Fatal("history disclosed after account switch")
	}
	entries, e := os.ReadDir(a.root)
	mustApply(t, e)
	for _, file := range entries {
		if strings.HasPrefix(file.Name(), "meter") {
			b, e := os.ReadFile(filepath.Join(a.root, file.Name()))
			mustApply(t, e)
			if bytes.Contains(b, []byte("gemini")) {
				t.Fatal("unencrypted data")
			}
		}
	}
}
