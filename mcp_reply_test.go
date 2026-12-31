package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

func parseReply(t *testing.T, text string) object {
	t.Helper()
	var out object
	mustApply(t, json.Unmarshal([]byte(text), &out))
	return out
}

func finishTest(t *testing.T, a *App, id, report string) {
	t.Helper()
	mustApply(t, a.update(id, "", func(job *taskItem) {
		job.Phase, job.Finished = "tamamlandı", time.Now().UnixMilli()
		job.Delegate.Report = report
	}))
}

func TestReplyKeepsCodeCharacters(t *testing.T) {
	text, err := marshalReply(object{"code": "if a < b && c > d {}"})
	mustApply(t, err)
	if text != `{"code":"if a < b && c > d {}"}` {
		t.Fatal(text)
	}
	stored, _ := json.Marshal(object{"a": `<b> & "c" \u003c \\u003e C:\u0026`, "z": []string{"\\", "\n"}})
	plain := plainJSON(string(stored))
	var before, after any
	mustApply(t, json.Unmarshal(stored, &before))
	mustApply(t, json.Unmarshal([]byte(plain), &after))
	if !reflect.DeepEqual(before, after) || len(plain) >= len(stored) || !strings.Contains(plain, "<b> & ") {
		t.Fatal(plain)
	}
	for _, same := range []string{`not \u003c json`, `{"a":1}`, ``, `"open \u003c`} {
		if plainJSON(same) != same {
			t.Fatal(same)
		}
	}
	// The whole line that reaches the client, with an answer from an older job.
	a := gitFixture(t)
	allowDelegate(t, a)
	id := submitTest(t, a, toolArgs{Mode: "consult", Task: "soru", RequestID: "plain-text-1"})
	raw, _ := json.Marshal(object{"code": "a < b && c"})
	finishTest(t, a, id, string(raw))
	root, _ := json.Marshal(a.project)
	var out bytes.Buffer
	mustApply(t, a.serveMCP(strings.NewReader(toolLine(1, "neon_wait", `{"project":`+string(root)+`,"id":"`+id+`"}`)+"\n"), &out))
	if line := out.String(); !strings.Contains(line, `\"code\":\"a < b && c\"`) || strings.Contains(line, `\u003c`) {
		t.Fatal(line)
	}
}

func TestReportIsAnObjectAndCountsCharacters(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	id := submitTest(t, a, toolArgs{Mode: "consult", Task: "soru", RequestID: "report-obj-1"})
	raw, _ := json.Marshal(object{"zeta": "x < y", "answer": []string{"a && b"}})
	finishTest(t, a, id, string(raw))
	for _, compact := range []bool{false, true} {
		text, err := a.waitDelegation(id, 0, compact)
		mustApply(t, err)
		report, ok := parseReply(t, text)["report"].(object)
		if !ok || report["zeta"] != "x < y" || strings.Contains(text, `\u00`) || strings.Contains(text, `\"`) {
			t.Fatal(text)
		}
	}
	many, _, err := a.waitMany(nil, []string{id}, "all", 0, true, false)
	mustApply(t, err)
	if row := parseReply(t, many)["results"].([]any)[0].(object); row["report"].(object)["zeta"] != "x < y" {
		t.Fatal(many)
	}
	// A plain sentence, a number and broken JSON stay text.
	for _, plain := range []string{"kısa yanıt", "42", "{açık", `"söz"`} {
		finishTest(t, a, id, plain)
		if got := jobStatus(t, a, id)["report"]; got != plain {
			t.Fatal(got)
		}
	}
	// The limit counts letters, not bytes.
	letters := strings.Repeat("ğ", maxInlineReport)
	finishTest(t, a, id, letters)
	if got := jobStatus(t, a, id); got["report"] != letters || got["report_chars"] != float64(maxInlineReport) || got["read_more"] != nil {
		t.Fatal(got["report_chars"], got["read_more"])
	}
	// A longer JSON report comes in pages of plain text that join to valid JSON.
	raw, _ = json.Marshal(object{"rows": strings.Repeat("<a & b> ğ ", 5000)})
	finishTest(t, a, id, string(raw))
	status := jobStatus(t, a, id)
	if status["report"] != nil || status["read_more"] != "neon_read_report" {
		t.Fatal(status["read_more"])
	}
	b, err := a.view()
	mustApply(t, err)
	joined, pages := "", 0
	for next := 0; ; pages++ {
		text, e := readReport(&b, id, next)
		mustApply(t, e)
		page := parseReply(t, text)
		joined += page["text"].(string)
		if page["done"] == true {
			break
		}
		next = int(page["next_offset"].(float64))
	}
	if pages != 2 || float64(utf8.RuneCountInString(joined)) != status["report_chars"] || !json.Valid([]byte(joined)) || strings.Contains(joined, `\u003c`) {
		t.Fatal(pages, len(joined), status["report_chars"])
	}
}

func TestStartedJobsOfferABackgroundWait(t *testing.T) {
	a := gitFixture(t)
	a.self = `C:\Program Files\Neon\neon.exe`
	allowDelegate(t, a)
	id := submitTest(t, a, toolArgs{Mode: "consult", Task: "soru", RequestID: "start-0001", Effort: "fast"})
	command := `"C:/Program Files/Neon/neon.exe" bekle "` + filepath.ToSlash(a.project) + `" ` + id
	text, err := a.startedJob(id)
	mustApply(t, err)
	started := parseReply(t, text)
	if started["wait_command"] != command || started["done"] != false || started["kind"] != "consult" || started["call_limit"] != float64(8) {
		t.Fatal(text)
	}
	for name, v := range started {
		if name != "done" && (emptyField(v) || reflect.ValueOf(v).IsZero()) || slices.Contains(echoedFields, name) {
			t.Errorf("start reply repeats or wastes %s", name)
		}
	}
	text, err = a.waitDelegation(id, 0, true)
	mustApply(t, err)
	if got := parseReply(t, text); got["wait_command"] != command || len(got) != 5 {
		t.Fatal(text)
	}
	if jobStatus(t, a, id)["wait_command"] != command {
		t.Fatal("full reply has no command")
	}
	second := submitTest(t, a, toolArgs{Mode: "consult", Task: "soru", RequestID: "start-0002"})
	for until, want := range map[string]string{"all": command + " " + second, "any": strings.TrimSuffix(command, id) + "--biri " + id + " " + second} {
		many, _, err := a.waitMany(nil, []string{id, second}, until, 0, true, false)
		mustApply(t, err)
		got := parseReply(t, many)
		if got["wait_command"] != want || got["done"] != false || got["results"].([]any)[0].(object)["wait_command"] != nil {
			t.Fatal(many)
		}
	}
	finishTest(t, a, id, "bitti")
	many, _, err := a.waitMany(nil, []string{id, second}, "any", 0, true, false)
	mustApply(t, err)
	got := parseReply(t, many)
	if got["done"] != true || !reflect.DeepEqual(got["pending"], []any{second}) || got["wait_command"] != strings.TrimSuffix(command, id)+second {
		t.Fatal(many)
	}
	for _, view := range []func() (string, error){func() (string, error) { return a.startedJob(id) }, func() (string, error) { return a.waitDelegation(id, 0) }} {
		text, err = view()
		mustApply(t, err)
		if done := parseReply(t, text); done["wait_command"] != nil || done["success"] != true || done["report"] != "bitti" {
			t.Fatal(text)
		}
	}
}

// gitBash finds the shell that Claude Code uses. bash.exe in PATH can be WSL.
func gitBash() string {
	git, _ := exec.LookPath("git")
	for dir := filepath.Dir(git); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if path := filepath.Join(dir, "bin", "bash.exe"); isFile(path) {
			return path
		}
	}
	return ""
}

func isFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

// A folder name must reach the program unchanged and must never run as code.
func TestWaitCommandQuotesFolderNames(t *testing.T) {
	shells := map[string]func(string) []string{"powershell": func(path string) []string {
		var script []byte
		for _, c := range utf16.Encode([]rune("[Console]::OutputEncoding = [Text.Encoding]::UTF8; [Console]::Write(" + path + ")")) {
			script = binary.LittleEndian.AppendUint16(script, c)
		}
		return []string{"-NoProfile", "-EncodedCommand", base64.StdEncoding.EncodeToString(script)}
	}}
	if bash := gitBash(); bash != "" {
		shells[bash] = func(path string) []string { return []string{"-c", "printf %s " + path} }
	} else {
		t.Log("Git Bash not found")
	}
	for _, name := range []string{"Örnek çalışma", "a'b", "a’b", "a$HOME b", "a`b", "$(exit 7)", "x” ; exit 7 ; “", "x„ ; exit 7 ; „", "x’ ; exit 7 ; ‘"} {
		path := "C:/" + name
		for shell, args := range shells {
			cmd := exec.Command(shell, args(shellPath(path))...)
			hideConsole(cmd)
			if out, err := cmd.Output(); err != nil || strings.TrimPrefix(string(out), "\ufeff") != path {
				t.Errorf("%s: %q became %q %v", filepath.Base(shell), path, out, err)
			}
		}
	}
	for _, name := range []string{"a'$(exit 7)", "a’`b", "a“'b"} {
		if got := shellPath("C:/" + name); got != "" {
			t.Errorf("no quotes are safe in both shells for %s", got)
		}
	}
	a := gitFixture(t)
	allowDelegate(t, a)
	id := submitTest(t, a, toolArgs{Mode: "consult", Task: "soru", RequestID: "quote-0001"})
	a.self = `C:\a'$b\neon.exe`
	if got := jobStatus(t, a, id); got["wait_command"] != nil || got["done"] != false {
		t.Fatal(got)
	}
}

// Only a finished review can say that there is no decision.
func TestCompactReplyKeepsAnOpenVerdict(t *testing.T) {
	var none *bool
	info := object{"done": true, "approved": none, "branch": "", "files": []string(nil), "model_calls": 0, "tests_passed": false}
	trimReply(info, compactReply, true)
	if len(info) != 4 || info["branch"] != nil {
		t.Fatal(info)
	}
	if text, err := marshalReply(info); err != nil || !strings.Contains(text, `"approved":null`) {
		t.Fatal(text, err)
	}
}

func TestWaitForTheFirstJob(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	first := submitTest(t, a, toolArgs{Mode: "consult", Task: "soru", RequestID: "first-0001"})
	second := submitTest(t, a, toolArgs{Mode: "consult", Task: "soru", RequestID: "first-0002"})
	finishTest(t, a, second, "bitti")
	stdout := os.Stdout
	r, w, err := os.Pipe()
	mustApply(t, err)
	os.Stdout = w
	done := make(chan error, 1)
	go func() { done <- a.waitCommand([]string{filepath.ToSlash(a.project), "--biri", first, second}) }()
	select {
	case err = <-done:
	case <-time.After(10 * time.Second):
		err = errors.New("waited for all jobs")
		finishTest(t, a, first, "bitti")
		<-done
	}
	os.Stdout = stdout
	w.Close()
	mustApply(t, err)
	text, err := io.ReadAll(r)
	mustApply(t, err)
	out := parseReply(t, string(text))
	if out["until"] != "any" || !reflect.DeepEqual(out["succeeded"], []any{second}) || !reflect.DeepEqual(out["pending"], []any{first}) {
		t.Fatal(out)
	}
	if a.waitCommand([]string{a.project, "--biri"}) == nil {
		t.Fatal("accepted a call without a job")
	}
}

func TestLongDiffNamesTheNextStep(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	id := submitTest(t, a, toolArgs{RequestID: "long-diff-1", Task: "yama"})
	part := func(name string, lines int) string {
		return "diff --git a/" + name + " b/" + name + "\n--- a/" + name + "\n+++ b/" + name + "\n@@ -1,1 +1,9 @@\n-old\n" + strings.Repeat("+if ğ < 1 && x > 2\n", lines)
	}
	save := func(parts ...string) {
		names := []string{"a.go", "b.go", "c.go"}[:len(parts)]
		mustApply(t, savePrivate(a.patchFile(id), verifiedPatch{Patch: []byte(strings.Join(parts, "")), Files: names}))
	}
	save(part("a.go", 2))
	text, err := a.diffReply(id)
	mustApply(t, err)
	small := parseReply(t, text)
	if small["truncated"] != false || small["next"] != nil || small["stats"] != nil || strings.Contains(text, `\u00`) || !strings.Contains(small["patch"].(string), "if ğ < 1 && x > 2") {
		t.Fatal(text)
	}
	save(part("a.go", 1500), part("b.go", 4000), part("c.go", 20))
	text, err = a.diffReply(id)
	mustApply(t, err)
	large := parseReply(t, text)
	patch := large["patch"].(string)
	stats := large["stats"].([]any)
	if large["truncated"] != true || utf8.RuneCountInString(patch) > maxInlinePatch || !strings.Contains(patch, "b/c.go") || strings.Contains(patch, "b/b.go") ||
		!reflect.DeepEqual(large["not_shown"], []any{"b.go"}) || len(stats) != 3 || stats[1].(object)["added"] != float64(4000) || stats[1].(object)["deleted"] != float64(1) {
		t.Fatal(large["not_shown"], stats, len(patch))
	}
	if next := large["next"].(string); !strings.Contains(next, "file=") || !strings.Contains(next, "save=true") {
		t.Fatal(next)
	}
	b, err := a.view()
	mustApply(t, err)
	text, err = a.taskDiffOptions(toolArgs{ID: id, File: "b.go"}, &b)
	mustApply(t, err)
	one := parseReply(t, text)
	if one["truncated"] != true || !strings.Contains(one["next"].(string), "save=true") || utf8.RuneCountInString(one["patch"].(string)) > maxInlinePatch || !strings.HasSuffix(one["patch"].(string), "\n") {
		t.Fatal(one["truncated"], one["next"])
	}
	text, err = a.taskDiffOptions(toolArgs{ID: id, File: "a.go"}, &b)
	mustApply(t, err)
	if one = parseReply(t, text); one["truncated"] != false || one["next"] != nil {
		t.Fatal(one["next"])
	}
	// One file above the limit: whole lines from its start.
	save(part("a.go", 5000))
	text, err = a.diffReply(id)
	mustApply(t, err)
	if one = parseReply(t, text); !strings.HasPrefix(one["patch"].(string), "diff --git a/a.go") || !strings.HasSuffix(one["patch"].(string), "> 2\n") {
		t.Fatal("cut inside a line")
	}
	// A credential in the part that does not fit still blocks the reply.
	save(part("a.go", 2), part("b.go", 5000)+"+password=hunter2hunter2\n")
	if text, err = a.diffReply(id); err == nil || !strings.Contains(err.Error(), "stat_only") {
		t.Fatal(len(text), err)
	}
	if text, err = a.taskDiffOptions(toolArgs{ID: id, File: "a.go"}, &b); err != nil || !strings.Contains(text, "a.go") {
		t.Fatal(err)
	}
	// The panel keeps its own limit.
	save(part("a.go", 4500))
	if view, e := a.taskDiff(id); e != nil || view.Truncated {
		t.Fatal(e, view.Truncated)
	}
}
