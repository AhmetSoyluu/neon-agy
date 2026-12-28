package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestInterruptedFailedProbeStopsRotation(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ch    chan struct{}
		reply Account
	}{
		{"before_login_failure", make(chan struct{}, 1), Account{err: errSignedOut}},
		{"before_usage_failure", make(chan struct{}, 1), Account{usageErr: errors.New("offline")}},
		{"before_success", make(chan struct{}, 1), Account{}},
		{"login_canceled", nil, Account{err: fmt.Errorf("login: %w", context.Canceled)}},
		{"usage_canceled", nil, Account{usageErr: fmt.Errorf("usage: %w", context.Canceled)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := boundTestApp(t)
			p := a.accountPool()
			o := Options{Model: "gemini", interrupt: tc.ch, waitQuota: true}
			probes := 0
			n, err := a.chooseWithWait(&p, o, func(slot int, model string) Account {
				probes++
				if probes == 1 && tc.ch != nil {
					tc.ch <- struct{}{}
				}
				return tc.reply
			})
			if !errors.Is(err, context.Canceled) || n != 0 || probes != 1 {
				t.Fatalf("interruption selected %d after %d account probes: %v", n, probes, err)
			}
		})
	}
}

func TestSlowProbePeer(t *testing.T) {
	if len(os.Args) < 2 || os.Args[len(os.Args)-1] != "neon-test-slow-login" {
		t.Skip("test peer")
	}
	mustApply(t, os.WriteFile("probe-started.txt", []byte("ready"), 0600))
	time.Sleep(time.Minute)
	t.Fatal("probe was not canceled")
}

func TestCancelRunningQueryIsNotATimeout(t *testing.T) {
	a := boundTestApp(t)
	binary, err := os.Executable()
	mustApply(t, err)
	a.cli = binary
	ctx, cancel := context.WithCancel(lifetime)
	defer cancel()
	a.probeCtx = ctx
	done := make(chan error, 1)
	go func() {
		_, e := a.query(1, "-test.run=^TestSlowProbePeer$", "--", "neon-test-slow-login")
		done <- e
	}()
	timeout := time.After(45 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(a.root, "probe-started.txt")); err == nil {
			break
		}
		select {
		case e := <-done:
			t.Fatal("slow probe never started", e)
		case <-timeout:
			cancel()
			<-done
			t.Fatal("probe startup timed out")
		case <-time.After(40 * time.Millisecond):
		}
	}
	cancel()
	if lifetime.Err() != nil {
		t.Fatal("interrupt leaked into other sessions")
	}
	select {
	case e := <-done:
		if !errors.Is(e, context.Canceled) {
			t.Fatal("cancellation lost", e)
		}
	case <-time.After(9 * time.Second):
		<-done
		t.Fatal("query kept running after cancellation")
	}
}

func TestStopDuringHandoffIsQuietAndKeepsBookmark(t *testing.T) {
	a := boundTestApp(t)
	mustApply(t, a.savePrefs(Preferences{Refresh: 60, NoBalance: true}))
	id := randomConversation()
	mustApply(t, os.WriteFile(filepath.Join(a.data(1), "conversations", id+".db"), []byte("synthetic"), 0600))
	stop := make(chan struct{})
	o := Options{Model: "gemini", interrupt: stop, waitQuota: true}
	probes, turns := 0, 0
	err := a.execute(o, func(n int, _ Options) Outcome {
		turns++
		if n != 1 || turns != 1 {
			t.Fatal("replayed a canceled turn")
		}
		close(stop)
		return Outcome{ID: id, Quota: true, Input: true}
	}, func(n int, m string) Account {
		probes++
		return Account{}
	})
	if !errors.Is(err, context.Canceled) || turns != 1 {
		t.Fatal("wrong terminal outcome", err, turns)
	}
	if probes != 1 {
		t.Error("queried another status after interrupt", probes)
	}
	if event, ok := a.takeNotice(); ok {
		t.Error("interrupt generated a false tray notification", event.Kind)
	}
	if conversationBusy(id) {
		t.Fatal("lease remains held")
	}
	pending, err := a.selectBookmark(id)
	mustApply(t, err)
	if pending.ID != id || !pending.Pending || pending.NeedsCheck {
		t.Fatal("lost safe point on cancellation", pending)
	}
}
