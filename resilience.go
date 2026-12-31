package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"time"
)

var connectionError = regexp.MustCompile("(?i)(connection (reset|refused|timed out)|dial tcp|temporary failure in name resolution|network is unreachable|tls handshake timeout|unexpected eof|http (502|503|504)\\b|service unavailable)")

func transientFailure(msg string) bool {
	return !unrelatedPattern.MatchString(msg) && !quotaError(msg, true) && connectionError.MatchString(msg)
}

func (o Options) checkInterrupt() error {
	select {
	case <-lifetime.Done():
		return lifetime.Err()
	case <-o.interrupt:
		return context.Canceled
	default:
		return nil
	}
}

func pause(ctx context.Context, interrupt <-chan struct{}, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-interrupt:
		return context.Canceled
	case <-timer.C:
		return nil
	}
}

// Only sleep for a known quota stop on every eligible account.
// A missing login or an offline quota service isn't an exhausted account.
func (a *App) waitWindow(model string, p *Pool) (until time.Time, estimated bool, ok bool) {
	e := a.hub(func(h *hubState) bool {
		now := time.Now().UnixMilli()
		var current quotaPolicy
		if p.reserved != [slots]int{} {
			var err error
			current, err = a.readQuotaPolicy()
			if err != nil {
				return false
			}
		}
		for i, id := range a.cfg.IDs {
			if id == "" || a.cfg.Manual && i+1 != a.cfg.Active {
				continue
			}
			k := a.quotaKey(i+1, model)
			at := h.Empty[k]
			if p.reserved[i] != 0 {
				if current.Reserves[i] != p.reserved[i] {
					until = time.Time{}
					return false
				}
				if current.Reserves[i] == 100 {
					continue
				}
				at = max(at, p.reserveUntil[i].UnixMilli())
			}
			if at <= now {
				until = time.Time{}
				return false
			}
			if until.IsZero() || at < until.UnixMilli() {
				until, estimated = time.UnixMilli(at), h.Estimated[k]
			}
		}
		return false
	})
	return until, estimated, e == nil && !until.IsZero()
}

// Re-evaluate wall time and local deadlines after sleep/hibernate. Reading
// the hub once a minute does not poll the provider or spend model quota.
func (a *App) waitForReset(o Options, until time.Time, estimated bool, p *Pool) error {
	defer a.noteQuotaWait(0)
	for {
		a.noteQuotaWait(until.UnixMilli())
		if a.job.WaitUntil != until.UnixMilli() || a.job.WaitEstimated != estimated {
			a.job.Slot = 0
			a.setProgress("waiting", o.Model, until.UnixMilli(), estimated)
			label := "Sonraki kontrol"
			if estimated {
				label = "Tahmini kontrol"
			}
			fmt.Fprintf(a.turnWriter(), "\n  Neon • Kota bekleniyor. %s %s. Ctrl+C ile durdurabilirsiniz.\n", label, until.Local().Format("02.01 15:04:05"))
		}
		delay := time.Until(until) + 200*time.Millisecond
		if err := pause(lifetime, o.interrupt, min(delay, time.Minute)); err != nil {
			return err
		}
		if !time.Now().Before(until) {
			return nil
		}
		var ok bool
		until, estimated, ok = a.waitWindow(o.Model, p)
		if !ok {
			return nil
		}
	}
}

var errUsageUnconfirmed = errors.New("kota doğrulanamadı")

func (a *App) chooseWithWait(p *Pool, o Options, inspect func(int, string) Account) (int, error) {
	verify := verifiedUsage(inspect)
	afterWait := false
	failures := 0
	for {
		if err := o.checkInterrupt(); err != nil {
			return 0, err
		}
		read := inspect
		if afterWait {
			read = verify
		}
		unconfirmed := false
		probe := func(n int, m string) Account {
			if err := o.checkInterrupt(); err != nil {
				return Account{err: err}
			}
			v := read(n, m)
			if err := o.checkInterrupt(); err != nil {
				return Account{err: err}
			}
			if errors.Is(v.err, errUsageUnconfirmed) {
				unconfirmed = true
			}
			return v
		}
		n, e := a.chooseQuotaSlot(p, o.Model, probe, o.interrupt)
		if e == nil || !o.waitQuota || errors.Is(e, context.Canceled) {
			return n, e
		}
		until, estimated, ok := a.waitWindow(o.Model, p)
		switch {
		case ok:
			if err := a.waitForReset(o, until, estimated, p); err != nil {
				return 0, err
			}
			failures = 0
		case unconfirmed:
			// Retry status reads only. Never re-submit the user's work.
			if o.noRetry || failures >= 2 {
				return 0, errUsageUnconfirmed
			}
			delay := [2]time.Duration{2 * time.Second, 8 * time.Second}[failures]
			failures++
			a.job.Slot = 0
			a.setProgress("rechecking", o.Model, time.Now().Add(delay).UnixMilli(), true)
			fmt.Fprintf(a.turnWriter(), "  Neon • Kota bilgisi alınamadı. %d saniye sonra yeniden kontrol edilecek (%d/2).\n", int(delay.Seconds()), failures)
			if err := pause(lifetime, o.interrupt, delay); err != nil {
				return 0, err
			}
		case !afterWait && !p.earliest.IsZero() && !time.Now().Before(p.earliest):
			// A deadline expired while another account was being checked.
		default:
			return 0, e
		}
		afterWait = true
		*p = a.accountPool()
	}
}

func (q Quota) confirmedPositive() bool {
	positive := false
	for _, b := range []*Bucket{q.Short, q.Weekly} {
		if b == nil || b.Disabled {
			continue
		}
		if b.Fraction == nil || *b.Fraction <= 0 || *b.Fraction > 1 {
			return false
		}
		positive = true
	}
	return positive
}

func verifiedUsage(fn func(int, string) Account) func(int, string) Account {
	return func(n int, m string) Account {
		x := fn(n, m)
		if x.err == nil {
			hit, _ := x.q.exhausted()
			if x.usageErr != nil || !hit && !x.q.confirmedPositive() {
				x.err = errUsageUnconfirmed
			}
		}
		return x
	}
}

const reconnectPrompt = "Bağlantı kesildi. Kayıtlı konuşmayı kontrol et. Tamamlanan işlemleri tekrar etme. Sonucu belirsiz araç veya dış işlem varsa dur ve kullanıcıya sor. Aksi halde son isteği kaldığı yerden sürdür."

func (a *App) runRecoverable(n int, o Options, run runFunc) Outcome {
	for attempt := 0; ; attempt++ {
		r := run(n, o)
		if o.inspectOnly && !r.startedTurn() {
			return r
		}
		if r.Err == nil || r.Quota || o.noRetry || (!r.Crash && !r.Transient) || attempt >= 2 || lifetime.Err() != nil {
			return r
		}
		if r.ID == "" || !a.saved(r.ID) || o.ID != "" && r.ID != o.ID || o.lease.claim(r.ID) != nil {
			return r
		}
		// Never repeat an uncertain tool invocation or a partially printed answer.
		if o.Print && (r.Tool || r.Progress || r.Crash) {
			return r
		}
		o.ID = r.ID
		if r.Model != "" {
			o.Model = r.Model
		}
		if r.Sandbox && !slices.Contains(o.Args, "--sandbox") {
			o.Args = append(o.Args, "--sandbox")
		}
		if r.Mode != "" {
			o.Args = append(withoutPair(o.Args, "--mode"), "--mode", r.Mode)
		}
		o.Prompt = reconnectPrompt
		o.inspectOnly = false
		if r.Crash || r.Tool {
			o.Prompt = ""
			o.inspectOnly = true
			fmt.Fprintln(os.Stderr, "  Neon • Kayıt yeniden açılacak. Devam etmeden önce son işlemi kontrol edin.")
		}
		if o.role == "" {
			_ = a.bookmark(o.bookmarkFor(o.ID, o.Model, false, r))
		}
		a.progress("recovering", o.Model)
		fmt.Fprintf(os.Stderr, "  Neon • Konuşma yeniden açılıyor (%d/2).\n", attempt+1)
		if e := pause(lifetime, o.interrupt, time.Second<<attempt); e != nil {
			return Outcome{Err: e}
		}
		a.progress("opening", o.Model)
	}
}
