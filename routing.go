package main

import "time"

// Route data may be exposed over MCP. Never include account IDs, paths,
// addresses, session keys, provider responses or raw sign-in errors.
type routeSlot struct {
	ReservePct int            `json:"reserve_pct"`
	Forecast   *quotaForecast `json:"forecast,omitempty"`
	Slot       int            `json:"slot"`
	Load       int            `json:"load"`
	State      string         `json:"state"`
	Weight     int            `json:"weight,omitempty"`
	MeasuredAt int64          `json:"measured_at,omitempty"`
	RetryAt    int64          `json:"retry_at,omitempty"`
	Estimated  bool           `json:"estimated,omitempty"`
}

type routePlan struct {
	Priority  bool             `json:"priority"`
	Waiting   []renewalPlace   `json:"waiting"`
	Group     string           `json:"group"`
	Policy    string           `json:"policy"`
	Live      bool             `json:"live"`
	Next      int              `json:"next"`
	Order     []int            `json:"order"`
	Slots     [slots]routeSlot `json:"slots"`
	RetryAt   int64            `json:"retry_at,omitempty"`
	Estimated bool             `json:"estimated,omitempty"`
}

// Build a point-in-time projection. Reservations and previews use this same
// function. Only an actual reservation receives a job key to ignore its own
// previous load. Live evidence can rule slots out but never grant a lease.
func (a *App) route(p *Pool, model string, h *hubState, prefs Preferences, own string, live *[slots]Account) routePlan {
	r := routePlan{Group: group(model), Live: live != nil, Order: []int{}, Policy: "balanced"}
	balance := p.only == 0 && !prefs.NoBalance
	switch {
	case p.only != 0:
		r.Policy = "manual"
	case !balance:
		r.Policy = "circular"
	case prefs.PreferQuota:
		r.Policy = "quota"
	}
	for key, job := range h.Sessions {
		if key != own && job.Slot >= 1 && job.Slot <= slots {
			r.Slots[job.Slot-1].Load++
		}
	}

	var eligible [slots]bool
	now := time.Now()
	var meter *quotaLedger
	var policy quotaPolicy
	if own == "" {
		meter, _ = a.readMeter()
		policy, _ = a.readQuotaPolicy()
		r.Priority = policy.Priority
		r.Waiting = renewalOrder(h, model, now.UnixMilli(), r.Priority)
	}
	canWait := true
	for i := range slots {
		n := i + 1
		item := &r.Slots[i]
		item.Slot = n
		item.ReservePct = policy.Reserves[i]
		key := a.quotaKey(n, model)
		switch {
		case key == "" && (own == "" || a.cfg.IDs != [slots]string{}):
			item.State = "unbound"
			continue
		case p.only != 0 && n != p.only:
			item.State = "manual"
			continue
		case p.used[i] && now.Before(p.reset[i]):
			if p.known[i] {
				p.note(p.reset[i])
			}
			item.State = "tried"
			continue
		}
		item.Weight, item.MeasuredAt = h.Quota[key], h.QuotaAt[key]
		item.State = "probe"
		if until := h.Empty[key]; until > now.UnixMilli() {
			item.State, item.RetryAt, item.Estimated = "cooldown", until, h.Estimated[key]
			p.note(time.UnixMilli(until))
			p.sharedEmpty = true
		} else if live != nil {
			v := live[i]
			hit, reset := v.q.exhausted()
			switch {
			case v.err != nil:
				item.State = "auth"
				canWait = false
			case v.usageErr != nil:
				item.State = "unknown"
			case hit:
				item.State = "empty"
				if reset.After(now) {
					item.RetryAt = reset.UnixMilli()
				} else {
					canWait = false
				}
			case v.q.confirmedPositive():
				item.State = "confirmed"
			default:
				item.State = "unknown"
			}
		}
		if item.RetryAt > 0 && (r.RetryAt == 0 || item.RetryAt < r.RetryAt) {
			r.RetryAt, r.Estimated = item.RetryAt, item.Estimated
		}
		if meter != nil && (item.State == "confirmed" || item.State == "probe") {
			var q *Quota
			if live != nil {
				q = &live[i].q
			}
			item.Forecast = meter.forecast(a.cfg.IDs[i], r.Group, now.UnixMilli(), q)
		}
		eligible[i] = item.State == "probe" || item.State == "confirmed" || item.State == "unknown"
	}

	// A successful handoff advances the circular start. Recompute ties from
	// that new position instead of sorting once from the initial slot.
	start := p.start
	for range slots {
		best, first := 0, 0
		for i := range slots {
			n := 1 + (start-1+i)%slots
			if !eligible[n-1] {
				continue
			}
			if best == 0 {
				first, best = n, n
				continue
			}
			if balance {
				x, y := r.Slots[n-1], r.Slots[best-1]
				if x.Load < y.Load || (x.Load == y.Load && prefs.PreferQuota && x.Weight > y.Weight) {
					best = n
				}
			}
		}
		// A planned team prefers distinct accounts, subject to all normal
		// eligibility, manual selection, cooldown and reserve checks.
		if r.Next == 0 && a.workerIndex > 0 && a.workerIndex <= slots && eligible[a.workerIndex-1] && p.only == 0 {
			best = a.workerIndex
		}
		if best == 0 {
			break
		}
		if r.Next == 0 {
			r.Next = best
			p.balanced = first != best
		}
		r.Order = append(r.Order, best)
		eligible[best-1] = false
		start = 1 + best%slots
	}
	if r.Next != 0 || !canWait {
		r.RetryAt, r.Estimated = 0, false
	}
	return r
}

func (a *App) previewRoute(model string, live *[slots]Account) (routePlan, error) {
	var plan routePlan
	p, prefs := a.accountPool(), a.preferences()
	err := a.hub(func(h *hubState) bool {
		plan = a.route(&p, model, h, prefs, "", live)
		return false
	})
	return plan, err
}
