package main

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type publicQuotaFixture struct {
	Accounts []struct {
		Short     *float64 `json:"short_pct"`
		Exhausted bool     `json:"exhausted"`
	} `json:"accounts"`
	Summary *struct {
		Bound, Verified, Positive, Exhausted, Unknown int
		Short                                         *float64 `json:"short_pct"`
		Weekly                                        *float64 `json:"weekly_pct"`
	} `json:"summary"`
	Group string `json:"group"`
}

func decodePublicQuota(t *testing.T, a *App, replies [slots]Account) publicQuotaFixture {
	t.Helper()
	raw, err := json.Marshal(a.quotaReport("gemini", func(n int, _ string) Account { return replies[n-1] }))
	mustApply(t, err)
	if strings.Contains(string(raw), "private") || strings.Contains(string(raw), "@") {
		t.Fatal("quota report exposed an address or provider response")
	}
	for _, id := range a.cfg.IDs {
		if id != "" && strings.Contains(string(raw), id) {
			t.Fatal("leaked account fingerprint")
		}
	}
	var result publicQuotaFixture
	mustApply(t, json.Unmarshal(raw, &result))
	if result.Summary == nil || len(result.Accounts) != slots {
		t.Fatal("missing unified summary or profiles")
	}
	return result
}

func TestQuotaSummaryDistinguishesPositiveTracesFromExhaustion(t *testing.T) {
	a := boundTestApp(t)
	var replies [slots]Account
	for i, v := range []float64{0.001, 0, 0.005} {
		week := []float64{0.4, 0.2, 0.9}[i]
		replies[i] = Account{slot: i + 1, name: "private@example.invalid", q: Quota{Short: &Bucket{Fraction: &v}, Weekly: &Bucket{Fraction: &week}}}
	}
	result := decodePublicQuota(t, a, replies)
	s := result.Summary
	if s.Bound != 3 || s.Verified != 3 || s.Positive != 2 || s.Exhausted != 1 || s.Unknown != 0 || s.Weekly == nil || *s.Weekly != 50 || s.Short == nil || math.Abs(*s.Short-0.2) > 1e-9 {
		t.Fatal("wrong aggregate for three windows", s)
	}
	for i, v := range []float64{0.1, 0, 0.5} {
		raw := result.Accounts[i]
		if raw.Short == nil || *raw.Short != v || raw.Exhausted != (v == 0) {
			t.Fatal("a positive amount was rounded to zero", i, raw)
		}
	}
	replies[1].q.Weekly.Disabled = true
	s = decodePublicQuota(t, a, replies).Summary
	if s.Weekly != nil || s.Short == nil || s.Exhausted != 1 {
		t.Fatal("missing weekly should not suppress the short window", s)
	}
	replies[1].err = errors.New("private login failure")
	s = decodePublicQuota(t, a, replies).Summary
	if s.Short != nil || s.Weekly != nil || s.Verified != 2 || s.Unknown != 1 || s.Positive != 2 {
		t.Fatal("incomplete data used for mean", s)
	}
	a.cfg.IDs[1] = ""
	s = decodePublicQuota(t, a, replies).Summary
	if s.Short == nil || s.Weekly == nil || s.Bound != 2 || s.Verified != 2 || s.Unknown != 0 || *s.Weekly != 65 {
		t.Fatal("unbound profile counted", s)
	}
	replies[0].usageErr = errors.New("private usage error")
	s = decodePublicQuota(t, a, replies).Summary
	if s.Short != nil || s.Weekly != nil || s.Verified != 2 || s.Unknown != 1 || s.Positive != 1 {
		t.Fatal("failed quota read counted", s)
	}
}

func TestStatusJSONAcceptsEitherFlagOrderAndRequiresExplicitModel(t *testing.T) {
	root := offlineProfile(t)
	exe := filepath.Join(filepath.Dir(root), "agy", "bin", "agy.exe")
	mustApply(t, os.MkdirAll(filepath.Dir(exe), 0700))
	mustApply(t, os.WriteFile(exe, []byte("fixture only"), 0600))
	for _, args := range [][]string{{"--json", "--model", "opus"}, {"--model", "opus", "--json"}, {"--model", "Claude Opus", "--json"}, {"--json"}} {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			raw := localOutput(t, append([]string{"durum"}, args...)...)
			var result publicQuotaFixture
			mustApply(t, json.Unmarshal(raw, &result))
			want := "3p"
			if len(args) == 1 {
				want = "gemini"
			}
			if result.Group != want || len(result.Accounts) != 3 || result.Summary == nil || result.Summary.Bound != 0 || result.Summary.Short != nil || result.Summary.Weekly != nil {
				t.Fatal("unexpected empty profile response", string(raw))
			}
		})
	}
	for _, args := range [][]string{{"--json", "--json"}, {"--model", "--json"}, {"--model", ""}, {"--model", "a", "--model", "b"}, {"--model", "with\ncontrol"}, {"--wrong"}} {
		if dispatch(append([]string{"durum"}, args...)) == nil {
			t.Errorf("invalid status options accepted %v", args)
		}
	}
}
