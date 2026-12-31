package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func put(t *testing.T, root, name, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	mustApply(t, os.MkdirAll(filepath.Dir(path), 0700))
	mustApply(t, os.WriteFile(path, []byte(body), 0600))
}

func bodyOf(t *testing.T, root, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
	if errors.Is(err, os.ErrNotExist) {
		return "<yok>"
	}
	mustApply(t, err)
	return string(raw)
}

func callArgs(a *App, name string, args toolArgs) (string, error) {
	var m rpcMessage
	m.Params.Name = name
	m.Params.Arguments = args
	m.Params.Arguments.Project = a.project
	return a.callTool(m)
}

func toolCall(t *testing.T, a *App, name string, args object) map[string]any {
	t.Helper()
	// Decode the arguments as a client would send them.
	raw, err := json.Marshal(args)
	mustApply(t, err)
	var in toolArgs
	mustApply(t, json.Unmarshal(raw, &in))
	text, err := callArgs(a, name, in)
	mustApply(t, err)
	var out map[string]any
	mustApply(t, json.Unmarshal([]byte(text), &out))
	return out
}

// writes returns an agent whose worker leaves the given files.
func writes(plan string, files map[string]string, verdict string) func(*App, string, string) (string, error) {
	return func(w *App, role, _ string) (string, error) {
		switch role {
		case "plan":
			return plan, nil
		case "swarm", "repair":
			for name, body := range files {
				path := filepath.Join(w.cwd, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					return "", err
				}
				if err := os.WriteFile(path, []byte(body), 0600); err != nil {
					return "", err
				}
			}
			return "ok", nil
		}
		return verdict, nil
	}
}

const approved = `{"approved":true,"report":"ok"}`

func TestArgumentAndRecordNamesStayUnique(t *testing.T) {
	// An embedded field with the same name at the same depth disappears from
	// JSON without any error.
	for _, kind := range []reflect.Type{reflect.TypeFor[toolArgs](), reflect.TypeFor[delegation]()} {
		seen := map[string]string{}
		var walk func(reflect.Type, string)
		walk = func(typ reflect.Type, from string) {
			for i := range typ.NumField() {
				f := typ.Field(i)
				if f.Anonymous {
					walk(f.Type, typ.Name()+"."+f.Name)
					continue
				}
				name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
				if name == "-" {
					continue
				}
				if name == "" {
					name = f.Name
				}
				name = strings.ToLower(name)
				if other := seen[name]; other != "" {
					t.Errorf("%s: %s and %s both use %q", kind.Name(), other, from, name)
				}
				seen[name] = from + "." + f.Name
			}
		}
		walk(kind, kind.Name())
	}
}

func TestPatchPathsNarrowTheCopyAndTheLimitNamesFolders(t *testing.T) {
	a := folderFixture(t)
	put(t, a.cwd, "src/app.py", "x = 1\n")
	put(t, a.cwd, "other/big.py", "y = 1\n")
	for i := range maxCopyFiles {
		mustApply(t, os.MkdirAll(filepath.Join(a.cwd, "many"), 0700))
		mustApply(t, os.WriteFile(filepath.Join(a.cwd, "many", fmt.Sprintf("f%d.txt", i)), nil, 0600))
	}
	_, err := a.acceptDelegation(toolArgs{Task: "yap", RequestID: "paths.001", PatchOnly: true}, func(string) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "many") || !strings.Contains(err.Error(), "paths") {
		t.Fatal(err)
	}
	if b, _ := a.view(); len(b.Tasks) != 0 {
		t.Fatal("a refused scope left a job behind")
	}
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "paths.002", PatchOnly: true, Paths: []string{"src"}, MaxCalls: 6})
	seen := ""
	mustApply(t, a.runDelegation(id, func(w *App, role, prompt string) (string, error) {
		if role == "swarm" {
			seen = bodyOf(t, w.cwd, "src/app.py") + bodyOf(t, w.cwd, "other/big.py")
		}
		return writes(`{"tasks":["a"],"files":[["src/app.py"]],"models":["neon"]}`, map[string]string{"src/app.py": "x = 2\n"}, approved)(w, role, prompt)
	}, verifyCombined))
	if seen != "x = 1\n<yok>" {
		t.Fatalf("%q", seen)
	}
	if job := jobStatus(t, a, id); fmt.Sprint(job["paths"]) != "[src]" || job["reviewed"] != true {
		t.Fatal(job)
	}
}

func TestPathsNeedAPatchJobInGit(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	_, err := a.acceptDelegation(toolArgs{Task: "yap", RequestID: "gitpath.1", Paths: []string{"x"}}, func(string) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "allowed_paths") {
		t.Fatal(err)
	}
}

func TestDisabledWorktreeNamesTheEnabledFolder(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	tree := filepath.Join(t.TempDir(), "ikinci")
	mustApply(t, runGit(a.project, "worktree", "add", "-q", "--detach", tree))
	var m rpcMessage
	m.Params.Name = "neon_status"
	m.Params.Arguments.Project = tree
	if _, err := a.callTool(m); err == nil || !strings.Contains(err.Error(), "project="+canonical(a.project)) {
		t.Fatal(err)
	}
}

func TestGitJobReportsEditsItDidNotSee(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	put(t, a.cwd, "notes.txt", "new\n")
	put(t, a.cwd, "api-key.txt", "hidden\n")
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "left.0001"})
	job := jobStatus(t, a, id)
	left, _ := job["uncommitted_not_included"].(map[string]any)
	if left["untracked"] != float64(2) || strings.Contains(fmt.Sprint(left["files"]), "api-key") || !strings.Contains(fmt.Sprint(left["files"]), "notes.txt") {
		t.Fatal(job)
	}
}

func TestUncommittedCopyIncludesNewFilesButNotIgnored(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	put(t, a.cwd, ".gitignore", "out/\n")
	put(t, a.cwd, "fresh.txt", "fresh\n")
	put(t, a.cwd, "out/junk.txt", "junk\n")
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "fresh.001", IncludeUncommitted: true, MaxCalls: 6})
	seen := ""
	mustApply(t, a.runDelegation(id, func(w *App, role, prompt string) (string, error) {
		if role == "swarm" {
			seen = bodyOf(t, w.cwd, "fresh.txt") + bodyOf(t, w.cwd, "out/junk.txt")
		}
		return writes(`{"tasks":["a"],"files":[["fresh.txt"]],"models":["neon"]}`, map[string]string{"fresh.txt": "fresh 2\n"}, approved)(w, role, prompt)
	}, verifyCombined))
	if seen != "fresh\n<yok>" || jobStatus(t, a, id)["untracked_copied"] == nil {
		t.Fatalf("%q %v", seen, jobStatus(t, a, id))
	}
}

func TestQuickJobSkipsPlannerAndReviewButNotChecks(t *testing.T) {
	for _, git := range []bool{false, true} {
		a := folderFixture(t)
		if git {
			a = gitFixture(t)
			allowDelegate(t, a)
		}
		id := submitTest(t, a, toolArgs{Task: "part dosyasını yaz", RequestID: "quick.001", PatchOnly: !git, codeArgs: codeArgs{Quick: true}})
		var roles []string
		checks := 0
		mustApply(t, a.runDelegation(id, func(w *App, role, prompt string) (string, error) {
			roles = append(roles, role)
			if role == "swarm" && !strings.Contains(prompt, "part dosyasını yaz") {
				t.Error("the worker did not get the goal", prompt)
			}
			return writes("", map[string]string{"part-1.txt": "done\n"}, approved)(w, role, prompt)
		}, func(dir string) error { checks++; return verifyCombined(dir) }))
		job := jobStatus(t, a, id)
		if !slices.Equal(roles, []string{"swarm"}) || checks == 0 || job["reviewed"] != false || job["quick"] != true || job["success"] != true {
			t.Fatal(git, roles, checks, job)
		}
		if limit := job["call_limit"]; limit != float64(defaultQuickCalls) {
			t.Fatal(limit)
		}
	}
	a := folderFixture(t)
	two := 2
	if _, err := a.acceptDelegation(toolArgs{Task: "yap", RequestID: "quick.002", PatchOnly: true, Agents: &two, codeArgs: codeArgs{Quick: true}}, func(string) error { return nil }); err == nil {
		t.Fatal("quick accepted two workers")
	}
}

func TestFailedJobKeepsAnUnverifiedDraft(t *testing.T) {
	for _, git := range []bool{false, true} {
		a := folderFixture(t)
		if git {
			a = gitFixture(t)
			allowDelegate(t, a)
		}
		id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "draft.001", PatchOnly: !git, MaxCalls: 20})
		plan := `{"tasks":["a"],"files":[["part-1.txt"]],"models":["neon"]}`
		bad := errors.New("beklenen 2, bulunan 1")
		if a.runDelegation(id, writes(plan, map[string]string{"part-1.txt": "half\n"}, approved), func(string) error { return bad }) == nil {
			t.Fatal("a failing check passed")
		}
		job := jobStatus(t, a, id)
		if job["success"] == true || job["unverified_patch"] != true || !strings.Contains(fmt.Sprint(job["files"]), "part-1.txt") || !strings.Contains(fmt.Sprint(job["draft_reason"]), "beklenen 2") {
			t.Fatal(git, job)
		}
		diff := toolCall(t, a, "neon_task_diff", object{"id": id, "file": "part-1.txt"})
		if diff["verified"] != false || !strings.Contains(fmt.Sprint(diff["patch"]), "+half") {
			t.Fatal(diff)
		}
		if _, err := a.applyJob(toolArgs{ID: id}, ptr(mustView(t, a))); err == nil || !strings.Contains(err.Error(), "allow_unverified") {
			t.Fatal(err)
		}
		if _, err := os.Stat(a.patchFile(id)); err == nil {
			t.Fatal("a draft sits where recovery would deliver it")
		}

		// A correction starts from the draft and may finish without new edits.
		fix := submitTest(t, a, toolArgs{ID: id, Task: "sürdür", RequestID: "draft.002", MaxCalls: 20})
		start := ""
		mustApply(t, a.runDelegation(fix, func(w *App, role, prompt string) (string, error) {
			if role == "swarm" {
				start = strings.ReplaceAll(bodyOf(t, w.cwd, "part-1.txt"), "\r", "")
				return "nothing left to do", nil
			}
			return writes(plan, nil, approved)(w, role, prompt)
		}, verifyCombined))
		job = jobStatus(t, a, fix)
		if start != "half\n" || job["success"] != true || job["seed_state"] != "applied" || job["unverified_patch"] != nil {
			t.Fatal(git, start, job)
		}
	}
}

func ptr[T any](v T) *T { return &v }

func mustView(t *testing.T, a *App) board {
	t.Helper()
	b, err := a.view()
	mustApply(t, err)
	return b
}

func TestDraftIsRefusedOutsideAllowedPaths(t *testing.T) {
	a := folderFixture(t)
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "draft.out", PatchOnly: true, MaxCalls: 6, AllowedPaths: []string{"part-1.txt"}})
	b := mustView(t, a)
	w := *a
	w.flow = &automation{id: id, delegation: b.find(id).Delegate}
	dir := t.TempDir()
	mustApply(t, runGit(dir, "init", "-q"))
	put(t, dir, "seed.txt", "x\n")
	mustApply(t, runGit(dir, "add", "-A"))
	mustApply(t, runGit(dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-qm", "x"))
	put(t, dir, "elsewhere.txt", "x\n")
	w.keepDraft(dir, "HEAD", errors.New("why"))
	d := ptr(mustView(t, a)).find(id).Delegate
	if d.Draft != "" || d.DraftProblem == "" {
		t.Fatal(d.Draft, d.DraftProblem)
	}
}

func runGit(dir string, args ...string) error {
	_, err := gitText(dir, args...)
	return err
}

func TestCorrectionOfAPatchJobContinuesFromItsResult(t *testing.T) {
	for _, applied := range []bool{false, true} {
		a := folderFixture(t)
		plan := `{"tasks":["a"],"files":[["part-1.txt"]],"models":["neon"]}`
		id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "chain.001", PatchOnly: true, MaxCalls: 6})
		mustApply(t, a.runDelegation(id, writes(plan, map[string]string{"part-1.txt": "one\n"}, approved), verifyCombined))
		if applied {
			if r := toolCall(t, a, "neon_apply", object{"id": id}); r["applied"] != true {
				t.Fatal(r)
			}
		}
		fix := submitTest(t, a, toolArgs{ID: id, Task: "iki yap", RequestID: "chain.002", MaxCalls: 6})
		start := ""
		mustApply(t, a.runDelegation(fix, func(w *App, role, prompt string) (string, error) {
			if role == "swarm" {
				start = bodyOf(t, w.cwd, "part-1.txt")
			}
			return writes(plan, map[string]string{"part-1.txt": "two\n"}, approved)(w, role, prompt)
		}, verifyCombined))
		want := "applied"
		if applied {
			want = "already_applied"
		}
		if job := jobStatus(t, a, fix); start != "one\n" || job["seed_state"] != want {
			t.Fatal(applied, start, job)
		}
		if r := toolCall(t, a, "neon_apply", object{"id": fix}); r["applied"] != true || bodyOf(t, a.cwd, "part-1.txt") != "two\n" {
			t.Fatal(applied, r, bodyOf(t, a.cwd, "part-1.txt"))
		}
	}
}

func TestCorrectionStopsBeforeAnyCallWhenThePatchNoLongerFits(t *testing.T) {
	a := folderFixture(t)
	plan := `{"tasks":["a"],"files":[["base.txt"]],"models":["neon"]}`
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "clash.001", PatchOnly: true, MaxCalls: 6})
	mustApply(t, a.runDelegation(id, writes(plan, map[string]string{"base.txt": "changed\n"}, approved), verifyCombined))
	put(t, a.cwd, "base.txt", "the user went another way\n")
	fix := submitTest(t, a, toolArgs{ID: id, Task: "sürdür", RequestID: "clash.002", MaxCalls: 6})
	calls := 0
	err := a.runDelegation(fix, func(*App, string, string) (string, error) { calls++; return "", nil }, verifyCombined)
	if err == nil || calls != 0 || !strings.Contains(fmt.Sprint(jobStatus(t, a, fix)["error"]), "base.txt") {
		t.Fatal(err, calls, jobStatus(t, a, fix))
	}
}

func TestBranchJobSurvivesANewCommitInTheProject(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	first := gitValue(t, a.project, "rev-parse", "HEAD")
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "moved.001", MaxCalls: 8})
	commit := func(name string) {
		put(t, a.cwd, name, "mine\n")
		mustApply(t, runGit(a.cwd, "add", "--", name))
		mustApply(t, runGit(a.cwd, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-qm", name))
	}
	commit("before.txt")
	plan := `{"tasks":["a"],"files":[["part-1.txt"]],"models":["neon"]}`
	mustApply(t, a.runDelegation(id, func(w *App, role, prompt string) (string, error) {
		if role == "swarm" {
			if bodyOf(t, w.cwd, "before.txt") != "<yok>" {
				t.Error("the worker saw a later commit")
			}
			commit("during.txt")
		}
		return writes(plan, map[string]string{"part-1.txt": "x\n"}, approved)(w, role, prompt)
	}, verifyCombined))
	done := ptr(mustView(t, a)).find(id)
	if gitValue(t, a.project, "rev-parse", done.Branch+"^") != first || jobStatus(t, a, id)["head_moved"] != true {
		t.Fatal(done, jobStatus(t, a, id))
	}
	fix := submitTest(t, a, toolArgs{ID: id, Task: "düzelt", RequestID: "moved.002", MaxCalls: 8})
	mustApply(t, a.runDelegation(fix, writes(plan, map[string]string{"part-1.txt": "y\n"}, approved), verifyCombined))
	if got := gitValue(t, a.project, "show", ptr(mustView(t, a)).find(fix).Branch+":part-1.txt"); got != "y" {
		t.Fatal(got)
	}
	if bodyOf(t, a.cwd, "during.txt") != "mine\n" {
		t.Fatal("the user's own work changed")
	}
}

func TestApplyWritesAllOrNothingAndUndoes(t *testing.T) {
	a := folderFixture(t)
	put(t, a.cwd, "crlf.txt", "one\r\ntwo\r\nthree\r\n")
	put(t, a.cwd, "gone.txt", "bye\n")
	plan := `{"tasks":["a"],"files":[["crlf.txt","new/deep.txt","gone.txt","base.txt"]],"models":["neon"]}`
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "apply.001", PatchOnly: true, MaxCalls: 6})
	mustApply(t, a.runDelegation(id, func(w *App, role, prompt string) (string, error) {
		if role == "swarm" {
			body := strings.Replace(bodyOf(t, w.cwd, "crlf.txt"), "two", "TWO", 1)
			mustApply(t, os.Remove(filepath.Join(w.cwd, "gone.txt")))
			return writes(plan, map[string]string{"crlf.txt": body, "new/deep.txt": "deep\n", "base.txt": "changed\n"}, approved)(w, role, prompt)
		}
		return writes(plan, nil, approved)(w, role, prompt)
	}, verifyCombined))

	put(t, a.cwd, "base.txt", "mine now\n")
	r := toolCall(t, a, "neon_apply", object{"id": id})
	if r["applied"] != false || !strings.Contains(fmt.Sprint(r["conflicts"]), "base.txt") || bodyOf(t, a.cwd, "gone.txt") != "bye\n" || bodyOf(t, a.cwd, "new/deep.txt") != "<yok>" {
		t.Fatal(r)
	}
	some := []string{"crlf.txt", "new/deep.txt", "gone.txt"}
	r = toolCall(t, a, "neon_apply", object{"id": id, "files": some, "dry_run": true})
	if r["applicable"] != true || bodyOf(t, a.cwd, "gone.txt") != "bye\n" {
		t.Fatal(r)
	}
	r = toolCall(t, a, "neon_apply", object{"id": id, "files": some})
	if r["applied"] != true || bodyOf(t, a.cwd, "crlf.txt") != "one\r\nTWO\r\nthree\r\n" || bodyOf(t, a.cwd, "new/deep.txt") != "deep\n" || bodyOf(t, a.cwd, "gone.txt") != "<yok>" || bodyOf(t, a.cwd, "base.txt") != "mine now\n" {
		t.Fatal(r, bodyOf(t, a.cwd, "crlf.txt"))
	}
	if again := toolCall(t, a, "neon_apply", object{"id": id, "files": some}); again["already_applied"] != true {
		t.Fatal(again)
	}

	put(t, a.cwd, "new/deep.txt", "edited later\n")
	if r = toolCall(t, a, "neon_apply", object{"id": id, "undo": true}); r["undone"] != false || fmt.Sprint(r["changed_since"]) != "[new/deep.txt]" || bodyOf(t, a.cwd, "gone.txt") != "<yok>" {
		t.Fatal(r)
	}
	put(t, a.cwd, "new/deep.txt", "deep\n")
	r = toolCall(t, a, "neon_apply", object{"id": id, "undo": true})
	if bodyOf(t, a.cwd, "crlf.txt") != "one\r\ntwo\r\nthree\r\n" || bodyOf(t, a.cwd, "gone.txt") != "bye\n" || bodyOf(t, a.cwd, "new/deep.txt") != "<yok>" {
		t.Fatal(r)
	}
}

func TestTidyFormatFixesBlanksAndReportsTheRest(t *testing.T) {
	dir := t.TempDir()
	mustApply(t, runGit(dir, "init", "-q"))
	put(t, dir, "old.js", "keep  \nx\n")
	put(t, dir, "win.js", "a\r\nb\r\n")
	mustApply(t, runGit(dir, "add", "-A"))
	mustApply(t, runGit(dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-qm", "x"))
	put(t, dir, "old.js", "keep  \nx \t\n\n\n")
	put(t, dir, "win.js", "a\r\nb2  \r\n")
	put(t, dir, "şöyle.js", "satır \n")
	put(t, dir, "note.md", "break  \nnext\n")
	mustApply(t, runGit(dir, "add", "-A"))
	left, changed, err := tidyFormat(dir, "HEAD")
	mustApply(t, err)
	if !changed || len(left) != 0 {
		t.Fatal(left, changed)
	}
	for name, want := range map[string]string{"old.js": "keep  \nx\n", "win.js": "a\r\nb2\r\n", "şöyle.js": "satır\n", "note.md": "break  \nnext\n"} {
		if got := bodyOf(t, dir, name); got != want {
			t.Errorf("%s: %q", name, got)
		}
	}
	put(t, dir, "clash.txt", "<<<<<<< a\nx\n=======\ny\n>>>>>>> b\n")
	mustApply(t, runGit(dir, "add", "-A"))
	if left, _, err = tidyFormat(dir, "HEAD"); err != nil || len(left) != 3 || !strings.HasPrefix(left[0], "clash.txt:1:") {
		t.Fatal(left, err)
	}
}

func TestJobClockCountsWorkAndWaitingApart(t *testing.T) {
	now := time.Now()
	c := jobClock{last: now}
	for range 60 * 60 {
		now = now.Add(time.Second)
		if err := c.tick(now, false, false); err != nil {
			t.Fatal("queue time ended the job", err)
		}
	}
	for range 30 * 60 {
		now = now.Add(time.Second)
		mustApply(t, c.tick(now, true, true))
	}
	mustApply(t, c.tick(now.Add(8*time.Hour), true, false)) // the computer slept
	now = now.Add(8 * time.Hour)
	var err error
	for range 46 * 60 {
		now = now.Add(time.Second)
		if err = c.tick(now, true, false); err != nil {
			break
		}
	}
	if err == nil || !strings.Contains(err.Error(), "45 dakika") {
		t.Fatal(err)
	}
}

func TestStopReasonExplainsACancelledJob(t *testing.T) {
	old := lifetime
	defer func() { lifetime = old }()
	ctx, cancel := context.WithCancelCause(context.Background())
	lifetime = ctx
	cancel(errors.New("45 dakikalık çalışma süresi doldu"))
	if got := stopReason(context.Canceled); !strings.Contains(got.Error(), "45 dakika") {
		t.Fatal(got)
	}
}

func TestDelegatedJobsShareTheProjectButExcludeOthers(t *testing.T) {
	a := testApp(t)
	var held []func()
	defer func() {
		for _, free := range held {
			free()
		}
	}()
	for range maxProjectJobs {
		free, err := a.lockJob()
		mustApply(t, err)
		held = append(held, free)
	}
	if _, err := a.lockJob(); !errors.Is(err, errQueueBusy) {
		t.Fatal(err)
	}
	if _, err := a.lockQueue(); !errors.Is(err, errQueueBusy) {
		t.Fatal(err)
	}
	for _, free := range held {
		free()
	}
	held = nil
	free, err := a.lockQueue()
	mustApply(t, err)
	if _, err = a.lockJob(); !errors.Is(err, errQueueBusy) {
		t.Fatal(err)
	}
	free()
	free, err = a.lockJob()
	mustApply(t, err)
	free()
}

func TestResumeRunsAQuestionAgain(t *testing.T) {
	a := folderFixture(t)
	id := submitTest(t, a, toolArgs{Mode: "consult", Task: "nedir", RequestID: "again.001", MaxCalls: 4})
	if a.runDelegation(id, func(*App, string, string) (string, error) { return "", errors.New("down") }, nil) == nil {
		t.Fatal("expected a failure")
	}
	if jobStatus(t, a, id)["can_resume"] != true {
		t.Fatal(jobStatus(t, a, id))
	}
}

func TestReviewReadsNewFilesAndLocatesQuotes(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	put(t, a.cwd, "fresh.go", "package x\n\nfunc f() int {\n\treturn 1 / 0\n}\n")
	diff, skips, err := a.reviewRequest(toolArgs{})
	mustApply(t, err)
	if !strings.Contains(string(diff), "+++ b/fresh.go") || len(skips) != 0 {
		t.Fatal(string(diff), skips)
	}
	if err = runGitInput(a.cwd, diff, "apply", "--check", "--reverse", "-"); err != nil {
		t.Fatal("not a real patch", err)
	}
	f := reviewFinding{File: "fresh.go", Quote: "return 1 / 0", Problem: "böler"}
	lineOf(&f, diff)
	if f.Line != 4 || !f.Verified {
		t.Fatal(f)
	}
	g := reviewFinding{File: "fresh.go", Quote: "uydurma satır"}
	if lineOf(&g, diff); g.Verified {
		t.Fatal(g)
	}

	put(t, a.cwd, "api-key.txt", "x\n")
	_, skips, err = a.reviewRequest(toolArgs{})
	mustApply(t, err)
	yes := true
	r := reviewReport{Approved: &yes, Complete: true}
	if r.withSkips(skips); r.Approved != nil || r.Complete {
		t.Fatal("approved a change with an unread file", r, skips)
	}
}

func runGitInput(dir string, input []byte, args ...string) error {
	_, err := gitOutput(dir, "", input, 1<<20, args...)
	return err
}

func TestReviewAllReadsEveryPartAndKeepsPartialWork(t *testing.T) {
	a := gitFixture(t)
	big := newFilePatch("a.txt", []byte(strings.Repeat("some words on one line\n", 4000)))
	chunks := len(reviewChunks("g", big))
	if chunks < 2 {
		t.Fatal("the sample fits one part")
	}
	n := 0
	reject := `{"approved":false,"report":"r","findings":[{"file":"a.txt","quote":"some words on one line","severity":"high","problem":"p","fix":"f"}]}`
	r, err := a.reviewAll("g", big, func(*App, string, string) (string, error) { n++; return reject, nil })
	mustApply(t, err)
	if n != chunks || r.Done != chunks || !r.Complete || *r.Approved || len(r.Findings) == 0 {
		t.Fatal(n, chunks, r)
	}
	n = 0
	r, err = a.reviewAll("g", big, func(*App, string, string) (string, error) {
		if n++; n > 1 {
			return "", errCallLimit
		}
		return `{"approved":true,"report":"ok","findings":[]}`, nil
	})
	mustApply(t, err)
	if r.Approved != nil || r.Complete || r.Done != 1 || r.Stopped == "" {
		t.Fatal(r)
	}
}

func TestCleanupKeepsRecentResultsAndUndoRecords(t *testing.T) {
	a := folderFixture(t)
	plan := `{"tasks":["a"],"files":[["part-1.txt"]],"models":["neon"]}`
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "clean.001", PatchOnly: true, MaxCalls: 6})
	mustApply(t, a.runDelegation(id, writes(plan, map[string]string{"part-1.txt": "one\n"}, approved), verifyCombined))
	toolCall(t, a, "neon_apply", object{"id": id})
	_, err := a.cleanup(false, false)
	mustApply(t, err)
	if _, _, err = a.jobPatch(ptr(mustView(t, a)).find(id)); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-savedResultTime - time.Hour)
	mustApply(t, os.Chtimes(a.patchFile(id), old, old))
	_, err = a.cleanup(false, false)
	mustApply(t, err)
	if jobStatus(t, a, id)["patch_expired"] != true {
		t.Fatal(jobStatus(t, a, id))
	}
	if r := toolCall(t, a, "neon_apply", object{"id": id, "undo": true}); bodyOf(t, a.cwd, "part-1.txt") != "<yok>" {
		t.Fatal(r)
	}
}

func TestCopyStaysOutOfRedirectedFolders(t *testing.T) {
	a := folderFixture(t)
	outside := t.TempDir()
	put(t, outside, "private.txt", "elsewhere\n")
	put(t, a.cwd, "src/app.txt", "x\n")
	link := filepath.Join(a.cwd, "src", "link")
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, outside).CombinedOutput(); err != nil {
		t.Skip("no junction", string(out))
	}
	p, err := planCopy(a.cwd, nil, nil)
	mustApply(t, err)
	if strings.Contains(fmt.Sprint(p.Files), "private") || p.Skips["unsupported"].Count != 1 {
		t.Fatal(p.Files, p.Skips)
	}
	for _, scope := range []string{"src/link", "src/link/private.txt"} {
		if p, err = planCopy(a.cwd, []string{scope}, nil); err == nil {
			t.Fatal("followed a junction", scope, p.Files)
		}
	}
}
