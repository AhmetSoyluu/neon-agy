package main

import (
	"context"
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

// A missing login, malformed usage or account mismatch is not a quota wait.
func (a *App) allFull(model string) (time.Time, bool) {
	_, deadlines, e := a.liveView()
	if e != nil {
		return time.Time{}, false
	}
	g := 0
	if group(model) == "3p" {
		g = 1
	}
	var next time.Time
	for i, id := range a.cfg.IDs {
		if id == "" || a.cfg.Manual && i+1 != a.cfg.Active {
			continue
		}
		t := time.UnixMilli(deadlines[i][g])
		if !t.After(time.Now()) {
			return time.Time{}, false
		}
		if next.IsZero() || t.Before(next) {
			next = t
		}
	}
	return next, !next.IsZero()
}

func (a *App) chooseWithWait(p *Pool, o Options, inspect func(int, string) Account) (int, error) {
	probe := verifiedUsage(inspect)
	for {
		n, e := a.nextSlot(p, o.Model, inspect)
		if e == nil || !o.waitQuota {
			return n, e
		}
		until, ok := a.allFull(o.Model)
		if !ok {
			return 0, e
		}
		a.job.Slot = 0
		a.progress("waiting", o.Model)
		fmt.Fprintf(os.Stderr, "\n  Neon • Kota bekleniyor. Sonraki kontrol %s. Ctrl+C ile durdurabilirsiniz.\n", until.Local().Format("02.01 15:04:05"))
		if err := pause(lifetime, o.interrupt, time.Until(until)+200*time.Millisecond); err != nil {
			return 0, err
		}
		*p = a.accountPool()
		// After a wait, insist on a positive usage reading before dispatch.
		inspect = probe
	}
}

func verifiedUsage(fn func(int, string) Account) func(int, string) Account {
	return func(n int, m string) Account {
		x := fn(n, m)
		if x.err == nil {
			x.err = x.usageErr
			positive := false
			for _, bucket := range []*Bucket{x.q.Short, x.q.Weekly} {
				if bucket != nil && !bucket.Disabled && bucket.Fraction != nil && *bucket.Fraction > 0 {
					positive = true
				}
			}
			if hit, _ := x.q.exhausted(); x.err == nil && !positive && !hit {
				x.err = fmt.Errorf("kota doğrulanamadı")
			}
		}
		return x
	}
}

const reconnectPrompt = "Bağlantı kesildi. Kayıtlı konuşmayı kontrol et. Tamamlanan işlemleri tekrar etme. Sonucu belirsiz araç veya dış işlem varsa dur ve kullanıcıya sor. Aksi halde son isteği kaldığı yerden sürdür."

func (a *App) runRecoverable(n int, o Options, run runFunc) Outcome {
	for attempt := 0; ; attempt++ {
		r := run(n, o)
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
		if r.Crash || r.Tool {
			o.Prompt = ""
			fmt.Fprintln(os.Stderr, "  Neon • Kayıt yeniden açılacak. Devam etmeden önce son işlemi kontrol edin.")
		}
		if o.role == "" {
			_ = a.bookmark(Bookmark{ID: o.ID, Model: o.Model})
		}
		a.progress("recovering", o.Model)
		fmt.Fprintf(os.Stderr, "  Neon • Konuşma yeniden açılıyor (%d/2).\n", attempt+1)
		if e := pause(lifetime, o.interrupt, time.Second<<attempt); e != nil {
			return Outcome{Err: e}
		}
		a.progress("opening", o.Model)
	}
}
