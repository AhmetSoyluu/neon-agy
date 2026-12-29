package main

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

func TestResearchKeepsVerifiedQuoteWithUnknownDate(t *testing.T) {
	w := webProof{searched: true, answer: `{"claims":[{"claim":"sample","url":"https://example.org/history","date":"2024-10-07","evidence":"published release notes"},{"claim":"invented","url":"https://example.org/wrong","date":"2024-10-07","evidence":"not present in document"},{"claim":"dead link","url":"https://example.org/dead","date":"","evidence":"unable to fetch"}]}`}
	result, err := w.verifySources(func(raw string) (string, error) {
		if strings.HasSuffix(raw, "dead") {
			return "", errSource
		}
		return "We published release notes today.", nil
	})
	if err != nil {
		t.Fatalf("valid quote lost: %v", err)
	}
	var r struct {
		Claims   []object
		Rejected []object
	}
	mustApply(t, json.Unmarshal([]byte(result), &r))
	if len(r.Claims) != 1 || len(r.Rejected) != 2 {
		t.Fatal(result)
	}
	if d, ok := r.Claims[0]["date"]; !ok || d != nil || r.Claims[0]["date_verified"] != false {
		t.Fatal(result)
	}
	for _, v := range r.Rejected {
		if v["url"] == nil || v["reason"] == nil || v["claim"] != nil {
			t.Fatal(result)
		}
	}
}
func TestResearchExplainsAllFailedSources(t *testing.T) {
	w := webProof{searched: true, answer: `{"claims":[{"claim":"sample","url":"https://example.org/lost","date":"2024-10-07","evidence":"unknown content"}]}`}
	s, e := w.verifySources(func(string) (string, error) { return "", errSource })
	if e == nil || !strings.Contains(s, "https://example.org/lost") || !strings.Contains(s, "reason") {
		t.Fatal(s, e)
	}
}
func TestMCPWaitCompactFinishedOmitsEmptyFields(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	id := submitTest(t, a, toolArgs{Mode: "consult", Task: "draft", RequestID: "compact-finish-63"})
	mustApply(t, a.update(id, "", func(job *taskItem) {
		job.Phase = "tamamlandı"
		job.Finished = time.Now().UnixMilli()
		job.Delegate.Report = "done"
	}))
	data, e := a.waitDelegation(id, 0, true)
	mustApply(t, e)
	var out object
	mustApply(t, json.Unmarshal([]byte(data), &out))
	if out["done"] != true || out["success"] != true || out["model_calls"] != float64(0) {
		t.Fatal(out)
	}
	for k, v := range out {
		b, _ := json.Marshal(v)
		switch string(b) {
		case "null", "[]", "{}", `""`:
			t.Fatalf("empty field %s", k)
		}
	}
}

func TestMCPBusyReportsPool(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	id := submitTest(t, a, toolArgs{Mode: "consult", Task: "busy", RequestID: "parallel-busy-01"})
	var src bytes.Buffer
	enc := json.NewEncoder(&src)
	for i := 1; i <= 33; i++ {
		mustApply(t, enc.Encode(object{"jsonrpc": "2.0", "method": "tools/call", "id": i, "params": object{"name": "neon_wait", "arguments": object{"project": a.project, "seconds": 20, "id": id}}}))
	}
	for i := 1; i <= 32; i++ {
		mustApply(t, enc.Encode(object{"jsonrpc": "2.0", "method": "notifications/cancelled", "params": object{"requestId": i}}))
	}
	var dst bytes.Buffer
	mustApply(t, a.serveMCP(&src, &dst))
	dec := json.NewDecoder(&dst)
	for {
		var msg struct {
			ID    int
			Error struct {
				Code    int
				Message string
				Data    struct {
					Limit, Active int
					Pool          string
				}
			}
		}
		if e := dec.Decode(&msg); e == io.EOF {
			break
		} else if e != nil {
			t.Fatal(e)
		}
		if msg.ID == 33 && msg.Error.Code == -32000 && msg.Error.Data.Limit == 32 && msg.Error.Data.Active == 32 && msg.Error.Data.Pool == "wait" && strings.Contains(msg.Error.Message, "32") {
			return
		}
	}
	t.Fatal("pool capacity missing")
}

func TestResearchUnknownDateTypesAndBoundaries(t *testing.T) {
	w := webProof{searched: true, answer: `{"claims":[{"claim":"A","url":"https://example.org/a","date":2024,"evidence":"valid proof text"},{"claim":"B","url":"https://example.org/a","date":"2024-10-07","evidence":"valid proof text"},{"claim":"C","url":"https://example.org/a","date":"2024-10-17","evidence":"valid proof text"}]}`}
	s, e := w.verifySources(func(string) (string, error) {
		return "valid proof text. 17 October 2024. Record 2024-10-0710.", nil
	})
	mustApply(t, e)
	var result struct{ Claims []object }
	mustApply(t, json.Unmarshal([]byte(s), &result))
	if len(result.Claims) != 3 || result.Claims[0]["date_verified"] != false || result.Claims[1]["date_verified"] != false || result.Claims[2]["date_verified"] != true {
		t.Fatal(s)
	}
}
