package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestParallelSessionsKeepProfileEditsExclusive(t *testing.T) {
	a := testApp(t)
	var sessions []func()
	for range 12 {
		done, err := a.sessionLock()
		mustApply(t, err)
		sessions = append(sessions, done)
	}
	for _, done := range sessions {
		if !a.inUse() || a.editing() {
			t.Fatal("panel should allow launching but block profile edits")
		}
		if release, err := a.lock(); err == nil {
			release()
			t.Fatal("account edits allowed during a session")
		}
		done()
	}
	if a.inUse() {
		t.Fatal("last session did not release the profile")
	}
	unlock, err := a.lock()
	mustApply(t, err)
	defer unlock()
	if !a.editing() {
		t.Fatal("panel missed account edit")
	}
	if release, err := a.sessionLock(); err == nil {
		release()
		t.Fatal("session started during account edit")
	}
}

func TestSharedHookLivesUntilLastTerminal(t *testing.T) {
	a := testApp(t)
	first, ok := a.installHook(1)
	if !ok {
		t.Fatal("first hook")
	}
	second, ok := a.installHook(1)
	if !ok {
		t.Fatal("second hook")
	}
	first()
	path := filepath.Join(a.config(1), "hooks.json")
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, hookData()) {
		t.Fatal("first exit broke the remaining terminal", err)
	}
	second()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("hook left behind", err)
	}
}

func TestParallelActivityWrites(t *testing.T) {
	a := testApp(t)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() { a.record("empty", 1+i%slots, 0) })
	}
	wg.Wait()
	if n := len(a.activities()); n != 20 {
		t.Fatalf("lost events, got %d", n)
	}
}

func TestParallelConversations(t *testing.T) {
	a := testApp(t)
	mustApply(t, os.WriteFile(filepath.Join(a.data(1), "conversations", otherID+".db"), []byte("dummy"), 0600))
	b := *a
	finish := func(int, Options) Outcome { return Outcome{Finished: true} }
	mustApply(t, a.execute(Options{ID: testID}, func(n int, o Options) Outcome {
		if err := b.execute(Options{ID: strings.ToUpper(testID)}, finish, available); err == nil {
			t.Fatal("same conversation opened twice")
		}
		mustApply(t, b.execute(Options{ID: otherID}, finish, available))
		b.cwd = filepath.Join(b.root, "other")
		mustApply(t, b.execute(Options{}, func(int, Options) Outcome {
			return Outcome{ID: otherID, Finished: true}
		}, available))
		return Outcome{Finished: true}
	}, available))
	for app, id := range map[*App]string{a: testID, &b: otherID} {
		o := Options{Continue: true}
		mustApply(t, app.restore(&o))
		if o.ID != id {
			t.Fatal("project bookmark mixed up", o.ID)
		}
		mustApply(t, app.execute(o, finish, available))
	}
}
