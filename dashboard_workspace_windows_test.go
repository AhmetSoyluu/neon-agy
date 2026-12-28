//go:build desktop

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDashboardBoardDraftAndQueue(t *testing.T) {
	a := gitFixture(t)
	mustApply(t, a.chooseProject(a.project))
	d := Dashboard{base: *a}
	one, e := a.addTask("bir")
	mustApply(t, e)
	done, e := a.addTask("tamam")
	mustApply(t, e)
	mustApply(t, a.update(done, "bitti", func(row *taskItem) { row.Phase = "tamamlandı" }))
	two, e := a.addTask("iki")
	mustApply(t, e)
	three, e := a.addTask("üç")
	mustApply(t, e)
	turn := func(id, from, to, before string) error {
		b, e := a.view()
		mustApply(t, e)
		_, err := d.handle(Request{Root: a.project, Action: "boardDrop", ID: id, Kind: from, Text: to, Name: before, Expected: b.find(id).Task})
		return err
	}
	check := func(want string) {
		b, err := a.view()
		mustApply(t, err)
		var lines []string
		for _, r := range b.Tasks {
			lines = append(lines, r.Phase+" "+r.Task)
		}
		if strings.Join(lines, "|") != want {
			t.Fatal(lines)
		}
	}
	mustApply(t, turn(three, "sırada", "sırada", one))
	check("sırada üç|tamamlandı tamam|sırada bir|sırada iki")
	mustApply(t, turn(one, "sırada", "taslak", ""))
	mustApply(t, turn(one, "taslak", "sırada", two))
	check("sırada üç|tamamlandı tamam|sırada bir|sırada iki")
	for _, bad := range [][4]string{{one, "sırada", "tamamlandı", ""}, {one, "taslak", "sırada", ""}, {done, "tamamlandı", "sırada", ""}, {one, "sırada", "sırada", done}, {one, "sırada", "sırada", runID()}} {
		if turn(bad[0], bad[1], bad[2], bad[3]) == nil {
			t.Error("invalid move accepted", bad)
		}
	}
	mustApply(t, turn(three, "sırada", "sırada", ""))
	check("sırada bir|tamamlandı tamam|sırada iki|sırada üç")
	mustApply(t, a.alter(func(b *board) error { b.Blocked = true; return nil }))
	if turn(one, "sırada", "taslak", "") == nil {
		t.Fatal("blocked project modified")
	}
	if _, err := d.handle(Request{Action: "boardDrop", Root: t.TempDir(), ID: one, Text: "taslak", Kind: "sırada"}); err == nil {
		t.Fatal("wrong project")
	}
}

func TestDashboardLiveChangesRedactionAndScope(t *testing.T) {
	a := gitFixture(t)
	mustApply(t, a.chooseProject(a.project))
	d := Dashboard{base: *a}
	for n, s := range map[string]string{"base.txt": "public\npassword=neverShow\n", "not tracked.txt": "hidden", ".env.production": "DO_NOT_LEAK=value", "etiket [1].go": "package main\n"} {
		mustApply(t, os.WriteFile(filepath.Join(a.project, n), []byte(s), 0600))
	}
	_, e := gitText(a.project, "add", "--", ".env.production", "etiket [1].go")
	mustApply(t, e)
	get := func(name string) (workspaceChanges, error) {
		v, err := d.handle(Request{Action: "liveDiff", Root: a.project, Text: name})
		if err != nil {
			return workspaceChanges{}, err
		}
		return v.(workspaceChanges), nil
	}
	s, e := get("")
	mustApply(t, e)
	if s.Patch != "" || len(s.Files) != 2 || s.Hidden != 1 {
		t.Fatalf("metadata wrong %#v", s)
	}
	s, e = get("base.txt")
	mustApply(t, e)
	if !strings.Contains(s.Patch, "+public") || strings.Contains(s.Patch, "neverShow") {
		t.Fatal("unfiltered secret or no patch")
	}
	s, e = get("etiket [1].go")
	mustApply(t, e)
	if !strings.Contains(s.Patch, "+package main") {
		t.Fatal(s.Patch)
	}
	for _, invalid := range []string{"*", ".env.production", "not tracked.txt", "../base.txt", ":(exclude)base.txt"} {
		if _, err := get(invalid); err == nil {
			t.Errorf("accepted path %q", invalid)
		}
	}
	if _, err := d.handle(Request{Action: "liveDiff", Root: t.TempDir(), Text: "base.txt"}); err == nil {
		t.Fatal("wrong project")
	}
}

func TestDashboardNightAndRecoveryRequirements(t *testing.T) {
	a := gitFixture(t)
	mustApply(t, a.chooseProject(a.project))
	d := Dashboard{base: *a}
	for _, bad := range []Request{
		{Action: "nightStart", Text: "24:10", Seconds: 24}, {Action: "nightStart", Text: "09:30", Seconds: 201},
		{Action: "nightStart", Text: "09:30", Seconds: 0}, {Action: "nightStart", Text: "7:10 --run", Seconds: 1},
		{Action: "nightStart", Text: "09:30", Seconds: 2, Root: t.TempDir()},
		{Action: "resumeAll", Root: t.TempDir()}, {Action: "installLatest"},
	} {
		if bad.Root == "" {
			bad.Root = a.project
		}
		if _, err := d.handle(bad); err == nil {
			t.Fatal("accepted unsafe request", bad)
		}
	}
}

func TestDashboardDraftReviewAndPersistence(t *testing.T) {
	a := gitFixture(t)
	mustApply(t, a.chooseProject(a.project))
	d := Dashboard{base: *a}
	full := strings.Repeat("metin ", 50) + "bitti"
	branch := true
	raw, e := d.handle(Request{Root: a.project, Action: "saveDraft", Text: full, Branch: &branch, Agents: 2})
	mustApply(t, e)
	s := raw.(PanelState)
	if len(s.Studio.Tasks) != 1 || s.Studio.Tasks[0].Task != full {
		t.Fatal("draft not returned in full")
	}
	id := s.Studio.Tasks[0].ID
	if a.dropReviewedTask(id, "taslak", "sırada", "", nil) == nil {
		t.Fatal("draft activated without review")
	}
	r, e := a.buildReport(time.Now())
	mustApply(t, e)
	if r.Tasks.Queued != 0 || r.Tasks.Drafts != 1 {
		t.Fatal("wrong report", r.Tasks)
	}
	approval := Request{Root: a.project, Action: "boardDrop", Text: "sırada", Kind: "taslak", ID: id, Expected: full, Branch: &branch, Agents: 2}
	mustApply(t, a.editTask(id, "Düzenlendi", 1))
	if _, e := d.handle(approval); e == nil {
		t.Fatal("stale approval accepted")
	}
	approval.Expected = "Düzenlendi"
	approval.Agents = 1
	_, e = d.handle(approval)
	mustApply(t, e)
	b, e := a.view()
	mustApply(t, e)
	if row := b.find(id); row == nil || !row.BranchOnly || row.Agents != 1 || row.Phase != "sırada" {
		t.Fatal("approval lost options", row)
	}
}

func TestDashboardGlobalActions(t *testing.T) {
	a := testApp(t)
	d := Dashboard{base: *a}
	for _, r := range []Request{{Action: "usageHistory"}, {Action: "retentionDays"}, {Action: "diskReport", Seconds: 14}, {Action: "setRetention", Seconds: 2}, {Action: "setRetention", Seconds: 0}} {
		if _, e := d.handle(r); e != nil {
			t.Fatalf("%s: %v", r.Action, e)
		}
	}
	for _, r := range []Request{{Action: "quotaReserve", Slot: 1, Seconds: -1}, {Action: "setRetention", Seconds: -2}, {Action: "diskReport", Seconds: 0, Value: true}, {Action: "diskReport", Seconds: 366}, {Action: "installLatest", Text: "6.1.0", Value: true}} {
		if _, e := d.handle(r); e == nil {
			t.Fatalf("accepted %s", r.Action)
		}
	}
}
