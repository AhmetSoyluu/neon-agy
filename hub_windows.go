package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

const (
	quotaFreshness = 15 * time.Minute
	hubGuard       = hookUserBase + slots + 1
	archiveGuard   = hubGuard + 1
)

type LiveSession struct {
	Specialty, File                  string
	MemoryDir                        string
	Key, Project, Kind, Model, Phase string
	Scope                            []string `json:",omitempty"`
	Slot                             int
	Started                          int64
	WaitUntil                        int64 `json:",omitempty"`
	WaitEstimated                    bool  `json:",omitempty"`
}

type notice struct {
	Kind, Key      string
	Slot, Previous int
	When           int64
}
type hubState struct {
	Renewal   map[string]renewalGate `json:",omitempty"`
	Claims    map[string]string
	Sessions  map[string]LiveSession
	Empty     map[string]int64
	Estimated map[string]bool
	Quota     map[string]int   `json:",omitempty"`
	QuotaAt   map[string]int64 `json:",omitempty"`
	Notices   []notice
}

func liveName(key string) *uint16 { return winText("Local\\Neon.Agy.Run." + key) }

func stillRunning(key string) bool {
	if len(key) != 32 {
		return false
	}
	h, e := windows.OpenMutex(windows.SYNCHRONIZE, false, liveName(key))
	if e != nil {
		return !errors.Is(e, windows.ERROR_FILE_NOT_FOUND)
	}
	windows.CloseHandle(h)
	return true
}

// One short transaction for the shared schedule. Owner handles disappear
// even after a hard exit. Never wait for agy, Git or the network here.
func (a *App) hub(fn func(*hubState) bool) error {
	unlock, err := a.guard(hubGuard)
	if err != nil {
		return err
	}
	defer unlock()
	path := filepath.Join(a.root, "hub.json")
	var s hubState
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	dirty := false
	if err == nil && json.Unmarshal(data, &s) != nil {
		// Only ephemeral information. Rebuild instead of blocking the CLI.
		s = hubState{}
		dirty = true
	}
	if s.Sessions == nil {
		s.Sessions = map[string]LiveSession{}
	}
	if s.Estimated == nil {
		s.Estimated = map[string]bool{}
	}
	if s.Empty == nil {
		s.Empty = map[string]int64{}
	}
	if s.Quota == nil {
		s.Quota = map[string]int{}
	}
	if s.QuotaAt == nil {
		s.QuotaAt = map[string]int64{}
	}
	for key := range s.Sessions {
		if !stillRunning(key) {
			delete(s.Sessions, key)
			dirty = true
		}
	}
	now := time.Now().UnixMilli()
	// Never use measurements from older releases without a timestamp, a
	// different clock, or a pre-stop quota window to prefer an account.
	for k, v := range s.Quota {
		age := now - s.QuotaAt[k]
		if age < 0 || age >= quotaFreshness.Milliseconds() || s.Empty[k] > 0 || v < 1 || v > 100 {
			delete(s.Quota, k)
			dirty = true
		}
	}
	for k := range s.QuotaAt {
		if _, ok := s.Quota[k]; !ok {
			delete(s.QuotaAt, k)
			dirty = true
		}
	}
	for k, until := range s.Empty {
		if until <= now {
			delete(s.Empty, k)
			delete(s.Estimated, k)
			dirty = true
		}
	}
	changed := fn(&s)
	for model, gate := range s.Renewal {
		_, alive := s.Sessions[gate.Owner]
		if gate.Until+renewalSpacing.Milliseconds() < now || gate.Owner != "" && !alive {
			delete(s.Renewal, model)
			dirty = true
		}
	}
	for k, owner := range s.Claims {
		if _, ok := s.Sessions[owner]; !ok {
			delete(s.Claims, k)
			dirty = true
		}
	}
	if !changed && !dirty {
		return nil
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return atomicWrite(path, b)
}

func (a *App) startJob(kind, model string) (func(), error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	key := hex.EncodeToString(id[:])
	h, err := windows.CreateMutex(nil, false, liveName(key))
	if err != nil {
		if h != 0 {
			windows.CloseHandle(h)
		}
		return nil, err
	}
	a.job = LiveSession{Specialty: a.specialty, Key: key, MemoryDir: a.project, Project: a.cwd, Kind: kind, Model: model, Phase: "checking", Scope: slices.Clone(a.allowedScope), Started: time.Now().UnixMilli()}
	if err = a.hub(func(s *hubState) bool { s.Sessions[key] = a.job; return true }); err != nil {
		windows.CloseHandle(h)
		a.job = LiveSession{}
		return nil, err
	}
	// An explicit stop may also have a deferred cleanup. A closed Windows
	// handle can be reused immediately by the next session.
	return sync.OnceFunc(func() {
		_ = a.hub(func(s *hubState) bool { delete(s.Sessions, key); return true })
		windows.CloseHandle(h)
		if a.job.Key == key {
			a.job = LiveSession{}
		}
	}), nil
}

func (a *App) progress(phase, model string) {
	a.setProgress(phase, model, 0, false)
}

func (a *App) setProgress(phase, model string, until int64, estimated bool) {
	if a.job.Key == "" {
		return
	}
	if model == "" {
		model = a.job.Model
	}
	if a.job.Phase == phase && a.job.Model == model && a.job.WaitUntil == until && a.job.WaitEstimated == estimated {
		return
	}
	a.job.Phase, a.job.Model = phase, model
	a.job.WaitUntil, a.job.WaitEstimated = until, estimated
	_ = a.hub(func(s *hubState) bool {
		a.job.File = s.Sessions[a.job.Key].File
		s.Sessions[a.job.Key] = a.job
		return true
	})
}

func (a *App) alert(kind string, previous int) {
	if a.job.Key == "" || lifetime.Err() != nil || a.preferences().Muted {
		return
	}
	n := notice{Kind: kind, Key: a.job.Key[:6], Slot: a.job.Slot, Previous: previous, When: time.Now().UnixMilli()}
	_ = a.hub(func(s *hubState) bool {
		s.Notices = append(s.Notices, n)
		if len(s.Notices) > 32 {
			s.Notices = s.Notices[len(s.Notices)-32:]
		}
		return true
	})
}

func (a *App) takeNotice() (notice, bool) {
	var out notice
	_ = a.hub(func(s *hubState) bool {
		if len(s.Notices) == 0 {
			return false
		}
		if a.preferences().Muted {
			s.Notices = nil
			return true
		}
		for len(s.Notices) > 0 {
			n := s.Notices[0]
			s.Notices = s.Notices[1:]
			if age := time.Since(time.UnixMilli(n.When)); age >= 0 && age < 2*time.Minute {
				out = n
				break
			}
		}
		return true
	})
	return out, out.Kind != ""
}

func (a *App) quotaKey(n int, model string) string {
	if n < 1 || n > slots || a.cfg.IDs[n-1] == "" {
		return ""
	}
	return a.cfg.IDs[n-1] + "/" + group(model)
}

func (a *App) markEmpty(n int, model string, reset time.Time) {
	key := a.quotaKey(n, model)
	if key == "" {
		return
	}
	// A CLI quota error can precede the usage endpoint. A missing time
	// warrants a short cooldown, never an invented five-hour outage.
	estimated := !reset.After(time.Now())
	if estimated {
		reset = time.Now().Add(estimatedCooldown)
	}
	_ = a.hub(func(s *hubState) bool {
		if s.Empty[key] != 0 && (estimated || (!s.Estimated[key] && s.Empty[key] >= reset.UnixMilli())) {
			return false
		}
		delete(s.Quota, key)
		delete(s.QuotaAt, key)
		s.Empty[key] = reset.UnixMilli()
		s.Estimated[key] = estimated
		return true
	})
}

func (a *App) liveView() (list []LiveSession, empty [slots][2]int64, err error) {
	return a.schedulerView(nil, Preferences{})
}

// Read both panel projections and the displayed sessions under one lock.
func (a *App) schedulerView(routes *[2]routePlan, prefs Preferences) (list []LiveSession, empty [slots][2]int64, err error) {
	err = a.hub(func(s *hubState) bool {
		if routes != nil {
			for i, model := range [...]string{"gemini", "claude"} {
				p := a.accountPool()
				routes[i] = a.route(&p, model, s, prefs, "", nil)
			}
		}
		for _, job := range s.Sessions {
			list = append(list, job)
		}
		for i := range empty {
			empty[i] = [2]int64{s.Empty[a.quotaKey(i+1, "gemini")], s.Empty[a.quotaKey(i+1, "claude")]}
		}
		return false
	})
	slices.SortFunc(list, func(x, y LiveSession) int {
		if x.Started != y.Started {
			return int(x.Started - y.Started)
		}
		return strings.Compare(x.Key, y.Key)
	})
	return
}

func (a *App) recordQuota(n int, model string, q Quota) {
	k := a.quotaKey(n, model)
	if k == "" {
		return
	}
	pct, ok := quotaWeight(q)
	_ = a.hub(func(s *hubState) bool {
		if s.Empty[k] != 0 {
			return false
		}
		old, exists := s.Quota[k]
		if !ok {
			delete(s.Quota, k)
			delete(s.QuotaAt, k)
			return exists
		}
		now := time.Now().UnixMilli()
		if exists && old == pct && now-s.QuotaAt[k] < time.Minute.Milliseconds() {
			return false
		}
		s.Quota[k], s.QuotaAt[k] = pct, now
		return true
	})
}

// A lower short or weekly limit caps the attainable quota. An incomplete
// response has no preference. A tiny positive amount is never a stop.
func quotaWeight(q Quota) (int, bool) {
	if !q.confirmedPositive() {
		return 0, false
	}
	pct := 100
	for _, b := range []*Bucket{q.Short, q.Weekly} {
		if b != nil && !b.Disabled {
			pct = min(pct, max(1, int(*b.Fraction*100+0.5)))
		}
	}
	return pct, true
}

// Reserve before slow identity and quota checks so simultaneous launches
// see one another. Ties follow the user's configured circular order (or
// highest cached quota when PreferQuota is enabled).
func (a *App) reserve(p *Pool, model string) (int, error) {
	prefs := a.preferences()
	best := 0
	err := a.hub(func(s *hubState) bool {
		best = a.route(p, model, s, prefs, a.job.Key, nil).Next
		if best == 0 {
			return false
		}
		a.job.Slot, a.job.Model, a.job.Phase = best, model, "checking"
		a.job.WaitUntil, a.job.WaitEstimated = 0, false
		s.Sessions[a.job.Key] = a.job
		return true
	})
	return best, err
}

func (a *App) nextSlot(p *Pool, model string, inspect func(int, string) Account) (int, error) {
	return a.chooseQuotaSlot(p, model, inspect, nil)
}

func (a *App) chooseQuotaSlot(p *Pool, model string, inspect func(int, string) Account, interrupt <-chan struct{}) (int, error) {
	policy, err := a.readQuotaPolicy()
	if err != nil && a.job.Kind != "terminal" {
		return 0, err
	}
	if policy.Priority {
		release, e := a.awaitQuotaTurn(model, interrupt)
		if e != nil {
			return 0, e
		}
		defer release()
	}
	p.earliest = time.Time{}
	background := a.job.Key != "" && a.job.Kind != "terminal"
	if background {
		for i, pct := range policy.Reserves {
			if pct == 100 && (p.only == 0 || p.only == i+1) {
				// Always interactive-only, even if this account also has an
				// active shared cooldown. No reason to probe or wait for it.
				p.reserved[i], p.reserveUntil[i] = pct, time.Time{}
				p.remember(i+1, time.Time{})
			}
		}
	}
	for range slots {
		n, err := a.reserve(p, model)
		if err != nil {
			return 0, err
		}
		if n == 0 {
			break
		}
		p.remember(n, time.Time{})
		p.reserved[n-1], p.reserveUntil[n-1] = 0, time.Time{}
		info := inspect(n, model)
		if errors.Is(info.err, context.Canceled) || errors.Is(info.usageErr, context.Canceled) {
			return 0, context.Canceled
		}
		if info.err != nil {
			fmt.Fprintf(os.Stderr, "  Hesap %d atlandı • %s\n", n, info.err)
			continue
		}
		if info.usageErr == nil {
			a.observeQuota(n, model, info.q)
			a.recordQuota(n, model, info.q)
		}
		if hit, t := info.q.exhausted(); hit {
			p.sharedEmpty = true
			p.remember(n, t)
			a.markEmpty(n, model, t)
			if p.known[n-1] {
				p.note(t)
			}
			continue
		}
		// Another terminal may have exhausted this account during inspection.
		blocked := false
		err = a.hub(func(s *hubState) bool {
			if until := s.Empty[a.quotaKey(n, model)]; until > time.Now().UnixMilli() {
				p.note(time.UnixMilli(until))
				blocked = true
			}
			return false
		})
		if err != nil {
			return 0, err
		}
		if blocked {
			p.sharedEmpty = true
			continue
		}
		// Never mark a reserved account empty in the shared hub. Another
		// interactive terminal can make immediate use of that same account.
		if background {
			current, e := a.readQuotaPolicy()
			if e != nil {
				return 0, e
			}
			if protected, until := blockedByReserve(current.Reserves[n-1], info); protected {
				p.reserved[n-1] = current.Reserves[n-1]
				p.reserveUntil[n-1] = until
				p.remember(n, until)
				p.note(until)
				continue
			}
		}
		if info.usageErr != nil {
			fmt.Fprintf(os.Stderr, "  Hesap %d kota bilgisi alınamadı. CLI yanıtı kontrol edilecek.\n", n)
		}
		p.start = n%slots + 1
		return n, nil
	}
	return 0, p.unavailable()
}

func (a *App) activate(n, previous int, p *Pool) error {
	// A balancing decision must not silently change the preferred account.
	if (previous == 0 && p.balanced) || a.flow != nil && a.flow.delegation != nil {
		a.cfg.Active = n
	} else if err := a.selectForTurn(n); err != nil {
		return err
	}
	if previous != 0 && previous != n {
		a.alert("switched", previous)
	}
	return nil
}
