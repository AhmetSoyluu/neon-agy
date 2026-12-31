package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// correctJob corrects a job with a quick job whose worker edits with edit.
func correctJob(t *testing.T, a *App, id, key string, edit func(dir string)) string {
	t.Helper()
	next := submitTest(t, a, toolArgs{ID: id, Task: "düzelt", RequestID: key, codeArgs: codeArgs{Quick: true}})
	mustApply(t, a.runDelegation(next, func(w *App, _, _ string) (string, error) {
		edit(w.cwd)
		return "ok", nil
	}, func(string) error { return nil }))
	return next
}

func TestCorrectionTakesThePlaceOfTheAppliedResult(t *testing.T) {
	a := gitProject(t, map[string]string{"a.txt": "1\n2\n3\n", "b.txt": "b\n", "c.txt": "c\r\nd\r\n"}, "core.autocrlf", "true")
	state := func() string {
		out := ""
		for _, name := range []string{"a.txt", "b.txt", "c.txt", "new.txt", "late.txt"} {
			out += bodyOf(t, a.cwd, name) + "|"
		}
		return strings.ReplaceAll(out, "\r\n", "\n")
	}
	apply := func(id string, want string, more object) map[string]any {
		t.Helper()
		args := object{"id": id}
		for k, v := range more {
			args[k] = v
		}
		r := toolCall(t, a, "neon_apply", args)
		if got := state(); got != want {
			t.Fatalf("%v\n%q\n%q", r, got, want)
		}
		return r
	}
	const s0, s1 = "1\n2\n3\n|b\n|c\nd\n|<yok>|<yok>|", "1\nTWO\n3\n|B\n|c\nD\n|new\n|<yok>|"
	const s2, s3 = "1\nTwo!\n3\n|b\n|c\nD\n|new\n|late\n|", "1\nTwo!\n3\n|b\n|c\nD\n|newer\n|late\n|"
	one := madeJob(t, a, "chain.001", func(dir string) {
		put(t, dir, "a.txt", "1\nTWO\n3\n")
		put(t, dir, "b.txt", "B\n")
		put(t, dir, "c.txt", "c\nD\n")
		put(t, dir, "new.txt", "new\n")
	})
	apply(one, s1, nil)
	two := correctJob(t, a, one, "chain.002", func(dir string) {
		put(t, dir, "a.txt", "1\nTwo!\n3\n")
		put(t, dir, "b.txt", "b\n") // the correction takes this change back
		put(t, dir, "late.txt", "late\n")
	})
	if r := apply(two, s1, object{"dry_run": true}); r["applicable"] != true || r["replaces"] != one || r["edited_since_start"] != nil {
		t.Fatal(r)
	}
	if r := apply(two, s2, nil); r["applied"] != true || fmt.Sprint(r["restored"]) != "[b.txt]" {
		t.Fatal(r)
	}
	if r := apply(two, s2, nil); r["already_applied"] != true {
		t.Fatal(r)
	}
	// new.txt still comes from the first apply, a.txt from the second one.
	three := correctJob(t, a, two, "chain.003", func(dir string) { put(t, dir, "new.txt", "newer\n") })
	apply(three, s3, nil)
	if r := apply(one, s3, object{"undo": true}); r["undone"] != false {
		t.Fatal(r)
	}
	apply(three, s2, object{"undo": true})
	apply(two, s1, object{"undo": true})
	apply(one, s0, object{"undo": true})

	// An edit on top of the first result is never lost.
	apply(one, s1, nil)
	put(t, a.cwd, "a.txt", "1\nmine\n3\n")
	put(t, a.cwd, "b.txt", "mine\n")
	r := toolCall(t, a, "neon_apply", object{"id": two, "dry_run": true})
	if r["applicable"] != false || r["dry_run"] != true || !strings.Contains(fmt.Sprint(r["note"]), one) {
		t.Fatal(r)
	}
	r = toolCall(t, a, "neon_apply", object{"id": two, "files": []string{"late.txt"}})
	if r["applied"] != true || bodyOf(t, a.cwd, "a.txt") != "1\nmine\n3\n" || bodyOf(t, a.cwd, "b.txt") != "mine\n" {
		t.Fatal(r)
	}
}

func TestReviewRetryFindsItsJobAfterMoreEdits(t *testing.T) {
	a := gitProject(t, map[string]string{"a.txt": "one\n"})
	put(t, a.cwd, "a.txt", "two\n")
	args := toolArgs{Mode: "review", Task: "incele", RequestID: "retry.001"}
	id := submitTest(t, a, args)
	put(t, a.cwd, "a.txt", "three\n")
	if again, err := a.acceptDelegation(args, func(string) error { return errors.New("started twice") }); err != nil || again != id {
		t.Fatal(again, err)
	}
	args.Task = "başka"
	if _, err := a.acceptDelegation(args, func(string) error { return nil }); err == nil {
		t.Fatal("another goal counts as the same request")
	}
}

func TestBranchJobSucceedsAfterItsSavedPatchExpired(t *testing.T) {
	a := gitProject(t, nil)
	id := madeJob(t, a, "expired.001", func(dir string) { put(t, dir, "x.txt", "x\n") })
	mustApply(t, os.Remove(a.patchFile(id)))
	if r := jobStatus(t, a, id); r["success"] != true || r["patch_expired"] != true || r["commit"] == nil {
		t.Fatal(r)
	}
	// Moving the branch is still noticed.
	mustApply(t, runGit(a.cwd, "branch", "-f", jobOf(t, a, id).Branch, "HEAD"))
	if r := jobStatus(t, a, id); r["success"] != false {
		t.Fatal(r)
	}
}

func TestPatchDoesNotFollowTheUsersDiffSettings(t *testing.T) {
	a := gitProject(t, map[string]string{"src/x.txt": "x\n", ".gitignore": "*.tmp\n"}, "diff.noprefix", "true", "diff.mnemonicPrefix", "true")
	id := madeJob(t, a, "prefix.001", func(dir string) {
		put(t, dir, "src/x.txt", "y\n")
		put(t, dir, ".gitignore", "*.tmp\n*.log\n")
		put(t, dir, "tokenizer.go", "package x\n")
	})
	r := toolCall(t, a, "neon_task_diff", object{"id": id, "stat_only": true})
	if fmt.Sprint(r["files"]) != "[.gitignore src/x.txt tokenizer.go]" {
		t.Fatal(r)
	}
	if r = toolCall(t, a, "neon_task_diff", object{"id": id, "file": "src/x.txt"}); !strings.Contains(fmt.Sprint(r["patch"]), "a/src/x.txt b/src/x.txt") {
		t.Fatal(r)
	}
	if r = toolCall(t, a, "neon_apply", object{"id": id}); r["applied"] != true || bodyOf(t, a.cwd, "src/x.txt") != "y\n" {
		t.Fatal(r)
	}
}

func TestConsoleTextReadsOldCodePages(t *testing.T) {
	const want = "başarısız ğüşİöç"
	for page, raw := range map[uint32]string{
		1254: "ba\xfear\xfds\xfdz \xf0\xfc\xfe\xdd\xf6\xe7",
		857:  "ba\x9far\x8ds\x8dz \xa7\x81\x9f\x98\x94\x87",
		0:    want, // UTF-8 stays as it is on every computer
	} {
		if got := consoleText([]byte(raw), page, false); got != want {
			t.Errorf("%d: %q", page, got)
		}
	}
	log := &checkLog{page: 1254}
	_, _ = log.Write([]byte("FAIL: test_\xfe (a.B)\r\n"))
	if names, _ := log.failures(""); !slices.ContainsFunc(names, func(s string) bool { return strings.Contains(s, "ş") }) {
		t.Error(names)
	}
}

func TestUndoStopsWhenTheRecordChangedWhileItWaited(t *testing.T) {
	a := gitProject(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
	id := madeJob(t, a, "race.001", func(dir string) {
		put(t, dir, "a.txt", "A\n")
		put(t, dir, "b.txt", "B\n")
	})
	toolCall(t, a, "neon_apply", object{"id": id, "files": []string{"a.txt"}})
	unlock, err := a.guard(checkpointGuard)
	mustApply(t, err)
	done := make(chan error)
	go func() {
		_, e := a.undoApplied(toolArgs{ID: id})
		done <- e
	}()
	time.Sleep(700 * time.Millisecond) // the undo has read its record by now
	var record appliedPatch
	mustApply(t, loadPrivate(a.appliedFile(id), &record))
	record.Files, record.When = append(record.Files, "b.txt"), record.When+1
	record.Before["b.txt"], record.After["b.txt"] = []byte("b\n"), contentHash([]byte("B\n"))
	put(t, a.cwd, "b.txt", "B\n")
	mustApply(t, savePrivate(a.appliedFile(id), record))
	unlock()
	if e := <-done; e == nil || bodyOf(t, a.cwd, "a.txt") != "A\n" {
		t.Fatal(e, bodyOf(t, a.cwd, "a.txt"))
	}
	if _, err = a.undoApplied(toolArgs{ID: id}); err != nil || bodyOf(t, a.cwd, "a.txt")+bodyOf(t, a.cwd, "b.txt") != "a\nb\n" {
		t.Fatal(err)
	}
}

func TestApplyLeavesLinksAlone(t *testing.T) {
	a := folderFixture(t)
	id := submitTest(t, a, toolArgs{Task: "ekle", RequestID: "link.001", PatchOnly: true, codeArgs: codeArgs{Quick: true}})
	mustApply(t, a.runDelegation(id, func(w *App, _, _ string) (string, error) {
		put(t, w.cwd, "x.txt", "base.txt\n")
		return "ok", nil
	}, func(string) error { return nil }))
	var v verifiedPatch
	mustApply(t, loadPrivate(a.patchFile(id), &v))
	v.Patch = bytes.Replace(v.Patch, []byte("new file mode 100644"), []byte("new file mode 120000"), 1)
	mustApply(t, savePrivate(a.patchFile(id), v))
	b, err := a.view()
	mustApply(t, err)
	if _, err = a.applyJob(toolArgs{ID: id}, &b); err == nil || !strings.Contains(err.Error(), "x.txt bir bağlantı") || bodyOf(t, a.cwd, "x.txt") != "<yok>" {
		t.Fatal(err)
	}
}

func TestFindingLinesOfALongerQuote(t *testing.T) {
	diff := newFilePatch("a.go", []byte("package a\n\nfunc f() {\n\tif x == nil {\n\n\t\treturn\n\t}\n}\n\nfunc g() {\n\tif y == nil {\n\t\treturn\n\t}\n}\n"))
	for quote, line := range map[string]int{
		"func f() { if x == nil { return } }": 3, "+\tif x == nil {\n+\n+\t\treturn\n+\t}": 4, "== nil {\n\t\treturn\n\t}\n}": 0,
		"if y == nil { return } } … dahası yok": 0, "x == nil { return } } func g() { if y…": 4,
	} {
		_, _, found, err := parseFindings(replyJSON(object{"approved": false, "report": "r", "findings": []object{{"file": "a.go", "quote": quote, "severity": "high", "problem": "p", "fix": "f"}}}))
		mustApply(t, err)
		lineOf(&found[0], diff)
		if found[0].Line != line || found[0].Verified != (line > 0) {
			t.Errorf("%q: %+v", quote, found[0])
		}
	}
}

// Live finding: a correction warned that the result it continues from was not
// included, only because that result was already in the working files.
func TestCorrectionDoesNotMissItsOwnAppliedResult(t *testing.T) {
	a := gitProject(t, map[string]string{"a.txt": "a\n", "b.txt": "b\n"})
	one := madeJob(t, a, "carried.001", func(dir string) { put(t, dir, "a.txt", "A\n") })
	toolCall(t, a, "neon_apply", object{"id": one})
	left := func(id string) any {
		return jobStatus(t, a, id)["uncommitted_not_included"]
	}
	if got := left(correctJob(t, a, one, "carried.002", func(dir string) { put(t, dir, "b.txt", "B\n") })); got != nil {
		t.Fatal(got)
	}
	put(t, a.cwd, "a.txt", "A\nmine\n")
	if got := left(correctJob(t, a, one, "carried.003", func(dir string) { put(t, dir, "b.txt", "B\n") })); !strings.Contains(fmt.Sprint(got), "a.txt") {
		t.Fatal(got)
	}
	// Git names a new folder, not its files. The chain can have a job in the
	// middle that was never applied.
	put(t, a.cwd, "a.txt", "a\n")
	next := madeJob(t, a, "carried.005", func(dir string) { put(t, dir, "web/index.html", "<p>\n") })
	toolCall(t, a, "neon_apply", object{"id": next})
	for _, key := range []string{"carried.006", "carried.007"} {
		next = correctJob(t, a, next, key, func(dir string) { put(t, dir, key+".txt", "B\n") })
		if got := left(next); got != nil {
			t.Fatal(key, got)
		}
	}
	put(t, a.cwd, "web/mine.html", "<p>\n")
	if got := left(correctJob(t, a, next, "carried.008", func(dir string) { put(t, dir, "b.txt", "B\n") })); !strings.Contains(fmt.Sprint(got), "web/") {
		t.Fatal(got)
	}
	put(t, a.cwd, "a.txt", "A\nmine\n")
	if got := left(madeJob(t, a, "carried.004", func(dir string) { put(t, dir, "b.txt", "B\n") })); !strings.Contains(fmt.Sprint(got), "a.txt") {
		t.Fatal(got)
	}
}
