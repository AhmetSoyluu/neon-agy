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
	if err == nil || repairs != 2 {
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
	if !newer("4.0.1") || newer("4.0.0") || newer("3.10.0") {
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
