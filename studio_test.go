package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStudioRecoveryAndUndo(t *testing.T) {
	a := gitFixture(t)
	id, e := a.addTask("özel deneme")
	mustApply(t, e)
	next, e := a.addTask("bekleyen")
	mustApply(t, e)
	checks, fixes, reviews := 0, 0, 0
	agent := func(w *App, role, task string) (string, error) {
		switch role {
		case "plan":
			return `{"tasks":["front","back","tests"]}`, nil
		case "swarm":
			if w.specialty == "" || w.project != a.project || w.cwd == a.project {
				return "", errors.New("bad workspace")
			}
			name := filepath.Base(w.cwd) + ".txt"
			if name == "agent-2.txt" {
				name = "base.txt"
			}
			return "ok", os.WriteFile(filepath.Join(w.cwd, name), []byte("new\n"), 0600)
		case "repair":
			fixes++
			return "ok", os.WriteFile(filepath.Join(w.cwd, "repaired.txt"), []byte(fmt.Sprint(fixes)+"\n"), 0600)
		case "review":
			reviews++
			if reviews == 1 {
				return `{"approved":false,"report":"still broken"}`, nil
			}
			return `{"approved":true,"report":"fixed behavior"}`, nil
		}
		return "", errors.New(role)
	}
	err := a.workQueue(id, agent, func(dir string) error {
		checks++
		if checks == 1 {
			return errors.New("failed tests")
		}
		return nil
	})
	mustApply(t, err)
	b, e := a.view()
	mustApply(t, e)
	if b.find(id).Phase != "tamamlandı" || b.find(next).Phase != "sırada" || checks != 3 || fixes != 2 || reviews != 2 || len(b.find(id).Files) != 4 {
		t.Fatal(b, checks, fixes, reviews)
	}
	data, _ := os.ReadFile(a.boardPath())
	if bytes.Contains(data, []byte("deneme")) {
		t.Fatal("plaintext board")
	}
	summary, e := a.contextBrief()
	if e != nil || !strings.Contains(summary, "fixed behavior") {
		t.Fatal(e, summary)
	}
	mustApply(t, a.update(id, "", func(t *taskItem) { t.Owner = strings.Repeat("1", 32) }))
	mustApply(t, a.restoreRun(id))
	file := filepath.Join(a.project, "base.txt")
	mustApply(t, os.WriteFile(file, []byte("manually changed\n"), 0600))
	if a.undo(id) == nil {
		t.Fatal("manual edit lost")
	}
	mustApply(t, os.WriteFile(file, []byte("new\n"), 0600))
	mustApply(t, a.undo(id))
	restored, _ := os.ReadFile(file)
	if string(restored) != "original\n" {
		t.Fatalf("unexpected line endings %q", restored)
	}
	status, e := gitText(a.project, "status", "--porcelain")
	if e != nil || status != "" {
		t.Fatal(e, status)
	}
	if a.undo(id) == nil {
		t.Fatal("double undo")
	}
	mustApply(t, a.update(id, "", func(t *taskItem) { t.Owner = strings.Repeat("2", 32) }))
	mustApply(t, a.restoreRun(id))
	got, _ := os.ReadFile(file)
	if strings.TrimSpace(string(got)) != "new" {
		t.Fatal(string(got))
	}
	mustApply(t, a.queue([]string{"iptal", next}))
	mustApply(t, a.queue([]string{"duraklat"}))
	if a.workQueue("", agent, verifyCombined) == nil {
		t.Fatal("pause ignored")
	}
}
func TestStudioNoBlindReplay(t *testing.T) {
	a := gitFixture(t)
	id, e := a.addTask("broken")
	mustApply(t, e)
	mustApply(t, a.update(id, "", func(t *taskItem) { t.Owner = strings.Repeat("3", 32) }))
	if a.restoreRun(id) == nil || a.workQueue("", nil, nil) == nil {
		t.Fatal("replayed unfinished task")
	}
	if a.undo("../../wrong") == nil {
		t.Fatal("bad id")
	}
}
func TestStudioReviewRefusal(t *testing.T) {
	a := gitFixture(t)
	id, e := a.addTask("broken")
	mustApply(t, e)
	repairs := 0
	agent := func(w *App, role, task string) (string, error) {
		switch role {
		case "plan":
			return `{"tasks":["a","b","c"]}`, nil
		case "swarm":
			return "ok", os.WriteFile(filepath.Join(w.cwd, w.specialty+".txt"), []byte("new\n"), 0600)
		case "repair":
			repairs++
			return "ok", nil
		case "review":
			return `{"approved":false,"report":"no"}`, nil
		}
		return "", errors.New(role)
	}
	err := a.workQueue(id, agent, verifyCombined)
	if err == nil || repairs != 1 || !strings.Contains(err.Error(), "ilerleme") {
		t.Fatal(err, repairs)
	}
	status, _ := gitText(a.project, "status", "--porcelain")
	if status != "" {
		t.Fatal("review bypassed")
	}
	accepted := func(w *App, role, task string) (string, error) {
		if role != "review" {
			return "", errors.New("replayed worker")
		}
		return `{"approved":true,"report":"passed"}`, nil
	}
	if a.recheck(id, "../foo", accepted, verifyCombined) == nil {
		t.Fatal("unsafe worktree accepted")
	}
	mustApply(t, a.recheck(id, "", accepted, verifyCombined))
	status, _ = gitText(a.project, "status", "--porcelain")
	if status == "" {
		t.Fatal("approved changes missing")
	}
}
func TestStudioMCPAndPermissions(t *testing.T) {
	a := gitFixture(t)
	var m rpcMessage
	m.Params.Name = "neon_queue"
	m.Params.Arguments.Project = a.project
	m.Params.Arguments.Task = "secret task"
	if _, e := a.callTool(m); e == nil {
		t.Fatal("MCP enabled implicitly")
	}
	mustApply(t, a.projectOptions([]string{"mcp", "ac"}))
	_, e := a.callTool(m)
	mustApply(t, e)
	m.Params.Name = "neon_status"
	status, e := a.callTool(m)
	if e != nil || strings.Contains(status, "secret") || !strings.Contains(status, "sırada") {
		t.Fatal(e, status)
	}
	mustApply(t, a.projectOptions([]string{"otomasyon", "kapat"}))
	if _, e = a.addTask("x"); e == nil {
		t.Fatal("blocked project accepted task")
	}
	mustApply(t, a.permissionCommand([]string{"atla"}))
	mustApply(t, a.projectOptions([]string{"izin", "normal"}))
	o := Options{}
	a.applyTerminalPermissions(&o)
	if o.skipPermissions {
		t.Fatal("global override")
	}
	var out bytes.Buffer
	mustApply(t, a.serveMCP(strings.NewReader(`{"jsonrpc":"2.0","method":"initialize","id":1}
{"jsonrpc":"2.0","method":"notifications/initialized"}
{"jsonrpc":"2.0","method":"tools/list","id":2}
{"jsonrpc":"2.0","method":"not-a-method","id":3}
`), &out))
	if lines := strings.Split(strings.TrimSpace(out.String()), "\n"); len(lines) != 3 || !json.Valid([]byte(lines[0])) || !strings.Contains(lines[1], "neon_queue") || !strings.Contains(lines[2], "-32601") {
		t.Fatal(out.String())
	}
}
func TestStudioNotes(t *testing.T) {
	a := boundTestApp(t)
	a.project = a.cwd
	for range 2 {
		a.remember("Karar: Use UTC\nTercih: parola = secret\nÇözüm: Alt sorgu düzeltildi")
	}
	notes, e := a.readNotes()
	if e != nil || len(notes) != 2 {
		t.Fatal(notes, e)
	}
	mustApply(t, a.projectOptions([]string{"hafiza", "kapat"}))
	a.remember("Tercih: Node")
	notes, _ = a.readNotes()
	if len(notes) != 2 {
		t.Fatal(notes)
	}
}
func TestStudioForecastAndModel(t *testing.T) {
	a := boundTestApp(t)
	var cards [slots]PanelAccount
	value := .8
	cards[0] = PanelAccount{Ready: true, Gemini: Quota{Short: &Bucket{ID: "gemini-5h", Fraction: &value}}}
	ts := time.Now().UnixMilli()
	if a.meter(cards, ts)[0].Gemini != 0 {
		t.Fatal("insufficient samples")
	}
	value = .7
	a.meter(cards, ts+180000)
	value = .6
	got := a.meter(cards, ts+360000)[0].Gemini
	if got < 18 || got > 19 {
		t.Fatal(got)
	}
	value = .9
	if a.meter(cards, ts+540000)[0].Gemini != 0 {
		t.Fatal("reset not detected")
	}
	list := "gemini-4-neon-high High\ngemini-4-neon-medium Medium\ngemini-4-neon-low Low"
	for task, tier := range map[string]string{"mimari değişiklik": "high", "yazım düzelt": "low", "ekle": "medium"} {
		if !strings.HasSuffix(chooseModel(list, task), tier) {
			t.Fatal(task)
		}
	}
	if !strings.HasSuffix(chooseModelTier(list, "mimari değişiklik", "low"), "low") ||
		!strings.HasSuffix(chooseModelTier(list, "yazım düzelt", "high"), "high") ||
		!strings.HasSuffix(chooseModelTier(list, "yazım düzelt", "auto"), "low") {
		t.Fatal("chooseModelTier mismatch")
	}
	val2 := 0.85
	cards[0].Gemini.Short = &Bucket{ID: "gemini-5h", Fraction: &val2}
	_, trends := a.meterWithTrends(cards, ts+720000)
	if len(trends[0].Gemini.Points) < 1 {
		t.Fatal("expected trend struct to be returned")
	}
	tr := buildTrend([]sample{{At: 0, Fraction: 0.9}, {At: 180000, Fraction: 0.8}, {At: 360000, Fraction: 0.7}})
	if len(tr.Points) != 3 || tr.Points[0] != 90 || tr.Points[2] != 70 || tr.Rate <= 0 {
		t.Fatalf("unexpected buildTrend result: %+v", tr)
	}
	if !newer(nextTestVersion(t)) || newer(currentVersion) || newer("4.4.0") {
		t.Fatal("version error")
	}
}

func TestStudioQueueSequential(t *testing.T) {
	a := gitFixture(t)
	_, e := a.addTask("first")
	mustApply(t, e)
	_, e = a.addTask("second")
	mustApply(t, e)
	mustApply(t, os.WriteFile(filepath.Join(a.project, "unrelated.txt"), []byte("private"), 0600))
	count := 0
	agent := func(w *App, role, task string) (string, error) {
		switch role {
		case "plan":
			count++
			if _, e := os.Stat(filepath.Join(w.cwd, "unrelated.txt")); !os.IsNotExist(e) {
				return "", errors.New("included unrelated files")
			}
			if count == 2 {
				if _, e := os.Stat(filepath.Join(w.cwd, "first.txt")); e != nil {
					return "", e
				}
			}
			return `{"tasks":["a","b","c"]}`, nil
		case "swarm":
			if filepath.Base(w.cwd) != "agent-1" {
				return "ok", nil
			}
			return "ok", os.WriteFile(filepath.Join(w.cwd, "first.txt"), []byte(fmt.Sprintf("result %d\n", count)), 0600)
		case "review":
			return `{"approved":true,"report":"good"}`, nil
		}
		return "", errors.New(role)
	}
	mustApply(t, a.workQueue("", agent, verifyCombined))
	got, _ := os.ReadFile(filepath.Join(a.project, "first.txt"))
	if count != 2 || strings.TrimSpace(string(got)) != "result 2" {
		t.Fatal(count, string(got))
	}
	staged, _ := gitText(a.project, "diff", "--cached", "--name-only")
	if staged != "" {
		t.Fatal(staged)
	}
}
func TestStudioApproval(t *testing.T) {
	a := boundTestApp(t)
	stop, e := a.startJob("terminal", "")
	mustApply(t, e)
	defer stop()
	var tr turnTracker
	for range 2 {
		tr.observe(a, Event{State: "awaiting_approval"}, Stop{}, false)
	}
	if n, ok := a.takeNotice(); !ok || n.Kind != "review" {
		t.Fatal(n)
	}
	if _, ok := a.takeNotice(); ok {
		t.Fatal("duplicate")
	}
}

func TestVerdictTypedAndStringBools(t *testing.T) {
	for _, s := range []string{"true", `"true"`, "false", `"false"`, "null", "1", `"approved"`, `"false true"`} {
		ok, _, e := parseVerdict(`{"approved":` + s + `,"report":"valid"}`)
		switch s {
		case "true", `"true"`:
			if !ok || e != nil {
				t.Fatal(s, e)
			}
		case "false", `"false"`:
			if ok || e != nil {
				t.Fatal(s, e)
			}
		default:
			if ok || e == nil {
				t.Fatal("accepted invalid decision", s)
			}
		}
	}
	for _, s := range []string{"", `{"approved":true}`, `{"report":"valid"}`} {
		if ok, _, e := parseVerdict(s); ok || e == nil {
			t.Fatal("accepted malformed response")
		}
	}
}

func TestRepeatedStructuredOutput(t *testing.T) {
	okDoc := `{"approved":true,"report":"same result"}`
	noDoc := `{"approved":false,"report":"changes needed"}`
	reordered := `{"report": "same result", "approved":true}`
	if ok, _, e := parseVerdict(okDoc + "\n" + reordered); !ok || e != nil {
		t.Fatal(e)
	}
	if ok, _, e := parseVerdict(okDoc + "\n" + okDoc); !ok || e != nil {
		t.Fatal(e)
	}
	for _, a := range []string{okDoc + "\n" + noDoc, okDoc + " {", okDoc + " error", noDoc + "\n" + okDoc} {
		if ok, _, e := parseVerdict(a); e == nil || ok {
			t.Fatal("conflicting results accepted")
		}
	}
}

func TestStudioFlexibleAgents(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want int
		rest int
		ok   bool
	}{
		{[]string{"task"}, 0, 1, true},
		{[]string{"--ajan", "1", "task"}, 1, 1, true},
		{[]string{"--ajan=2", "task"}, 2, 1, true},
		{[]string{"--ajan", "3", "task"}, 3, 1, true},
		{[]string{"--ajan", "otomatik", "task"}, 0, 1, true},
		{[]string{"--ajan", "auto", "task"}, 0, 1, true},
		{[]string{"--ajan=0", "task"}, 0, 1, true},
		{[]string{"--ajan"}, 0, 0, false},
		{[]string{"--ajan", "4", "task"}, 0, 0, false},
		{[]string{"--ajan", "foo", "task"}, 0, 0, false},
	} {
		got, rest, err := parseAgentFlag(tc.args)
		if tc.ok && (err != nil || got != tc.want || len(rest) != tc.rest) {
			t.Fatalf("parseAgentFlag(%v) = (%d, %v, %v)", tc.args, got, rest, err)
		}
		if !tc.ok && err == nil {
			t.Fatalf("expected error for %v", tc.args)
		}
	}

	// Single-agent mode skips planner and uses 1 worktree.
	a := gitFixture(t)
	plannerCalled := false
	workers := 0
	err := a.swarmWithAgents([]string{"single edit"}, 1, func(w *App, role, task string) (string, error) {
		if role == "plan" {
			plannerCalled = true
			return "", errors.New("planner must be skipped")
		}
		workers++
		if filepath.Base(w.cwd) != "agent-1" || w.specialty != "Uygulama" {
			return "", fmt.Errorf("unexpected worker dir/specialty: %s / %s", w.cwd, w.specialty)
		}
		return "ok", os.WriteFile(filepath.Join(w.cwd, "one.txt"), []byte("1\n"), 0600)
	}, verifyCombined)
	mustApply(t, err)
	if plannerCalled || workers != 1 {
		t.Fatal("plannerCalled/workers:", plannerCalled, workers)
	}

	// Two-agent mode runs 2 parallel workers.
	b := gitFixture(t)
	done := make(chan string, 3)
	err = b.swarmWithAgents([]string{"two edits"}, 2, func(w *App, role, task string) (string, error) {
		if role == "plan" {
			if w.planAgents != 2 {
				return "", fmt.Errorf("planAgents=%d", w.planAgents)
			}
			return `{"tasks":["first","second"]}`, nil
		}
		name := filepath.Base(w.cwd) + ".txt"
		done <- name
		return "ok", os.WriteFile(filepath.Join(w.cwd, name), []byte("ok\n"), 0600)
	}, verifyCombined)
	mustApply(t, err)
	if len(done) != 2 {
		t.Fatal("expected 2 workers, got", len(done))
	}
	if first, second := <-done, <-done; first == second {
		t.Fatalf("duplicate worker %q", first)
	}
	if err = b.swarmWithAgents([]string{"a", "b"}, 2, func(w *App, role, task string) (string, error) { return "", nil }, verifyCombined); err == nil {
		t.Fatal("accepted --ajan with multiple tasks")
	}
	if err = b.swarmWithAgents([]string{"a"}, 4, func(w *App, role, task string) (string, error) { return "", nil }, verifyCombined); err == nil {
		t.Fatal("accepted invalid want=4")
	}
}

func TestStudioErrorAndRetry(t *testing.T) {
	a := gitFixture(t)
	id, err := a.addTaskWithAgents("failing task", 2)
	mustApply(t, err)
	err = a.workQueue(id, func(w *App, role, task string) (string, error) {
		if role == "plan" {
			return `{"tasks":["a","b"]}`, nil
		}
		return "", errors.New("boom\x1b[31m detail")
	}, verifyCombined)
	if err == nil {
		t.Fatal("expected failure")
	}
	b, err := a.view()
	mustApply(t, err)
	task := b.find(id)
	if task == nil || task.Phase != "başarısız" || task.Agents != 2 || task.Started <= 0 || task.Finished < task.Started || !strings.Contains(task.Error, "boom") || strings.ContainsRune(task.Error, '\x1b') {
		t.Fatalf("unexpected failed task metadata: %+v", task)
	}
	retryID, err := a.retryTask(id)
	mustApply(t, err)
	if retryID == id {
		t.Fatal("retry reused ID")
	}
	b, err = a.view()
	mustApply(t, err)
	retried := b.find(retryID)
	if retried == nil || retried.Phase != "sırada" || retried.Task != "failing task" || retried.Agents != 2 {
		t.Fatalf("unexpected retried task: %+v", retried)
	}
	if _, err = a.retryTask(retryID); err == nil {
		t.Fatal("retried queued task")
	}
	if _, err = a.retryTask("../bad"); err == nil {
		t.Fatal("accepted invalid retry ID")
	}
	doneID, err := a.addTask("done task")
	mustApply(t, err)
	mustApply(t, a.update(doneID, "ok", func(item *taskItem) { item.Phase = "tamamlandı" }))
	if _, err = a.retryTask(doneID); err == nil {
		t.Fatal("retried completed task")
	}
	cutID, err := a.addTask("interrupted task")
	mustApply(t, err)
	mustApply(t, a.update(cutID, "cut", func(item *taskItem) { item.Phase = "kesildi" }))
	if _, err = a.retryTask(cutID); err == nil {
		t.Fatal("retried interrupted task")
	}
}

func TestStudioCleanup(t *testing.T) {
	a := gitFixture(t)
	head, err := gitText(a.project, "rev-parse", "HEAD")
	mustApply(t, err)

	// 1. Current-HEAD completed transaction (must stay).
	keepID, err := a.addTask("keep done")
	mustApply(t, err)
	mustApply(t, a.update(keepID, "done", func(item *taskItem) { item.Phase = "tamamlandı"; item.Checkpoint = "20260101-000001-0000000001" }))
	mustApply(t, savePrivate(a.patchFile(keepID), verifiedPatch{Head: head, Patch: []byte("p")}))

	// 2. Obsolete transaction (canceled task, must be deleted).
	oldTxID, err := a.addTask("old canceled")
	mustApply(t, err)
	mustApply(t, a.update(oldTxID, "cancel", func(item *taskItem) { item.Phase = "iptal" }))
	mustApply(t, savePrivate(a.patchFile(oldTxID), verifiedPatch{Head: head, Patch: []byte("old")}))

	// 3. Interrupted workspace (must stay even with all=true).
	cutWS := runID()
	cutDir := filepath.Join(a.root, "swarm", cutWS)
	mustApply(t, os.MkdirAll(cutDir, 0700))
	_, err = a.worktree(cutDir, "combined", head)
	mustApply(t, err)
	cutID, err := a.addTask("cut task")
	mustApply(t, err)
	mustApply(t, a.update(cutID, "cut", func(item *taskItem) { item.Phase = "kesildi"; item.Workspace = cutWS }))

	// 4. Old failed workspace (deleted on default cleanup).
	oldWS := "20250101-000000-aaaaaaaaaa"
	oldWSDir := filepath.Join(a.root, "swarm", oldWS)
	mustApply(t, os.MkdirAll(oldWSDir, 0700))
	_, err = a.worktree(oldWSDir, "combined", head)
	mustApply(t, err)
	oldTime := time.Now().Add(-10 * 24 * time.Hour)
	mustApply(t, os.Chtimes(oldWSDir, oldTime, oldTime))
	oldFailID, err := a.addTask("old fail")
	mustApply(t, err)
	mustApply(t, a.update(oldFailID, "fail", func(item *taskItem) {
		item.Phase = "başarısız"
		item.Workspace = oldWS
		item.Finished = oldTime.UnixMilli()
	}))

	// 5. Recent failed workspace (kept on default, deleted with all=true).
	recentWS := "20261226-000000-bbbbbbbbbb"
	recentWSDir := filepath.Join(a.root, "swarm", recentWS)
	mustApply(t, os.MkdirAll(recentWSDir, 0700))
	_, err = a.worktree(recentWSDir, "combined", head)
	mustApply(t, err)
	recFailID, err := a.addTask("recent fail")
	mustApply(t, err)
	mustApply(t, a.update(recFailID, "fail", func(item *taskItem) {
		item.Phase = "başarısız"
		item.Workspace = recentWS
		item.Finished = time.Now().UnixMilli()
	}))

	// 6. Another repo's worktree under shared swarm dir (must never be deleted).
	otherRepo := filepath.Join(a.root, "other-repo")
	mustApply(t, os.MkdirAll(otherRepo, 0700))
	_, err = gitText(otherRepo, "init", "-q")
	mustApply(t, err)
	mustApply(t, os.WriteFile(filepath.Join(otherRepo, "o.txt"), []byte("o\n"), 0600))
	_, err = gitText(otherRepo, "add", "o.txt")
	mustApply(t, err)
	_, err = gitText(otherRepo, "commit", "-qm", "other")
	mustApply(t, err)
	otherWS := "20250102-000000-cccccccccc"
	otherWSDir := filepath.Join(a.root, "swarm", otherWS)
	mustApply(t, os.MkdirAll(otherWSDir, 0700))
	_, err = gitText(otherRepo, "worktree", "add", "--detach", filepath.Join(otherWSDir, "combined"), "HEAD")
	mustApply(t, err)
	mustApply(t, os.Chtimes(otherWSDir, oldTime, oldTime))

	// 7. Previews: old named preview, old temp preview-*, fresh temp preview-*.
	oldPrev := filepath.Join(a.root, "previews", "20250103-000000-dddddddddd")
	mustApply(t, os.MkdirAll(oldPrev, 0700))
	mustApply(t, os.Chtimes(oldPrev, oldTime, oldTime))
	oldTemp := filepath.Join(a.root, "preview-old")
	mustApply(t, os.MkdirAll(oldTemp, 0700))
	twoHoursAgo := time.Now().Add(-2 * time.Hour)
	mustApply(t, os.Chtimes(oldTemp, twoHoursAgo, twoHoursAgo))
	freshTemp := filepath.Join(a.root, "preview-fresh")
	mustApply(t, os.MkdirAll(freshTemp, 0700))

	// 8. 25 checkpoints.
	for i := 1; i <= 25; i++ {
		ref := fmt.Sprintf("%s20260101-%06d-%010x", checkpointPrefix, i, i)
		_, err = gitText(a.project, "update-ref", ref, head, "")
		mustApply(t, err)
	}

	// Dry-run must delete nothing.
	dry, err := a.cleanup(true, false)
	mustApply(t, err)
	if dry.Transactions != 1 || dry.Swarm != 1 || dry.Previews != 2 || dry.Checkpoints != 5 {
		t.Fatalf("unexpected dry-run report: %+v", dry)
	}
	if _, err = os.Stat(a.patchFile(oldTxID)); err != nil {
		t.Fatal("dry-run removed transaction")
	}

	// Default cleanup.
	rep, err := a.cleanup(false, false)
	mustApply(t, err)
	if rep.Transactions != 1 || rep.Swarm != 1 || rep.Previews != 2 || rep.Checkpoints != 5 {
		t.Fatalf("unexpected cleanup report: %+v", rep)
	}
	for _, mustExist := range []string{a.patchFile(keepID), cutDir, recentWSDir, otherWSDir, freshTemp} {
		if _, err = os.Stat(mustExist); err != nil {
			t.Fatalf("cleanup removed protected path %s: %v", mustExist, err)
		}
	}
	for _, mustGone := range []string{a.patchFile(oldTxID), oldWSDir, oldPrev, oldTemp} {
		if _, err = os.Stat(mustGone); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("cleanup kept obsolete path %s: %v", mustGone, err)
		}
	}

	// All cleanup trims recent failed ws and reduces checkpoints to 5, keeping protected items.
	repAll, err := a.cleanup(false, true)
	mustApply(t, err)
	if repAll.Swarm != 1 || repAll.Checkpoints != 15 {
		t.Fatalf("unexpected all-cleanup report: %+v", repAll)
	}
	for _, mustExist := range []string{a.patchFile(keepID), cutDir, otherWSDir, freshTemp} {
		if _, err = os.Stat(mustExist); err != nil {
			t.Fatalf("all-cleanup removed protected path %s: %v", mustExist, err)
		}
	}
	if _, err = os.Stat(recentWSDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("all-cleanup kept recent failed workspace")
	}
}

func TestStudioMCPExpanded(t *testing.T) {
	a := gitFixture(t)
	mustApply(t, a.projectOptions([]string{"mcp", "ac"}))

	// neon_queue with agents=2.
	var m rpcMessage
	agents2 := 2
	m.Params.Name = "neon_queue"
	m.Params.Arguments.Project = a.project
	m.Params.Arguments.Task = "mcp task"
	m.Params.Arguments.Agents = &agents2
	out, err := a.callToolWith(m, nil, nil)
	mustApply(t, err)
	id := strings.TrimPrefix(out, "Sıraya eklendi • ")

	// neon_queue_edit preserves Agents when nil, and neon_queue_move reorders.
	m = rpcMessage{}
	m.Params.Name = "neon_queue_edit"
	m.Params.Arguments.Project = a.project
	m.Params.Arguments.ID = id
	m.Params.Arguments.Task = "mcp edited"
	_, err = a.callToolWith(m, nil, nil)
	mustApply(t, err)
	id2, err := a.addTask("second mcp task")
	mustApply(t, err)
	m = rpcMessage{}
	m.Params.Name = "neon_queue_move"
	m.Params.Arguments.Project = a.project
	m.Params.Arguments.ID = id2
	m.Params.Arguments.Direction = "one"
	_, err = a.callToolWith(m, nil, nil)
	mustApply(t, err)
	if b, e := a.view(); e != nil || b.Tasks[0].ID != id2 {
		t.Fatalf("neon_queue_move failed: %+v %v", b.Tasks, e)
	}

	// neon_task_detail.
	m = rpcMessage{}
	m.Params.Name = "neon_task_detail"
	m.Params.Arguments.Project = a.project
	m.Params.Arguments.ID = id
	detailRaw, err := a.callToolWith(m, nil, nil)
	mustApply(t, err)
	var detail map[string]any
	mustApply(t, json.Unmarshal([]byte(detailRaw), &detail))
	if detail["id"] != id || detail["agents"] != float64(2) || detail["Owner"] != nil || detail["Workspace"] != nil {
		t.Fatalf("unexpected detail: %v", detail)
	}
	m.Params.Arguments.ID = "../bad"
	if _, err = a.callToolWith(m, nil, nil); err == nil {
		t.Fatal("accepted bad task ID")
	}

	// neon_task_diff returns sanitized patch.
	head, err := gitText(a.project, "rev-parse", "HEAD")
	mustApply(t, err)
	mustApply(t, savePrivate(a.patchFile(id), verifiedPatch{Patch: []byte("diff --git a/a.go b/a.go\n@@ -1 +1 @@\n+ok\n"), Base: head, Head: head, Files: []string{"a.go"}, After: []string{""}}))
	m = rpcMessage{}
	m.Params.Name = "neon_task_diff"
	m.Params.Arguments.Project = a.project
	m.Params.Arguments.ID = id
	diffRaw, err := a.callToolWith(m, nil, nil)
	mustApply(t, err)
	if !strings.Contains(diffRaw, "+ok") {
		t.Fatalf("unexpected neon_task_diff: %s", diffRaw)
	}

	// neon_memory add/list/secret rejection.
	m = rpcMessage{}
	m.Params.Name = "neon_memory"
	m.Params.Arguments.Project = a.project
	m.Params.Arguments.Action = "add"
	m.Params.Arguments.Kind = "karar"
	m.Params.Arguments.Text = "API uses UTC"
	_, err = a.callToolWith(m, nil, nil)
	mustApply(t, err)
	m.Params.Arguments.Text = "token=abcdef"
	if _, err = a.callToolWith(m, nil, nil); err == nil {
		t.Fatal("accepted secret memory note")
	}
	m.Params.Arguments.Action = "list"
	memList, err := a.callToolWith(m, nil, nil)
	if err != nil || !strings.Contains(memList, "API uses UTC") {
		t.Fatal(memList, err)
	}

	// neon_quota and neon_doctor never expose email or fingerprint.
	m = rpcMessage{}
	m.Params.Name = "neon_quota"
	m.Params.Arguments.Project = a.project
	const secretEmail = "private.user@example.invalid"
	mustApply(t, a.register(1, secretEmail))
	half := 0.5
	qRaw, err := a.callToolWith(m, func(n int, model string) Account {
		if n != 1 {
			return Account{slot: n, err: errSignedOut}
		}
		return Account{slot: 1, name: secretEmail, q: Quota{Short: &Bucket{Fraction: &half}, Weekly: &Bucket{Fraction: &half}}}
	}, nil)
	mustApply(t, err)
	if strings.Contains(qRaw, secretEmail) || strings.Contains(qRaw, fingerprint(secretEmail)) || !strings.Contains(qRaw, `"short_pct":50`) {
		t.Fatalf("unexpected quota payload: %s", qRaw)
	}
	m = rpcMessage{}
	m.Params.Name = "neon_doctor"
	m.Params.Arguments.Project = a.project
	docRaw, err := a.callToolWith(m, nil, nil)
	mustApply(t, err)
	if strings.Contains(docRaw, secretEmail) || !strings.Contains(docRaw, currentVersion) {
		t.Fatalf("unexpected neon_doctor payload: %s", docRaw)
	}

	// neon_review clean, dirty, and blocked.
	m = rpcMessage{}
	m.Params.Name = "neon_review"
	m.Params.Arguments.Project = a.project
	rev, err := a.callToolWith(m, nil, func(w *App, role, task string) (string, error) {
		t.Fatal("reviewer called on clean tree")
		return "", nil
	})
	if err != nil || !strings.Contains(rev, "incelenecek değişiklik yok") || !strings.Contains(rev, `"approved":null`) {
		t.Fatal(rev, err)
	}
	mustApply(t, os.WriteFile(filepath.Join(a.project, "base.txt"), []byte("changed\n"), 0600))
	rev, err = a.callToolWith(m, nil, func(w *App, role, task string) (string, error) {
		return `{"approved":true,"report":"looks clean"}`, nil
	})
	if err != nil || !strings.Contains(rev, "looks clean") {
		t.Fatal(rev, err)
	}
	mustApply(t, a.projectOptions([]string{"otomasyon", "kapat"}))
	if _, err = a.callToolWith(m, nil, nil); err == nil {
		t.Fatal("allowed review on blocked project")
	}
	mustApply(t, a.projectOptions([]string{"otomasyon", "ac"}))

	// neon_queue with branch=true, neon_branches, and neon_report.
	m = rpcMessage{}
	branchTrue := true
	m.Params.Name = "neon_queue"
	m.Params.Arguments.Project = a.project
	m.Params.Arguments.Task = "branch via mcp"
	m.Params.Arguments.Branch = &branchTrue
	bOut, err := a.callToolWith(m, nil, nil)
	mustApply(t, err)
	bID := strings.TrimPrefix(bOut, "Sıraya eklendi • ")
	bNow, err := a.view()
	mustApply(t, err)
	if !bNow.find(bID).BranchOnly {
		t.Fatal("neon_queue did not set BranchOnly")
	}

	m = rpcMessage{}
	m.Params.Name = "neon_branches"
	m.Params.Arguments.Project = a.project
	brRaw, err := a.callToolWith(m, nil, nil)
	mustApply(t, err)
	if !strings.Contains(brRaw, `"branches"`) {
		t.Fatalf("unexpected neon_branches payload: %s", brRaw)
	}

	m = rpcMessage{}
	m.Params.Name = "neon_report"
	m.Params.Arguments.Project = a.project
	repRaw, err := a.callToolWith(m, nil, nil)
	mustApply(t, err)
	if strings.Contains(repRaw, secretEmail) || !strings.Contains(repRaw, currentVersion) || !strings.Contains(repRaw, `"markdown"`) {
		t.Fatalf("unexpected neon_report payload: %s", repRaw)
	}

	// tools/list includes all 13 tools.
	var outBuf bytes.Buffer
	mustApply(t, a.serveMCP(strings.NewReader(`{"jsonrpc":"2.0","method":"tools/list","id":1}`+"\n"), &outBuf))
	for _, name := range []string{"neon_status", "neon_queue", "neon_queue_edit", "neon_queue_move", "neon_task_detail", "neon_task_diff", "neon_branches", "neon_report", "neon_doctor", "neon_memory", "neon_quota", "neon_review", "neon_project_map"} {
		if !strings.Contains(outBuf.String(), name) {
			t.Fatalf("missing tool %s in %s", name, outBuf.String())
		}
	}
}

func TestSplitDiffChunksAndTaskDiff(t *testing.T) {
	fileA := "diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1 +1 @@\n-old\n+" + strings.Repeat("a", 40) + "\n"
	fileB := "diff --git a/b.txt b/b.txt\n--- a/b.txt\n+++ b/b.txt\n@@ -1 +1 @@\n-old\n+" + strings.Repeat("b", 40) + "\n"
	chunks := splitDiffChunks([]byte(fileA+fileB), len(fileA)+10)
	if len(chunks) != 2 || !strings.HasPrefix(string(chunks[0]), "diff --git a/a.txt") || !strings.HasPrefix(string(chunks[1]), "diff --git a/b.txt") {
		t.Fatalf("expected clean file-boundary split, got %d chunks", len(chunks))
	}

	header := "diff --git a/big.txt b/big.txt\n--- a/big.txt\n+++ b/big.txt\n"
	hunk1 := "@@ -1,2 +1,2 @@\n-a\n+" + strings.Repeat("1", 40) + "\n"
	hunk2 := "@@ -10,2 +10,2 @@\n-b\n+" + strings.Repeat("2", 40) + "\n"
	hChunks := splitDiffChunks([]byte(header+hunk1+hunk2), len(header)+len(hunk1)+10)
	if len(hChunks) != 2 || !strings.HasPrefix(string(hChunks[1]), header) || !strings.Contains(string(hChunks[1]), "@@ -10,2 +10,2 @@") {
		t.Fatalf("expected hunk-boundary split with repeated header, got %d chunks", len(hChunks))
	}

	hugeHunk := header + "@@ -1 +1 @@\n+" + strings.Repeat("x", 150) + "\n"
	oversized := splitDiffChunks([]byte(hugeHunk), 80)
	if len(oversized) < 2 {
		t.Fatalf("expected oversized hunk split, got %d chunks", len(oversized))
	}

	raw := "diff --git a/bin.png b/bin.png\nGIT binary patch\nliteral 123\nSECRET_BIN_DATA\ndiff --git a/c.txt b/c.txt\n@@ -1 +1 @@\n+ok\x07\x1bçşğ\n"
	cleaned, truncated := sanitizePatchText([]byte(raw), 0)
	if truncated || strings.Contains(cleaned, "SECRET_BIN_DATA") || !strings.Contains(cleaned, "(ikili dosya değişikliği)") || strings.ContainsAny(cleaned, "\x07\x1b") || !strings.Contains(cleaned, "+okçşğ") {
		t.Fatalf("bad sanitizePatchText: truncated=%v text=%q", truncated, cleaned)
	}
	cut, truncated := sanitizePatchText([]byte(strings.Repeat("şğü\n", 20)), 25)
	if !truncated || len(cut) > 25 || !strings.HasSuffix(cut, "\n") {
		t.Fatalf("bad truncation: truncated=%v len=%d text=%q", truncated, len(cut), cut)
	}

	a := gitFixture(t)
	id, err := a.addTask("diff view")
	mustApply(t, err)
	head, err := gitText(a.project, "rev-parse", "HEAD")
	mustApply(t, err)
	mustApply(t, savePrivate(a.patchFile(id), verifiedPatch{
		Patch: []byte(raw),
		Base:  head,
		Head:  head,
		Files: []string{"bin.png", "c.txt"},
		After: []string{"", ""},
	}))
	pv, err := a.taskDiff(id)
	mustApply(t, err)
	if len(pv.Files) != 2 || strings.Contains(pv.Patch, "SECRET_BIN_DATA") || !strings.Contains(pv.Patch, "(ikili dosya değişikliği)") {
		t.Fatalf("unexpected taskDiff: %+v", pv)
	}
	if _, err = a.taskDiff("../bad"); err == nil {
		t.Fatal("accepted invalid task ID")
	}
}

func TestPlannerFileOwnership(t *testing.T) {
	norm, digests, err := validatePlanScopes(2, [][]string{{"ui/app.js"}, {"api"}})
	if err != nil || len(norm) != 2 || len(digests) != 2 || norm[0][0] != "ui/app.js" || norm[1][0] != "api" {
		t.Fatalf("valid scopes failed: %v %v %v", norm, digests, err)
	}
	if _, _, err = validatePlanScopes(2, [][]string{{"src"}, {"src/sub/a.go"}}); err == nil {
		t.Fatal("accepted overlapping directory/file scope")
	}
	for _, bad := range []string{"../x", ".env", "a/.git/config"} {
		if _, _, err = validatePlanScopes(2, [][]string{{bad}, {"ok.go"}}); err == nil {
			t.Fatalf("accepted unsafe scope %q", bad)
		}
	}

	a := gitFixture(t)
	a.allowedScope = []string{scopeDigest("src")}
	stop, err := a.startJob("swarm", "")
	mustApply(t, err)
	defer stop()
	hubRaw, err := os.ReadFile(filepath.Join(a.root, "hub.json"))
	mustApply(t, err)
	if strings.Contains(string(hubRaw), `"src"`) {
		t.Fatalf("plaintext scope leaked into hub.json: %s", string(hubRaw))
	}
	mustApply(t, a.claimFile(filepath.Join(a.cwd, "src", "ok.go")))
	if err = a.claimFile(filepath.Join(a.cwd, "other.go")); err == nil {
		t.Fatal("claimFile allowed out-of-scope file")
	}
	stop()

	// Overlapping planner scopes abort before agent-1 worktree is created.
	b := gitFixture(t)
	swarmRoot := filepath.Join(b.root, "swarm")
	err = b.swarmWithAgents([]string{"two files"}, 2, func(w *App, role, task string) (string, error) {
		if role == "plan" {
			return `{"tasks":["one","two"],"files":[["src"],["src/a.txt"]]}`, nil
		}
		return "", errors.New("worker must not run on overlapping scopes")
	}, verifyCombined)
	if err == nil || !strings.Contains(err.Error(), "çakışan") {
		t.Fatalf("expected overlapping scope error, got %v", err)
	}
	if entries, _ := filepath.Glob(filepath.Join(swarmRoot, "*", "agent-1")); len(entries) > 0 {
		t.Fatalf("created worker worktree on overlapping scopes: %v", entries)
	}

	// Worker editing outside its assigned scope is rejected post-collectPatch.
	c := gitFixture(t)
	err = c.swarmWithAgents([]string{"scoped edit"}, 2, func(w *App, role, task string) (string, error) {
		if role == "plan" {
			return `{"tasks":["one","two"],"files":[["allowed.txt"],["second.txt"]]}`, nil
		}
		if filepath.Base(w.cwd) == "agent-1" {
			return "ok", os.WriteFile(filepath.Join(w.cwd, "other.txt"), []byte("nope\n"), 0600)
		}
		return "ok", nil
	}, verifyCombined)
	if err == nil || !strings.Contains(err.Error(), "kapsamı dışına") {
		t.Fatalf("expected out-of-scope patch error, got %v", err)
	}
}

func TestQueueEditAndReorder(t *testing.T) {
	a := gitFixture(t)
	id1, err := a.addTaskWithAgents("task one", 1)
	mustApply(t, err)
	id2, err := a.addTaskWithAgents("task two", 2)
	mustApply(t, err)
	id3, err := a.addTaskWithAgents("task three", 3)
	mustApply(t, err)

	mustApply(t, a.editTask(id2, "updated two", -1))
	b, err := a.view()
	mustApply(t, err)
	if t2 := b.find(id2); t2 == nil || t2.Task != "updated two" || t2.Agents != 2 {
		t.Fatalf("editTask did not preserve agents: %+v", t2)
	}
	mustApply(t, a.editTask(id2, "updated again", 3))
	b, err = a.view()
	mustApply(t, err)
	if t2 := b.find(id2); t2 == nil || t2.Task != "updated again" || t2.Agents != 3 {
		t.Fatalf("editTask did not update agents: %+v", t2)
	}

	mustApply(t, a.queue([]string{"duzenle", id1, "cli", "edited"}))
	b, err = a.view()
	mustApply(t, err)
	if t1 := b.find(id1); t1 == nil || t1.Task != "cli edited" || t1.Agents != 1 {
		t.Fatalf("queue duzenle did not preserve agents: %+v", t1)
	}
	mustApply(t, a.queue([]string{"duzenle", id1, "--ajan", "2", "cli", "edited", "2"}))
	b, err = a.view()
	mustApply(t, err)
	if t1 := b.find(id1); t1 == nil || t1.Task != "cli edited 2" || t1.Agents != 2 {
		t.Fatalf("queue duzenle --ajan failed: %+v", t1)
	}

	order := func() []string {
		t.Helper()
		view, e := a.view()
		mustApply(t, e)
		out := make([]string, len(view.Tasks))
		for i, item := range view.Tasks {
			out[i] = item.ID
		}
		return out
	}
	mustApply(t, a.moveTask(id2, "one"))
	if got := order(); got[0] != id2 || got[1] != id1 || got[2] != id3 {
		t.Fatalf("one failed: %v", got)
	}
	mustApply(t, a.moveTask(id2, "sonraya"))
	if got := order(); got[0] != id1 || got[1] != id2 || got[2] != id3 {
		t.Fatalf("sonraya failed: %v", got)
	}
	mustApply(t, a.moveTask(id3, "basa"))
	if got := order(); got[0] != id3 || got[1] != id1 || got[2] != id2 {
		t.Fatalf("basa failed: %v", got)
	}
	mustApply(t, a.moveTask(id3, "sona"))
	if got := order(); got[0] != id1 || got[1] != id2 || got[2] != id3 {
		t.Fatalf("sona failed: %v", got)
	}

	mustApply(t, a.queue([]string{"iptal", id3}))
	if err = a.moveTask(id3, "one"); err == nil {
		t.Fatal("moved canceled task")
	}
	if err = a.editTask(id3, "nope", -1); err == nil {
		t.Fatal("edited canceled task")
	}
}

func TestSecretFilterPrecision(t *testing.T) {
	for _, safe := range []string{
		"Tercih: @scope/paket ve @vitest/coverage-v8 kullan",
		"Karar: InternationalizationConfigurationManagerFactory sinifi",
	} {
		if hasSecret(safe) {
			t.Errorf("false positive for %q", safe)
		}
	}
	for _, secret := range []string{
		"user@example.com",
		"token=abc",
		"api_key: xyz",
		"https://example.com",
		"AbcdEfghIjklMnopQrstUvwxYz0123456789",
	} {
		if !hasSecret(secret) {
			t.Errorf("missed secret %q", secret)
		}
	}
}

func TestDetectChecksMonorepo(t *testing.T) {
	root := t.TempDir()
	mustApply(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/test\n"), 0600))
	for _, sub := range []string{"panel", "web", "backend", "api", "client"} {
		mustApply(t, os.MkdirAll(filepath.Join(root, sub), 0700))
	}
	// panel uses pnpm-lock.yaml, web uses yarn.lock, backend uses python unittest, api uses csproj, client uses npm.
	mustApply(t, os.WriteFile(filepath.Join(root, "panel", "package.json"), []byte(`{"scripts":{"test":"node --test"}}`), 0600))
	mustApply(t, os.WriteFile(filepath.Join(root, "panel", "pnpm-lock.yaml"), []byte("lockfileVersion: 9\n"), 0600))
	mustApply(t, os.WriteFile(filepath.Join(root, "web", "package.json"), []byte(`{"scripts":{"test":"vitest"}}`), 0600))
	mustApply(t, os.WriteFile(filepath.Join(root, "web", "yarn.lock"), []byte("# yarn\n"), 0600))
	mustApply(t, os.WriteFile(filepath.Join(root, "backend", "setup.py"), []byte(""), 0600))
	mustApply(t, os.MkdirAll(filepath.Join(root, "backend", "tests"), 0700))
	mustApply(t, os.WriteFile(filepath.Join(root, "api", "Service.csproj"), []byte("<Project/>"), 0600))
	mustApply(t, os.WriteFile(filepath.Join(root, "client", "package.json"), []byte(`{"scripts":{"test":"jest"}}`), 0600))

	fakeLook := func(name string) (string, error) {
		switch name {
		case "pnpm.cmd":
			return `C:\tools\pnpm.cmd`, nil
		case "yarn.cmd":
			return `C:\tools\yarn.cmd`, nil
		case "npm.cmd":
			return `C:\tools\npm.cmd`, nil
		}
		return "", errors.New("not found")
	}
	cmds, err := detectChecksWith(root, fakeLook)
	mustApply(t, err)
	if len(cmds) != 6 {
		t.Fatalf("expected 6 monorepo checks, got %d: %+v", len(cmds), cmds)
	}
	if cmds[0].Argv[0] != "go" ||
		cmds[1].Argv[0] != `C:\tools\pnpm.cmd` ||
		cmds[2].Argv[0] != `C:\tools\yarn.cmd` ||
		cmds[3].Argv[0] != "python" || cmds[3].Argv[2] != "unittest" ||
		cmds[4].Argv[0] != "dotnet" ||
		cmds[5].Argv[0] != "node" {
		t.Fatalf("unexpected detected commands: %+v", cmds)
	}
}

func TestProjectProfileAndContinueOnError(t *testing.T) {
	a := gitFixture(t)
	mustApply(t, a.projectOptions([]string{"ajan", "2"}))
	mustApply(t, a.projectOptions([]string{"model", "high"}))
	mustApply(t, a.projectOptions([]string{"gorsel", "kapat"}))
	mustApply(t, a.projectOptions([]string{"devam", "ac"}))
	b, err := a.view()
	mustApply(t, err)
	if b.DefaultAgents != 2 || b.ModelTier != "high" || !b.NoVisual || !b.ContinueOnError {
		t.Fatalf("unexpected project options: %+v", b)
	}
	// First task fails, second task still runs when ContinueOnError is true.
	id1, err := a.addTask("fail first")
	mustApply(t, err)
	id2, err := a.addTask("succeed second")
	mustApply(t, err)
	calls := 0
	err = a.workQueue("", func(w *App, role, task string) (string, error) {
		if role == "plan" {
			return `{"tasks":["a","b"]}`, nil
		}
		if role == "review" {
			return `{"approved":true,"report":"ok"}`, nil
		}
		if strings.Contains(task, "fail first") {
			return "", errors.New("intentional fail")
		}
		if filepath.Base(w.cwd) == "agent-1" {
			calls++
			return "ok", os.WriteFile(filepath.Join(w.cwd, "second.txt"), []byte("ok\n"), 0600)
		}
		return "ok", nil
	}, verifyCombined)
	if err == nil {
		t.Fatal("expected last error from failed task")
	}
	b, err = a.view()
	mustApply(t, err)
	if b.find(id1).Phase != "başarısız" || b.find(id2).Phase != "tamamlandı" || calls != 1 {
		t.Fatalf("ContinueOnError did not run second task: id1=%s id2=%s calls=%d", b.find(id1).Phase, b.find(id2).Phase, calls)
	}
	n, err := a.pruneTasks()
	mustApply(t, err)
	if n != 2 {
		t.Fatalf("expected 2 pruned tasks, got %d", n)
	}
}

func TestIsolatedBranchMode(t *testing.T) {
	want, branch, rest, err := parseAutoFlags([]string{"--dal", "--ajan", "1", "branch task"})
	if err != nil || !branch || want != 1 || len(rest) != 1 || rest[0] != "branch task" {
		t.Fatalf("parseAutoFlags failed: want=%d branch=%v rest=%v err=%v", want, branch, rest, err)
	}
	a := gitFixture(t)
	id, err := a.addTaskWithOptions("create feature branch", 1, true)
	mustApply(t, err)
	err = a.workQueue(id, func(w *App, role, task string) (string, error) {
		if role == "review" {
			return `{"approved":true,"report":"ok"}`, nil
		}
		return "ok", os.WriteFile(filepath.Join(w.cwd, "branch_only.txt"), []byte("hello branch\n"), 0600)
	}, verifyCombined)
	mustApply(t, err)
	if _, statErr := os.Stat(filepath.Join(a.project, "branch_only.txt")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatal("branch mode modified working tree")
	}
	b, err := a.view()
	mustApply(t, err)
	item := b.find(id)
	if item == nil || item.Phase != "tamamlandı" || item.Branch != "neon/"+id {
		t.Fatalf("unexpected branch task state: %+v", item)
	}
	out, err := gitText(a.project, "show", item.Branch+":branch_only.txt")
	mustApply(t, err)
	if out != "hello branch" {
		t.Fatalf("unexpected file content on branch: %q", out)
	}
	if err = a.undo(id); err == nil {
		t.Fatal("allowed undo on branch-only task")
	}
}

func TestDoctorDiagnostics(t *testing.T) {
	a := gitFixture(t)
	const secret = "doctor.secret@example.invalid"
	mustApply(t, a.register(1, secret))
	badHook := filepath.Join(a.home(1), ".gemini", "config", "hooks.json")
	mustApply(t, os.MkdirAll(filepath.Dir(badHook), 0700))
	mustApply(t, os.WriteFile(badHook, []byte("{bad"), 0600))
	rep := a.diagnose()
	if rep.Version != currentVersion || len(rep.Checks) == 0 {
		t.Fatalf("unexpected doctorReport: %+v", rep)
	}
	foundHookWarn := false
	for _, c := range rep.Checks {
		if strings.Contains(c.Detail, secret) {
			t.Fatalf("doctor leaked email in %s: %s", c.ID, c.Detail)
		}
		if c.ID == "hooks" && c.Status == "warn" {
			foundHookWarn = true
		}
	}
	if !foundHookWarn {
		t.Fatalf("expected hook warn for malformed hooks.json: %+v", rep.Checks)
	}
}

func TestBranchLifecycleApplyAndDelete(t *testing.T) {
	for _, bad := range []string{"main", "master", "../foo", "--force", "neon/not-valid", "refs/heads/main"} {
		if _, _, err := validNeonBranch(bad); err == nil {
			t.Fatalf("validNeonBranch accepted %q", bad)
		}
	}
	a := gitFixture(t)
	id, err := a.addTaskWithOptions("dal uygula testi", 1, true)
	mustApply(t, err)
	err = a.workQueue(id, func(w *App, role, task string) (string, error) {
		if role == "review" {
			return `{"approved":true,"report":"ok"}`, nil
		}
		return "ok", os.WriteFile(filepath.Join(w.cwd, "feature.txt"), []byte("from-branch\n"), 0600)
	}, verifyCombined)
	mustApply(t, err)

	branches, err := a.listBranches()
	mustApply(t, err)
	if len(branches) != 1 || branches[0].Name != "neon/"+id || branches[0].Applied {
		t.Fatalf("unexpected listBranches: %+v", branches)
	}

	// Dirty tracked file blocks applyBranch.
	mustApply(t, os.WriteFile(filepath.Join(a.project, "base.txt"), []byte("dirty\n"), 0600))
	if _, err = a.applyBranch(id); err == nil {
		t.Fatal("applyBranch ran on dirty tree")
	}
	_, err = gitText(a.project, "checkout", "--", "base.txt")
	mustApply(t, err)

	// Fast-forward apply succeeds cleanly.
	mode, err := a.applyBranch(id)
	mustApply(t, err)
	if mode != "ileri-sarma" {
		t.Fatalf("expected ileri-sarma, got %q", mode)
	}
	got, err := os.ReadFile(filepath.Join(a.project, "feature.txt"))
	mustApply(t, err)
	if strings.TrimSpace(string(got)) != "from-branch" {
		t.Fatalf("unexpected feature.txt: %q", string(got))
	}
	b, err := a.view()
	mustApply(t, err)
	if !b.find(id).BranchApplied {
		t.Fatal("BranchApplied not recorded")
	}

	// Delete branch marks BranchDeleted and removes ref.
	deleted, err := a.deleteBranch("neon/" + id)
	mustApply(t, err)
	if deleted != "neon/"+id {
		t.Fatalf("unexpected deleted name: %q", deleted)
	}
	b, err = a.view()
	mustApply(t, err)
	if !b.find(id).BranchDeleted {
		t.Fatal("BranchDeleted not recorded")
	}
	branches, err = a.listBranches()
	mustApply(t, err)
	if len(branches) != 0 {
		t.Fatalf("expected 0 branches after delete, got %+v", branches)
	}
}

func TestTaskTemplates(t *testing.T) {
	a := gitFixture(t)
	if err := a.saveTemplate("bad", "token=secret123", 1, false); err == nil {
		t.Fatal("saved template with secret")
	}
	mustApply(t, a.saveTemplate("Testler", "Eksik birim testlerini tamamla", 2, true))
	mustApply(t, a.saveTemplate("testler", "Tüm testleri gözden geçir", 1, true))
	b, err := a.view()
	mustApply(t, err)
	if len(b.Templates) != 1 || b.Templates[0].Agents != 1 || !b.Templates[0].BranchOnly || b.Templates[0].Task != "Tüm testleri gözden geçir" {
		t.Fatalf("template upsert mismatch: %+v", b.Templates)
	}
	id, err := a.queueTemplate("TESTLER")
	mustApply(t, err)
	b, err = a.view()
	mustApply(t, err)
	item := b.find(id)
	if item == nil || item.Agents != 1 || !item.BranchOnly || item.Task != "Tüm testleri gözden geçir" {
		t.Fatalf("queued template mismatch: %+v", item)
	}
	mustApply(t, a.deleteTemplate("testler"))
	b, err = a.view()
	mustApply(t, err)
	if len(b.Templates) != 0 {
		t.Fatalf("template not deleted: %+v", b.Templates)
	}
}

func TestSpecialistBreakdown(t *testing.T) {
	a := gitFixture(t)
	id, err := a.addTaskWithAgents("iki uzman işi", 2)
	mustApply(t, err)
	err = a.workQueue(id, func(w *App, role, task string) (string, error) {
		if role == "plan" {
			return `{"tasks":["kod yaz","test yaz"],"files":[["app.txt"],["app_test.txt"]]}`, nil
		}
		if role == "review" {
			return `{"approved":true,"report":"temiz"}`, nil
		}
		if filepath.Base(w.cwd) == "agent-1" {
			return "Uygulama tamamlandı", os.WriteFile(filepath.Join(w.cwd, "app.txt"), []byte("code\n"), 0600)
		}
		return "token=gizli-deger", os.WriteFile(filepath.Join(w.cwd, "app_test.txt"), []byte("test\n"), 0600)
	}, verifyCombined)
	mustApply(t, err)
	b, err := a.view()
	mustApply(t, err)
	item := b.find(id)
	if len(item.Specialists) != 2 {
		t.Fatalf("expected 2 specialists, got %+v", item.Specialists)
	}
	if item.Specialists[0].Role != "Uygulama" || item.Specialists[0].Summary != "Uygulama tamamlandı" || len(item.Specialists[0].Files) != 1 {
		t.Fatalf("unexpected specialist 0: %+v", item.Specialists[0])
	}
	if item.Specialists[1].Role != "Test" || item.Specialists[1].Summary != "" {
		t.Fatalf("expected secret summary redacted on specialist 1: %+v", item.Specialists[1])
	}
}

func TestDoctorRepairHooksAndFix(t *testing.T) {
	a := gitFixture(t)
	// Slot 1: corrupt JSON -> backed up and removed.
	p1 := filepath.Join(a.home(1), ".gemini", "config", "hooks.json")
	mustApply(t, os.MkdirAll(filepath.Dir(p1), 0700))
	mustApply(t, os.WriteFile(p1, []byte("{broken"), 0600))
	// Slot 2: conflicting neon-agy-stop + valid user hook -> preserve user hook only.
	p2 := filepath.Join(a.home(2), ".gemini", "config", "hooks.json")
	mustApply(t, os.MkdirAll(filepath.Dir(p2), 0700))
	mustApply(t, os.WriteFile(p2, []byte(`{"neon-agy-stop":{"Stop":[]},"custom-user":{"Stop":[]}}`), 0600))

	res, err := a.doctorFix("hooks")
	mustApply(t, err)
	if len(res.Actions) == 0 {
		t.Fatal("expected hook repair action")
	}
	if _, err = os.Stat(p1); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("corrupt hooks.json not removed")
	}
	baks, _ := filepath.Glob(p1 + ".*.bak")
	if len(baks) != 1 {
		t.Fatalf("expected backup file for corrupt hooks.json, got %v", baks)
	}
	raw2, err := os.ReadFile(p2)
	mustApply(t, err)
	if strings.Contains(string(raw2), "neon-agy-stop") || !strings.Contains(string(raw2), "custom-user") {
		t.Fatalf("unexpected repaired slot 2 hooks.json: %s", string(raw2))
	}
	for _, c := range res.Report.Checks {
		if c.ID == "hooks" && c.Status != "ok" {
			t.Fatalf("hooks still warning after repair: %+v", c)
		}
	}
}

func TestProjectReportAndDailyStats(t *testing.T) {
	a := gitFixture(t)
	now := time.Date(2026, 12, 27, 14, 0, 0, 0, time.Local)
	a.recordDailyAt("done", 15000, now.AddDate(0, 0, -10)) // pruned
	a.recordDailyAt("done", 25000, now.AddDate(0, 0, -2))
	a.recordDailyAt("switched", 0, now)
	a.recordDailyAt("failed", 5000, now)

	id, err := a.addTask("rapor testi")
	mustApply(t, err)
	mustApply(t, a.update(id, "tamamlandı", func(item *taskItem) {
		item.Phase = "tamamlandı"
		item.Model = "gemini-pro"
		item.Files = []string{"a.go"}
		item.Started = 1000
		item.Finished = 21000
	}))

	rep, err := a.buildReport(now)
	mustApply(t, err)
	if len(rep.Daily) != 7 || rep.Daily[4].Done != 1 || rep.Daily[6].Switches != 1 || rep.Daily[6].Failed != 1 {
		t.Fatalf("unexpected 7-day stats: %+v", rep.Daily)
	}
	if rep.Tasks.Done != 1 || rep.Tasks.AvgDurationMs != 20000 || rep.Tasks.Models["gemini-pro"] != 1 {
		t.Fatalf("unexpected task report summary: %+v", rep.Tasks)
	}
	if !strings.Contains(rep.Markdown, "## Neon Raporu") || !strings.Contains(rep.Markdown, "gemini-pro") {
		t.Fatalf("unexpected markdown: %s", rep.Markdown)
	}
}

func TestStrictCheckProfileAndSHA256(t *testing.T) {
	root := t.TempDir()
	mustApply(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/strict\n"), 0600))
	mustApply(t, os.WriteFile(filepath.Join(root, "Cargo.toml"), []byte("[package]\nname=\"x\"\n"), 0600))
	mustApply(t, os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"scripts":{"typecheck":"tsc","lint":"eslint","test":"node --test"}}`), 0600))
	fakeLook := func(name string) (string, error) {
		if name == "npm.cmd" {
			return `C:\tools\npm.cmd`, nil
		}
		return "", errors.New("not found")
	}
	cmds, err := detectChecksWithProfile(root, "siki", fakeLook)
	mustApply(t, err)
	if len(cmds) != 7 {
		t.Fatalf("expected 7 strict commands (go vet/test, cargo clippy/test, npm typecheck/lint/test), got %d: %+v", len(cmds), cmds)
	}
	if cmds[0].Argv[1] != "vet" || cmds[2].Argv[1] != "clippy" {
		t.Fatalf("unexpected strict order: %+v", cmds)
	}

	// Release JSON & SHA-256 verification.
	next := nextTestVersion(t)
	tag := "v" + next
	name := "neon-" + next + "-windows-x64.zip"
	base := releasePage + "/download/" + tag + "/"
	asset := func(path string) object { return object{"name": path, "browser_download_url": base + path} }
	relJSON, err := json.Marshal(object{"tag_name": tag, "html_url": releasePage + "/tag/" + tag, "assets": []object{asset(name), asset(name + ".sha256")}})
	mustApply(t, err)
	info, ok := parseReleaseJSON(relJSON, 12345)
	if !ok || info.Version != next || !info.Newer || info.Asset == "" || info.SHA256URL == "" {
		t.Fatalf("parseReleaseJSON failed: %+v %v", info, ok)
	}
	pkg := filepath.Join(root, "neon-4.4.0-windows-x64.zip")
	mustApply(t, os.WriteFile(pkg, []byte("hello"), 0600))
	const helloSHA = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
	shaBytes := []byte(helloSHA + "  neon-4.4.0-windows-x64.zip\n")
	parsed, err := parseSHA256File(shaBytes, pkg)
	mustApply(t, err)
	if parsed != helloSHA {
		t.Fatalf("parseSHA256File mismatch: %q", parsed)
	}
	actual, match, err := verifyFileSHA256(pkg, parsed)
	mustApply(t, err)
	if !match || actual != helloSHA {
		t.Fatalf("verifyFileSHA256 mismatch: actual=%q match=%v", actual, match)
	}
	_, match, err = verifyFileSHA256(pkg, strings.Repeat("0", 64))
	mustApply(t, err)
	if match {
		t.Fatal("matched wrong SHA-256")
	}
}

func TestQueuedMCPDetailShowsIsolatedBranchIntent(t *testing.T) {
	a := gitFixture(t)
	mustApply(t, a.projectOptions([]string{"mcp", "ac"}))
	mustApply(t, a.projectOptions([]string{"butce", "4"}))
	for _, separate := range []bool{true, false} {
		id, err := a.addTaskWithOptions("private queue test prompt", 2, separate)
		mustApply(t, err)
		var m rpcMessage
		m.Params.Name = "neon_task_detail"
		m.Params.Arguments.Project, m.Params.Arguments.ID = a.project, id
		raw, err := a.callTool(m)
		mustApply(t, err)
		var detail struct {
			Isolated *bool  `json:"branch_only"`
			Branch   string `json:"branch"`
			Limit    int    `json:"call_limit"`
		}
		mustApply(t, json.Unmarshal([]byte(raw), &detail))
		if detail.Isolated == nil || *detail.Isolated != separate || detail.Branch != "" || detail.Limit != 4 || strings.Contains(raw, "private queue") {
			t.Fatal("missing branch selection or unexpected disclosure on an unstarted task")
		}
	}
}

func nextTestVersion(t *testing.T) string {
	t.Helper()
	var major, minor, patch int
	if n, e := fmt.Sscanf(currentVersion, "%d.%d.%d", &major, &minor, &patch); e != nil || n != 3 {
		t.Fatal(currentVersion)
	}
	return fmt.Sprintf("%d.%d.%d", major, minor, patch+1)
}
