package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func (a *App) interactive(c *Console, n int, o Options) Outcome {
	dir, err := os.MkdirTemp(a.root, "turn-")
	if err != nil {
		return Outcome{Err: err}
	}
	defer a.trackPreviewOutput(dir)
	defer func() {
		for _, name := range []string{"_status.json", "_stop.json"} {
			_ = os.Remove(filepath.Join(dir, name))
		}
		_ = os.Remove(dir)
	}()
	cleanup, hooked := a.installHook(n)
	defer cleanup()
	if !hooked {
		fmt.Fprintln(os.Stderr, "  Özel hooks.json korunuyor. Geçiş için CLI hata durumu ve kota birlikte kontrol edilecek.")
	}
	env := append(a.env(n), "NEON_JOB_KEY="+a.job.Key, "NEON_AGY_RUN="+dir, "NEON_AGY_EXE="+a.self, "NEON_AGY_SLOT="+strconv.Itoa(n))
	settings := liveSettings()
	if o.sameTrustedFolder {
		settings = liveSettings(a.cwd)
	}
	p, err := spawnTerminal(a.cli, o.cliArgs(settings), env, a.cwd, os.Stdout)
	if err != nil {
		return Outcome{Err: err}
	}
	defer p.close()
	p.job = childJob(p.process)
	c.attach(p.input)
	defer c.attach(nil)
	return a.watch(c, p, n, o, dir)
}

func eventOptions(o Options, e Event) Outcome {
	model := o.Model
	if e.Model.ID != "" {
		model = e.Model.ID
	}
	res := Outcome{ID: e.ID, Model: model, Sandbox: e.Sandbox.Enabled}
	switch e.Mode {
	case "auto", "plan", "accept-edits":
		res.Mode = e.Mode
	}
	return res
}

// Never let the last turn's stop file close a newer foreground turn.
// Creation times come from the two local helpers, not from model output.
type terminalEvents struct{ busySince int64 }

func (v *terminalEvents) current(e Event, s Stop, ok bool) bool {
	if e.busy() && e.Observed > v.busySince {
		v.busySince = e.Observed
	}
	return ok && (s.When == 0 || s.When >= v.busySince)
}

func (e Event) readyForHandoff() bool {
	return !e.busy() && (e.State == "" || e.State == "idle" || e.State == "error")
}

// Return true only for terminal quota errors. Never interrupt a tool,
// queued prompt, user cancellation, background job or manual approval.
func shouldSwitch(e Event, s Stop, hasStop bool, confirmed bool) bool {
	if !e.readyForHandoff() {
		return false
	}
	if hasStop {
		if !conversationID.MatchString(s.ID) || s.Canceled || !s.Idle || !s.Error || (e.ID != "" && e.ID != s.ID) {
			return false
		}
		return s.Quota || (confirmed && s.Ambiguous)
	}
	return e.State == "error" && conversationID.MatchString(e.ID) && confirmed
}

func (a *App) watch(c *Console, p *childTerm, n int, o Options, dir string) Outcome {
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()
	var e Event
	var attempt, switched time.Time
	var reported, usedTool bool
	var seenID, checkID string
	var check chan bool
	var confirmed, checked, warned bool
	var nextExit time.Time
	var exitKeys int
	var pending Outcome
	var tracker turnTracker
	var events terminalEvents
	var started bool
	observeTurn := func(e Event, s Stop, ok bool) {
		if e.State == "working" || e.State == "tool_use" ||
			ok && conversationID.MatchString(s.ID) && (e.ID == "" || s.ID == e.ID) && c.submittedBefore(s.When) {
			started = true
		}
	}
	for {
		select {
		case <-lifetime.Done():
			c.attach(nil)
			p.shutdown()
			return Outcome{Err: lifetime.Err()}
		case wait := <-p.wait:
			if lifetime.Err() != nil && p.job != 0 {
				stopChild(p.job, p.process)
			}
			if !switched.IsZero() {
				// Only a supervisor-initiated exit on an idle, saved turn
				// can treat the native Ctrl+C status as a clean handoff.
				if wait != nil && (wait != controlExit || warned) {
					pending.Err = wait
					pending.Transient = false
				}
				return pending
			}
			if last, ok := readEvent[Event](dir, "_status"); ok && last.ID != "" {
				e = last
			}
			r := eventOptions(o, e)
			last, ok := readEvent[Stop](dir, "_stop")
			if ok && r.ID == "" {
				r.ID = last.ID
			}
			if o.inspectOnly {
				observeTurn(e, last, ok)
				r.Input = started
			}
			r.Err = wait
			if wait != nil && r.ID != "" && e.Queue == 0 && wait != controlExit {
				r.Crash = true
			}
			r.Finished = wait == nil
			return r
		case hit := <-check:
			confirmed, checked, check = hit, true, nil
		case <-ticker.C:
			p.resize()
			if !switched.IsZero() {
				// A transient banner can consume the normal exit shortcut.
				if exitKeys < 2 && time.Now().After(nextExit) {
					exitKeys++
					_, _ = p.input.Write([]byte{3})
					time.Sleep(200 * time.Millisecond)
					_, _ = p.input.Write([]byte{3})
				}
				if !warned && time.Since(switched) > 6*time.Second {
					c.attach(p.input)
					fmt.Fprintln(os.Stderr, "\n  Neon • Geçiş için mevcut CLI oturumunu Ctrl+D ile kapatın.")
					warned = true
				}
				continue
			}
			if current, ok := readEvent[Event](dir, "_status"); ok {
				e = current
			}
			s, hasStop := readEvent[Stop](dir, "_stop")
			hasStop = events.current(e, s, hasStop)
			if o.inspectOnly && !started {
				observeTurn(e, s, hasStop)
				if !started {
					continue
				}
			}
			tracker.observe(a, e, s, hasStop)
			if e.State == "tool_use" {
				usedTool = true
			}
			if e.ID != "" && e.ID != seenID && a.saved(e.ID) && o.lease.claim(e.ID) == nil {
				seenID = e.ID
				if !o.Pending || o.ID != e.ID {
					observed := eventOptions(o, e)
					_ = a.bookmark(o.bookmarkFor(e.ID, observed.Model, false, observed))
				}
			}
			id := e.ID
			if hasStop {
				id = s.ID
			}
			// Wait for agy to flush its final state before requesting exit.
			if id == "" || !e.readyForHandoff() || !c.quiet() || (hasStop && (s.Canceled || !s.Idle || !s.Error || (!s.Quota && !s.Ambiguous && (!s.Transient || o.noRetry)))) || (!hasStop && e.State != "error") {
				attempt = time.Time{}
				reported = false
				confirmed, checked, check = false, false, nil
				continue
			}
			if checkID != id || attempt.IsZero() {
				attempt = time.Now()
				checkID = id
				checked, confirmed, check = false, false, nil
				continue
			}
			if time.Since(attempt) < 900*time.Millisecond {
				continue
			}
			retry := hasStop && s.Transient && !o.noRetry && !s.Quota && !s.Canceled && s.ID == e.ID
			if !s.Quota && !retry && !checked && check == nil {
				check = make(chan bool, 1)
				go func(ch chan bool, model string) {
					q, err := a.quota(n, model)
					hit, _ := q.exhausted()
					ch <- err == nil && hit
				}(check, eventOptions(o, e).Model)
				continue
			}
			if checked && !confirmed && !reported && !s.Quota && (!hasStop || s.ID == e.ID) {
				a.alert("error", 0)
				reported = true
			}
			if (!retry && !shouldSwitch(e, s, hasStop, confirmed)) || !a.saved(id) {
				continue
			}
			pending = eventOptions(o, e)
			pending.ID = id
			if e.Model.ID == "" && s.Model != "" && !strings.ContainsAny(s.Model, "\r\n") {
				pending.Model = s.Model
			}
			pending.Input = true
			pending.Quota = !retry
			pending.Transient = retry
			pending.Tool = usedTool
			if retry {
				pending.Err = fmt.Errorf("geçici bağlantı hatası")
			}
			if err := o.lease.claim(id); err != nil {
				fmt.Fprintln(os.Stderr, "\n  Neon •", err)
				continue
			}
			if err := a.bookmark(o.bookmarkFor(id, pending.Model, !retry, pending)); err != nil {
				fmt.Fprintln(os.Stderr, "\n  Neon • Devam bilgisi kaydedilemedi.", err)
				continue
			}
			if !retry {
				a.markEmpty(n, pending.Model, time.Time{})
			}
			a.progress("switching", pending.Model)
			switched = time.Now()
			nextExit = switched.Add(1800 * time.Millisecond)
			exitKeys = 1
			c.attach(nil)
			if err := p.requestExit(); err != nil {
				fmt.Fprintln(os.Stderr, "\n  Neon • Geçiş için mevcut CLI oturumunu kapatın.")
			}
		}
	}
}

// Ctrl+C twice is agy's native exit gesture. Restrict it to the child's
// private ConPTY. No command or synthetic prompt goes into a project shell.
func (p *childTerm) shutdown() {
	timer := time.NewTimer(4 * time.Second)
	defer timer.Stop()
	for i := 0; i < 2; i++ {
		_, _ = p.input.Write([]byte{3})
		if i == 0 {
			time.Sleep(200 * time.Millisecond)
		}
	}
	select {
	case <-p.wait:
		if p.job != 0 {
			stopChild(p.job, p.process)
		}
	case <-timer.C:
		stopChild(p.job, p.process)
		<-p.wait
	}
}

func (p *childTerm) requestExit() error {
	// Clear any modal and the editing line before issuing agy's exit
	// command. The host shell is never connected to this input pipe.
	if _, err := p.input.Write([]byte{27}); err != nil {
		return err
	}
	time.Sleep(180 * time.Millisecond)
	if _, err := p.input.Write([]byte{21}); err != nil {
		return err
	}
	time.Sleep(120 * time.Millisecond)
	if _, err := p.input.Write([]byte("/exit")); err != nil {
		return err
	}
	time.Sleep(250 * time.Millisecond)
	_, err := p.input.Write([]byte{'\r'})
	return err
}
