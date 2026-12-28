package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestQuotaPreferenceIgnoresLegacyAndExpiredWeights(t *testing.T) {
	for _, test := range []struct {
		name  string
		stamp int64
	}{
		{"legacy", 0}, {"expired", time.Now().Add(-16 * time.Minute).UnixMilli()},
		{"future", time.Now().Add(2 * time.Hour).UnixMilli()},
	} {
		t.Run(test.name, func(t *testing.T) {
			a := boundTestApp(t)
			mustApply(t, a.savePrefs(Preferences{Refresh: 60, PreferQuota: true}))
			k := a.quotaKey(3, "gemini")
			hub := map[string]any{"Quota": map[string]int{k: 99}}
			if test.stamp > 0 {
				hub["QuotaAt"] = map[string]int64{k: test.stamp}
			}
			raw, e := json.Marshal(hub)
			mustApply(t, e)
			mustApply(t, atomicWrite(filepath.Join(a.root, "hub.json"), raw))
			stop, e := a.startJob("terminal", "gemini")
			mustApply(t, e)
			defer stop()
			p := a.accountPool()
			n, e := a.reserve(&p, "gemini")
			if e != nil || n != 1 {
				t.Fatalf("old measurement changed first choice: slot %d, %v", n, e)
			}
		})
	}
}

func TestQuotaStopInvalidatesPriorWeight(t *testing.T) {
	a := boundTestApp(t)
	mustApply(t, a.savePrefs(Preferences{Refresh: 60, PreferQuota: true}))
	full := 1.0
	a.recordQuota(3, "gemini", Quota{Weekly: &Bucket{Fraction: &full}})
	a.recordQuota(3, "claude", Quota{Weekly: &Bucket{Fraction: &full}})
	a.markEmpty(3, "gemini", time.Now().Add(time.Hour))
	// Simulate the known stop expiring before any new reading.
	mustApply(t, a.hub(func(s *hubState) bool {
		s.Empty[a.quotaKey(3, "gemini")] = time.Now().Add(-time.Minute).UnixMilli()
		return true
	}))
	stop, e := a.startJob("terminal", "gemini")
	mustApply(t, e)
	defer stop()
	p := a.accountPool()
	n, e := a.reserve(&p, "gemini")
	if e != nil || n != 1 {
		t.Fatalf("reused 100%% pre-stop measurement: slot %d, %v", n, e)
	}
	n, e = a.reserve(&p, "opus")
	if e != nil || n != 3 {
		t.Fatalf("cleared unrelated group: slot %d, %v", n, e)
	}
}

func TestQuotaCacheDoesNotRestoreWeightDuringCooldown(t *testing.T) {
	a := boundTestApp(t)
	k := a.quotaKey(3, "gemini")
	a.markEmpty(3, "gemini", time.Now().Add(time.Hour))
	full := 1.0
	a.recordQuota(3, "gemini", Quota{Short: &Bucket{Fraction: &full}})
	mustApply(t, a.hub(func(h *hubState) bool {
		if _, ok := h.Quota[k]; ok || h.Empty[k] == 0 {
			t.Error("late reading superseded the stop")
		}
		return false
	}))
}

func TestQuotaReportShowsProjectedRouteWithoutBinding(t *testing.T) {
	a := boundTestApp(t)
	mustApply(t, a.savePrefs(Preferences{Refresh: 60, NoBalance: true}))
	zero, some := 0.0, 0.65
	const email = "do-not-publish@example.invalid"
	wait := time.Now().Add(2 * time.Hour)
	report := a.quotaReport("opus", func(n int, m string) Account {
		acc := Account{slot: n, name: email, q: Quota{Short: &Bucket{Fraction: &some}}}
		if n == 1 {
			acc.err = errSignedOut
		}
		if n == 2 {
			acc.q.Weekly = &Bucket{Fraction: &zero, Reset: wait.Format(time.RFC3339)}
		}
		return acc
	})
	raw, e := json.Marshal(report)
	mustApply(t, e)
	for _, private := range []string{email, a.root, a.cwd, a.cfg.IDs[0], a.cfg.IDs[1], a.cfg.IDs[2]} {
		if strings.Contains(string(raw), private) {
			t.Fatal("private route details in report")
		}
	}
	var view struct {
		Route struct {
			Next  int
			Order []int
			Group string
			Live  bool
			Slots []struct{ State string }
		}
	}
	mustApply(t, json.Unmarshal(raw, &view))
	route := view.Route
	if route.Group != "3p" || !route.Live || route.Next != 3 || len(route.Order) != 1 || route.Order[0] != 3 || len(route.Slots) != 3 ||
		route.Slots[0].State != "auth" || route.Slots[1].State != "empty" || route.Slots[2].State != "confirmed" {
		t.Fatalf("missing or incorrect preview: %+v", route)
	}
	jobs, empty, e := a.liveView()
	if e != nil || len(jobs) != 0 || empty != [slots][2]int64{} || a.cfg.Active != 1 || a.job.Key != "" {
		t.Fatalf("route made a reservation or mutated cooldowns: %v %v %v", jobs, empty, e)
	}
}

func TestPlannedOrderMatchesThreeConsecutiveReservations(t *testing.T) {
	for _, tc := range []struct {
		name   string
		prefs  Preferences
		manual bool
		want   []int
	}{
		{"round_robin", Preferences{NoBalance: true}, false, []int{2, 3, 1}},
		{"balanced", Preferences{}, false, []int{3, 1, 2}},
		{"quota_first_on_tie", Preferences{PreferQuota: true}, false, []int{1, 3, 2}},
		{"manual", Preferences{PreferQuota: true}, true, []int{2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := boundTestApp(t)
			tc.prefs.Refresh = 60
			mustApply(t, a.savePrefs(tc.prefs))
			a.cfg.Active = 2
			a.cfg.Manual = tc.manual
			peer := *a
			end, e := peer.startJob("terminal", "gemini")
			mustApply(t, e)
			defer end()
			p := Pool{start: 2, only: 2}
			n, e := peer.reserve(&p, "gemini")
			if e != nil || n != 2 {
				t.Fatal("first peer", n, e)
			}
			for i, left := range []float64{0.60, 0.95, 0.31} {
				a.recordQuota(i+1, "gemini", Quota{Short: &Bucket{Fraction: &left}})
			}
			before := peer.job
			plan, e := a.previewRoute("gemini", nil)
			mustApply(t, e)
			if plan.Live || plan.Next != tc.want[0] || !slices.Equal(plan.Order, tc.want) || plan.Slots[1].Load != 1 || plan.Slots[1].Weight != 95 || plan.Slots[1].MeasuredAt == 0 {
				t.Fatalf("preview %+v want %v", plan, tc.want)
			}
			if tc.manual && (plan.Slots[0].State != "manual" || plan.Slots[2].State != "manual" || plan.Slots[0].Weight != 0 || plan.Slots[2].Weight != 0) {
				t.Fatal("disabled accounts have ranking weights")
			}
			jobs, _, e := a.liveView()
			if e != nil || len(jobs) != 1 || jobs[0].Key != before.Key || jobs[0].Slot != 2 || a.job.Key != "" {
				t.Fatal("preview disturbed peer")
			}
			stop, e := a.startJob("terminal", "gemini")
			mustApply(t, e)
			defer stop()
			p = a.accountPool()
			for i, want := range tc.want {
				n, e := a.nextSlot(&p, "gemini", func(n int, m string) Account { return Account{slot: n, usageErr: errUsageUnconfirmed} })
				if e != nil || n != want {
					t.Fatalf("reservation %d yielded slot %d want %d: %v", i, n, want, e)
				}
			}
		})
	}
}
func TestProjectedRouteRespectsGroupAndCooldown(t *testing.T) {
	a := boundTestApp(t)
	a.cfg.IDs[2] = ""
	late := time.Now().Add(3 * time.Hour)
	a.markEmpty(1, "gemini", late)
	a.markEmpty(2, "gemini", time.Time{})
	plan, e := a.previewRoute("gemini", nil)
	mustApply(t, e)
	if plan.Next != 0 || len(plan.Order) != 0 || plan.Slots[2].State != "unbound" || plan.Slots[0].State != "cooldown" || !plan.Slots[1].Estimated || plan.RetryAt != plan.Slots[1].RetryAt || !plan.Estimated {
		t.Fatalf("wrong wait projection: %+v", plan)
	}
	plan, e = a.previewRoute("gpt", nil)
	mustApply(t, e)
	if plan.Next != 1 || !slices.Equal(plan.Order, []int{1, 2}) || plan.Group != "3p" || plan.RetryAt != 0 || plan.Slots[0].State != "probe" {
		t.Fatalf("disjoint model pools: %+v", plan)
	}
	a.cfg.Manual = true
	plan, e = a.previewRoute("gemini", nil)
	mustApply(t, e)
	if plan.Next != 0 || plan.Estimated || plan.RetryAt != late.UnixMilli() || plan.Slots[1].State != "manual" {
		t.Fatalf("manual mode included alternatives %+v", plan)
	}
	a.cfg.IDs = [slots]string{}
	plan, e = a.previewRoute("gemini", nil)
	mustApply(t, e)
	if plan.Next != 0 || len(plan.Order) != 0 || plan.RetryAt != 0 {
		t.Fatal("invented available accounts")
	}
}

func TestRoutingCommandDoesNotProbeWithoutOptIn(t *testing.T) {
	a := boundTestApp(t)
	a.cfg.IDs[1] = ""
	var called [slots]atomic.Int32
	var out bytes.Buffer
	probe := func(n int, model string) Account {
		called[n-1].Add(1)
		if model != "claude" {
			t.Errorf("wrong model %q", model)
		}
		if n == 1 {
			return Account{slot: n, err: errors.New("raw@example.invalid")}
		}
		return Account{slot: n, usageErr: errUsageUnconfirmed}
	}
	for _, args := range [][]string{{"--model"}, {"--json", "--json"}, {"--model", "--canli"}, {"--canli", "--canli"}, {"--model", "auto"}, {"--model", "a\nb"}, {"--unknown"}, {"--canli", "anything"}} {
		if e := a.routeCommand(args, probe, &out); e == nil {
			t.Fatalf("accepted invalid input: %v", args)
		}
	}
	mustApply(t, a.routeCommand([]string{"--json"}, probe, &out))
	var plan routePlan
	mustApply(t, json.Unmarshal(out.Bytes(), &plan))
	if plan.Group != "gemini" || plan.Live || plan.Next != 1 || !slices.Equal(plan.Order, []int{1, 3}) {
		t.Fatalf("%+v", plan)
	}
	for i := range slots {
		if called[i].Load() != 0 {
			t.Fatal("default did network IO")
		}
	}
	out.Reset()
	mustApply(t, a.routeCommand([]string{"--canli", "--model", "claude"}, probe, &out))
	text := out.String()
	if !strings.Contains(text, "Hesap 3") || !strings.Contains(text, "Claude") || strings.Contains(text, "@") || strings.Contains(text, a.cfg.IDs[0]) {
		t.Fatalf("unsafe or incomplete command: %q", text)
	}
	if called[0].Load() != 1 || called[1].Load() != 0 || called[2].Load() != 1 {
		t.Fatal("expected one probe per bound slot")
	}
}
