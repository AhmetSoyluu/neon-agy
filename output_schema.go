package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

var errSchema = errors.New("çıktı şemaya uymuyor [output_schema]")

const (
	maxSchemaBytes = 4096
	maxSchemaDepth = 5
	maxSchemaList  = 32 // properties of one object and values of one enum
)

type outputRule struct {
	Type       string
	Nullable   bool
	Properties map[string]*outputRule
	Items      *outputRule
	Required   []string
	Additional *bool
	Enum       []any
	Min, Max   *float64
	MinLen     *int
	MaxLen     *int
	MinItems   *int
	MaxItems   *int
}

// parseSchema names the exact reason for a refusal, so the caller can fix the
// schema instead of guessing.
func parseSchema(s string) (*outputRule, error) {
	if s == "" {
		return nil, nil
	}
	refuse := func(format string, args ...any) error {
		return fmt.Errorf("output_schema reddedildi: "+format, args...)
	}
	if len(s) > maxSchemaBytes {
		return nil, refuse("%d bayt, sınır %d bayt", len(s), maxSchemaBytes)
	}
	if !json.Valid([]byte(s)) {
		return nil, refuse("geçerli JSON değil")
	}
	if rule := credentialRule(s); rule != "" {
		return nil, refuse("gizli değere benzeyen metin var [%s]", rule)
	}
	rule, why := readRule([]byte(s), "$", 0)
	if why != "" {
		return nil, refuse("%s", why)
	}
	return rule, nil
}

func readRule(raw []byte, at string, depth int) (*outputRule, string) {
	if depth > maxSchemaDepth {
		return nil, fmt.Sprintf("%s: en çok %d iç düzey desteklenir", at, maxSchemaDepth)
	}
	var in map[string]json.RawMessage
	if json.Unmarshal(raw, &in) != nil || in == nil {
		return nil, at + ": nesne olmalı"
	}
	r := &outputRule{}
	if in["type"] == nil {
		return nil, at + ": type gerekli"
	}
	for _, key := range slices.Sorted(maps.Keys(in)) {
		raw, here := in[key], at+"."+key
		read := func(target any) bool { return string(raw) != "null" && json.Unmarshal(raw, target) == nil }
		ok := true
		switch key {
		case "title", "description", "format", "$schema":
			// Notes for the reader. The model still sees them in the schema.
		case "type":
			var kinds []string
			var one string
			if read(&one) {
				kinds = []string{one}
			} else if !read(&kinds) {
				ok = false
				break
			}
			for _, kind := range kinds {
				if kind == "null" && len(kinds) == 2 && !r.Nullable {
					r.Nullable = true
				} else {
					r.Type = kind
				}
			}
			if len(kinds) != 1 && (len(kinds) != 2 || !r.Nullable || r.Type == "null") {
				return nil, here + `: tek bir tür veya [tür, "null"] olmalı`
			}
			if !slices.Contains([]string{"object", "string", "number", "integer", "array", "boolean", "null"}, r.Type) {
				return nil, here + ": bilinmeyen tür"
			}
		case "properties":
			var props map[string]json.RawMessage
			if ok = read(&props); !ok {
				break
			}
			if len(props) > maxSchemaList {
				return nil, fmt.Sprintf("%s: %d alan var, sınır %d", here, len(props), maxSchemaList)
			}
			r.Properties = map[string]*outputRule{}
			for _, name := range slices.Sorted(maps.Keys(props)) {
				if name == "" {
					return nil, here + ": boş alan adı"
				}
				child, why := readRule(props[name], here+"."+name, depth+1)
				if why != "" {
					return nil, why
				}
				r.Properties[name] = child
			}
		case "items":
			child, why := readRule(raw, here, depth+1)
			if why != "" {
				return nil, why
			}
			r.Items = child
		case "required":
			ok = read(&r.Required)
		case "additionalProperties":
			if ok = read(&r.Additional); !ok {
				return nil, here + ": yalnız true veya false desteklenir"
			}
		case "enum":
			if ok = read(&r.Enum) && len(r.Enum) > 0; ok && len(r.Enum) > maxSchemaList {
				return nil, fmt.Sprintf("%s: %d değer var, sınır %d", here, len(r.Enum), maxSchemaList)
			}
		case "minimum":
			ok = read(&r.Min)
		case "maximum":
			ok = read(&r.Max)
		case "minLength":
			ok = read(&r.MinLen)
		case "maxLength":
			ok = read(&r.MaxLen)
		case "minItems":
			ok = read(&r.MinItems)
		case "maxItems":
			ok = read(&r.MaxItems)
		default:
			return nil, here + ": desteklenmeyen anahtar"
		}
		if !ok {
			return nil, here + ": geçersiz değer"
		}
	}
	return r, r.conflict(at)
}

func (r *outputRule) conflict(at string) string {
	if r.Type != "object" && (r.Properties != nil || r.Required != nil || r.Additional != nil) {
		return at + ": properties, required ve additionalProperties yalnız object içindir"
	}
	for _, k := range r.Required {
		if r.Properties[k] == nil {
			return at + ".required." + k + ": properties içinde yok"
		}
	}
	if r.Items != nil && r.Type != "array" {
		return at + ".items: yalnız array içindir"
	}
	if (r.Min != nil || r.Max != nil) && r.Type != "number" && r.Type != "integer" {
		return at + ": minimum ve maximum yalnız sayılar içindir"
	}
	if r.Min != nil && r.Max != nil && *r.Min > *r.Max {
		return at + ": minimum değeri maximum değerinden büyük"
	}
	for _, p := range []struct {
		kind, names string
		lo, hi      *int
	}{{"string", "minLength ve maxLength", r.MinLen, r.MaxLen}, {"array", "minItems ve maxItems", r.MinItems, r.MaxItems}} {
		if p.lo == nil && p.hi == nil {
			continue
		}
		if p.kind != r.Type {
			return at + ": " + p.names + " yalnız " + p.kind + " içindir"
		}
		if p.lo != nil && *p.lo < 0 || p.hi != nil && *p.hi < 0 || p.lo != nil && p.hi != nil && *p.lo > *p.hi {
			return at + ": " + p.names + " sınırları geçersiz"
		}
	}
	return ""
}

// check returns the first place where a value breaks the rule. It names paths
// and types of the schema, never a value of the answer.
func (r *outputRule) check(raw []byte) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return "$: geçerli JSON değil"
	}
	return r.mismatch(v, "$")
}

func (r *outputRule) mismatch(v any, at string) string {
	if len(r.Enum) > 0 && !slices.ContainsFunc(r.Enum, func(a any) bool { return reflect.DeepEqual(a, v) }) {
		return at + ": enum dışında değer"
	}
	if v == nil && r.Nullable {
		return ""
	}
	wrong := at + ": " + r.Type + " bekleniyordu"
	switch x := v.(type) {
	case nil:
		if r.Type != "null" {
			return wrong
		}
	case bool:
		if r.Type != "boolean" {
			return wrong
		}
	case string:
		if r.Type != "string" {
			return wrong
		}
		if n := utf8.RuneCountInString(x); r.MinLen != nil && n < *r.MinLen || r.MaxLen != nil && n > *r.MaxLen {
			return fmt.Sprintf("%s: metin uzunluğu %d, sınırların dışında", at, n)
		}
	case float64:
		if r.Type != "number" && (r.Type != "integer" || math.Trunc(x) != x) {
			return wrong
		}
		if r.Min != nil && x < *r.Min || r.Max != nil && x > *r.Max {
			return at + ": sayı sınırların dışında"
		}
	case []any:
		if r.Type != "array" {
			return wrong
		}
		if r.MinItems != nil && len(x) < *r.MinItems || r.MaxItems != nil && len(x) > *r.MaxItems {
			return fmt.Sprintf("%s: %d öğe var, sınırların dışında", at, len(x))
		}
		for i, it := range x {
			if r.Items == nil {
				break
			}
			if why := r.Items.mismatch(it, at+"["+strconv.Itoa(i)+"]"); why != "" {
				return why
			}
		}
	case map[string]any:
		if r.Type != "object" {
			return wrong
		}
		for _, k := range r.Required {
			if _, ok := x[k]; !ok {
				return at + "." + k + ": zorunlu alan eksik"
			}
		}
		for _, k := range slices.Sorted(maps.Keys(x)) {
			if child := r.Properties[k]; child != nil {
				if why := child.mismatch(x[k], at+"."+k); why != "" {
					return why
				}
			} else if r.Additional != nil && !*r.Additional {
				return at + ": şemada olmayan alan var"
			}
		}
	}
	return ""
}

// listKey finds the one array that further rounds can extend. It is the whole
// answer ("") or the only required field of an object.
func (r *outputRule) listKey() (string, bool) {
	if r == nil {
		return "", false
	}
	if r.Type == "array" {
		return "", true
	}
	if r.Type != "object" {
		return "", false
	}
	key := ""
	switch {
	case len(r.Required) == 1:
		key = r.Required[0]
	case len(r.Required) == 0 && len(r.Properties) == 1:
		for key = range r.Properties {
		}
	default:
		return "", false
	}
	return key, r.Properties[key].Type == "array"
}

func (r *outputRule) collects() bool {
	_, ok := r.listKey()
	return ok
}

// part is the rule for the list of one round. Limits on the number of items
// belong to the joined list.
func (r *outputRule) part() *outputRule {
	key, _ := r.listKey()
	out := *r
	if key == "" {
		out.MinItems, out.MaxItems = nil, nil
		return &out
	}
	list := *r.Properties[key]
	list.MinItems, list.MaxItems = nil, nil
	out.Properties = maps.Clone(r.Properties)
	out.Properties[key] = &list
	return &out
}

// roundsDiffer replaces a field whose value is not the same in all rounds. The
// value of one round would be wrong for the whole list.
type roundsDiffer struct{}

type listAnswer struct {
	items   []any
	seen    map[string]bool
	rest    map[string]any
	omitted int
}

func (l *listAnswer) add(r *outputRule, raw []byte) {
	if l.seen == nil {
		l.seen, l.rest = map[string]bool{}, map[string]any{}
	}
	key, _ := r.listKey()
	var v any
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if dec.Decode(&v) != nil {
		return
	}
	if obj, ok := v.(map[string]any); ok && key != "" {
		v = obj[key]
		delete(obj, key)
		for k, x := range obj {
			if old := l.rest[k]; old == nil {
				l.rest[k] = x
			} else if x != nil && !reflect.DeepEqual(old, x) {
				l.rest[k] = roundsDiffer{}
			}
		}
	}
	items, _ := v.([]any)
	for _, it := range items {
		if id := jsonLine(it); !l.seen[id] {
			l.seen[id] = true
			l.items = append(l.items, it)
		}
	}
}

func (l *listAnswer) value(r *outputRule) json.RawMessage {
	key, _ := r.listKey()
	limit := r.MaxItems
	if key != "" {
		limit = r.Properties[key].MaxItems
	}
	items := append([]any{}, l.items...)
	if limit != nil && len(items) > *limit {
		l.omitted = len(items) - *limit
		items = items[:*limit]
	}
	if key == "" {
		return json.RawMessage(jsonLine(items))
	}
	out := map[string]any{key: items}
	for k, x := range l.rest {
		if _, skip := x.(roundsDiffer); !skip {
			out[k] = x
		}
	}
	return json.RawMessage(jsonLine(out))
}

// answerText runs a consult or explore job. An answer that was paid for comes
// back together with the error that keeps it from being complete.
func (a *App) answerText(t *taskItem, dir string, agent swarmAgent) (string, error) {
	d := t.Delegate
	rule, e := parseSchema(d.Schema)
	if e != nil {
		return "", e
	}
	switch {
	case d.Mode == "explore":
		return a.searchProject(t, rule)
	case hasPagedInput(d):
		return a.consultPages(t, rule)
	case d.Source != "":
		return a.consultDocuments(t, dir, rule)
	}
	r := a.newReading(t, rule, false)
	prompt := "Yalnız iletilen içerikten hareket et. Araç çağırma, dosya okuma veya değiştirme. Belirsizliği belirt. İstek:\n" + t.Task
	if rule != nil {
		prompt += schemaNote("your entire answer", d.Schema)
	}
	var out textAnswer
	e = r.repair(0, func(fix string) (string, error) {
		return a.invokeAgent(agent, "consult", prompt+fix)
	}, out.parser(rule))
	return out.text, e
}

// textAnswer keeps the last clean answer, also when it breaks the schema.
type textAnswer struct {
	text       string
	structured bool
}

func (o *textAnswer) parser(rule *outputRule) func(string) error {
	return func(text string) error {
		if rule == nil {
			o.text = text
			return nil
		}
		clean := maskEmails(cleanJSON(text))
		if !json.Valid([]byte(clean)) {
			if !o.structured {
				o.text = text
			}
			return fmt.Errorf("%w: yanıt geçerli JSON değil", errSchema)
		}
		o.text, o.structured = clean, true
		if why := rule.check([]byte(clean)); why != "" {
			return fmt.Errorf("%w: %s", errSchema, why)
		}
		return nil
	}
}
