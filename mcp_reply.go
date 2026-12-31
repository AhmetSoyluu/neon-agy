package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"
)

// Every character of a reply costs Claude context. These limits count
// characters, so Turkish text gets the same room as English text.
const (
	maxInlineReport = 24000
	maxInlinePatch  = 60000
)

// marshalReply encodes a tool result. The default encoder writes <, > and & as
// six characters each, which nearly doubles some code replies.
func marshalReply(v any) (string, error) {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(out.String(), "\n"), nil
}

// plainJSON turns \u003c, \u003e and \u0026 in finished JSON back into the
// characters. Stored reports carry them. Key order and meaning stay the same.
func plainJSON(text string) string {
	if !strings.Contains(text, `\u00`) || !json.Valid([]byte(text)) {
		return text
	}
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		// In JSON a backslash only occurs in a string and always starts a pair.
		if text[i] != '\\' {
			out.WriteByte(text[i])
			continue
		}
		size := 2
		switch strings.ToLower(text[i:min(i+6, len(text))]) {
		case `\u003c`:
			out.WriteByte('<')
			size = 6
		case `\u003e`:
			out.WriteByte('>')
			size = 6
		case `\u0026`:
			out.WriteByte('&')
			size = 6
		default:
			out.WriteString(text[i : i+2])
		}
		i += size - 1
	}
	return out.String()
}

// structured reports whether a text is a JSON object or list. A bare number or
// word is also valid JSON, but as an answer it is text.
func structured(text string) bool {
	text = strings.TrimSpace(text)
	return text != "" && (text[0] == '{' || text[0] == '[') && json.Valid([]byte(text))
}

// reportFields adds the report itself, or the way to read a longer one.
func reportFields(res object, report string) {
	report = plainJSON(report)
	size := utf8.RuneCountInString(report)
	res["report_chars"] = size
	switch {
	case size > maxInlineReport:
		res["read_more"] = "neon_read_report"
	case structured(report):
		res["report"] = json.RawMessage(report)
	default:
		res["report"] = report
	}
}

type replyView int

const (
	fullReply replyView = iota
	compactReply
	startReply
)

// Progress of an unfinished job, with the reason when it waits.
var progressFields = []string{"id", "phase", "done", "model_calls", "waiting_for", "jobs_ahead", "retry_at", "wait_command"}

// Claude sent these with the request, so the first reply does not repeat them.
var echoedFields = []string{"request_id", "parent_id", "model", "allowed_paths", "effort"}

// A nil pointer is not empty: a review reports "no decision" that way.
func emptyField(v any) bool {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Invalid:
		return true
	case reflect.String, reflect.Slice, reflect.Map:
		return rv.Len() == 0
	}
	return false
}

// trimReply drops what carries no information in the chosen view.
func trimReply(info object, view replyView, finished bool) {
	switch {
	case view == fullReply:
	case finished:
		if _, ok := info["report"]; ok {
			delete(info, "summary")
		}
		// Keep boolean verdicts and zero counters, which carry meaning.
		for name, v := range info {
			if emptyField(v) {
				delete(info, name)
			}
		}
	case view == compactReply:
		for name, v := range info {
			if !slices.Contains(progressFields, name) || emptyField(v) {
				delete(info, name)
			}
		}
	default:
		// Nothing has happened yet, so false and zero say nothing either.
		for name, v := range info {
			if name != "done" && (emptyField(v) || reflect.ValueOf(v).IsZero()) || slices.Contains(echoedFields, name) {
				delete(info, name)
			}
		}
	}
}

// shellPath quotes a path for Git Bash and PowerShell. Both read forward
// slashes. A folder name must not end the quotes or start a command in them:
// PowerShell also takes curly quotes as quotes. A name that fits neither form
// gives no path.
func shellPath(path string) string {
	path = filepath.ToSlash(path)
	switch {
	case !strings.ContainsAny(path, "$`\"\u201c\u201d\u201e"):
		return `"` + path + `"`
	case !strings.ContainsAny(path, "'\u2018\u2019\u201a\u201b"):
		return "'" + path + "'"
	}
	return ""
}

// waitLine is a command that ends when the jobs end. Claude Code can run it in
// the background and is woken by its exit, so it does not spend a turn per poll.
// It is empty when a path cannot be quoted. neon_wait still works then.
func (a *App) waitLine(first bool, ids ...string) string {
	exe, project := "neon", shellPath(a.project)
	if a.self != "" {
		exe = shellPath(a.self)
	}
	if exe == "" || project == "" {
		return ""
	}
	parts := []string{exe, "bekle", project}
	if first && len(ids) > 1 {
		parts = append(parts, "--biri")
	}
	return strings.Join(append(parts, ids...), " ")
}
