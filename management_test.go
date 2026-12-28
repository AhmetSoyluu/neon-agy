package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func mustApply(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestPanelDetachAndReattach(t *testing.T) {
	a := testApp(t)
	for n := 1; n <= slots; n++ {
		mustApply(t, a.register(n, fmt.Sprintf("fixture%d@example.invalid", n)))
	}
	// Only the mapping belongs to Neon. No CLI file should be touched on detach.
	sentinel := filepath.Join(a.data(2), "settings.json")
	mustApply(t, os.MkdirAll(filepath.Dir(sentinel), 0700))
	mustApply(t, os.WriteFile(sentinel, []byte("{}"), 0600))
	mustApply(t, a.change(Request{Action: "rename", Slot: 2, Text: "   Çalışma   "}))
	if a.state().Names[1] != "Çalışma" {
		t.Fatal("label not persisted")
	}
	mustApply(t, a.change(Request{Action: "remove", Slot: 3}))
	if a.cfg.Active != 1 {
		t.Fatal("non-active removal moved selection")
	}
	mustApply(t, a.change(Request{Action: "remove", Slot: 1}))
	if a.cfg.Active != 2 || a.state().Bound != [slots]bool{false, true, false} {
		t.Fatal("active removal did not choose remaining account")
	}
	mustApply(t, a.change(Request{Action: "remove", Slot: 2}))
	s := a.state()
	if s.Bound != [slots]bool{} || s.Names != [slots]string{} || s.Active != 1 {
		t.Fatal(s)
	}
	if !a.saved(testID) {
		t.Error("conversation removed")
	}
	raw, err := os.ReadFile(sentinel)
	mustApply(t, err)
	if string(raw) != "{}" {
		t.Error("CLI profile was modified")
	}
	if a.launchProject(false) == nil {
		t.Fatal("empty account list accepted")
	}
	mustApply(t, a.register(3, "third@example.invalid"))
	if a.cfg.Active != 3 || a.register(1, "third@example.invalid") == nil {
		t.Fatal("reattach or duplicate check failed")
	}
	mustApply(t, a.register(1, "first@example.invalid"))
	mustApply(t, a.change(Request{Action: "remove", Slot: 3}))
	if a.cfg.Active != 1 {
		t.Fatal("activation should wrap to first remaining slot")
	}
}

func TestPanelValidationAndLock(t *testing.T) {
	a := testApp(t)
	mustApply(t, a.register(1, "first@example.invalid"))
	initial := a.cfg
	for _, req := range []Request{
		{Action: "remove", Slot: 0}, {Action: "remove", Slot: 4}, {Action: "remove", Slot: -1}, {Action: "remove", Slot: 2},
		{Action: "rename", Slot: 1, Text: "a\nb"}, {Action: "rename", Slot: 1, Text: strings.Repeat("ş", 31)},
		{Action: "unknown", Slot: 1},
	} {
		if a.change(req) == nil {
			t.Errorf("accepted %+v", req)
		}
	}
	if a.inUse() {
		t.Fatal("lock leaked")
	}
	unlock, err := a.lock()
	mustApply(t, err)
	if !a.state().Busy || a.change(Request{Action: "remove", Slot: 1}) == nil {
		t.Error("session did not protect account")
	}
	unlock()
	mustApply(t, a.load())
	if a.cfg != initial || a.inUse() {
		t.Error("unexpected state after rejected changes")
	}
	mustApply(t, a.change(Request{Action: "rename", Slot: 1, Text: strings.Repeat("ş", 30)}))
	mustApply(t, a.change(Request{Action: "rename", Slot: 1}))
	if a.cfg.Names[0] != "" {
		t.Error("failed to reset name")
	}
}

func TestManualModeAndPendingResume(t *testing.T) {
	a := testApp(t)
	mustApply(t, a.register(2, "second@example.invalid"))
	mustApply(t, a.register(1, "first@example.invalid"))
	mustApply(t, a.change(Request{Action: "auto", Value: false}))
	mustApply(t, a.load())
	if a.state().Auto || a.cfg.Active != 2 {
		t.Fatal("manual mode lost")
	}
	var ran []int
	err := a.execute(Options{}, func(n int, o Options) Outcome {
		ran = append(ran, n)
		return Outcome{ID: testID, Input: true, Quota: true}
	}, func(n int, model string) Account {
		if n != 2 {
			t.Fatalf("manual mode looked up account %d", n)
		}
		return available(n, model)
	})
	if err == nil || !strings.Contains(err.Error(), "otomatik geçiş kapalı") || !slices.Equal(ran, []int{2}) {
		t.Fatal(err, ran)
	}
	mustApply(t, os.MkdirAll(a.cwd, 0700))
	mustApply(t, a.chooseProject(a.cwd))
	s := a.state()
	if !s.CanResume || !s.Pending {
		t.Fatal("pending state missing")
	}
	mustApply(t, a.change(Request{Action: "auto", Value: true}))
	mustApply(t, a.execute(Options{Continue: true}, func(n int, o Options) Outcome {
		if n != 1 || !o.Pending || o.ID != testID || o.Prompt != resumeMessage {
			t.Fatal(n, o)
		}
		return Outcome{ID: testID, Finished: true}
	}, func(n int, model string) Account {
		if n != 1 {
			return Account{slot: n, err: errSignedOut}
		}
		return available(n, model)
	}))
	if a.state().Pending || !a.state().Auto || a.cfg.Active != 1 {
		t.Fatal(a.state())
	}
	e := a.activities()[0]
	if e.Kind != "switched" || e.Previous != 2 || e.Slot != 1 {
		t.Fatal(e)
	}
}

func TestPanelRecentAndPreferences(t *testing.T) {
	a := testApp(t)
	if p := a.preferences(); p.Reveal || p.Refresh != 60 || len(p.Recent) != 0 {
		t.Fatal(p)
	}
	for _, s := range []int{-1, 10, 60 * 60} {
		if a.savePrefs(Preferences{Refresh: s}) == nil {
			t.Error(s)
		}
	}
	for _, s := range []int{0, 30, 60, 120, 300} {
		mustApply(t, a.savePrefs(Preferences{Refresh: s, Reveal: true}))
	}
	for _, path := range []string{".", "", filepath.Join(a.root, "does-not-exist"), filepath.Join(a.root, "panel.json"), "\\\\server\\share", "//server/share"} {
		if a.chooseProject(path) == nil {
			t.Errorf("invalid directory: %q", path)
		}
	}
	var dirs []string
	for i := 0; i < 14; i++ {
		dir := filepath.Join(a.root, fmt.Sprintf("Çalışma & test (%d)", i))
		mustApply(t, os.MkdirAll(dir, 0700))
		mustApply(t, a.chooseProject(dir))
		dirs = append(dirs, canonical(dir))
	}
	// Pin dirs[2] (oldest surviving entry among 12) and verify newer dirs do not evict it.
	p := a.preferences()
	if len(p.Recent) != maxRecentProjects || p.Recent[0] != dirs[13] || p.Recent[11] != dirs[2] {
		t.Fatal("unexpected 12-item recent list:", p.Recent)
	}
	p.Pinned = []string{dirs[2], dirs[2]}
	mustApply(t, a.savePrefs(p))
	for i := 14; i < 16; i++ {
		dir := filepath.Join(a.root, fmt.Sprintf("Çalışma & test (%d)", i))
		mustApply(t, os.MkdirAll(dir, 0700))
		mustApply(t, a.chooseProject(dir))
		dirs = append(dirs, canonical(dir))
	}
	mustApply(t, a.chooseProject(dirs[10]))
	p = a.preferences()
	if p.Refresh != 300 || !p.Reveal || len(p.Recent) != maxRecentProjects || p.Recent[0] != dirs[10] || !slices.Contains(p.Recent, dirs[2]) || len(p.Pinned) != 1 {
		t.Fatal("pin eviction or dedupe failed:", p)
	}
	if a.state().CanResume {
		t.Fatal("unrelated bookmark")
	}
	mustApply(t, os.WriteFile(filepath.Join(a.root, "panel.json"), []byte("{"), 0600))
	if p = a.preferences(); p.Refresh != 60 || p.Reveal || len(p.Recent) != 0 || len(p.Pinned) != 0 {
		t.Fatal("invalid preferences not reset")
	}
}

func TestPanelActivityMinimization(t *testing.T) {
	a := testApp(t)
	const email = "sample@example.invalid"
	mustApply(t, a.register(1, email))
	mustApply(t, a.change(Request{Action: "rename", Slot: 1, Text: "My private label"}))
	for i := 0; i < 50; i++ {
		a.record("switched", i%3+1, (i+2)%3+1)
	}
	log := a.activities()
	if len(log) != 40 || log[0].Slot != 2 {
		t.Fatal("history limit or order incorrect")
	}
	raw, err := os.ReadFile(filepath.Join(a.root, "activity.json"))
	mustApply(t, err)
	for _, v := range []string{email, fingerprint(email), "My private label", testID, a.cwd} {
		if bytes.Contains(raw, []byte(v)) {
			t.Error("too much information in activity log")
		}
	}
	data, err := json.Marshal(a.state())
	mustApply(t, err)
	if bytes.Contains(data, []byte(fingerprint(email))) {
		t.Error("fingerprint leaked into view")
	}
}
