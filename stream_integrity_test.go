package main

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestRejectCrossedStreamBeforeObserverOrOutput(t *testing.T) {
	other := randomConversation()
	start := fmt.Sprintf(`{"event":"init","conversation_id":%q}`, testID)
	finish := `{"event":"result","result":{"status":"SUCCESS","response":"untrusted"}}`
	for name, event := range map[string]string{
		"second_start":    fmt.Sprintf(`{"event":"init","conversation_id":%q}`, other),
		"duplicate_start": start,
		"step":            fmt.Sprintf(`{"event":"step_update","conversation_id":%q,"step_update":{"step_type":"agent_response","text_delta":"untrusted"}}`, other),
		"step_invalid":    `{"event":"step_update","conversation_id":"bad","step_update":{"step_type":"tool","state":"ACTIVE","tool_name":"delete"}}`,
		"embedded_result": `{"event":"step_update","result":{"status":"SUCCESS","response":"untrusted"}}`,
		"nested":          fmt.Sprintf(`{"event":"result","result":{"conversation_id":%q,"status":"SUCCESS","response":"untrusted"}}`, other),
		"outer":           fmt.Sprintf(`{"event":"result","conversation_id":%q,"result":{"status":"SUCCESS","response":"untrusted"}}`, other),
		"empty_result":    `{"event":"result"}`,
		"broken":          `missing-json`,
	} {
		t.Run(name, func(t *testing.T) {
			var out, progress bytes.Buffer
			observed := 0
			r := scanTurn(strings.NewReader(strings.Join([]string{start, event, finish}, "\n")), &out, &progress, func(turnEvent) error { observed++; return nil })
			if r.Err == nil || r.ID != testID || r.Finished || r.Quota || r.Message != "" || out.Len() > 0 || progress.Len() > 0 || observed != 1 {
				t.Fatalf("bad data reached consumer: %+v; outputs %d %d, observed %d", r, out.Len(), progress.Len(), observed)
			}
		})
	}
}

func TestStreamDoesNotExposeTerminalEscapesInToolLabels(t *testing.T) {
	var progress bytes.Buffer
	input := `{"event":"step_update","step_update":{"step_type":"tool","state":"ACTIVE","tool_name":"local\u001b[2J\nuntrusted"}}
{"event":"result","result":{"status":"SUCCESS","response":"done"}}`
	r := readTurn(strings.NewReader(input), io.Discard, &progress)
	if !r.Finished || !r.Tool || strings.Contains(progress.String(), "\x1b") || strings.Count(progress.String(), "\n") != 1 {
		t.Fatalf("unsafe tool label %q", progress.String())
	}
}

func TestResumeChecksExpectedIDBeforeAnyOutput(t *testing.T) {
	delta := `{"event":"step_update","step_update":{"step_type":"agent_response","text_delta":"unexpected"}}`
	success := `{"event":"result","result":{"status":"SUCCESS","response":"unexpected"}}`
	foreign := fmt.Sprintf(`{"event":"result","result":{"conversation_id":%q,"status":"SUCCESS","response":"unexpected"}}`, randomConversation())
	for _, input := range []string{delta + "\n" + success, success, foreign} {
		var out bytes.Buffer
		observed := 0
		r := scanExpectedTurn(strings.NewReader(input), &out, io.Discard, testID, func(turnEvent) error { observed++; return nil })
		if r.Err == nil || r.Finished || out.Len() != 0 || observed != 0 {
			t.Fatalf("resume mismatch not rejected before callbacks %+v / %d / %d", r, out.Len(), observed)
		}
	}
	// Some versions return a preflight error before any init. A genuine
	// quota notification must still be routed without inventing an ID.
	r := scanExpectedTurn(strings.NewReader(`{"status":"ERROR","error":"model quota exhausted"}`), io.Discard, io.Discard, testID, nil)
	if r.Err != nil || r.ID != "" || r.Finished || !quotaError(r.Message, false) {
		t.Fatalf("wrong preflight error: %+v", r)
	}
	input := fmt.Sprintf(`{"event":"init","conversation_id":%q}
{"event":"result","result":{"conversation_id":%q,"status":"SUCCESS","response":"ok"}}`, strings.ToUpper(testID), testID)
	r = scanExpectedTurn(strings.NewReader(input), io.Discard, io.Discard, testID, nil)
	if r.Err != nil || !r.Finished || r.ID != testID {
		t.Fatalf("case-only change: %+v", r)
	}
}
