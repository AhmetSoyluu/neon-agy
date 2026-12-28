package main

import (
	"cmp"
	"slices"
	"time"
)

// These are metadata-probe slots, not provider jobs. Never wait inside a
// hub transaction. A crashed process loses its mutex, and a stuck probe
// eventually loses priority without blocking the whole model group.
const (
	renewalSpacing = 400 * time.Millisecond
	renewalLease   = 15 * time.Second
)

type renewalGate struct {
	Owner string
	Until int64
}
type renewalPlace struct {
	Kind     string `json:"kind"`
	Position int    `json:"position"`
	ReadyAt  int64  `json:"ready_at"`
}

func waitingJobs(h *hubState, model string, now int64, priority bool) []LiveSession {
	var jobs []LiveSession
	for _, j := range h.Sessions {
		if (j.Phase == "waiting" || j.Phase == "rechecking") && j.WaitUntil != 0 && group(j.Model) == group(model) {
			jobs = append(jobs, j)
		}
	}
	slices.SortFunc(jobs, func(x, y LiveSession) int {
		// Once a cohort is due, an interactive terminal takes precedence even
		// when Windows woke its background peers slightly sooner.
		if priority && (x.WaitUntil == y.WaitUntil || x.WaitUntil <= now && y.WaitUntil <= now) && (x.Kind == "terminal") != (y.Kind == "terminal") {
			if x.Kind == "terminal" {
				return -1
			}
			return 1
		}
		if x.WaitUntil != y.WaitUntil {
			return cmp.Compare(x.WaitUntil, y.WaitUntil)
		}
		if x.Started != y.Started {
			return cmp.Compare(x.Started, y.Started)
		}
		return cmp.Compare(x.Key, y.Key)
	})
	return jobs
}

func renewalOrder(h *hubState, model string, now int64, priority bool) []renewalPlace {
	rows := []renewalPlace{}
	for i, j := range waitingJobs(h, model, now, priority) {
		kind := "background"
		if j.Kind == "terminal" {
			kind = "terminal"
		}
		rows = append(rows, renewalPlace{Kind: kind, Position: i + 1, ReadyAt: j.WaitUntil})
	}
	return rows
}

func (a *App) awaitQuotaTurn(model string, interrupt <-chan struct{}) (func(), error) {
	noop := func() {}
	if a.job.Key == "" {
		return noop, nil
	}
	g, key := group(model), a.job.Key
	for {
		var delay time.Duration
		var claimed bool
		err := a.hub(func(h *hubState) bool {
			now := time.Now().UnixMilli()
			gate := h.Renewal[g]
			owner, alive := h.Sessions[gate.Owner]
			if gate.Until > now && (gate.Owner == "" || alive && owner.Phase == "checking") {
				delay = min(150*time.Millisecond, time.Duration(gate.Until-now)*time.Millisecond)
				return false
			}
			for _, job := range waitingJobs(h, model, now, true) {
				if job.WaitUntil > now {
					break
				}
				if job.Key == a.job.Key {
					break
				}
				if now-job.WaitUntil > renewalLease.Milliseconds() {
					continue
				}
				if a.job.Kind == "terminal" && job.Kind != "terminal" {
					break
				}
				delay = 100 * time.Millisecond
				return false
			}
			// Ordinary starts away from a quota renewal remain parallel.
			if a.job.Phase != "waiting" && a.job.Phase != "rechecking" && gate.Until+renewalSpacing.Milliseconds() < now {
				return false
			}
			if h.Renewal == nil {
				h.Renewal = map[string]renewalGate{}
			}
			h.Renewal[g] = renewalGate{Owner: a.job.Key, Until: now + renewalLease.Milliseconds()}
			a.job.Phase, a.job.WaitUntil, a.job.WaitEstimated = "checking", 0, false
			h.Sessions[a.job.Key] = a.job
			claimed = true
			return true
		})
		if err != nil {
			return nil, err
		}
		if claimed {
			return func() {
				_ = a.hub(func(h *hubState) bool {
					if h.Renewal[g].Owner != key {
						return false
					}
					h.Renewal[g] = renewalGate{Until: time.Now().Add(renewalSpacing).UnixMilli()}
					return true
				})
			}, nil
		}
		if delay <= 0 {
			return noop, nil
		}
		if err := pause(lifetime, interrupt, delay); err != nil {
			return nil, err
		}
	}
}
