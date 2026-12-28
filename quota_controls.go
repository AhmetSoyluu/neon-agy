package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"time"
)

// Profile identities stay in the protected store. A reassigned slot never
// inherits a prior member's rule, and only currently bound profiles appear
// in the wire representation.
type quotaRules struct {
	Reserves map[string]int
	Priority bool
}

type quotaPolicy struct {
	Reserves [slots]int `json:"reserves"`
	Priority bool       `json:"priority"`
}

func (a *App) quotaRulesPath() string { return filepath.Join(a.root, "quota-rules.bin") }

func (a *App) readQuotaPolicy() (quotaPolicy, error) {
	var rules quotaRules
	var p quotaPolicy
	if err := loadPrivate(a.quotaRulesPath(), &rules); err != nil {
		return p, fmt.Errorf("kota ayarları okunamadı: %w", err)
	}
	p.Priority = rules.Priority
	for i, id := range a.cfg.IDs {
		if id == "" {
			continue
		}
		v := rules.Reserves[id]
		if v < 0 || v > 100 {
			return quotaPolicy{}, errors.New("geçersiz kota rezervi")
		}
		p.Reserves[i] = v
	}
	return p, nil
}

func (a *App) updateQuotaPolicy(edit func(*quotaPolicy)) error {
	release, err := a.guard(hubGuard)
	if err != nil {
		return err
	}
	defer release()
	p, err := a.readQuotaPolicy()
	if err != nil {
		return err
	}
	edit(&p)
	rules := quotaRules{Priority: p.Priority, Reserves: map[string]int{}}
	for i, id := range a.cfg.IDs {
		if id != "" && p.Reserves[i] > 0 {
			rules.Reserves[id] = p.Reserves[i]
		}
	}
	return savePrivate(a.quotaRulesPath(), rules)
}

func (a *App) setQuotaReserve(slot, pct int) error {
	if slot < 1 || slot > slots || a.cfg.IDs[slot-1] == "" {
		return errors.New("rezerv için bağlı bir hesap seçin")
	}
	if pct < 0 || pct > 100 {
		return errors.New("kota rezervi 0–100 arasında tam sayı olmalı")
	}
	return a.updateQuotaPolicy(func(p *quotaPolicy) { p.Reserves[slot-1] = pct })
}
func (a *App) setQuotaPriority(enabled bool) error {
	return a.updateQuotaPolicy(func(p *quotaPolicy) { p.Priority = enabled })
}

func (a *App) quotaPolicyCommand(args []string, out io.Writer) error {
	usage := errors.New("neon kota [--json] | neon kota rezerv HESAP YÜZDE | neon kota oncelik ac|kapat")
	switch {
	case len(args) == 0, len(args) == 1 && args[0] == "--json":
	case len(args) == 3 && args[0] == "rezerv":
		slot, e := strconv.Atoi(args[1])
		pct, err := strconv.Atoi(args[2])
		if e != nil || err != nil {
			return usage
		}
		if err = a.setQuotaReserve(slot, pct); err != nil {
			return err
		}
	case len(args) == 2 && args[0] == "oncelik" && (args[1] == "ac" || args[1] == "kapat"):
		if err := a.setQuotaPriority(args[1] == "ac"); err != nil {
			return err
		}
	default:
		return usage
	}
	p, err := a.readQuotaPolicy()
	if err != nil {
		return err
	}
	if len(args) == 1 {
		return json.NewEncoder(out).Encode(p)
	}
	for i, pct := range p.Reserves {
		if a.cfg.IDs[i] != "" {
			fmt.Fprintf(out, "  Hesap %d • Terminal rezervi %%%d\n", i+1, pct)
		}
	}
	mode := "kapalı"
	if p.Priority {
		mode = "açık"
	}
	fmt.Fprintf(out, "  Kota yenilenirken terminal önceliği %s.\n", mode)
	fmt.Fprintln(out, "  Rezerv, arka plan işlerini başlatmadan önce kontrol edilir. Başlamış işleri durdurmaz.")
	return nil
}

// Only an interactive session can spend quota protected by a reserve.
// Compare the unrounded measurement for every enabled window. Missing
// evidence must not accidentally consume a protected allowance.
func blockedByReserve(pct int, info Account) (bool, time.Time) {
	if pct == 0 {
		return false, time.Time{}
	}
	if pct == 100 || info.err != nil || info.usageErr != nil || !info.q.confirmedPositive() {
		return true, time.Time{}
	}
	var latest time.Time
	for _, b := range []*Bucket{info.q.Short, info.q.Weekly} {
		if b == nil || b.Disabled || *b.Fraction > float64(pct)/100 {
			continue
		}
		t, e := time.Parse(time.RFC3339, b.Reset)
		if e != nil || !t.After(time.Now()) {
			return true, time.Time{}
		}
		if t.After(latest) {
			latest = t
		}
	}
	return !latest.IsZero(), latest
}
