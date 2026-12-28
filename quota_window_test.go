package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

func randomConversation() string {
	var token [16]byte
	_, _ = rand.Read(token[:])
	id := hex.EncodeToString(token[:])
	return id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
}

// A real wall-clock soak is opt-in. Use the exact same code path as the
// short CI check and synthetic quota probes only. Three independent jobs
// must survive a full window without polling the provider or losing a lease.
func TestQuotaWindowHandoff(t *testing.T) {
	// Include time to publish nine encrypted backups before all three
	// workers can actually enter the timed wait on a busy Windows host.
	window := 35 * time.Second
	if os.Getenv("NEON_TEST_WINDOW") == "5h" {
		window = 5 * time.Hour
	}
	a := boundTestApp(t)
	a.project = a.cwd
	mustApply(t, os.MkdirAll(a.cwd, 0700))
	mustApply(t, a.savePrefs(Preferences{NoBalance: true, Muted: true, Refresh: 60}))
	ctx, cancel := context.WithTimeout(lifetime, window+60*time.Second)
	defer cancel()
	var ids [3]string
	type terminal struct {
		seen   []int
		probes int
		err    error
	}
	var runs [3]terminal
	var reached [slots]chan struct{}
	var next [slots]chan struct{}
	for i := range slots {
		ids[i] = randomConversation()
		writeDummyConversation(t, a, ids[i])
		reached[i] = make(chan struct{}, 3)
		next[i] = make(chan struct{})
	}
	reset := time.Now().Add(window)
	t.Logf("start %s, earliest reset %s", time.Now().UTC().Format(time.RFC3339), reset.UTC().Format(time.RFC3339))
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Go(func() {
			app := *a
			r := &runs[i]
			var exhausted [slots]bool
			probe := func(n int, m string) Account {
				r.probes++
				refresh := reset.Add(time.Duration(n-1) * 10 * time.Minute)
				left := 1.0
				if exhausted[n-1] && time.Now().Before(refresh) {
					left = 0
				}
				return Account{slot: n, q: Quota{Short: &Bucket{Fraction: &left, Reset: refresh.Format(time.RFC3339Nano)}}}
			}
			r.err = app.execute(Options{Model: "gemini", Print: true, Prompt: fmt.Sprintf("local job %d", i), waitQuota: true, interrupt: ctx.Done()}, func(n int, o Options) Outcome {
				index := len(r.seen)
				r.seen = append(r.seen, n)
				if index > 0 && (o.ID != id || !o.Pending || o.Prompt != resumeMessage) {
					return Outcome{Err: errors.New("lost conversation or replayed original")}
				}
				if index == slots {
					if n != 1 || time.Now().Before(reset) {
						return Outcome{Err: errors.New("dispatched prematurely")}
					}
					return Outcome{ID: id, Finished: true}
				}
				if index >= slots || n != index+1 {
					return Outcome{Err: errors.New("unexpected dispatch")}
				}
				reached[index] <- struct{}{}
				select {
				case <-next[index]:
				case <-ctx.Done():
					return Outcome{Err: ctx.Err()}
				}
				exhausted[n-1] = true
				return Outcome{ID: id, Input: true, Progress: true, Quota: true}
			}, probe)
			if r.err != nil {
				cancel()
			}
		})
	}
	defer func() { cancel(); wg.Wait() }()
	for stage, arrivals := range reached {
		for range ids {
			select {
			case <-arrivals:
			case <-ctx.Done():
				t.Fatal("missing peer", stage)
			}
		}
		close(next[stage])
	}
	checks := 0
	for {
		rows, _, e := a.liveView()
		mustApply(t, e)
		if len(rows) == 3 && rows[0].Phase == "waiting" && rows[1].Phase == "waiting" && rows[2].Phase == "waiting" {
			for _, id := range ids {
				if !conversationBusy(id) {
					t.Fatal("lost a live conversation lease")
				}
				o := Options{Continue: true, selector: id}
				mustApply(t, a.restore(&o))
				if !o.Pending || o.ID != id || o.Prompt != resumeMessage {
					t.Fatal("pending state lost")
				}
				cp, body, e := a.readBackup(id, true)
				if e != nil || cp.ID != id || string(body) != "local fixture "+id {
					t.Fatal("backup mismatch", e)
				}
			}
			checks++
			if checks == 1 || checks%6 == 0 {
				t.Logf("all 3 waiting, leases/archives/bookmarks intact; remaining %s", time.Until(reset).Round(time.Second))
			}
			if time.Until(reset) <= 10*time.Minute {
				break
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(10 * time.Minute):
			}
			continue
		}
		if time.Now().After(reset) || ctx.Err() != nil {
			t.Fatalf("never reached three waiters or woke too early: %v", rows)
		}
		time.Sleep(20 * time.Millisecond)
	}
	wg.Wait()
	if time.Now().Before(reset) {
		t.Fatal("completed before reset")
	}
	if checks == 0 {
		t.Fatal("no verification while waiting")
	}
	for i, r := range runs {
		if r.err != nil || !slices.Equal(r.seen, []int{1, 2, 3, 1}) || r.probes != 7 || conversationBusy(ids[i]) {
			t.Fatalf("worker %d: %+v", i, r)
		}
		o := Options{Continue: true, selector: ids[i]}
		mustApply(t, a.restore(&o))
		if o.ID != ids[i] || o.Pending || o.Prompt != "" {
			t.Fatal("replayed after reset")
		}
	}
	t.Logf("all three sessions returned to account 1, %d checkpoints verified, no model requests", checks)
	if _, e := os.Stat(filepath.Join(a.root, "hub.json")); e != nil {
		t.Fatal(e)
	}
}
