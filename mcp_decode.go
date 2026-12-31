package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// The tool list never changes while the program runs.
var toolList = sync.OnceValue(mcpTools)

// toolFields holds the declared arguments of each tool.
var toolFields = sync.OnceValue(func() map[string]object {
	all := map[string]object{}
	for _, tool := range toolList() {
		all[tool["name"].(string)] = tool["inputSchema"].(object)["properties"].(object)
	}
	return all
})

// decodeRequest reads the envelope first and the tool arguments later, so that
// a wrong argument is answered under the id of its own request.
func decodeRequest(line []byte) (m rpcMessage, arguments json.RawMessage, problem object) {
	var head struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	err := json.Unmarshal(line, &head)
	if wrong := new(json.UnmarshalTypeError); err != nil && !errors.As(err, &wrong) {
		return m, nil, object{"code": -32700, "message": "Parse error"}
	}
	m.JSONRPC, m.ID, m.Method = head.JSONRPC, head.ID, head.Method
	if err != nil || head.JSONRPC != "2.0" {
		return m, nil, object{"code": -32600, "message": "Invalid request"}
	}
	var params struct {
		ProtocolVersion string          `json:"protocolVersion"`
		Name            string          `json:"name"`
		CancelID        json.RawMessage `json:"requestId"`
		Arguments       json.RawMessage `json:"arguments"`
	}
	if len(head.Params) > 0 {
		err = json.Unmarshal(head.Params, &params)
	}
	m.Params.ProtocolVersion, m.Params.Name, m.Params.CancelID = params.ProtocolVersion, params.Name, params.CancelID
	if m.Method == "tools/call" && (err != nil || params.Name == "") {
		return m, nil, object{"code": -32602, "message": "Invalid params: params.name is required"}
	}
	return m, params.Arguments, nil
}

// decodeArguments checks the arguments against the schema of the called tool. A
// silently ignored name is worse than an error: allowed_path instead of
// allowed_paths would start a coding job without a file limit.
func decodeArguments(tool string, raw json.RawMessage) (args toolArgs, err error) {
	fields, ok := toolFields()[tool]
	if !ok {
		text := "tanımsız Neon aracı: " + safeName(tool)
		if near := closestName(tool, slices.Sorted(maps.Keys(toolFields()))); near != "" {
			text += ". Yakın ad: " + near
		}
		return args, errors.New(text)
	}
	given := map[string]json.RawMessage{}
	if len(raw) > 0 && json.Unmarshal(raw, &given) != nil {
		return args, fmt.Errorf("%s: arguments için nesne gerekli, %s geldi", tool, jsonKind(raw))
	}
	names := slices.Sorted(maps.Keys(fields))
	clean := map[string]json.RawMessage{}
	var problems []string
	for _, name := range slices.Sorted(maps.Keys(given)) {
		value := given[name]
		schema, known := fields[name].(object)
		if !known {
			problems = append(problems, unknownField(tool, name, names))
			continue
		}
		if jsonKind(value) == "boş" {
			continue // the same as leaving the field out
		}
		fitted, e := fitValue(schema, value)
		if e != nil {
			problems = append(problems, name+": "+e.Error())
			continue
		}
		clean[name] = fitted
	}
	if len(problems) == 0 {
		data, e := json.Marshal(clean)
		if e == nil {
			e = json.Unmarshal(data, &args)
		}
		if e == nil {
			return args, nil
		}
		var wrong *json.UnmarshalTypeError
		if !errors.As(e, &wrong) {
			return toolArgs{}, errors.New(tool + ": alanlar okunamadı")
		}
		problems = append(problems, fmt.Sprintf("%s: değer türü uygun değil", wrong.Field))
	}
	valid := "Bu araç alan almaz."
	if len(names) > 0 {
		valid = "Geçerli alanlar: " + strings.Join(names, ", ")
	}
	return toolArgs{}, fmt.Errorf("%s çağrısı başlatılmadı. %s. %s", tool, strings.Join(problems, ". "), valid)
}

func unknownField(tool, name string, names []string) string {
	text := "bilinmeyen alan: " + safeName(name)
	var owners []string
	for _, other := range slices.Sorted(maps.Keys(toolFields())) {
		if toolFields()[other][name] != nil {
			owners = append(owners, other)
		}
	}
	if len(owners) > 0 {
		text = name + " bu araçta yok, " + strings.Join(owners[:min(3, len(owners))], ", ") + " kullanır"
	}
	if near := closestName(name, names); near != "" {
		text += " (" + near + " olabilir)"
	}
	return text
}

// Names come from the caller and go back into its context.
func safeName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, s)
	return strconv.Quote(short(s, 60))
}

// Words that callers mix up because the tools use different names.
var fieldFamilies = [][]string{
	{"task", "question", "goal", "prompt", "text"},
	{"files", "paths", "source", "images"},
	{"max_calls", "call_limit", "budget"},
	{"seconds", "timeout", "wait"},
	{"id", "ids", "job", "job_id", "task_id"},
}

func closestName(name string, names []string) string {
	plain := func(s string) string {
		return strings.ToLower(strings.NewReplacer("_", "", "-", "", " ", "").Replace(s))
	}
	want, best, least := plain(name), "", 3
	if want == "" || len(want) > 64 {
		return ""
	}
	for _, n := range names {
		if d := editDistance(want, plain(n)); d < least && d*2 < len(want) {
			best, least = n, d
		}
	}
	if best != "" {
		return best
	}
	for _, n := range names {
		if p := plain(n); len(want) > 3 && (strings.Contains(p, want) || len(p) > 3 && strings.Contains(want, p)) {
			return n
		}
	}
	for _, family := range fieldFamilies {
		if slices.Contains(family, strings.ToLower(name)) {
			for _, n := range family {
				if slices.Contains(names, n) {
					return n
				}
			}
		}
	}
	return ""
}

func editDistance(a, b string) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := 1; i <= len(a); i++ {
		diagonal := row[0]
		row[0] = i
		for j := 1; j <= len(b); j++ {
			cost := diagonal
			if a[i-1] != b[j-1] {
				cost++
			}
			diagonal = row[j]
			row[j] = min(cost, row[j]+1, row[j-1]+1)
		}
	}
	return row[len(b)]
}

func jsonKind(raw json.RawMessage) string {
	text := strings.TrimSpace(string(raw))
	switch {
	case text == "" || text == "null":
		return "boş"
	case text[0] == '"':
		return "metin"
	case text[0] == '{':
		return "nesne"
	case text[0] == '[':
		return "liste"
	case text == "true" || text == "false":
		return "true/false"
	}
	return "sayı"
}

var schemaKinds = map[string]string{"string": "metin", "integer": "tam sayı", "number": "sayı", "boolean": "true/false", "array": "liste", "object": "nesne"}

// fitValue accepts a value of the declared type. It also takes the slips that
// have only one meaning: "60" for 60, 3.0 for 3, true as text, one text for a
// list of texts, and a list or object that was sent as JSON text.
func fitValue(schema object, raw json.RawMessage) (json.RawMessage, error) {
	want, _ := schema["type"].(string)
	got := jsonKind(raw)
	text := strings.TrimSpace(string(raw))
	inner := text
	if got == "metin" {
		if json.Unmarshal(raw, &inner) != nil {
			return nil, errors.New("metin okunamadı")
		}
		inner = strings.TrimSpace(inner)
	}
	mismatch := fmt.Errorf("%s gerekli, %s geldi", schemaKinds[want], got)
	switch want {
	case "string":
		switch got {
		case "metin":
			return raw, nil
		case "sayı", "true/false":
			return json.Marshal(text)
		}
		return nil, mismatch
	case "integer", "number":
		if got != "sayı" && got != "metin" || jsonKind(json.RawMessage(inner)) != "sayı" || !json.Valid([]byte(inner)) {
			return nil, mismatch
		}
		value, err := strconv.ParseFloat(inner, 64)
		if err != nil {
			return nil, errors.New("sayı çok büyük")
		}
		if want == "number" {
			return json.RawMessage(inner), nil
		}
		if value != math.Trunc(value) || math.Abs(value) >= 1<<53 {
			return nil, errors.New("tam sayı gerekli, ondalıklı veya çok büyük sayı geldi")
		}
		return json.RawMessage(strconv.FormatInt(int64(value), 10)), nil
	case "boolean":
		if flag := strings.ToLower(inner); flag == "true" || flag == "false" {
			return json.RawMessage(flag), nil
		}
		return nil, mismatch
	case "object":
		if jsonKind(json.RawMessage(inner)) == "nesne" && json.Valid([]byte(inner)) {
			return json.RawMessage(inner), nil
		}
		return nil, mismatch
	case "array":
		item, _ := schema["items"].(object)
		if got == "metin" && jsonKind(json.RawMessage(inner)) == "liste" && json.Valid([]byte(inner)) {
			raw, got = json.RawMessage(inner), "liste"
		}
		var rows []json.RawMessage
		switch {
		case got == "liste":
			if json.Unmarshal(raw, &rows) != nil {
				return nil, mismatch
			}
		case item != nil && got == schemaKinds[item["type"].(string)]:
			rows = []json.RawMessage{raw}
		default:
			return nil, mismatch
		}
		if item == nil {
			return raw, nil
		}
		for i, row := range rows {
			fitted, err := fitValue(item, row)
			if err != nil {
				return nil, fmt.Errorf("%d. öğe: %w", i+1, err)
			}
			rows[i] = fitted
		}
		return json.Marshal(rows)
	}
	return raw, nil
}
