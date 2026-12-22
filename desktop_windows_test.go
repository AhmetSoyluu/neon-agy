//go:build desktop

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDashboardStateAndValidation(t *testing.T) {
	a := testApp(t)
	d := Dashboard{base: *a}
	result, err := d.handle(Request{Action: "refresh"})
	mustApply(t, err)
	snap := result.(Snapshot)
	if snap.Time <= 0 || snap.State.Busy || snap.State.Bound != [slots]bool{} || snap.State.Prefs.Reveal {
		t.Fatal("bad initial dashboard")
	}
	for i, c := range snap.Cards {
		if c.Slot != i+1 || c.Ready || c.Address != "" {
			t.Error("unbound profile queried", c)
		}
	}
	for _, r := range []Request{
		{Action: "connect", Slot: 0}, {Action: "renew", Slot: 4}, {Action: "select", Slot: 3},
		{Action: "prefs", Seconds: 2}, {Action: "launch", Text: "anything"},
		{Action: "recent", Slot: -1}, {Action: "forget", Slot: 0}, {Action: "exec", Text: "unknown"},
	} {
		if _, err := d.handle(r); err == nil {
			t.Errorf("accepted %+v", r)
		}
	}
	d.refresh.Lock()
	if _, err = d.handle(Request{Action: "refresh"}); err == nil {
		t.Error("duplicate refresh allowed")
	}
	d.refresh.Unlock()
	d.edit.Lock()
	if _, err = d.handle(Request{Action: "auto"}); err == nil {
		t.Error("duplicate edit allowed")
	}
	d.edit.Unlock()
	mustApply(t, a.register(1, "first@example.invalid"))
	if _, err = d.handle(Request{Action: "connect", Slot: 1}); err == nil {
		t.Error("already bound slot accepted")
	}
	unlock, err := a.lock()
	mustApply(t, err)
	defer unlock()
	if _, err = d.handle(Request{Action: "connect", Slot: 2}); err == nil {
		t.Error("login allowed during session")
	}
	v, err := d.handle(Request{Action: "state"})
	mustApply(t, err)
	if !v.(PanelState).Busy {
		t.Error("lock not reflected in panel")
	}
}

func TestDashboardProjects(t *testing.T) {
	a := testApp(t)
	one := filepath.Join(a.root, "çalışma & test")
	two := filepath.Join(a.root, "başka dosya")
	for _, dir := range []string{one, two} {
		mustApply(t, os.MkdirAll(dir, 0700))
		mustApply(t, a.chooseProject(dir))
	}
	d := Dashboard{base: *a}
	for _, req := range []Request{{Action: "prefs", Seconds: 120, Value: true}, {Action: "recent", Slot: 1}} {
		_, err := d.handle(req)
		mustApply(t, err)
	}
	if a.preferences().Recent[0] != one || a.preferences().Refresh != 120 || !a.preferences().Reveal {
		t.Fatal("preferences lost")
	}
	result, err := d.handle(Request{Action: "forget", Slot: 0})
	mustApply(t, err)
	if result.(PanelState).Prefs.Recent[0] != two {
		t.Fatal("wrong item forgotten")
	}
	if _, err = os.Stat(one); err != nil {
		t.Fatal("forget removed a directory")
	}
}

func TestPanelIsSelfContained(t *testing.T) {
	const key = "AbcDEF123456"
	page := panelHTML(key)
	for _, placeholder := range []string{"__KEY__", "__STYLE__", "__JS__", "__LOGO__", "__CAPABILITY__", "<script src=", "<iframe", "<link rel="} {
		if strings.Contains(page, placeholder) {
			t.Errorf("unexpected %s", placeholder)
		}
	}
	for _, want := range []string{"nonce=\"" + key + "\"", "'nonce-" + key + "'", "connect-src 'none'", "default-src 'none'", "data:image/png;base64,iVBOR", ".neonPost("} {
		if !strings.Contains(page, want) {
			t.Errorf("missing %q", want)
		}
	}
}
