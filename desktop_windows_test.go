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

func TestDashboardStudioAndProjectControls(t *testing.T) {
	a := gitFixture(t)
	mustApply(t, a.chooseProject(a.project))
	d := Dashboard{base: *a}

	// Non-Git root rejects AllowMCP.
	nonGit := filepath.Join(a.root, "plain")
	mustApply(t, os.MkdirAll(nonGit, 0700))
	mustApply(t, a.chooseProject(nonGit))
	allowMCP := true
	if _, err := d.handle(Request{Action: "projectSettings", Root: nonGit, AllowMCP: &allowMCP}); err == nil {
		t.Fatal("enabled MCP on non-git folder")
	}
	mustApply(t, a.chooseProject(a.project))

	// Mismatched root rejected.
	if _, err := d.handle(Request{Action: "memoryAdd", Root: nonGit, Kind: "karar", Text: "x"}); err == nil {
		t.Fatal("accepted mismatched root for memoryAdd")
	}
	if _, err := d.handle(Request{Action: "studioCleanPreview", Root: nonGit}); err == nil {
		t.Fatal("accepted mismatched root for studioCleanPreview")
	}

	// Project settings update.
	noMem, blocked := true, false
	res, err := d.handle(Request{Action: "projectSettings", Root: a.project, Text: "normal", NoMemory: &noMem, Blocked: &blocked, AllowMCP: &allowMCP})
	mustApply(t, err)
	st := res.(PanelState)
	if st.Version != currentVersion || st.Studio.Permission != "normal" || !st.Studio.NoMemory || st.Studio.Blocked || !st.Studio.AllowMCP {
		t.Fatal("unexpected project settings:", st.Studio)
	}
	if _, err = d.handle(Request{Action: "projectSettings", Root: a.project, Text: "invalid"}); err == nil {
		t.Fatal("accepted invalid permission")
	}

	// Memory add, complete, delete.
	res, err = d.handle(Request{Action: "memoryAdd", Root: a.project, Kind: "gorev", Text: "test note"})
	mustApply(t, err)
	if len(res.(PanelState).Notes) != 1 || res.(PanelState).Notes[0].Done {
		t.Fatal("memoryAdd failed", res.(PanelState).Notes)
	}
	res, err = d.handle(Request{Action: "memoryDone", Root: a.project, Slot: 1})
	mustApply(t, err)
	if !res.(PanelState).Notes[0].Done {
		t.Fatal("memoryDone failed")
	}
	res, err = d.handle(Request{Action: "memoryDelete", Root: a.project, Slot: 1})
	mustApply(t, err)
	if len(res.(PanelState).Notes) != 0 {
		t.Fatal("memoryDelete failed")
	}

	// studioAdd with Agents, cancel, retry.
	if _, err = d.handle(Request{Action: "studioAdd", Root: a.project, Text: "bad", Agents: 4}); err == nil {
		t.Fatal("accepted invalid Agents count")
	}
	res, err = d.handle(Request{Action: "studioAdd", Root: a.project, Text: "task with 2 agents", Agents: 2})
	mustApply(t, err)
	id := res.(PanelState).Studio.Tasks[0].ID
	if res.(PanelState).Studio.Tasks[0].Agents != 2 {
		t.Fatal("Agents not persisted")
	}
	_, err = d.handle(Request{Action: "studioCancel", Root: a.project, Text: id})
	mustApply(t, err)
	res, err = d.handle(Request{Action: "studioRetry", Root: a.project, Text: id})
	mustApply(t, err)
	if len(res.(PanelState).Studio.Tasks) != 2 || res.(PanelState).Studio.Tasks[1].Agents != 2 || res.(PanelState).Studio.Tasks[1].Phase != "sırada" {
		t.Fatal("studioRetry failed", res.(PanelState).Studio.Tasks)
	}

	// studioCleanPreview and studioClean.
	previewDir := filepath.Join(a.root, "previews", runID())
	mustApply(t, os.MkdirAll(previewDir, 0700))
	prev, err := d.handle(Request{Action: "studioCleanPreview", Root: a.project, Value: true})
	mustApply(t, err)
	if prev.(cleanupReport).Previews != 1 {
		t.Fatal("preview count wrong", prev)
	}
	if _, err = os.Stat(previewDir); err != nil {
		t.Fatal("preview deleted files")
	}
	_, err = d.handle(Request{Action: "studioClean", Root: a.project, Value: true})
	mustApply(t, err)
	if _, err = os.Stat(previewDir); !os.IsNotExist(err) {
		t.Fatal("cleanup did not remove previewDir")
	}
}

func TestDashboard42Features(t *testing.T) {
	a := gitFixture(t)
	one := filepath.Join(a.root, "alpha")
	two := filepath.Join(a.root, "beta")
	for _, dir := range []string{a.project, one, two} {
		mustApply(t, os.MkdirAll(dir, 0700))
	}
	mustApply(t, a.chooseProject(one))
	mustApply(t, a.chooseProject(a.project))
	d := Dashboard{base: *a}

	// Pinning toggles on and forget clears Pinned too.
	res, err := d.handle(Request{Action: "pin", Slot: 0})
	mustApply(t, err)
	if len(res.(PanelState).Prefs.Pinned) != 1 || !strings.EqualFold(res.(PanelState).Prefs.Pinned[0], a.project) {
		t.Fatal("pin did not add project:", res.(PanelState).Prefs.Pinned)
	}
	res, err = d.handle(Request{Action: "pin", Slot: 0})
	mustApply(t, err)
	if len(res.(PanelState).Prefs.Pinned) != 0 {
		t.Fatal("pin did not remove project:", res.(PanelState).Prefs.Pinned)
	}
	_, err = d.handle(Request{Action: "pin", Slot: 1})
	mustApply(t, err)
	res, err = d.handle(Request{Action: "forget", Slot: 1})
	mustApply(t, err)
	if len(res.(PanelState).Prefs.Pinned) != 0 {
		t.Fatal("forget did not remove pinned project:", res.(PanelState).Prefs.Pinned)
	}

	// Full queued task text is preserved (not truncated to 100 chars), edit & move work.
	longTask := strings.Repeat("uzun-gorev-", 20) + "SON"
	res, err = d.handle(Request{Action: "studioAdd", Root: a.project, Text: "first", Agents: 1})
	mustApply(t, err)
	firstID := res.(PanelState).Studio.Tasks[0].ID
	res, err = d.handle(Request{Action: "studioAdd", Root: a.project, Text: longTask, Agents: 2})
	mustApply(t, err)
	secondID := res.(PanelState).Studio.Tasks[1].ID
	if got := res.(PanelState).Studio.Tasks[1].Task; got != longTask {
		t.Fatalf("queued task text truncated: len=%d", len(got))
	}
	res, err = d.handle(Request{Action: "studioEdit", Root: a.project, ID: secondID, Text: "edited " + longTask, Agents: 3})
	mustApply(t, err)
	if t2 := res.(PanelState).Studio.Tasks[1]; t2.Task != "edited "+longTask || t2.Agents != 3 {
		t.Fatalf("studioEdit mismatch: %+v", t2)
	}
	res, err = d.handle(Request{Action: "studioMove", Root: a.project, ID: secondID, Text: "one"})
	mustApply(t, err)
	if res.(PanelState).Studio.Tasks[0].ID != secondID || res.(PanelState).Studio.Tasks[1].ID != firstID {
		t.Fatalf("studioMove failed: %+v", res.(PanelState).Studio.Tasks)
	}

	// studioPatch reads verified transaction patch.
	head, err := gitText(a.project, "rev-parse", "HEAD")
	mustApply(t, err)
	patchRaw := []byte("diff --git a/x.txt b/x.txt\n@@ -1 +1 @@\n-old\n+new\n")
	mustApply(t, savePrivate(a.patchFile(firstID), verifiedPatch{Patch: patchRaw, Base: head, Head: head, Files: []string{"x.txt"}, After: []string{""}}))
	pv, err := d.handle(Request{Action: "studioPatch", Root: a.project, Text: firstID})
	mustApply(t, err)
	if !strings.Contains(pv.(taskPatchView).Patch, "+new") {
		t.Fatalf("unexpected studioPatch view: %+v", pv)
	}

	// studioReview runs read-only review on tracked changes using injected reviewer.
	mustApply(t, a.register(1, "reviewer@example.invalid"))
	mustApply(t, os.WriteFile(filepath.Join(a.project, "base.txt"), []byte("changed\n"), 0600))
	d.reviewer = func(w *App, role, task string) (string, error) {
		return `{"approved":true,"report":"temiz"}`, nil
	}
	rv, err := d.handle(Request{Action: "studioReview", Root: a.project})
	mustApply(t, err)
	rm := rv.(map[string]any)
	if rm["Approved"] != true || rm["Report"] != "temiz" {
		t.Fatalf("unexpected studioReview result: %+v", rm)
	}
}

func TestDashboard43Features(t *testing.T) {
	a := gitFixture(t)
	mustApply(t, a.chooseProject(a.project))
	d := Dashboard{base: *a}

	// PreferQuota pref saved.
	prefer := true
	res, err := d.handle(Request{Action: "prefs", Seconds: 60, PreferQuota: &prefer})
	mustApply(t, err)
	if !res.(PanelState).Prefs.PreferQuota {
		t.Fatal("PreferQuota not persisted")
	}

	// Extended projectSettings.
	defAgents := 2
	noVisual, contErr := true, true
	res, err = d.handle(Request{Action: "projectSettings", Root: a.project, DefaultAgents: &defAgents, ModelTier: "high", NoVisual: &noVisual, ContinueOnError: &contErr})
	mustApply(t, err)
	b := res.(PanelState).Studio
	if b.DefaultAgents != 2 || b.ModelTier != "high" || !b.NoVisual || !b.ContinueOnError {
		t.Fatalf("unexpected 4.3 projectSettings: %+v", b)
	}
	if _, err = d.handle(Request{Action: "projectSettings", Root: a.project, ModelTier: "invalid"}); err == nil {
		t.Fatal("accepted invalid ModelTier")
	}

	// studioAdd with Branch=true.
	branch := true
	res, err = d.handle(Request{Action: "studioAdd", Root: a.project, Text: "branch task", Agents: 1, Branch: &branch})
	mustApply(t, err)
	if !res.(PanelState).Studio.Tasks[0].BranchOnly {
		t.Fatal("BranchOnly not set")
	}
	id1 := res.(PanelState).Studio.Tasks[0].ID
	_, err = d.handle(Request{Action: "studioCancel", Root: a.project, Text: id1})
	mustApply(t, err)
	res, err = d.handle(Request{Action: "studioAdd", Root: a.project, Text: "keep queued"})
	mustApply(t, err)
	if len(res.(PanelState).Studio.Tasks) != 2 {
		t.Fatal("expected 2 tasks")
	}

	// studioPrune removes canceled/done tasks while preserving queued ones.
	res, err = d.handle(Request{Action: "studioPrune", Root: a.project})
	mustApply(t, err)
	if len(res.(PanelState).Studio.Tasks) != 1 || res.(PanelState).Studio.Tasks[0].Task != "keep queued" {
		t.Fatalf("studioPrune mismatch: %+v", res.(PanelState).Studio.Tasks)
	}

	// studioDoctor returns structured checks without secrets.
	mustApply(t, a.register(1, "hidden.doctor@example.invalid"))
	docRaw, err := d.handle(Request{Action: "studioDoctor", Root: a.project})
	mustApply(t, err)
	doc := docRaw.(doctorReport)
	if doc.Version != currentVersion || len(doc.Checks) == 0 {
		t.Fatalf("unexpected doctorReport: %+v", doc)
	}
	for _, c := range doc.Checks {
		if strings.Contains(c.Detail, "hidden.doctor@example.invalid") {
			t.Fatal("doctor leaked email")
		}
	}
}

func TestDashboard44Features(t *testing.T) {
	a := gitFixture(t)
	mustApply(t, a.chooseProject(a.project))
	d := Dashboard{base: *a}

	// Strict CheckProfile validation and persistence.
	res, err := d.handle(Request{Action: "projectSettings", Root: a.project, CheckProfile: "siki"})
	mustApply(t, err)
	if res.(PanelState).Studio.CheckProfile != "siki" {
		t.Fatalf("CheckProfile not saved: %+v", res.(PanelState).Studio)
	}
	if _, err = d.handle(Request{Action: "projectSettings", Root: a.project, CheckProfile: "arbitrary"}); err == nil {
		t.Fatal("accepted invalid CheckProfile")
	}

	// Templates save & delete.
	branchTrue := true
	res, err = d.handle(Request{Action: "studioTemplateSave", Root: a.project, Name: "Güvenlik", Text: "Güvenlik taraması yap", Agents: 2, Branch: &branchTrue})
	mustApply(t, err)
	tpls := res.(PanelState).Studio.Templates
	if len(tpls) != 1 || tpls[0].Name != "Güvenlik" || tpls[0].Agents != 2 || !tpls[0].BranchOnly {
		t.Fatalf("unexpected saved template: %+v", tpls)
	}
	res, err = d.handle(Request{Action: "studioTemplateDelete", Root: a.project, Name: "güvenlik"})
	mustApply(t, err)
	if len(res.(PanelState).Studio.Templates) != 0 {
		t.Fatalf("template not deleted: %+v", res.(PanelState).Studio.Templates)
	}

	// studioReport returns structured 7-day report with markdown.
	repRaw, err := d.handle(Request{Action: "studioReport", Root: a.project})
	mustApply(t, err)
	rep := repRaw.(projectReport)
	if rep.Version != currentVersion || len(rep.Daily) != 7 || !strings.Contains(rep.Markdown, "## Neon Raporu") {
		t.Fatalf("unexpected studioReport: %+v", rep)
	}

	// studioDoctorFix repairs malformed hooks.json and returns updated report.
	badHook := filepath.Join(a.home(1), ".gemini", "config", "hooks.json")
	mustApply(t, os.MkdirAll(filepath.Dir(badHook), 0700))
	mustApply(t, os.WriteFile(badHook, []byte("{corrupt"), 0600))
	fixRaw, err := d.handle(Request{Action: "studioDoctorFix", Root: a.project, Text: "hooks"})
	mustApply(t, err)
	fixMap := fixRaw.(map[string]any)
	acts := fixMap["Actions"].([]string)
	if len(acts) == 0 {
		t.Fatalf("expected hook fix action, got %+v", fixMap)
	}

	// Branch RPC rejects non-neon refs safely.
	if _, err = d.handle(Request{Action: "studioBranchDelete", Root: a.project, Text: "main"}); err == nil {
		t.Fatal("allowed deleting non-neon branch")
	}
	if _, err = d.handle(Request{Action: "studioBranchApply", Root: a.project, Text: "--force"}); err == nil {
		t.Fatal("accepted flag as branch ref")
	}
}
