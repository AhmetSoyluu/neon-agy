package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
)

type rpcReply struct {
	ID     json.RawMessage
	Method string
	Result struct {
		IsError      bool
		Content      []struct{ Text string }
		Instructions string
		ServerInfo   struct{ Name, Version string }
		Capabilities struct {
			Tools struct{ ListChanged bool }
		}
	}
	Error *struct {
		Code    int
		Message string
	}
}

func (r rpcReply) text() string {
	if len(r.Result.Content) == 0 {
		return ""
	}
	return r.Result.Content[0].Text
}

// talkMCP sends raw lines to a server and returns the replies by id.
func talkMCP(t *testing.T, a *App, lines ...string) map[string]rpcReply {
	t.Helper()
	var out bytes.Buffer
	mustApply(t, a.serveMCP(strings.NewReader(strings.Join(lines, "\n")+"\n"), &out))
	replies := map[string]rpcReply{}
	dec := json.NewDecoder(&out)
	for {
		var r rpcReply
		if e := dec.Decode(&r); e == io.EOF {
			return replies
		} else if e != nil {
			t.Fatal(e)
		}
		replies[string(r.ID)] = r
	}
}

func toolLine(id int, tool, arguments string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, id, tool, arguments)
}

func TestMCPWrongArgumentIsAnsweredUnderItsRequest(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	root, _ := json.Marshal(a.project)
	for i, tc := range []struct{ tool, fields, want string }{
		{"neon_wait", `"seconds":"sixty"`, "seconds: tam sayı gerekli, metin geldi"},
		{"neon_wait", `"seconds":1.5`, "seconds: tam sayı gerekli"},
		{"neon_wait", `"job_id":"x"`, `bilinmeyen alan: "job_id" (id olabilir)`},
		{"neon_wait", `"compact":1`, "compact: true/false gerekli, sayı geldi"},
		{"neon_wait", `"ids":{"a":1}`, "ids: liste gerekli, nesne geldi"},
		{"neon_wait", `"ids":["x",["y"]]`, "ids: 2. öğe: metin gerekli, liste geldi"},
		{"neon_consult", `"task":["a"],"request_id":"wrong-001"`, "task: metin gerekli, liste geldi"},
		{"neon_consult", `"task":"a","request_id":"wrong-001","allow_upload":"yes"`, "allow_upload: true/false gerekli, metin geldi"},
		{"neon_consult", `"task":"a","request_id":"wrong-001","output_schema":"text"`, "output_schema: nesne gerekli, metin geldi"},
		{"neon_delegate", `"task":"a","request_id":"wrong-001","allowed_path":["src"]`, `bilinmeyen alan: "allowed_path" (allowed_paths olabilir)`},
		{"neon_delegate", `"task":"a","request_id":"wrong-001","max_call":2,"timeouts":5`, `"max_call" (max_calls olabilir). bilinmeyen alan: "timeouts"`},
		{"neon_media", `"task":"a","kind":"audio","source":"a.wav","request_id":"wrong-001","start_second":5`, "(start_seconds olabilir)"},
		// These names exist, but not for the called tool.
		{"neon_consult", `"task":"a","request_id":"wrong-001","paths":["src"]`, "paths bu araçta yok, neon_delegate, neon_explore"},
		{"neon_consult", `"question":"a","request_id":"wrong-001"`, "question bu araçta yok"},
		{"neon_queue", `"task":"a","allowed_paths":["src"]`, "allowed_paths bu araçta yok, neon_delegate"},
		{"neon_statu", ``, "tanımsız Neon aracı: \"neon_statu\". Yakın ad: neon_status"},
	} {
		fields := `{"project":` + string(root)
		if tc.fields != "" {
			fields += "," + tc.fields
		}
		reply, ok := talkMCP(t, a, toolLine(i+1, tc.tool, fields+"}"))[fmt.Sprint(i+1)]
		text := reply.text()
		if !ok || reply.Error != nil || !reply.Result.IsError || !strings.Contains(text, tc.want) {
			t.Errorf("%s %s: %+v", tc.tool, tc.fields, reply)
		}
		if tc.tool != "neon_statu" && (!strings.Contains(text, "Geçerli alanlar: ") || !strings.Contains(text, "project")) {
			t.Errorf("no valid fields in %q", text)
		}
	}
	b, err := a.view()
	mustApply(t, err)
	if len(b.Tasks) != 0 {
		t.Fatal("a refused call started a job")
	}
}

func TestMCPAcceptsUnambiguousValues(t *testing.T) {
	for _, tc := range []struct {
		tool, given string
		check       func(toolArgs) bool
	}{
		{"neon_wait", `{"seconds":"60","compact":"true"}`, func(a toolArgs) bool { return *a.Seconds == 60 && a.Compact }},
		{"neon_wait", `{"seconds":3.0,"ids":"one"}`, func(a toolArgs) bool { return *a.Seconds == 3 && slices.Equal(a.IDs, []string{"one"}) }},
		{"neon_wait", `{"ids":"[\"one\",\"two\"]","id":null}`, func(a toolArgs) bool { return slices.Equal(a.IDs, []string{"one", "two"}) }},
		{"neon_consult", `{"max_calls":"3","task":42,"files":"a.txt"}`, func(a toolArgs) bool {
			return a.MaxCalls == 3 && a.Task == "42" && slices.Equal(a.Files, []string{"a.txt"})
		}},
		{"neon_consult", `{"allow_upload":"True","task":true}`, func(a toolArgs) bool { return a.AllowUpload && a.Task == "true" }},
		{"neon_consult", `{"output_schema":"{\"type\":\"object\"}"}`, func(a toolArgs) bool { return string(a.OutputSchema) == `{"type":"object"}` }},
		{"neon_explore", `{"paths":"[ab]*.go"}`, func(a toolArgs) bool { return slices.Equal(a.Paths, []string{"[ab]*.go"}) }},
		{"neon_media", `{"start_seconds":"1.25","duration_seconds":2}`, func(a toolArgs) bool { return a.Start == 1.25 && a.Duration == 2 }},
		{"neon_frame", `{"seconds_list":[1,"2.5"]}`, func(a toolArgs) bool { return slices.Equal(a.SecondsList, []float64{1, 2.5}) }},
		{"neon_queue", `{"agents":0,"branch":"false"}`, func(a toolArgs) bool { return *a.Agents == 0 && !*a.Branch }},
		{"neon_projects", ``, func(a toolArgs) bool { return reflect.DeepEqual(a, toolArgs{}) }},
	} {
		args, err := decodeArguments(tc.tool, json.RawMessage(tc.given))
		if err != nil || !tc.check(args) {
			t.Errorf("%s %s: %+v %v", tc.tool, tc.given, args, err)
		}
	}
	for _, bad := range []string{`"1e999"`, `"NaN"`, `"0x10"`, `""`, `9007199254740993`, `[60]`} {
		if _, err := decodeArguments("neon_wait", json.RawMessage(`{"seconds":`+bad+`}`)); err == nil {
			t.Error("accepted", bad)
		}
	}
}

func TestMCPEnvelopeErrors(t *testing.T) {
	a := gitFixture(t)
	for _, tc := range []struct {
		line, id string
		code     int
	}{
		{`{"jsonrpc":"2.0","id":7,"method":"tools/call",`, "null", -32700},
		{`not json`, "null", -32700},
		{`{"jsonrpc":2.0,"id":7,"method":"ping"}`, "7", -32600},
		{`{"jsonrpc":"1.0","id":"a","method":"ping"}`, `"a"`, -32600},
		{`[{"jsonrpc":"2.0","id":7,"method":"ping"}]`, "null", -32600},
		{`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"arguments":{}}}`, "7", -32602},
		{`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":[]}`, "7", -32602},
		{`{"jsonrpc":"2.0","id":7,"method":"other"}`, "7", -32601},
	} {
		reply, ok := talkMCP(t, a, tc.line)[tc.id]
		if !ok || reply.Error == nil || reply.Error.Code != tc.code {
			t.Errorf("%s: %+v", tc.line, reply)
		}
	}
	if n := len(talkMCP(t, a, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, `{"jsonrpc":"2.0","method":"tools/list","params":3}`)); n != 0 {
		t.Fatal("answered a notification")
	}
}

// A property in a schema that no argument field takes would be dropped without
// a word. Two embedded structs with the same name cause exactly that.
func TestEveryToolFieldReachesTheArguments(t *testing.T) {
	sample := func(schema object) string {
		one := map[any]string{"string": `"x"`, "integer": "1", "number": "1.5", "boolean": "true", "object": "{}"}
		if schema["type"] == "array" {
			return "[" + one[schema["items"].(object)["type"]] + "]"
		}
		return one[schema["type"]]
	}
	if len(toolFields()) != len(mcpTools()) {
		t.Fatal("duplicate tool name")
	}
	for tool, fields := range toolFields() {
		for name, schema := range fields {
			value := sample(schema.(object))
			dec := json.NewDecoder(strings.NewReader(`{"` + name + `":` + value + `}`))
			dec.DisallowUnknownFields()
			var direct toolArgs
			if err := dec.Decode(&direct); value == "" || err != nil {
				t.Errorf("%s.%s: %q %v", tool, name, value, err)
			}
			args, err := decodeArguments(tool, json.RawMessage(`{"`+name+`":`+value+`}`))
			if err != nil || reflect.DeepEqual(args, toolArgs{}) || !reflect.DeepEqual(args, direct) {
				t.Errorf("%s.%s lost its value: %v", tool, name, err)
			}
		}
	}
	names := slices.Sorted(maps.Keys(toolFields()))
	if closestName("neon_task_dif", names) != "neon_task_diff" || closestName("xyzxyz", names) != "" {
		t.Fatal("wrong hint")
	}
}
