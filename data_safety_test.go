package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// madeJob runs a quick job whose only worker edits its own copy with edit.
func madeJob(t *testing.T, a *App, key string, edit func(dir string)) string {
	t.Helper()
	git := repository(a.project) != ""
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: key, PatchOnly: !git, codeArgs: codeArgs{Quick: true}})
	mustApply(t, a.runDelegation(id, func(w *App, _, _ string) (string, error) {
		edit(w.cwd)
		return "ok", nil
	}, func(string) error { return nil }))
	return id
}

func gitProject(t *testing.T, files map[string]string, config ...string) *App {
	t.Helper()
	a := gitFixture(t)
	allowDelegate(t, a)
	for i := 0; i < len(config); i += 2 {
		mustApply(t, runGit(a.cwd, "config", config[i], config[i+1]))
	}
	for name, body := range files {
		put(t, a.cwd, name, body)
	}
	if len(files) > 0 {
		mustApply(t, runGit(a.cwd, "add", "-A"))
		mustApply(t, runGit(a.cwd, "commit", "-qm", "files"))
	}
	return a
}

// hold opens a file as a program does that lets nobody replace or delete it.
func hold(t *testing.T, path string) (free func()) {
	t.Helper()
	h, err := windows.CreateFile(winText(path), windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	mustApply(t, err)
	return func() { windows.CloseHandle(h) }
}

func TestApplyCreatesAnEmptyFileInACRLFProject(t *testing.T) {
	a := gitProject(t, map[string]string{"win.txt": "a\r\nb\r\n"}, "core.autocrlf", "true")
	id := madeJob(t, a, "empty.001", func(dir string) {
		put(t, dir, "paket/__init__.py", "")
		put(t, dir, "win.txt", "")
	})
	if r := toolCall(t, a, "neon_apply", object{"id": id}); r["applied"] != true {
		t.Fatal(r)
	}
	if got := bodyOf(t, a.cwd, "paket/__init__.py") + "|" + bodyOf(t, a.cwd, "win.txt"); got != "|" {
		t.Fatalf("%q", got)
	}
	if r := toolCall(t, a, "neon_apply", object{"id": id, "undo": true}); r["undone"] != true || bodyOf(t, a.cwd, "paket/__init__.py") != "<yok>" || bodyOf(t, a.cwd, "win.txt") != "a\r\nb\r\n" {
		t.Fatal(r)
	}
}

func TestApplyGivesNewFilesTheLineEndsOfTheProject(t *testing.T) {
	a := gitProject(t, map[string]string{".gitattributes": "*.sh text eol=lf\n*.raw -text\n*.cmd text eol=crlf\n"}, "core.autocrlf", "true")
	files := map[string]string{"başlat.sh": "#!/bin/sh\necho\n", "x.raw": "a\nb\n", "y.cmd": "echo\n", "z.txt": "a\nb\n"}
	id := madeJob(t, a, "ends.0001", func(dir string) {
		for name, body := range files {
			put(t, dir, name, body)
		}
	})
	toolCall(t, a, "neon_apply", object{"id": id})
	for name, want := range map[string]string{"başlat.sh": "#!/bin/sh\necho\n", "x.raw": "a\nb\n", "y.cmd": "echo\r\n", "z.txt": "a\r\nb\r\n"} {
		if got := bodyOf(t, a.cwd, name); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestApplyIgnoresAttributesInsideThePatch(t *testing.T) {
	names := []string{".gitattributes", "lf.txt"}
	before := map[string][]byte{".gitattributes": []byte("*.txt text eol=crlf\n"), "lf.txt": []byte("a\nb\nc\n")}
	dir := t.TempDir()
	mustApply(t, runGit(dir, "init", "-q"))
	mustApply(t, runGit(dir, "config", "core.autocrlf", "false"))
	put(t, dir, ".gitattributes", "*.txt text eol=crlf\n")
	put(t, dir, "lf.txt", "a\nb\nc\n")
	mustApply(t, runGit(dir, "add", "-A"))
	mustApply(t, runGit(dir, "commit", "-qm", "x"))
	put(t, dir, ".gitattributes", "*.txt text eol=crlf\n# x\n")
	put(t, dir, "lf.txt", "a\nB\nc\n")
	mustApply(t, runGit(dir, "add", "-A"))
	patch, err := gitCall(dir, nil, "diff", "--cached", "--full-index", "--binary", "HEAD", "--")
	mustApply(t, err)
	parts := splitPatches(patch)
	after, _, conflicts, err := buildResult(names, map[string][]byte{names[0]: parts[0], names[1]: parts[1]}, before, nil, nil)
	mustApply(t, err)
	if len(conflicts) != 0 || string(after["lf.txt"]) != "a\nB\nc\n" {
		t.Fatalf("%v %q", conflicts, after["lf.txt"])
	}
}

func TestApplyKeepsOddLineEndsOutsideTheChange(t *testing.T) {
	rows := strings.Repeat("line\r\n", 8) + "end\r\n"
	a := gitProject(t, map[string]string{"odd.txt": rows, "mixed.txt": "a\r\nb\nc\nd\ne\nf\ng\n", "bom.txt": "\ufeffşu\r\nbu\r\n"}, "core.autocrlf", "true")
	id := madeJob(t, a, "odd.00001", func(dir string) {
		put(t, dir, "odd.txt", strings.Replace(bodyOf(t, dir, "odd.txt"), "end", "END", 1))
		put(t, dir, "mixed.txt", strings.Replace(bodyOf(t, dir, "mixed.txt"), "g", "G", 1))
		put(t, dir, "bom.txt", strings.Replace(bodyOf(t, dir, "bom.txt"), "bu", "BU", 1))
	})
	put(t, a.cwd, "odd.txt", "mine\r\r\n"+rows) // an edit with a doubled CR
	if r := toolCall(t, a, "neon_apply", object{"id": id}); r["applied"] != true {
		t.Fatal(r)
	}
	for name, want := range map[string]string{"odd.txt": "mine\r\r\n" + strings.Replace(rows, "end", "END", 1), "mixed.txt": "a\r\nb\nc\nd\ne\nf\nG\n", "bom.txt": "\ufeffşu\r\nBU\r\n"} {
		if got := bodyOf(t, a.cwd, name); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestApplyTwiceDoesNotRepeatTheChange(t *testing.T) {
	a := folderFixture(t)
	put(t, a.cwd, "rows.txt", strings.Repeat("0,\n", 8))
	id := madeJob(t, a, "twice.001", func(dir string) { put(t, dir, "rows.txt", strings.Repeat("0,\n", 9)) })
	toolCall(t, a, "neon_apply", object{"id": id})
	r := toolCall(t, a, "neon_apply", object{"id": id})
	if n := strings.Count(bodyOf(t, a.cwd, "rows.txt"), "0,"); n != 9 || r["already_applied"] != true {
		t.Fatal(n, r)
	}
}

func TestUndoAfterPartialAppliesRestoresAll(t *testing.T) {
	a := folderFixture(t)
	put(t, a.cwd, "boş.txt", "")
	put(t, a.cwd, "eski.txt", "gidecek")
	id := madeJob(t, a, "parts.001", func(dir string) {
		put(t, dir, "base.txt", "new\n")
		put(t, dir, "boş.txt", "dolu\n")
		put(t, dir, "yeni.txt", "")
		mustApply(t, os.Remove(filepath.Join(dir, "eski.txt")))
	})
	for _, files := range [][]string{{"base.txt", "yeni.txt"}, {"boş.txt"}, {"eski.txt"}} {
		if r := toolCall(t, a, "neon_apply", object{"id": id, "files": files}); r["applied"] != true {
			t.Fatal(r)
		}
	}
	state := func() string {
		return fmt.Sprintf("%q %q %q %q", bodyOf(t, a.cwd, "base.txt"), bodyOf(t, a.cwd, "boş.txt"), bodyOf(t, a.cwd, "yeni.txt"), bodyOf(t, a.cwd, "eski.txt"))
	}
	if got := state(); got != `"new\n" "dolu\n" "" "<yok>"` {
		t.Fatal(got)
	}
	if r := toolCall(t, a, "neon_apply", object{"id": id, "undo": true}); r["undone"] != true || state() != `"original\n" "" "<yok>" "gidecek"` {
		t.Fatal(r, state())
	}
}

func TestUndoReturnsToTheContentJustBeforeTheLastApply(t *testing.T) {
	a := folderFixture(t)
	lines := "1\n2\n3\n4\n5\n6\n7\n8\n9\n"
	put(t, a.cwd, "f.txt", lines)
	id := madeJob(t, a, "again.001", func(dir string) { put(t, dir, "f.txt", strings.Replace(lines, "1", "one", 1)) })
	toolCall(t, a, "neon_apply", object{"id": id})
	// The user takes the change out by hand, works on, and applies again.
	mine := strings.Replace(lines, "9", "my own line", 1)
	put(t, a.cwd, "f.txt", mine)
	if r := toolCall(t, a, "neon_apply", object{"id": id}); r["applied"] != true {
		t.Fatal(r)
	}
	toolCall(t, a, "neon_apply", object{"id": id, "undo": true})
	if got := bodyOf(t, a.cwd, "f.txt"); got != mine {
		t.Fatalf("%q", got)
	}
}

func TestUndoWorksAfterACrashBetweenTwoFiles(t *testing.T) {
	a := folderFixture(t)
	put(t, a.cwd, "b.txt", "b\n")
	id := madeJob(t, a, "crash.001", func(dir string) {
		put(t, dir, "a.txt", "a2\n")
		put(t, dir, "b.txt", "b2\n")
		put(t, dir, "base.txt", "c2\n")
	})
	toolCall(t, a, "neon_apply", object{"id": id})
	// The process ended after the first file: the record names all of them.
	put(t, a.cwd, "b.txt", "b\n")
	put(t, a.cwd, "base.txt", "original\n")
	r := toolCall(t, a, "neon_apply", object{"id": id, "undo": true})
	if got := bodyOf(t, a.cwd, "a.txt") + bodyOf(t, a.cwd, "b.txt") + bodyOf(t, a.cwd, "base.txt"); r["undone"] != true || got != "<yok>b\noriginal\n" {
		t.Fatal(r, got)
	}
}

func TestUndoRefusesAFileListInsteadOfIgnoringIt(t *testing.T) {
	a := folderFixture(t)
	id := madeJob(t, a, "some.0001", func(dir string) { put(t, dir, "a.txt", "a\n"); put(t, dir, "b.txt", "b\n") })
	toolCall(t, a, "neon_apply", object{"id": id})
	_, err := callArgs(a, "neon_apply", toolArgs{ID: id, Files: []string{"a.txt"}, codeArgs: codeArgs{Undo: true}})
	if err == nil || bodyOf(t, a.cwd, "b.txt") != "b\n" {
		t.Fatal(err, bodyOf(t, a.cwd, "b.txt"))
	}
}

func TestUndoOutlivesTheJobRecord(t *testing.T) {
	a := folderFixture(t)
	id := madeJob(t, a, "prune.001", func(dir string) { put(t, dir, "base.txt", "new\n") })
	toolCall(t, a, "neon_apply", object{"id": id})
	_, err := a.pruneTasks()
	mustApply(t, err)
	if r := toolCall(t, a, "neon_apply", object{"id": id, "undo": true}); r["undone"] != true || bodyOf(t, a.cwd, "base.txt") != "original\n" {
		t.Fatal(r)
	}
}

func TestApplyKeepsTheUndoRecordWhenItCannotRollBack(t *testing.T) {
	a := folderFixture(t)
	put(t, a.cwd, "a.txt", "old a\n")
	put(t, a.cwd, "b.txt", "old b\n")
	id := madeJob(t, a, "stuck.001", func(dir string) { put(t, dir, "a.txt", "new a\n"); put(t, dir, "b.txt", "new b\n") })
	first := filepath.Join(a.cwd, "a.txt")
	freeSecond := hold(t, filepath.Join(a.cwd, "b.txt"))
	held := make(chan func())
	go func() {
		for {
			if raw, _ := os.ReadFile(first); string(raw) == "new a\n" {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		held <- hold(t, first)
	}()
	_, err := callArgs(a, "neon_apply", toolArgs{ID: id})
	(<-held)()
	if err == nil || bodyOf(t, a.cwd, "a.txt") != "new a\n" {
		t.Fatal("the case was not reached", err, bodyOf(t, a.cwd, "a.txt"))
	}
	freeSecond()
	r := toolCall(t, a, "neon_apply", object{"id": id, "undo": true})
	if got := bodyOf(t, a.cwd, "a.txt") + bodyOf(t, a.cwd, "b.txt"); got != "old a\nold b\n" {
		t.Fatal(r, got)
	}
}

func TestApplyDoesNotOverwriteAnEditSavedWhileItWaits(t *testing.T) {
	a := folderFixture(t)
	id := madeJob(t, a, "race.0001", func(dir string) { put(t, dir, "base.txt", "neon\n") })
	path := filepath.Join(a.cwd, "base.txt")
	// An editor that keeps the file open and saves into it.
	h, err := windows.CreateFile(winText(path), windows.GENERIC_READ|windows.GENERIC_WRITE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	mustApply(t, err)
	editor := os.NewFile(uintptr(h), path)
	done := make(chan struct{})
	go func() {
		defer close(done)
		// Wait until the undo record exists: from then on files are written.
		for {
			if _, err := os.Stat(a.appliedFile(id)); err == nil {
				break
			}
			time.Sleep(time.Millisecond)
		}
		time.Sleep(60 * time.Millisecond)
		_, _ = editor.WriteString("saved in the editor\n")
		editor.Close()
	}()
	_, err = callArgs(a, "neon_apply", toolArgs{ID: id})
	<-done
	if got := bodyOf(t, a.cwd, "base.txt"); got != "saved in the editor\n" || err == nil {
		t.Fatalf("%q %v", got, err)
	}
}

func TestApplyStopsWhenTheOldUndoRecordCannotBeRead(t *testing.T) {
	a := folderFixture(t)
	id := madeJob(t, a, "record.01", func(dir string) { put(t, dir, "a.txt", "a\n"); put(t, dir, "base.txt", "new\n") })
	toolCall(t, a, "neon_apply", object{"id": id, "files": []string{"base.txt"}})
	raw, err := os.ReadFile(a.appliedFile(id))
	mustApply(t, err)
	mustApply(t, os.WriteFile(a.appliedFile(id), []byte("damaged"), 0600))
	if _, err = callArgs(a, "neon_apply", toolArgs{ID: id, Files: []string{"a.txt"}}); err == nil {
		t.Fatal("the only record of the old content was replaced")
	}
	mustApply(t, os.WriteFile(a.appliedFile(id), raw, 0600))
	toolCall(t, a, "neon_apply", object{"id": id, "undo": true})
	if got := bodyOf(t, a.cwd, "base.txt"); got != "original\n" {
		t.Fatal(got)
	}
}

func TestApplyRefusesNamesThatDifferOnlyInCase(t *testing.T) {
	a := folderFixture(t)
	put(t, a.cwd, "Oku.txt", "text\n")
	id := madeJob(t, a, "case.0001", func(dir string) { put(t, dir, "a.txt", "a\n") })
	patch := "diff --git a/Oku.txt b/Oku.txt\ndeleted file mode 100644\nindex 8e27be7d6154a1f68ea9160ef0e18691d20560dc..0000000000000000000000000000000000000000\n--- a/Oku.txt\n+++ /dev/null\n@@ -1 +0,0 @@\n-text\n" +
		"diff --git a/oku.txt b/oku.txt\nnew file mode 100644\nindex 0000000000000000000000000000000000000000..8e27be7d6154a1f68ea9160ef0e18691d20560dc\n--- /dev/null\n+++ b/oku.txt\n@@ -0,0 +1 @@\n+text\n"
	mustApply(t, savePrivate(a.patchFile(id), verifiedPatch{Patch: []byte(patch), Files: []string{"Oku.txt", "oku.txt"}}))
	_, err := callArgs(a, "neon_apply", toolArgs{ID: id})
	if got := bodyOf(t, a.cwd, "Oku.txt"); got != "text\n" {
		t.Fatal("the file was deleted", err)
	}
}

func TestSecondJobOnTheSameFileUndoesInOrder(t *testing.T) {
	a := folderFixture(t)
	one := madeJob(t, a, "order.001", func(dir string) { put(t, dir, "base.txt", "one\n") })
	toolCall(t, a, "neon_apply", object{"id": one})
	two := madeJob(t, a, "order.002", func(dir string) { put(t, dir, "base.txt", "two\n") })
	toolCall(t, a, "neon_apply", object{"id": two})
	if r := toolCall(t, a, "neon_apply", object{"id": one, "undo": true}); r["undone"] != false || bodyOf(t, a.cwd, "base.txt") != "two\n" {
		t.Fatal(r)
	}
	toolCall(t, a, "neon_apply", object{"id": two, "undo": true})
	toolCall(t, a, "neon_apply", object{"id": one, "undo": true})
	if got := bodyOf(t, a.cwd, "base.txt"); got != "original\n" {
		t.Fatal(got)
	}
}

func TestApplyLeavesAReadOnlyFileAndTheRestAlone(t *testing.T) {
	a := folderFixture(t)
	put(t, a.cwd, "z.txt", "z\n")
	id := madeJob(t, a, "ronly.001", func(dir string) {
		put(t, dir, "base.txt", "new\n")
		put(t, dir, "yeni/x.txt", "x\n")
		put(t, dir, "z.txt", "z2\n")
	})
	mustApply(t, os.Chmod(filepath.Join(a.cwd, "z.txt"), 0400))
	defer os.Chmod(filepath.Join(a.cwd, "z.txt"), 0600)
	_, err := callArgs(a, "neon_apply", toolArgs{ID: id})
	if got := bodyOf(t, a.cwd, "base.txt") + bodyOf(t, a.cwd, "yeni/x.txt") + bodyOf(t, a.cwd, "z.txt"); err == nil || got != "original\n<yok>z\n" {
		t.Fatal(err, got)
	}
	if _, err = os.Stat(a.appliedFile(id)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a record of an apply that did not happen", err)
	}
}

func TestApplyDoesNotDeleteAReadOnlyFile(t *testing.T) {
	a := folderFixture(t)
	put(t, a.cwd, "kilitli.txt", "z\n")
	id := madeJob(t, a, "ronly.002", func(dir string) { mustApply(t, os.Remove(filepath.Join(dir, "kilitli.txt"))) })
	path := filepath.Join(a.cwd, "kilitli.txt")
	mustApply(t, os.Chmod(path, 0400))
	defer os.Chmod(path, 0600)
	for _, dry := range []bool{true, false} {
		_, err := callArgs(a, "neon_apply", toolArgs{ID: id, codeArgs: codeArgs{DryRun: dry}})
		if err == nil || bodyOf(t, a.cwd, "kilitli.txt") != "z\n" {
			t.Fatal(dry, err, bodyOf(t, a.cwd, "kilitli.txt"))
		}
	}
}

func TestApplyDoesNotFollowAJunction(t *testing.T) {
	a := folderFixture(t)
	id := madeJob(t, a, "junct.001", func(dir string) { put(t, dir, "alt/x.txt", "x\n") })
	outside := t.TempDir()
	mustApply(t, ensureJunction(outside, filepath.Join(a.cwd, "alt")))
	_, err := callArgs(a, "neon_apply", toolArgs{ID: id})
	if list, _ := os.ReadDir(outside); err == nil || len(list) != 0 {
		t.Fatal(err, list)
	}
}

func TestCopyTakesATrackedFileWhoseNameChangedCase(t *testing.T) {
	a := gitProject(t, map[string]string{"Kod/Şema.py": "x = 1\n", ".gitignore": "gizli.txt\n"})
	mustApply(t, os.Rename(filepath.Join(a.cwd, "Kod", "Şema.py"), filepath.Join(a.cwd, "Kod", "ara")))
	mustApply(t, os.Rename(filepath.Join(a.cwd, "Kod", "ara"), filepath.Join(a.cwd, "Kod", "şema.py")))
	put(t, a.cwd, "gizli.txt", "ignored\n")
	known, err := gitCopyNames(a.cwd)
	mustApply(t, err)
	plan, err := planCopy(a.cwd, nil, known)
	mustApply(t, err)
	if got := filepath.ToSlash(strings.Join(plan.Files, " ")); got != "Kod/şema.py base.txt" {
		t.Fatal(got, plan.Skips)
	}
	if plan, err = planCopy(a.cwd, []string{"kod"}, known); err != nil || len(plan.Files) != 1 {
		t.Fatal(plan, err)
	}
}

func TestCopySkipsJunctionsAndProtectedFiles(t *testing.T) {
	a := folderFixture(t)
	outside := t.TempDir()
	put(t, outside, "dış.txt", "outside\n")
	mustApply(t, ensureJunction(outside, filepath.Join(a.cwd, "bağ")))
	put(t, a.cwd, ".gizli/x.txt", "x\n")
	put(t, a.cwd, "api_key.txt", "x\n")
	put(t, a.cwd, "kod.py", "TOKEN = \"ghp_"+strings.Repeat("aB3dE6", 6)+"\"\n")
	plan, err := planCopy(a.cwd, nil, nil)
	mustApply(t, err)
	if got := strings.Join(plan.Files, " "); got != "base.txt kod.py" {
		t.Fatal(got)
	}
	if _, reason, err := copySource(filepath.Join(a.cwd, "kod.py")); err != nil || reason != "secret" {
		t.Fatal(reason, err)
	}
	if _, err = planCopy(a.cwd, []string{"bağ"}, nil); err == nil {
		t.Fatal("a junction was accepted as a start folder")
	}
}

func TestShortNameDoesNotCopyAProtectedFile(t *testing.T) {
	a := folderFixture(t)
	put(t, a.cwd, "aws-credentials-list.txt", "x\n")
	put(t, a.cwd, ".saklı klasör/notlar.txt", "x\n")
	checked := false
	for _, name := range []string{"aws-credentials-list.txt", ".saklı klasör"} {
		short := filepath.Base(shortPathSpelling(filepath.Join(a.cwd, name)))
		if !strings.Contains(short, "~") {
			continue
		}
		checked = true
		if plan, err := planCopy(a.cwd, []string{short}, nil); err == nil {
			t.Error(name, plan.Files)
		}
	}
	if !checked {
		t.Skip("this drive keeps no short names")
	}
}

func TestShortNameDoesNotOpenAProtectedInput(t *testing.T) {
	a := gitFixture(t)
	checked := false
	for _, name := range []string{".env.uzunca.txt", "aws-credentials-list.txt", ".saklı klasör/notlar.txt"} {
		put(t, a.cwd, name, "x\n")
		full := filepath.Join(a.cwd, filepath.FromSlash(name))
		short := shortPathSpelling(full)
		rel, err := filepath.Rel(shortPathSpelling(a.cwd), short)
		if short == "" || err != nil || !strings.Contains(rel, "~") {
			continue
		}
		checked = true
		for _, spelling := range []string{rel, filepath.Join(a.cwd, rel)} {
			if _, label, err := localInput(a.inputRoots(), spelling); err == nil {
				t.Errorf("%s was opened as %s", name, label)
			}
		}
	}
	if !checked {
		t.Skip("this drive keeps no short names")
	}
}

func TestCleanupKeepsTheResultAWaitingCorrectionNeeds(t *testing.T) {
	a := folderFixture(t)
	id := madeJob(t, a, "wait.0001", func(dir string) { put(t, dir, "base.txt", "new\n") })
	fix := submitTest(t, a, toolArgs{ID: id, Task: "sürdür", RequestID: "wait.0002"})
	old := time.Now().Add(-savedResultTime - time.Hour)
	mustApply(t, os.Chtimes(a.patchFile(id), old, old))
	for _, all := range []bool{false, true} {
		_, err := a.cleanup(false, all)
		mustApply(t, err)
		if _, _, err = a.jobPatch(ptr(mustView(t, a)).find(id)); err != nil {
			t.Fatal(fix, err)
		}
	}
}

func TestCleanupKeepsAVerifiedPatchThatWasNotDelivered(t *testing.T) {
	a := gitProject(t, nil)
	id := madeJob(t, a, "deliv.001", func(dir string) { put(t, dir, "base.txt", "new\n") })
	mustApply(t, a.update(id, "", func(t *taskItem) { t.Phase, t.Error = "başarısız", "dal oluşturulamadı" }))
	_, err := a.cleanup(false, false)
	mustApply(t, err)
	if _, _, err = a.jobPatch(ptr(mustView(t, a)).find(id)); err != nil {
		t.Fatal(err)
	}
}

func TestCleanupWithoutGitKeepsUndoDataOfQueueTasks(t *testing.T) {
	a := gitFixture(t)
	id := runID()
	mustApply(t, a.alter(func(b *board) error {
		b.Tasks = append(b.Tasks, taskItem{ID: id, Task: "x", Phase: "tamamlandı", Files: []string{"base.txt"}})
		return nil
	}))
	head := gitValue(t, a.cwd, "rev-parse", "HEAD")
	mustApply(t, savePrivate(a.patchFile(id), verifiedPatch{Head: head, Patch: []byte("p"), Before: map[string][]byte{"base.txt": []byte("mine")}}))
	t.Setenv("PATH", t.TempDir()) // Git cannot be found
	_, err := a.cleanup(false, false)
	mustApply(t, err)
	if _, err = os.Stat(a.patchFile(id)); err != nil {
		t.Fatal(err)
	}
}

func TestCleanupLeavesTheCopyOfARunningJob(t *testing.T) {
	a := folderFixture(t)
	temp := canonical(t.TempDir())
	t.Setenv("TEMP", temp)
	t.Setenv("TMP", temp)
	old := time.Now().Add(-48 * time.Hour)
	var rep cleanupReport
	id := madeJob(t, a, "sleep.001", func(dir string) {
		// The computer slept for two days while the job waited.
		marks, _ := filepath.Glob(filepath.Join(temp, workCopyPrefix+"*", workCopyMark))
		if len(marks) != 1 {
			t.Fatal(marks)
		}
		mustApply(t, os.Chtimes(marks[0], old, old))
		mustApply(t, cleanWorkCopies(false, &rep))
		put(t, dir, "base.txt", "new\n")
	})
	if rep.Previews != 0 || jobStatus(t, a, id)["success"] != true {
		t.Fatal(rep, jobStatus(t, a, id))
	}
	if left, _ := filepath.Glob(filepath.Join(temp, workCopyPrefix+"*")); len(left) != 0 {
		t.Fatal("the finished job left its copy", left)
	}
}

func tidySample(t *testing.T, files map[string]string) (string, []string) {
	t.Helper()
	dir := t.TempDir()
	mustApply(t, runGit(dir, "init", "-q"))
	mustApply(t, runGit(dir, "config", "core.autocrlf", "false"))
	mustApply(t, runGit(dir, "commit", "-qm", "x", "--allow-empty"))
	for name, body := range files {
		put(t, dir, name, body)
	}
	mustApply(t, runGit(dir, "add", "-A"))
	left, _, err := tidyFormat(dir, "HEAD")
	mustApply(t, err)
	return dir, left
}

func TestTidyFormatKeepsBlanksThatCarryMeaning(t *testing.T) {
	files := map[string]string{
		"satır.tsv":               "ad\tsoyad\t\nali\t\t\n",
		"Makefile":                "SEP = x \nall:\n\techo\n",
		"fix.patch":               "--- a\n+++ b\n@@ -1,3 +1,3 @@\n x\n \n-a \n+b \n",
		"__snapshots__/a.snap":    "exports[`x`] = `a  \nb`;\n",
		"şablon.js":               "const s = `a  \nb`;\n",
		"metin.py":                "s = \"\"\"a  \nb\"\"\"\n",
		"makro.c":                 "#define A 1 // \\ \nint x;\n",
		"beklenen/çıktı.txt":      "toplam: \n\n\n",
		"ayar.properties":         "sep=, \n",
		"liste.yaml":              "a: |\n  x  \n",
		"sorgu.sql":               "select 'a  \nb';\n",
		"betik.sh":                "cat <<X\na  \nX\n",
		"kaynak/Metinler.tr.resx": "<a>x  \ny</a>\n",
	}
	dir, left := tidySample(t, files)
	if len(left) != 0 {
		t.Error("a model call would be spent on", left)
	}
	for name, want := range files {
		if got := bodyOf(t, dir, name); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
}

func TestTidyFormatRepairsCombinedRowsAndOddNames(t *testing.T) {
	dir, left := tidySample(t, map[string]string{"a.go": "package a\n\n \tvar x = 1  \n", "+page.ts": "let a = 1  \n"})
	if len(left) != 0 || bodyOf(t, dir, "a.go") != "package a\n\n \tvar x = 1\n" || bodyOf(t, dir, "+page.ts") != "let a = 1\n" {
		t.Fatal(left, bodyOf(t, dir, "a.go"), bodyOf(t, dir, "+page.ts"))
	}
}

func TestTidyFormatAcceptsAHeadingOfSevenLetters(t *testing.T) {
	_, left := tidySample(t, map[string]string{"KURULUM.md": "Kurulum\n=======\n\nmetin\n", "a.go": "package a\n=======\n", "b.md": "<<<<<<< x\na\n=======\nb\n>>>>>>> y\n"})
	if got := strings.Join(left, " "); strings.Contains(got, "KURULUM") || !strings.Contains(got, "a.go:2") || strings.Count(got, "b.md") != 3 {
		t.Fatal(left)
	}
}

func TestTidyFormatReadsAVeryLongReport(t *testing.T) {
	if _, left := tidySample(t, map[string]string{"sabit-genişlik-listesi.txt": strings.Repeat("x \n", 120000)}); len(left) != 0 {
		t.Fatal(len(left))
	}
}

func TestApplyDoesNotTakeAnOlderPatchForTheNewOne(t *testing.T) {
	a := folderFixture(t)
	id := madeJob(t, a, "newer.001", func(dir string) { put(t, dir, "base.txt", "half\n") })
	toolCall(t, a, "neon_apply", object{"id": id})
	// A resumed job has the same number and a longer patch.
	v, _, err := a.jobPatch(ptr(mustView(t, a)).find(id))
	mustApply(t, err)
	v.Patch = []byte(strings.Replace(strings.Replace(string(v.Patch), "+half", "+half\n+rest", 1), "@@ -1 +1 @@", "@@ -1 +1,2 @@", 1))
	mustApply(t, savePrivate(a.patchFile(id), v))
	if r, err := a.applyJob(toolArgs{ID: id}, ptr(mustView(t, a))); err == nil || !strings.Contains(err.Error(), "undo=true") {
		t.Fatal(r, err)
	}
	if r := toolCall(t, a, "neon_apply", object{"id": id, "files": []string{"base.txt"}}); r["already_applied"] == true || r["conflicts"] == nil {
		t.Fatal(r)
	}
	toolCall(t, a, "neon_apply", object{"id": id, "undo": true})
	if r := toolCall(t, a, "neon_apply", object{"id": id}); r["applied"] != true || bodyOf(t, a.cwd, "base.txt") != "half\nrest\n" {
		t.Fatal(r)
	}
}

func TestApplyNamesFilesThatTheJobSawDifferently(t *testing.T) {
	a := folderFixture(t)
	block := "{\n  a\n  b\n  c\n  eski\n  d\n  e\n  f\n}\n"
	put(t, a.cwd, "iki.txt", "bir\n"+block+"iki\n"+block)
	id := madeJob(t, a, "moved.001", func(dir string) {
		put(t, dir, "iki.txt", strings.Replace(bodyOf(t, dir, "iki.txt"), "eski", "yeni", 1))
		put(t, dir, "base.txt", "new\n")
	})
	// The user removed the first block. The same lines still exist below.
	put(t, a.cwd, "iki.txt", "iki\n"+block)
	for _, dry := range []bool{true, false} {
		if r := toolCall(t, a, "neon_apply", object{"id": id, "dry_run": dry}); fmt.Sprint(r["edited_since_start"]) != "[iki.txt]" {
			t.Fatal(r)
		}
	}
	b := gitProject(t, map[string]string{"win.txt": "a\r\nb\r\n"}, "core.autocrlf", "true")
	id = madeJob(t, b, "moved.002", func(dir string) { put(t, dir, "win.txt", "a\r\nB\r\n") })
	if r := toolCall(t, b, "neon_apply", object{"id": id}); r["applied"] != true || r["edited_since_start"] != nil {
		t.Fatal(r)
	}
}
