package main

import (
	"os"
	"reflect"
	"testing"
)

// saveLikeOlder writes the board as 6.3.5 does: without any newer field.
func saveLikeOlder(t *testing.T, a *App, edit func(b map[string]any)) {
	t.Helper()
	var b map[string]any
	mustApply(t, loadPrivate(a.boardPath(), &b))
	for _, name := range []string{"Format", "InputFolders", "ToolFolders"} {
		delete(b, name)
	}
	tasks, _ := b["Tasks"].([]any)
	for _, row := range tasks {
		d, _ := row.(map[string]any)["Delegate"].(map[string]any)
		for _, record := range []any{codeRecord{}, mediaRecord{}, readRecord{}, checkRecord{}} {
			for _, f := range reflect.VisibleFields(reflect.TypeOf(record)) {
				delete(d, f.Name)
			}
		}
		list, _ := d["Evidence"].([]any)
		for _, e := range list {
			delete(e.(map[string]any), "clipped")
		}
		if c, _ := d["Coverage"].(map[string]any); c != nil {
			delete(c, "Refused")
		}
	}
	if edit != nil {
		edit(b)
	}
	mustApply(t, savePrivate(a.boardPath(), b))
}

func TestOlderSessionDoesNotDropNewFields(t *testing.T) {
	a := folderFixture(t)
	mustApply(t, a.alter(func(b *board) error {
		b.InputFolders, b.ToolFolders = []string{`D:\kayit`}, []string{`D:\arac`}
		return nil
	}))
	one := madeJob(t, a, "older.0001", func(dir string) { put(t, dir, "part-1.txt", "one\n") })
	two := submitTest(t, a, toolArgs{ID: one, Task: "ikinciyi ekle", RequestID: "older.0002", codeArgs: codeArgs{Quick: true}})
	mustApply(t, a.update(one, "", func(t *taskItem) {
		t.Delegate.Evidence = []evidence{{File: "a", Clipped: true}, {File: "b"}}
		t.Delegate.Coverage = &exploreCoverage{Refused: []refusedFile{{}}}
	}))
	want := mustView(t, a)
	saveLikeOlder(t, a, func(b map[string]any) { b["Paused"] = true })
	got := mustView(t, a)
	if !got.Paused {
		t.Fatal("the change of the older session is lost")
	}
	got.Paused, got.Format = false, want.Format
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v\n%+v", got, want)
	}
	// A job of the older session has no copy. Another one may reuse a number.
	saveLikeOlder(t, a, func(b map[string]any) {
		b["Paused"] = false
		b["Tasks"].([]any)[0].(map[string]any)["Delegate"].(map[string]any)["Key"] = "someone.else"
	})
	if d := mustView(t, a).Tasks[0].Delegate; d.Quick || d.Key != "someone.else" {
		t.Fatalf("%+v", d)
	}
	saveLikeOlder(t, a, func(b map[string]any) {
		b["Tasks"].([]any)[0].(map[string]any)["Delegate"].(map[string]any)["Key"] = "older.0001"
	})
	seen := ""
	mustApply(t, a.runDelegation(two, func(w *App, _, _ string) (string, error) {
		seen = bodyOf(t, w.cwd, "part-1.txt")
		put(t, w.cwd, "part-2.txt", "two\n")
		return "ok", nil
	}, func(string) error { return nil }))
	if seen != "one\n" || jobStatus(t, a, two)["reviewed"] != false {
		t.Fatal(seen, jobStatus(t, a, two))
	}
}

func TestApprovedFoldersSurviveAnOlderSwitch(t *testing.T) {
	a := folderFixture(t)
	mustApply(t, a.alter(func(b *board) error { b.InputFolders, b.AllowMCP = []string{`D:\kayit`}, false; return nil }))
	saveLikeOlder(t, a, nil)
	mustApply(t, a.alter(func(b *board) error { b.AllowMCP = true; return nil }))
	if got := mustView(t, a).InputFolders; len(got) != 1 {
		t.Fatal(got)
	}
}

func TestDamagedBoardCopyDoesNotLockTheProject(t *testing.T) {
	a := folderFixture(t)
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "older.0003", PatchOnly: true})
	saveLikeOlder(t, a, nil)
	mustApply(t, os.WriteFile(a.boardCopyPath(), []byte("bozuk"), 0600))
	if jobOf(t, a, id) == nil {
		t.Fatal("job lost")
	}
	mustApply(t, a.alter(func(*board) error { return nil }))
	saveLikeOlder(t, a, nil)
	if jobOf(t, a, id) == nil {
		t.Fatal("job lost")
	}
}
