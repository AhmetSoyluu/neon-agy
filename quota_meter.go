package main

import (
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type quotaForecast struct {
	Minutes    int    `json:"minutes"`
	Window     string `json:"window"`
	Samples    int    `json:"samples"`
	MeasuredAt int64  `json:"measured_at"`
}

// Nil means we have no comparable pair of observations. Zero means the
// observed allowance did not fall. Units are percentage points, not tokens.
type UsageDay struct {
	Date          string
	Slot          int
	Gemini, Other *float64
}

type usageDeltas struct{ Gemini, Other *float64 }
type quotaLedger struct {
	Rows readings
	Days map[string]map[string]*usageDeltas
}

func (a *App) ledgerPath() string { return filepath.Join(a.root, "meter-v6.bin") }

func (a *App) readMeter() (*quotaLedger, error) {
	m := quotaLedger{}
	if err := loadPrivate(a.ledgerPath(), &m); err != nil {
		return nil, err
	}
	if m.Rows == nil {
		// Read v5 data only on migration. Never overwrite an older installation's
		// meter file or interpret its samples as a history of billed credits.
		if err := loadPrivate(filepath.Join(a.root, "meter.bin"), &m.Rows); err != nil {
			return nil, err
		}
		if m.Rows == nil {
			m.Rows = readings{}
		}
	}
	if m.Days == nil {
		m.Days = map[string]map[string]*usageDeltas{}
	}
	return &m, nil
}

func meterDate(at int64) string { return time.UnixMilli(at).Local().Format(time.DateOnly) }

func (m *quotaLedger) addDelta(id, model string, at int64, delta float64) {
	day := meterDate(at)
	if m.Days[day] == nil {
		m.Days[day] = map[string]*usageDeltas{}
	}
	x := m.Days[day][id]
	if x == nil {
		x = &usageDeltas{}
		m.Days[day][id] = x
	}
	field := &x.Gemini
	if model == "3p" {
		field = &x.Other
	}
	if *field == nil {
		*field = new(float64)
	}
	**field += delta * 100
}

func validMeasurement(b *Bucket) bool {
	return b != nil && !b.Disabled && b.Fraction != nil && *b.Fraction >= 0 && *b.Fraction <= 1
}

// A reset, replenishment, backward clock change or a gap over one hour
// starts a new series. Polling repeatedly cannot manufacture extra points.
func (m *quotaLedger) observe(id, model string, q Quota, at int64) bool {
	changed := false
	prefix := id + "/" + model + "-"
	for i, b := range []*Bucket{q.Short, q.Weekly} {
		key := prefix + [2]string{"5h", "weekly"}[i]
		if b != nil && b.Disabled && len(m.Rows[key]) != 0 {
			delete(m.Rows, key)
			changed = true
		}
		if !validMeasurement(b) {
			continue
		}
		rows := m.Rows[key]
		cur := sample{at, *b.Fraction, b.Reset}
		if len(rows) > 0 {
			prev := rows[len(rows)-1]
			switch {
			case prev.Reset != cur.Reset || prev.Fraction < cur.Fraction || at < prev.At || at-prev.At > time.Hour.Milliseconds():
				rows = nil
			case at-prev.At < 30000 && prev.Fraction == cur.Fraction:
				continue
			default:
				// Prefer the short window. Never add short and weekly consumption
				// for the same call, or assign a cross-midnight gap to either day.
				if (i == 0 || len(m.Rows[prefix+"5h"]) == 0) && meterDate(prev.At) == meterDate(at) {
					m.addDelta(id, model, at, prev.Fraction-cur.Fraction)
				}
				// Preserve the first reference and use fixed 30-second intervals.
				// A sliding interval could replace the same point forever.
				if at == prev.At || len(rows) > 1 && at/30000 == prev.At/30000 {
					rows = rows[:len(rows)-1]
				}
			}
		}
		rows = append(rows, cur)
		m.Rows[key] = rows[max(0, len(rows)-120):]
		changed = true
	}
	return changed
}

func (m *quotaLedger) prune(ids [slots]string, now int64) {
	for key, rows := range m.Rows {
		id, _, ok := strings.Cut(key, "/")
		if !ok || id == "" || !slices.Contains(ids[:], id) || len(rows) == 0 || now-rows[len(rows)-1].At > time.Hour.Milliseconds() {
			delete(m.Rows, key)
		}
	}
	earliest := time.UnixMilli(now).Local().AddDate(0, 0, -89).Format(time.DateOnly)
	for day, entries := range m.Days {
		if day < earliest || day > meterDate(now) {
			delete(m.Days, day)
			continue
		}
		for id := range entries {
			if id == "" || !slices.Contains(ids[:], id) {
				delete(entries, id)
			}
		}
	}
}

func (a *App) quotaHistory() []UsageDay {
	rows := []UsageDay{}
	m, err := a.readMeter()
	if err != nil {
		return rows
	}
	m.prune(a.cfg.IDs, time.Now().UnixMilli())
	var days []string
	for day := range m.Days {
		days = append(days, day)
	}
	slices.Sort(days)
	for _, day := range days {
		for i, id := range a.cfg.IDs {
			if item := m.Days[day][id]; id != "" && item != nil {
				rounded := func(p *float64) *float64 {
					if p == nil {
						return nil
					}
					return new(math.Round(*p*1000) / 1000)
				}
				rows = append(rows, UsageDay{day, i + 1, rounded(item.Gemini), rounded(item.Other)})
			}
		}
	}
	return rows
}

func (m *quotaLedger) forecast(id, model string, now int64, live *Quota) *quotaForecast {
	var best *quotaForecast
	if id == "" || live != nil && !live.confirmedPositive() {
		return nil
	}
	for i, w := range []string{"5h", "weekly"} {
		rows := m.Rows[id+"/"+model+"-"+w]
		if len(rows) == 0 {
			continue
		}
		last := rows[len(rows)-1]
		if last.At > now || now-last.At >= quotaFreshness.Milliseconds() {
			continue
		}
		if live == nil && last.Fraction <= 0 {
			return nil
		}
		if len(rows) < 3 {
			continue
		}
		if live != nil {
			b := []*Bucket{live.Short, live.Weekly}[i]
			if !validMeasurement(b) || *b.Fraction != last.Fraction || b.Reset != last.Reset {
				continue
			}
		}
		mins := estimateMins(rows)
		if mins <= 0 {
			continue
		}
		// Do not pretend a stale velocity is still meaningful after an
		// extended pause, or carry an estimate past its reset boundary.
		change := len(rows) - 1
		for change > 0 && rows[change-1].Fraction == last.Fraction {
			change--
		}
		if now-rows[change].At >= quotaFreshness.Milliseconds() {
			continue
		}
		if reset, e := time.Parse(time.RFC3339, last.Reset); e == nil && reset.UnixMilli() <= now+int64(mins)*60000 {
			continue
		}
		if best == nil || mins < best.Minutes {
			best = &quotaForecast{mins, w, len(rows), last.At}
		}
	}
	return best
}

func (a *App) meterWithTrends(cards [slots]PanelAccount, now int64) ([slots]estimate, [slots]TrendSet) {
	var out [slots]estimate
	var trends [slots]TrendSet
	release, e := a.guard(meterGuard)
	if e != nil {
		return out, trends
	}
	defer release()
	m, e := a.readMeter()
	if e != nil {
		return out, trends
	}
	m.prune(a.cfg.IDs, now)
	changed := false
	for i, c := range cards {
		id := a.cfg.IDs[i]
		if id == "" || !c.Ready {
			continue
		}
		for j, q := range []Quota{c.Gemini, c.Other} {
			model := [2]string{"gemini", "3p"}[j]
			if m.observe(id, model, q, now) {
				changed = true
			}
			points := m.Rows[id+"/"+model+"-5h"]
			if len(points) < 2 || !validMeasurement(q.Short) {
				points = m.Rows[id+"/"+model+"-weekly"]
			}
			trend, eta := &trends[i].Gemini, &out[i].Gemini
			if j == 1 {
				trend, eta = &trends[i].Other, &out[i].Other
			}
			if validMeasurement(q.Short) || validMeasurement(q.Weekly) {
				*trend = buildTrend(points)
			}
			if f := m.forecast(id, model, now, &q); f != nil {
				*eta = f.Minutes
			}
		}
	}
	if changed {
		_ = savePrivate(a.ledgerPath(), m)
	}
	return out, trends
}

func (a *App) observeReadings(model string, list [slots]Account) {
	var cards [slots]PanelAccount
	anyValid := false
	for i, x := range list {
		if x.err != nil || x.usageErr != nil || a.cfg.IDs[i] == "" || !validMeasurement(x.q.Short) && !validMeasurement(x.q.Weekly) {
			continue
		}
		cards[i].Ready = true
		if group(model) == "3p" {
			cards[i].Other = x.q
		} else {
			cards[i].Gemini = x.q
		}
		anyValid = true
	}
	if anyValid {
		a.meterWithTrends(cards, time.Now().UnixMilli())
	}
}

func (a *App) observeQuota(slot int, model string, q Quota) {
	var list [slots]Account
	list[slot-1] = Account{q: q}
	a.observeReadings(model, list)
}
