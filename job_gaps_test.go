package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// These tests cover changes in the code that job_code_test.go did not notice.

const onePartPlan = `{"tasks":["a"],"files":[["part-1.txt"]],"models":["neon"]}`

func finishedPatch(t *testing.T, a *App, key string) string {
	t.Helper()
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: key, PatchOnly: true, MaxCalls: 6})
	mustApply(t, a.runDelegation(id, writes(onePartPlan, map[string]string{"part-1.txt": "one\n"}, approved), verifyCombined))
	return id
}

func TestApplyRefusals(t *testing.T) {
	a := folderFixture(t)
	id := finishedPatch(t, a, "gaps.0001")
	refused := func(args toolArgs, want string) {
		t.Helper()
		args.ID = id
		if _, err := a.applyJob(args, ptr(mustView(t, a))); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want %q", err, want)
		}
		if bodyOf(t, a.cwd, "part-1.txt") != "<yok>" {
			t.Fatal("a refused call wrote the file")
		}
	}
	refused(toolArgs{Files: []string{"part-1.txt", "yok.txt"}}, "part-1.txt")
	mustApply(t, a.alter(func(b *board) error { b.Blocked = true; return nil }))
	refused(toolArgs{}, "otomasyon kapalı")
	mustApply(t, a.alter(func(b *board) error { b.Blocked = false; return nil }))

	// The saved record is a file on disk. It must not choose any path.
	for _, name := range []string{".env", "../out.txt", ".git/config", "-x"} {
		mustApply(t, savePrivate(a.patchFile(id), verifiedPatch{Patch: newFilePatch(name, []byte("x\n")), Files: []string{name}}))
		refused(toolArgs{}, "korumalı")
	}
}

func TestUndoCanBeTriedFirst(t *testing.T) {
	a := folderFixture(t)
	id := finishedPatch(t, a, "gaps.0002")
	toolCall(t, a, "neon_apply", object{"id": id})
	r := toolCall(t, a, "neon_apply", object{"id": id, "undo": true, "dry_run": true})
	if r["applicable"] != true || r["undone"] != false || bodyOf(t, a.cwd, "part-1.txt") != "one\n" {
		t.Fatal(r)
	}
	if r = toolCall(t, a, "neon_apply", object{"id": id, "undo": true}); r["undone"] != true || bodyOf(t, a.cwd, "part-1.txt") != "<yok>" {
		t.Fatal(r)
	}
}

func TestDraftPassesTheSameFiltersAsAResult(t *testing.T) {
	for name, body := range map[string]string{
		"plain.txt":        "x\n",
		"config.txt":       "password = \"hunter2-Zq81xK\"\n",
		"token_reader.txt": "x\n",
	} {
		a := folderFixture(t)
		id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "gaps.0003", PatchOnly: true, MaxCalls: 6})
		w := *a
		w.flow = &automation{id: id, delegation: ptr(mustView(t, a)).find(id).Delegate}
		dir := t.TempDir()
		mustApply(t, runGit(dir, "init", "-q"))
		mustApply(t, runGit(dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-q", "--allow-empty", "-m", "x"))
		put(t, dir, name, body)
		w.keepDraft(dir, "HEAD", errors.New("ali@example.com yazdı"))
		d := ptr(mustView(t, a)).find(id).Delegate
		_, err := os.Stat(a.draftFile(id))
		if name == "plain.txt" {
			if err != nil || d.Draft == "" || strings.Contains(d.Draft, "example.com") {
				t.Errorf("%v %q", err, d.Draft)
			}
		} else if err == nil || d.Draft != "" || d.DraftProblem == "" {
			t.Errorf("%s: %v %q %q", name, err, d.Draft, d.DraftProblem)
		}
	}
}

func TestCorrectionKeepsHowTheFirstJobWasRun(t *testing.T) {
	a := reviewFixture(t)
	put(t, a.cwd, "src/new.txt", "new\n")
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "gaps.0004", IncludeUncommitted: true, Paths: []string{"src"}, MaxCalls: 6})
	mustApply(t, a.runDelegation(id, writes(`{"tasks":["a"],"files":[["src/new.txt"]],"models":["neon"]}`, map[string]string{"src/new.txt": "newer\n"}, approved), verifyCombined))
	fix := submitTest(t, a, toolArgs{ID: id, Task: "sürdür", RequestID: "gaps.0005", MaxCalls: 6})
	if d := ptr(mustView(t, a)).find(fix).Delegate; !d.PatchOnly || !d.IncludeUncommitted || fmt.Sprint(d.Paths) != "[src]" {
		t.Fatal(d.PatchOnly, d.IncludeUncommitted, d.Paths)
	}
}

func TestDeletedBranchCannotBeCorrected(t *testing.T) {
	a := reviewFixture(t)
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "gaps.0006", MaxCalls: 6})
	mustApply(t, a.runDelegation(id, writes(onePartPlan, map[string]string{"part-1.txt": "x\n"}, approved), verifyCombined))
	mustApply(t, a.update(id, "", func(x *taskItem) { x.BranchDeleted = true }))
	_, err := a.acceptDelegation(toolArgs{ID: id, Task: "sürdür", RequestID: "gaps.0007"}, func(string) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "dalı silinmiş") {
		t.Fatal(err)
	}
}

// A file that Git ignores can be private. The name of its folder must not be
// the only reason that it stays here.
func TestUncommittedCopyLeavesOutIgnoredAndOtherFiles(t *testing.T) {
	a := reviewFixture(t)
	put(t, a.cwd, ".gitignore", "ozel-notlar.txt\n")
	put(t, a.cwd, "ozel-notlar.txt", "private\n")
	put(t, a.cwd, "yeni.txt", "new\n")
	put(t, a.cwd, "big.txt", strings.Repeat("x", maxCopyFileSize+1))
	put(t, a.cwd, "secret_store/a.txt", "x\n")
	put(t, a.cwd, "auth.json", "{}\n")
	put(t, a.cwd, "ic/a.txt", "x\n")
	mustApply(t, runGit(filepath.Join(a.cwd, "ic"), "init", "-q"))
	known, err := gitCopyNames(a.project)
	mustApply(t, err)
	p, err := planCopy(a.project, nil, known)
	mustApply(t, err)
	got := fmt.Sprint(p.Files)
	for _, name := range []string{"ozel-notlar", "big.txt", "secret_store", "auth.json", "ic"} {
		if strings.Contains(got, name) {
			t.Errorf("%s was copied: %s", name, got)
		}
	}
	if !strings.Contains(got, "yeni.txt") || p.Skips["ignored"].Count != 1 || p.Skips["too_large"].Count != 1 || p.Skips["nested_repository"].Count != 1 {
		t.Error(got, p.Skips)
	}
	for _, name := range []string{"secret_store/a.txt", "ic/a.txt"} {
		if _, err = planCopy(a.project, []string{name}, nil); err == nil {
			t.Errorf("%s was accepted as a path", name)
		}
	}
}

func TestRetryFindsItsJobAfterTheFolderChanged(t *testing.T) {
	a := folderFixture(t)
	put(t, a.cwd, "src/app.py", "x = 1\n")
	args := toolArgs{Task: "yap", RequestID: "gaps.0008", PatchOnly: true, Paths: []string{"src"}, MaxCalls: 6}
	id := submitTest(t, a, args)
	mustApply(t, os.RemoveAll(filepath.Join(a.cwd, "src")))
	if again := submitTest(t, a, args); again != id {
		t.Fatal(again, id)
	}
}

func TestWaitingAndExpiredJobsSayWhy(t *testing.T) {
	a := folderFixture(t)
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "gaps.0009", PatchOnly: true, MaxCalls: 6})
	mustApply(t, a.update(id, "", func(x *taskItem) { x.Delegate.QuotaUntil = time.Now().Add(time.Hour).UnixMilli() }))
	if job := jobStatus(t, a, id); job["waiting_for"] != "quota" || job["retry_at"] == nil {
		t.Error(job)
	}
	b := mustView(t, a)
	b.find(id).Delegate.QuotaUntil = 1
	job := object{}
	if a.jobState(job, b.find(id), &b); job["waiting_for"] != nil {
		t.Error("nothing runs, but the job waits", job)
	}
	b.Tasks = append(b.Tasks, taskItem{ID: runID(), Task: "panel", Phase: "çalışıyor", Owner: "x"})
	if a.jobState(job, b.find(id), &b); job["waiting_for"] != "queue" || job["retry_at"] != nil {
		t.Error(job)
	}

	a = folderFixture(t)
	id = finishedPatch(t, a, "gaps.0010")
	mustApply(t, os.Remove(a.patchFile(id)))
	if job := jobStatus(t, a, id); job["patch_expired"] != true || job["patch_available"] != false {
		t.Error(job)
	}
}

func TestQuotaWaitIsNotWork(t *testing.T) {
	now := time.Now()
	c := jobClock{last: now}
	for range 3600 {
		now = now.Add(time.Second)
		mustApply(t, c.tick(now, true, true))
	}
	if c.work != 0 || c.waited != time.Hour {
		t.Fatal(c.work, c.waited)
	}
}

func TestLeftOutEditsDoNotNameProtectedFiles(t *testing.T) {
	a := reviewFixture(t)
	// Only the rule for protected names knows a dot file.
	put(t, a.cwd, ".ozel.txt", "x\n")
	put(t, a.cwd, "notlar.txt", "x\n")
	l := a.leftOut("")
	if l == nil || l.Untracked != 2 || fmt.Sprint(l.Files) != "[notlar.txt]" {
		t.Fatal(l)
	}
}

func TestReportsOfManyJobsShareOneLimit(t *testing.T) {
	a := folderFixture(t)
	var ids []string
	for i := range 4 {
		id := submitTest(t, a, toolArgs{Mode: "consult", Task: "soru", RequestID: fmt.Sprintf("share.%03d", i)})
		finishTest(t, a, id, strings.Repeat("rapor ", 1600))
		ids = append(ids, id)
	}
	text, ok, err := a.waitMany(nil, ids, "all", 0, true, false)
	mustApply(t, err)
	whole := 0
	for _, r := range parseReply(t, text)["results"].([]any) {
		if row := r.(object); row["report"] != nil {
			whole++
		} else if row["read_more"] != "neon_read_report" || row["report_chars"] == nil {
			t.Error(row)
		}
	}
	if !ok || whole != 2 || len(text) > maxInlineReport+4000 {
		t.Fatal(ok, whole, len(text))
	}
}

func TestReviewWithABudgetIsAJob(t *testing.T) {
	if !(toolArgs{MaxCalls: 1}).reviewJob() || !(toolArgs{Base: "HEAD~1"}).reviewJob() || (toolArgs{Goal: "bak"}).reviewJob() {
		t.Fatal("a direct review cannot keep a budget")
	}
}

func TestResumeRefusalNamesTheNextStep(t *testing.T) {
	a := folderFixture(t)
	refusal := func(id, key string) string {
		t.Helper()
		err := a.resumeDelegation(id, key, 0, func(string) error { return nil })
		if err == nil {
			t.Fatal("resumed")
		}
		return err.Error()
	}
	id := madeJob(t, a, "refuse.001", func(dir string) { put(t, dir, "x.txt", "x\n") })
	if s := refusal(id, "refuse.r01"); !strings.Contains(s, "neon_revise") {
		t.Error(s)
	}
	id = submitTest(t, a, toolArgs{Task: "yap", RequestID: "refuse.002", PatchOnly: true, codeArgs: codeArgs{Quick: true}})
	if a.runDelegation(id, func(*App, string, string) (string, error) { return "", errors.New("bozuk") }, func(string) error { return nil }) == nil {
		t.Fatal("the job must fail")
	}
	if s := refusal(id, "refuse.r02"); strings.Contains(s, "bütçe") || !strings.Contains(s, "Yeni bir iş") {
		t.Error(s)
	}
	id = submitTest(t, a, toolArgs{Mode: "consult", Task: "soru", RequestID: "refuse.003", MaxCalls: 1})
	mustApply(t, a.alter(func(b *board) error {
		job := b.find(id)
		job.Phase, job.Owner, job.ModelCalls = "başarısız", "", 1
		return nil
	}))
	if s := refusal(id, "refuse.r03"); !strings.Contains(s, "max_calls") {
		t.Error(s)
	}
	mustApply(t, a.alter(func(b *board) error {
		b.find(id).Delegate.Cancel = true
		return nil
	}))
	if s := refusal(id, "refuse.r04"); !strings.Contains(s, "iptal") {
		t.Error(s)
	}
}
