package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

type jobListPayload struct {
	Jobs       []map[string]any `json:"jobs"`
	Shown      int              `json:"shown"`
	Total      int              `json:"total"`
	Unfinished int              `json:"unfinished"`
}

func decodeJobList(t *testing.T, raw string) jobListPayload {
	t.Helper()
	var out jobListPayload
	mustApply(t, json.Unmarshal([]byte(raw), &out))
	return out
}

func TestJobList(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)

	base := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC).UnixMilli()
	const (
		queueGoal = "private human queue goal"
		emailAddr = "alice@example.invalid"
		emailGoal = "notify " + emailAddr + " about build"
		safeErr   = "timeout waiting for worker"
	)

	codeDoneID := submitTest(t, a, toolArgs{
		Task:      "implement parser\nsecond line detail",
		RequestID: "code.done01",
	})
	consultFailID := submitTest(t, a, toolArgs{
		Task:      "review caching design",
		RequestID: "consult.01",
		Mode:      "consult",
	})
	queueID, err := a.addTask(queueGoal)
	mustApply(t, err)
	emailID := runID()
	mustApply(t, runGit(a.project, "branch", "neon/"+codeDoneID))
	researchRunID := submitTest(t, a, toolArgs{
		Task:      "compare retry strategies",
		RequestID: "research01",
		Mode:      "research",
	})

	// Populate distinct phases, timestamps and a tie on When to check newest-first ordering.
	mustApply(t, a.alter(func(b *board) error {
		code := b.find(codeDoneID)
		code.When = base + 1000
		code.Finished = base + 5000
		code.Phase = "tamamlandı"
		code.Branch = "neon/" + codeDoneID
		code.ModelCalls = 4
		code.Delegate.Requested = base + 1000
		code.Delegate.TestState = "passed"

		fail := b.find(consultFailID)
		fail.When = base + 2000
		fail.Finished = base + 6000
		fail.Phase = "başarısız"
		fail.Error = safeErr
		fail.Delegate.Requested = base + 2000

		q := b.find(queueID)
		q.When = base + 3000

		// Insert via alter because acceptDelegation rejects e-mail addresses on submission.
		emailTask := taskItem{
			ID:       emailID,
			Task:     emailGoal,
			Phase:    "tamamlandı",
			When:     base + 3000,
			Finished: base + 7000,
			Delegate: &delegation{
				Mode:      "consult",
				Key:       "email.done1",
				Report:    "done",
				Requested: base + 3000,
			},
		}
		run := b.find(researchRunID)
		run.When = base + 4000
		run.Phase = delegatePending
		run.Delegate.Requested = base + 4000

		// Place emailID after queueID so a tie on When puts emailID first.
		b.Tasks = []taskItem{*code, *fail, *q, emailTask, *run}
		return nil
	}))

	b, err := a.view()
	mustApply(t, err)

	// Default limit (0 -> 20) returns all five jobs newest first, ties broken by later index.
	raw, err := a.jobList(&b, 0, false)
	mustApply(t, err)
	if strings.Contains(raw, queueGoal) || strings.Contains(raw, emailAddr) || strings.Contains(raw, "notify alice") || strings.Contains(raw, "second line detail") {
		t.Fatalf("leaked hidden or multi-line goal text: %s", raw)
	}
	all := decodeJobList(t, raw)
	if all.Shown != 5 || all.Total != 5 || all.Unfinished != 2 || len(all.Jobs) != 5 {
		t.Fatalf("unexpected counts: %+v", all)
	}
	wantOrder := []string{researchRunID, emailID, queueID, consultFailID, codeDoneID}
	for i, wantID := range wantOrder {
		if all.Jobs[i]["id"] != wantID {
			t.Fatalf("order[%d] = %v, want %s (full: %s)", i, all.Jobs[i]["id"], wantID, raw)
		}
	}

	// Verify per-row kinds, completion, success, redaction and optional fields.
	runRow := all.Jobs[0]
	if runRow["kind"] != "research" || runRow["done"] != false || runRow["phase"] != delegatePending || runRow["goal"] != "compare retry strategies" {
		t.Fatalf("unexpected running row: %v", runRow)
	}
	if _, ok := runRow["success"]; ok {
		t.Fatalf("running job must not report success: %v", runRow)
	}
	if _, ok := runRow["finished"]; ok {
		t.Fatalf("running job must not report finished: %v", runRow)
	}
	if _, ok := runRow["test_state"]; ok {
		t.Fatalf("non-code job must not report test_state: %v", runRow)
	}

	emailRow := all.Jobs[1]
	if emailRow["kind"] != "consult" || emailRow["done"] != true || emailRow["success"] != true || emailRow["goal_hidden"] != true {
		t.Fatalf("unexpected email-goal row: %v", emailRow)
	}
	if _, ok := emailRow["goal"]; ok {
		t.Fatalf("hidden email goal key must be omitted: %v", emailRow)
	}

	queueRow := all.Jobs[2]
	wantQueueReq := time.UnixMilli(base + 3000).UTC().Format(time.RFC3339)
	if queueRow["kind"] != "queue" || queueRow["done"] != false || queueRow["phase"] != "sırada" || queueRow["goal_hidden"] != true || queueRow["requested"] != wantQueueReq {
		t.Fatalf("unexpected queue row: %v", queueRow)
	}
	if _, ok := queueRow["goal"]; ok {
		t.Fatalf("queue job goal must be omitted: %v", queueRow)
	}
	if _, ok := queueRow["success"]; ok {
		t.Fatalf("queue job must not report success: %v", queueRow)
	}

	failRow := all.Jobs[3]
	if failRow["kind"] != "consult" || failRow["done"] != true || failRow["success"] != false || failRow["error"] != safeErr || failRow["request_id"] != "consult.01" {
		t.Fatalf("unexpected failed row: %v", failRow)
	}

	codeRow := all.Jobs[4]
	wantCodeReq := time.UnixMilli(base + 1000).UTC().Format(time.RFC3339)
	wantCodeFin := time.UnixMilli(base + 5000).UTC().Format(time.RFC3339)
	if codeRow["kind"] != "code" || codeRow["done"] != true || codeRow["success"] != true || codeRow["goal"] != "implement parser" || codeRow["model_calls"] != float64(4) || codeRow["test_state"] != "passed" || codeRow["requested"] != wantCodeReq || codeRow["finished"] != wantCodeFin {
		t.Fatalf("unexpected completed code row: %v", codeRow)
	}

	// Explicit limit truncates shown while preserving total and unfinished.
	limRaw, err := a.jobList(&b, 2, false)
	mustApply(t, err)
	lim := decodeJobList(t, limRaw)
	if lim.Shown != 2 || lim.Total != 5 || lim.Unfinished != 2 || len(lim.Jobs) != 2 || lim.Jobs[0]["id"] != researchRunID || lim.Jobs[1]["id"] != emailID {
		t.Fatalf("unexpected limited result: %s", limRaw)
	}

	// Active filter keeps only unfinished jobs and adjusts total accordingly.
	actRaw, err := a.jobList(&b, 0, true)
	mustApply(t, err)
	act := decodeJobList(t, actRaw)
	if act.Shown != 2 || act.Total != 2 || act.Unfinished != 2 || len(act.Jobs) != 2 || act.Jobs[0]["id"] != researchRunID || act.Jobs[1]["id"] != queueID {
		t.Fatalf("unexpected active result: %s", actRaw)
	}

	// Rejected limits return an error.
	for _, bad := range []int{-1, 151} {
		if _, err := a.jobList(&b, bad, false); err == nil {
			t.Fatalf("accepted invalid limit %d", bad)
		}
	}

	// Exercise neon_status over MCP JSON-RPC with limit, active and an invalid limit.
	req := func(id int, args object) string {
		args["project"] = a.project
		line, e := json.Marshal(object{"jsonrpc": "2.0", "id": id, "method": "tools/call", "params": object{"name": "neon_status", "arguments": args}})
		mustApply(t, e)
		return string(line) + "\n"
	}
	var out bytes.Buffer
	mustApply(t, a.serveMCP(strings.NewReader(
		`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`+"\n"+
			req(2, object{"limit": 1, "active": true})+
			req(3, object{"limit": 151}),
	), &out))
	type mcpReply struct {
		ID     int `json:"id"`
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
			Tools []struct {
				Name        string `json:"name"`
				InputSchema struct {
					Properties map[string]any `json:"properties"`
				} `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	replies := map[int]mcpReply{}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var r mcpReply
		mustApply(t, json.Unmarshal([]byte(line), &r))
		replies[r.ID] = r
	}
	foundSpec := false
	for _, tool := range replies[1].Result.Tools {
		if tool.Name == "neon_status" {
			_, hasLimit := tool.InputSchema.Properties["limit"]
			_, hasActive := tool.InputSchema.Properties["active"]
			foundSpec = hasLimit && hasActive
		}
	}
	if !foundSpec {
		t.Fatalf("neon_status schema missing limit/active: %s", out.String())
	}
	if replies[2].Result.IsError || len(replies[2].Result.Content) == 0 {
		t.Fatalf("neon_status active call failed: %+v", replies[2])
	}
	mcpAct := decodeJobList(t, replies[2].Result.Content[0].Text)
	if mcpAct.Shown != 1 || mcpAct.Total != 2 || mcpAct.Unfinished != 2 || mcpAct.Jobs[0]["id"] != researchRunID {
		t.Fatalf("unexpected neon_status mcp output: %s", replies[2].Result.Content[0].Text)
	}
	if !replies[3].Result.IsError {
		t.Fatalf("expected error for limit=151: %+v", replies[3])
	}
}

func TestJobListEmptyAndRedactedError(t *testing.T) {
	a := gitFixture(t)
	empty := board{}
	raw, err := a.jobList(&empty, 0, false)
	mustApply(t, err)
	if !strings.Contains(raw, `"jobs":[]`) {
		t.Fatalf("empty board must serialize jobs as []: %s", raw)
	}
	got := decodeJobList(t, raw)
	if got.Shown != 0 || got.Total != 0 || got.Unfinished != 0 || got.Jobs == nil {
		t.Fatalf("unexpected empty payload: %+v", got)
	}

	const secretErr = "failed for bob@example.invalid"
	b := board{
		Tasks: []taskItem{
			{
				ID:       runID(),
				Task:     "send summary",
				Phase:    "başarısız",
				Error:    secretErr,
				When:     time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC).UnixMilli(),
				Finished: time.Date(2026, 12, 30, 12, 1, 0, 0, time.UTC).UnixMilli(),
				Delegate: &delegation{Mode: "consult", Key: "err.redact1"},
			},
		},
	}
	raw, err = a.jobList(&b, 10, false)
	mustApply(t, err)
	if strings.Contains(raw, "bob@example.invalid") {
		t.Fatalf("leaked e-mail from error field: %s", raw)
	}
	got = decodeJobList(t, raw)
	if len(got.Jobs) != 1 || got.Jobs[0]["success"] != false {
		t.Fatalf("unexpected redacted-error row: %s", raw)
	}
	if _, ok := got.Jobs[0]["error"]; ok {
		t.Fatalf("error containing e-mail must be omitted: %v", got.Jobs[0])
	}
}
