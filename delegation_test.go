package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestMCPDelegationProtocol(t *testing.T) {
	a := gitFixture(t)
	tool := func(id int, method, tool string, args object) string {
		if args == nil {
			args = object{}
		}
		args["project"] = a.project
		raw, e := json.Marshal(object{"jsonrpc": "2.0", "id": id, "method": method, "params": object{"name": tool, "arguments": args}})
		mustApply(t, e)
		return string(raw) + "\n"
	}
	var output bytes.Buffer
	mustApply(t, a.serveMCP(strings.NewReader(tool(1, "tools/list", "", nil)+tool(2, "tools/call", "neon_delegate", object{"task": "sample", "request_id": "req.123456"})+tool(3, "ping", "", nil)), &output))
	lines := strings.Split(strings.TrimSpace(output.String()), "\n")
	if len(lines) == 3 && strings.Contains(lines[1], `"id":3`) {
		lines[1], lines[2] = lines[2], lines[1]
	}
	if len(lines) != 3 || !strings.Contains(lines[1], "\"isError\":true") || !strings.Contains(lines[2], "\"id\":3") {
		t.Fatal("expected isolated requests, disabled project rejection, and ping")
	}
	var response struct {
		Result struct {
			Tools []struct {
				Name        string
				InputSchema struct{ Required []string }
			}
		}
	}
	mustApply(t, json.Unmarshal([]byte(lines[0]), &response))
	for _, n := range []string{"neon_delegate", "neon_wait", "neon_revise", "neon_cancel", "neon_queue"} {
		found := false
		for _, x := range response.Result.Tools {
			if x.Name == n && (len(x.InputSchema.Required) > 1 || n == "neon_wait") {
				found = true
			}
		}
		if !found {
			t.Errorf("missing tool contract: %s", n)
		}
	}
}

func allowDelegate(t *testing.T, a *App) {
	t.Helper()
	mustApply(t, a.alter(func(b *board) error { b.AllowMCP = true; return nil }))
}
func submitTest(t *testing.T, a *App, args toolArgs) string {
	t.Helper()
	id, err := a.acceptDelegation(args, func(string) error { return nil })
	mustApply(t, err)
	return id
}
func TestDelegationCanOnlyStartASingleApprovedTask(t *testing.T) {
	a := gitFixture(t)
	args := toolArgs{Task: "implement", RequestID: "client.1234"}
	var launches atomic.Int32
	launch := func(string) error { launches.Add(1); return nil }
	if _, e := a.acceptDelegation(args, launch); e == nil {
		t.Fatal("disabled")
	}
	allowDelegate(t, a)
	old, e := a.addTask("not requested")
	mustApply(t, e)
	for _, bad := range []toolArgs{{Task: "missing key"}, {Task: "", RequestID: "noprompt"}, {Task: "bad", RequestID: "../unsafe"}, {Task: "bad", RequestID: "too-high", MaxCalls: 201}, {Task: "bad", RequestID: "negative", MaxCalls: -1}, {Task: "bad", RequestID: "noparent", ID: old}} {
		if _, e := a.acceptDelegation(bad, launch); e == nil {
			t.Fatal("accepted invalid arguments", bad)
		}
	}
	var wg sync.WaitGroup
	ids := make(chan string, 5)
	for range 5 {
		wg.Go(func() {
			id, e := a.acceptDelegation(args, launch)
			if e != nil {
				t.Error(e)
			}
			ids <- id
		})
	}
	wg.Wait()
	close(ids)
	id := <-ids
	for other := range ids {
		if other != id {
			t.Fatal("duplicated")
		}
	}
	args.Task = "changed"
	if _, e := a.acceptDelegation(args, launch); e == nil {
		t.Fatal("same key changed text")
	}
	if launches.Load() != 1 {
		t.Fatal(launches.Load())
	}
	b, e := a.view()
	mustApply(t, e)
	if len(b.Tasks) != 2 || b.find(old).Phase != "sırada" || !b.find(id).BranchOnly || len(nightCandidates(b, nightOptions{})) != 1 {
		t.Fatal("mixed queues")
	}
	if _, e := a.cancelDelegation(old); e == nil {
		t.Fatal("unrelated job canceled")
	}
	if _, e := a.cancelDelegation(id); e != nil {
		t.Fatal(e)
	}
	if e := a.runDelegation(id, nil, nil); e == nil {
		t.Fatal("canceled before start")
	}
	b, e = a.view()
	mustApply(t, e)
	if b.find(id).Phase != "iptal" || b.find(old).Phase != "sırada" {
		t.Fatal(b.Tasks)
	}
}

func TestDelegationAccountPreferencesRespectCooldownAndManual(t *testing.T) {
	a := boundTestApp(t)
	a.workerIndex = 3
	p := a.accountPool()
	job := &hubState{}
	job.Sessions = map[string]LiveSession{"unrelated": {Slot: 3}}
	result := a.route(&p, "gemini", job, Preferences{}, "worker", nil)
	if result.Next != 3 {
		t.Fatal(result)
	}
	p.remember(3, time.Now().Add(time.Hour))
	if a.route(&p, "gemini", job, Preferences{}, "worker", nil).Next == 3 {
		t.Fatal("ignored cooldown")
	}
	a.cfg.Manual = true
	a.cfg.Active = 2
	p = a.accountPool()
	if a.route(&p, "gemini", job, Preferences{}, "worker", nil).Next != 2 {
		t.Fatal("manual")
	}
}
func TestDelegationPlannerMayExecuteAndDelegate(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	original := gitValue(t, a.project, "rev-parse", "HEAD")
	n := 3
	id := submitTest(t, a, toolArgs{Task: "example", RequestID: "run.001", Agents: &n, MaxCalls: 5})
	s := &stepFixture{}
	agent := func(w *App, role, task string) (string, error) {
		if role == "plan" {
			if w.flow.model != "gemini-pro-orchestrator-neon" {
				return "", errors.New("wrong boss")
			}
			return `{"tasks":["alpha","beta","gamma"],"files":[["file-1.txt"],["file-2.txt"],["file-3.txt"]],"models":["helium","neon","helium"]}`, nil
		}
		expected := "gemini-pro-orchestrator-neon"
		if role == "swarm" && w.workerIndex != 2 {
			expected = "gemini-helium-high"
		}
		if w.flow.model != expected {
			return "", fmt.Errorf("incorrect worker model %s", w.flow.model)
		}
		return s.run(w, role, task)
	}
	mustApply(t, a.runDelegation(id, agent, verifyCombined))
	b, e := a.view()
	mustApply(t, e)
	done := b.find(id)
	if done.Phase != "tamamlandı" || done.ModelCalls != 5 || done.Branch == "" || done.ApprovedChunks != 1 {
		t.Fatal(done)
	}
	if head := gitValue(t, a.project, "rev-parse", "HEAD"); head != original {
		t.Fatal("touched user branch")
	}
	if e := a.runDelegation(id, agent, verifyCombined); e == nil {
		t.Fatal("replayed")
	}
	fix := submitTest(t, a, toolArgs{ID: id, Task: "improve alpha", RequestID: "fix.002", MaxCalls: 3})
	revision := func(w *App, role, task string) (string, error) {
		switch role {
		case "plan":
			return `{"tasks":["fix"],"files":[["file-1.txt"]],"models":["neon"]}`, nil
		case "swarm":
			if w.flow.model != "gemini-pro-orchestrator-neon" {
				return "", errors.New("incorrect boss model")
			}
			file := filepath.Join(w.cwd, "file-1.txt")
			raw, e := os.ReadFile(file)
			if e != nil || !strings.Contains(string(raw), "safely completed") {
				return "", errors.New("lost first pass")
			}
			return "fixed", os.WriteFile(file, []byte("corrected\n"), 0600)
		default:
			return s.run(w, role, task)
		}
	}
	mustApply(t, a.runDelegation(fix, revision, verifyCombined))
	b, e = a.view()
	mustApply(t, e)
	corrected := b.find(fix)
	if corrected.Branch == done.Branch || gitValue(t, a.project, "show", corrected.Branch+":file-1.txt") != "corrected" || gitValue(t, a.project, "show", corrected.Branch+":file-2.txt") != "safely completed file-2.txt" || gitValue(t, a.project, "show", done.Branch+":file-1.txt") != "safely completed file-1.txt" || gitValue(t, a.project, "status", "--porcelain") != "" {
		t.Fatal("bad follow-up")
	}
	patch, e := a.taskDiff(fix)
	mustApply(t, e)
	if len(patch.Files) != 3 {
		t.Fatal(patch)
	}
	var m rpcMessage
	m.Params.Name = "neon_wait"
	m.Params.Arguments = toolArgs{Project: a.project, ID: fix}
	value, e := a.callTool(m)
	mustApply(t, e)
	var status struct {
		ID, Branch    string
		Done, Success bool
	}
	mustApply(t, json.Unmarshal([]byte(value), &status))
	if !status.Done || !status.Success || status.ID != fix || status.Branch != corrected.Branch {
		t.Fatal(value)
	}
	gitValue(t, a.project, "update-ref", "refs/heads/"+corrected.Branch, original)
	if _, e := a.acceptDelegation(toolArgs{ID: fix, Task: "again", RequestID: "stale003"}, func(string) error { return nil }); e == nil {
		t.Fatal("published branch changed")
	}
}
func TestDelegationLimitRevocationAndLaunchFailure(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	_, e := a.acceptDelegation(toolArgs{RequestID: "oops.001", Task: "fail"}, func(string) error { return errors.New("spawn failed") })
	if e == nil {
		t.Fatal("silent launch failure")
	}
	b, e := a.view()
	mustApply(t, e)
	if b.Tasks[0].Phase != "başarısız" {
		t.Fatal("stuck")
	}
	id := submitTest(t, a, toolArgs{Task: "example", RequestID: "limit.01", MaxCalls: 1})
	s := &stepFixture{}
	agent := func(w *App, role, task string) (string, error) {
		if role == "plan" {
			return `{"tasks":["alpha"],"files":[["file-1.txt"]],"models":["neon"]}`, nil
		}
		return s.run(w, role, task)
	}
	if e = a.runDelegation(id, agent, nil); !errors.Is(e, errCallLimit) {
		t.Fatal(e)
	}
	b, e = a.view()
	mustApply(t, e)
	if b.find(id).ModelCalls != 1 || s.calls[0] != 0 {
		t.Fatal("limit ignored")
	}
	id = submitTest(t, a, toolArgs{Task: "example", RequestID: "revoke-01"})
	mustApply(t, a.alter(func(b *board) error { b.AllowMCP = false; return nil }))
	if e = a.runDelegation(id, agent, nil); e == nil {
		t.Fatal("revoked")
	}
}

func TestDelegationResumePreservesWorkAndLimit(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	id := submitTest(t, a, toolArgs{RequestID: "save.001", Task: "recover", MaxCalls: 6})
	s := &stepFixture{fail: 2}
	agent := func(w *App, role, task string) (string, error) {
		if role == "plan" {
			return `{"tasks":["alpha","beta","gamma"],"files":[["file-1.txt"],["file-2.txt"],["file-3.txt"]],"models":["helium","neon","helium"]}`, nil
		}
		return s.run(w, role, task)
	}
	if e := a.runDelegation(id, agent, verifyCombined); e == nil {
		t.Fatal("unexpected success")
	}
	count := 0
	launch := func(key string) error {
		if key != id {
			t.Fatal(key)
		}
		count++
		return nil
	}
	mustApply(t, a.resumeDelegation(id, "resume.01", 0, launch))
	mustApply(t, a.resumeDelegation(id, "resume.01", 0, launch))
	if count != 1 {
		t.Fatal(count)
	}
	s.fail = 0
	mustApply(t, a.runDelegation(id, agent, verifyCombined))
	b, e := a.view()
	mustApply(t, e)
	item := b.find(id)
	if item.Phase != "tamamlandı" || item.Branch == "" || item.ModelCalls != 6 || s.calls != [3]int{1, 2, 1} {
		t.Fatal(item, s.calls)
	}
	if a.resumeDelegation(id, "resume.02", 0, launch) == nil {
		t.Fatal("finished job replay")
	}
}
func TestMediaReportPagination(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	id := submitTest(t, a, toolArgs{RequestID: "pages.01", Task: "question", Mode: "consult"})
	answer := strings.Repeat("Öç🌍", 9000)
	mustApply(t, a.runDelegation(id, func(*App, string, string) (string, error) { return answer, nil }, nil))
	b, e := a.view()
	mustApply(t, e)
	raw, e := a.waitDelegation(id, 0)
	mustApply(t, e)
	if !strings.Contains(raw, "neon_read_report") {
		t.Fatal("missing page pointer")
	}
	var got string
	for next := 0; ; {
		page, e := readReport(&b, id, next)
		mustApply(t, e)
		var p struct {
			Text string
			Done bool
			Next int `json:"next_offset"`
		}
		mustApply(t, json.Unmarshal([]byte(page), &p))
		got += p.Text
		if p.Done {
			break
		}
		if p.Next <= next {
			t.Fatal("bad offset")
		}
		next = p.Next
	}
	if got != answer {
		t.Fatal("lossy pages")
	}
	b.AllowMCP = false
	if _, e := readReport(&b, id, 0); e == nil {
		t.Fatal("revoked")
	}
}
