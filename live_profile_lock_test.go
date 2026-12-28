package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func expectSharedProfile(t *testing.T, a *App) {
	t.Helper()
	if !a.inUse() || a.editing() {
		t.Error("account edits not excluded by live operation")
	}
	other, err := a.sessionLock()
	if err != nil {
		t.Error("operation blocked a parallel terminal", err)
		return
	}
	other()
}

func TestMCPOnlyHoldsSharedProfileDuringLiveWork(t *testing.T) {
	a := gitFixture(t)
	mustApply(t, a.projectOptions([]string{"mcp", "ac"}))
	mustApply(t, os.WriteFile(filepath.Join(a.project, "base.txt"), []byte("review fixture\n"), 0600))
	var reads atomic.Int32
	check := func(n int, _ string) Account {
		reads.Add(1)
		expectSharedProfile(t, a)
		return Account{slot: n}
	}
	review := func(_ *App, role, task string) (string, error) {
		reads.Add(1)
		expectSharedProfile(t, a)
		return `{"approved":true,"report":"ok"}`, nil
	}
	var m rpcMessage
	m.Params.Arguments.Project = a.project
	for _, name := range []string{"neon_quota", "neon_review"} {
		m.Params.Name = name
		start := reads.Load()
		_, err := a.callToolWith(m, check, review)
		mustApply(t, err)
		if reads.Load() <= start || a.inUse() {
			t.Fatal("no live call or lock leaked", name)
		}
		hold, e := a.lock()
		mustApply(t, e)
		start = reads.Load()
		_, err = a.callToolWith(m, check, review)
		hold()
		if err == nil || !strings.Contains(err.Error(), "hesap işlemi") || reads.Load() != start {
			t.Errorf("%s ran during a login: %v", name, err)
		}
	}
	hold, err := a.lock()
	mustApply(t, err)
	defer hold()
	m.Params.Name = "neon_status"
	_, err = a.callToolWith(m, check, review)
	mustApply(t, err)
}

func TestQuotaRefreshRejectsProfileEditWithoutTouchingAccounts(t *testing.T) {
	a := boundTestApp(t)
	a.cli = filepath.Join(a.root, "absent-fixture.exe")
	hold, err := a.lock()
	mustApply(t, err)
	_, err = a.snapshot()
	hold()
	if err == nil || !strings.Contains(err.Error(), "hesap işlemi") {
		t.Error("refresh ran while changing account", err)
	}
	if _, e := os.Stat(a.data(2)); !os.IsNotExist(e) {
		t.Error("refresh prepared a profile while credentials were changing")
	}
	a.cfg = Config{Active: 1}
	mustApply(t, a.save())
	res, err := a.snapshot()
	mustApply(t, err)
	if a.inUse() || res.State.Busy || res.State.Editing {
		t.Fatal("refresh was counted as an ongoing terminal")
	}
	worker, err := a.sessionLock()
	mustApply(t, err)
	defer worker()
	res, err = a.snapshot()
	mustApply(t, err)
	if !res.State.Busy || res.State.Editing {
		t.Fatal("terminal lost from refresh")
	}
}

func TestStatusWaitsForProfileChanges(t *testing.T) {
	root := offlineProfile(t)
	exe := filepath.Join(filepath.Dir(root), "agy", "bin", "agy.exe")
	mustApply(t, os.MkdirAll(filepath.Dir(exe), 0700))
	mustApply(t, os.WriteFile(exe, []byte("fixture only"), 0600))
	a, err := openApp()
	mustApply(t, err)
	hold, err := a.lock()
	mustApply(t, err)
	defer hold()
	if e := dispatch([]string{"durum"}); e == nil || !strings.Contains(e.Error(), "hesap işlemi") {
		t.Fatal("live status accepted a changing profile", e)
	}
}

func TestPluginQuotaCheckRespectsProfileChanges(t *testing.T) {
	root := offlineProfile(t)
	path := filepath.Join(filepath.Dir(root), "agy", "bin", "agy.exe")
	mustApply(t, os.MkdirAll(filepath.Dir(path), 0700))
	mustApply(t, os.WriteFile(path, []byte("fixture only"), 0600))
	self, err := os.Executable()
	mustApply(t, err)
	t.Setenv("NEON_KG_EXE", self)
	a, err := openApp()
	mustApply(t, err)

	check := func(locked bool) {
		t.Helper()
		req, err := os.CreateTemp(t.TempDir(), "plugin-request")
		mustApply(t, err)
		defer req.Close()
		_, err = req.WriteString(`{"model":"auto"}`)
		mustApply(t, err)
		_, err = req.Seek(0, 0)
		mustApply(t, err)
		prev := os.Stdin
		os.Stdin = req
		defer func() { os.Stdin = prev }()
		if locked {
			if e := dispatch([]string{"_kg", "kontrol"}); e == nil || !strings.Contains(e.Error(), "hesap işlemi") {
				t.Errorf("plugin was allowed to read during account changes: %v", e)
			}
			return
		}
		reply := string(localOutput(t, "_kg", "kontrol"))
		if !strings.Contains(reply, `"ready":0`) || !strings.Contains(reply, `"accounts"`) {
			t.Error("empty fixture should still respond without a model")
		}
	}
	edit, err := a.lock()
	mustApply(t, err)
	func() { defer edit(); check(true) }()
	peer, err := a.sessionLock()
	mustApply(t, err)
	func() { defer peer(); check(false) }()
	edit, err = a.lock()
	mustApply(t, err)
	edit()
}
