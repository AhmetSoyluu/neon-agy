package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const onePart = `{"tasks":["a"],"files":[["part-1.txt"]],"models":["neon"]}`

// stopWith gives the test its own lifetime, which it can end with a reason.
func stopWith(t *testing.T) context.CancelCauseFunc {
	t.Helper()
	old := lifetime
	ctx, cancel := context.WithCancelCause(context.Background())
	lifetime = ctx
	t.Cleanup(func() { cancel(nil); lifetime = old })
	return cancel
}

func gitCommit(t *testing.T, dir string, names ...string) {
	t.Helper()
	mustApply(t, runGit(dir, append([]string{"add", "--"}, names...)...))
	mustApply(t, runGit(dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-qm", "x"))
}

func jobOf(t *testing.T, a *App, id string) *taskItem {
	t.Helper()
	return ptr(mustView(t, a)).find(id)
}

func TestQueueLimitReasonReachesTheCaller(t *testing.T) {
	a := folderFixture(t)
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "cycle.001", PatchOnly: true})
	free, err := a.lockQueue()
	mustApply(t, err)
	defer free()
	stop := stopWith(t)
	time.AfterFunc(200*time.Millisecond, func() { stop(errors.New("6 saatlik bekleme süresi doldu")) })
	if a.runDelegation(id, writes(onePart, nil, approved), verifyCombined) == nil {
		t.Fatal("a stopped job reported success")
	}
	if job := jobStatus(t, a, id); !strings.Contains(fmt.Sprint(job["error"]), "6 saat") || job["can_resume"] != true {
		t.Fatal(job)
	}
}

func TestClockReasonReachesAResumedReview(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "cycle.002", MaxCalls: 20})
	down := func(w *App, role, prompt string) (string, error) {
		if role == "review" {
			return "", errors.New("down")
		}
		return writes(onePart, map[string]string{"part-1.txt": "x\n"}, approved)(w, role, prompt)
	}
	if a.runDelegation(id, down, verifyCombined) == nil {
		t.Fatal("expected a failure")
	}
	mustApply(t, a.resumeDelegation(id, "cycle.002b", 0, func(string) error { return nil }))
	stop := stopWith(t)
	if a.runDelegation(id, func(w *App, role, prompt string) (string, error) {
		stop(errors.New("45 dakikalık çalışma süresi doldu"))
		return "", context.Canceled
	}, verifyCombined) == nil {
		t.Fatal("expected a stop")
	}
	if job := jobStatus(t, a, id); !strings.Contains(fmt.Sprint(job["error"]), "45 dakika") {
		t.Fatal(job)
	}
}

// failDelivery makes the branch name impossible, so a verified result cannot
// be delivered.
func failDelivery(t *testing.T, a *App) func() {
	t.Helper()
	mustApply(t, runGit(a.project, "update-ref", "refs/heads/neon", "HEAD"))
	return func() { mustApply(t, runGit(a.project, "update-ref", "-d", "refs/heads/neon")) }
}

func TestDiffShowsTheSameResultThatApplyWouldWrite(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	undo := failDelivery(t, a)
	defer undo()
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "cycle.003", MaxCalls: 30})
	if a.runDelegation(id, writes(onePart, map[string]string{"part-1.txt": "first\n"}, approved), verifyCombined) == nil {
		t.Fatal("expected a failed delivery")
	}
	if job := jobStatus(t, a, id); job["success"] == true || job["can_resume"] != true {
		t.Fatal(job)
	}
	mustApply(t, a.resumeDelegation(id, "cycle.003b", 0, func(string) error { return nil }))
	n := 0
	if a.runDelegation(id, func(w *App, role, prompt string) (string, error) {
		n++
		return writes(onePart, map[string]string{"part-1.txt": fmt.Sprintf("later %d\n", n)}, `{"approved":false,"report":"eksik"}`)(w, role, prompt)
	}, verifyCombined) == nil {
		t.Fatal("expected a rejected review")
	}
	v, reason, err := a.jobPatch(jobOf(t, a, id))
	mustApply(t, err)
	whole := toolCall(t, a, "neon_task_diff", object{"id": id})
	if reason == "" || whole["verified"] != false || !strings.Contains(string(v.Patch), "+later") || !strings.Contains(fmt.Sprint(whole["patch"]), "+later") {
		t.Fatal(reason, whole)
	}
}

func TestDiffOfAnUnfinishedWorkspaceIsNotVerified(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "cycle.004", MaxCalls: 30})
	running := map[string]any{}
	if a.runDelegation(id, func(w *App, role, prompt string) (string, error) {
		if role == "review" {
			running = toolCall(t, a, "neon_task_diff", object{"id": id})
			return "", errors.New("down")
		}
		return writes(onePart, map[string]string{"part-1.txt": "x\n"}, approved)(w, role, prompt)
	}, verifyCombined) == nil {
		t.Fatal("expected a failure")
	}
	if running["verified"] != false {
		t.Fatal("a running job showed a verified patch", running)
	}
	// 6.3.5 stored no draft.
	mustApply(t, a.update(id, "", func(x *taskItem) { a.dropDraft(x) }))
	if got := toolCall(t, a, "neon_task_diff", object{"id": id}); got["verified"] != false || !strings.Contains(fmt.Sprint(got["patch"]), "+x") {
		t.Fatal(got)
	}
}

func TestCompletedJobIgnoresADraftThatCouldNotBeRemoved(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "cycle.005", MaxCalls: 30})
	if a.runDelegation(id, func(w *App, role, prompt string) (string, error) {
		if role == "review" {
			return "", errors.New("down")
		}
		return writes(onePart, map[string]string{"part-1.txt": "x\n"}, approved)(w, role, prompt)
	}, verifyCombined) == nil {
		t.Fatal("expected a failure")
	}
	mustApply(t, a.resumeDelegation(id, "cycle.005b", 0, func(string) error { return nil }))
	busy, err := os.Open(a.draftFile(id)) // Windows refuses to delete an open file
	mustApply(t, err)
	mustApply(t, a.runDelegation(id, writes(onePart, nil, approved), verifyCombined))
	busy.Close()
	job := jobStatus(t, a, id)
	if job["success"] != true || job["unverified_patch"] == true {
		t.Fatal(job)
	}
	if r := toolCall(t, a, "neon_apply", object{"id": id}); r["applied"] != true {
		t.Fatal(r)
	}
}

func TestAppliedResultIsNotAddedASecondTime(t *testing.T) {
	const head = "# 1\n# 2\n# 3\n# 4\n# 5\n"
	block := "service:\n  image: app\n  restart: no\n  timeout: 30\n  retries: 2\n  region: eu\n  tier: low\n\n"
	for _, edited := range []bool{false, true} {
		a := folderFixture(t)
		put(t, a.cwd, "servis.yml", head+strings.Repeat(block, 3))
		plan := strings.ReplaceAll(onePart, "part-1.txt", "servis.yml")
		id := submitTest(t, a, toolArgs{Task: "ilk süreyi 60 yap", RequestID: "cycle.006", PatchOnly: true, MaxCalls: 6})
		want := strings.Replace(head+strings.Repeat(block, 3), "timeout: 30", "timeout: 60", 1)
		mustApply(t, a.runDelegation(id, writes(plan, map[string]string{"servis.yml": want}, approved), verifyCombined))
		if r := toolCall(t, a, "neon_apply", object{"id": id}); r["applied"] != true {
			t.Fatal(r)
		}
		if edited {
			want += "# sonradan\n"
			put(t, a.cwd, "servis.yml", want)
		}
		fix := submitTest(t, a, toolArgs{ID: id, Task: "sürdür", RequestID: "cycle.007", MaxCalls: 6})
		start := ""
		mustApply(t, a.runDelegation(fix, func(w *App, role, prompt string) (string, error) {
			if role == "swarm" {
				start = bodyOf(t, w.cwd, "servis.yml")
			}
			return writes(plan, map[string]string{"servis.yml": want + "# yeni\n"}, approved)(w, role, prompt)
		}, verifyCombined))
		if start != want || jobStatus(t, a, fix)["seed_state"] != "already_applied" {
			t.Fatal(edited, start, jobStatus(t, a, fix)["seed_state"])
		}
	}
}

func TestCorrectionFindsAnAppliedNewFileWithWindowsLineEnds(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	mustApply(t, runGit(a.project, "config", "core.autocrlf", "true"))
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "cycle.008", IncludeUncommitted: true, MaxCalls: 6})
	mustApply(t, a.runDelegation(id, writes(onePart, map[string]string{"part-1.txt": "one\ntwo\n"}, approved), verifyCombined))
	if r := toolCall(t, a, "neon_apply", object{"id": id}); r["applied"] != true || bodyOf(t, a.cwd, "part-1.txt") != "one\r\ntwo\r\n" {
		t.Fatal(r, bodyOf(t, a.cwd, "part-1.txt"))
	}
	fix := submitTest(t, a, toolArgs{ID: id, Task: "sürdür", RequestID: "cycle.009", MaxCalls: 6})
	mustApply(t, a.runDelegation(fix, writes(onePart, map[string]string{"part-1.txt": "one\r\nTWO\r\n"}, approved), verifyCombined))
	if job := jobStatus(t, a, fix); job["seed_state"] != "already_applied" || job["success"] != true {
		t.Fatal(job)
	}
}

func TestRetriedCorrectionFindsItsJobAfterTheFirstResultIsGone(t *testing.T) {
	a := folderFixture(t)
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "cycle.010", PatchOnly: true, MaxCalls: 6})
	mustApply(t, a.runDelegation(id, writes(onePart, map[string]string{"part-1.txt": "one\n"}, approved), verifyCombined))
	args := toolArgs{ID: id, Task: "sürdür", RequestID: "cycle.011", MaxCalls: 6}
	fix := submitTest(t, a, args)
	mustApply(t, a.runDelegation(fix, writes(onePart, map[string]string{"part-1.txt": "two\n"}, approved), verifyCombined))
	mustApply(t, os.Remove(a.patchFile(id)))
	if again, err := a.acceptDelegation(args, func(string) error { return errors.New("started twice") }); err != nil || again != fix {
		t.Fatal(again, err)
	}
	// A new correction still needs the result.
	args.RequestID = "cycle.012"
	if _, err := a.acceptDelegation(args, func(string) error { return nil }); err == nil {
		t.Fatal("a correction without its base was accepted")
	}
}

func TestRetryAcrossTheUpdateFindsAJobOf635(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	// 6.3.5 had a default budget of 8 and made it part of the fingerprint.
	old := fmt.Sprintf("%x", sha256.Sum256([]byte("\x000\x008\x00yap\x00\x00\x00\x000\x000")))
	mustApply(t, a.alter(func(b *board) error {
		b.Tasks = append(b.Tasks, taskItem{ID: runID(), Task: "yap", BranchOnly: true, Phase: "başarısız", Delegate: &delegation{Key: "cycle.013", Fingerprint: old, Limit: 8}})
		return nil
	}))
	want := mustView(t, a).Tasks[0].ID
	if got, err := a.acceptDelegation(toolArgs{Task: "yap", RequestID: "cycle.013"}, func(string) error { return errors.New("started twice") }); err != nil || got != want {
		t.Fatal(got, err)
	}
	if _, err := a.acceptDelegation(toolArgs{Task: "yap", RequestID: "cycle.013", MaxCalls: 9}, func(string) error { return nil }); err == nil {
		t.Fatal("another budget counts as the same request")
	}
}

// 6.3.5 used the diff in place of the arguments of a review.
func TestReviewRetryAcrossTheUpdateFindsItsJob(t *testing.T) {
	a := gitProject(t, map[string]string{"a.txt": "one\n"})
	put(t, a.cwd, "a.txt", "two\n")
	args := toolArgs{Mode: "review", Task: "incele", RequestID: "cycle.014"}
	id := submitTest(t, a, args)
	mustApply(t, a.update(id, "", func(t *taskItem) {
		old := fmt.Sprintf("\x000\x008\x00%s\x00review\x00%s\x00\x000\x000", t.Task, t.Delegate.Source)
		t.Delegate.Fingerprint = fmt.Sprintf("%x", sha256.Sum256([]byte(old)))
	}))
	put(t, a.cwd, "notes.txt", "6.3.5 did not send new files\n")
	if again, err := a.acceptDelegation(args, func(string) error { return errors.New("started twice") }); err != nil || again != id {
		t.Fatal(again, err)
	}
	// Only the diff tells what an old job reviewed.
	put(t, a.cwd, "a.txt", "three\n")
	if _, err := a.acceptDelegation(args, func(string) error { return nil }); err == nil {
		t.Fatal("another change counts as the same request")
	}
	put(t, a.cwd, "a.txt", "two\n")
	args.Task = "başka"
	if _, err := a.acceptDelegation(args, func(string) error { return nil }); err == nil {
		t.Fatal("another goal counts as the same request")
	}
}

func TestResumeForgetsAnOldQuotaWait(t *testing.T) {
	a := folderFixture(t)
	id := submitTest(t, a, toolArgs{Mode: "consult", Task: "nedir", RequestID: "cycle.014", MaxCalls: 4})
	// The process died while it waited for quota.
	mustApply(t, a.update(id, "", func(x *taskItem) {
		x.Phase, x.Delegate.QuotaUntil = "kesildi", time.Now().Add(3*time.Hour).UnixMilli()
	}))
	mustApply(t, a.resumeDelegation(id, "cycle.014b", 0, func(string) error { return nil }))
	waiting := map[string]any{}
	mustApply(t, a.runDelegation(id, func(*App, string, string) (string, error) {
		waiting = jobStatus(t, a, id)
		return "yanıt", nil
	}, nil))
	if waiting["waiting_for"] != nil {
		t.Fatal(waiting)
	}
}

func TestFullListKeepsTheResultACorrectionStartsFrom(t *testing.T) {
	a := folderFixture(t)
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "cycle.015", PatchOnly: true, MaxCalls: 6})
	mustApply(t, a.runDelegation(id, writes(onePart, map[string]string{"part-1.txt": "one\n"}, approved), verifyCombined))
	mustApply(t, a.alter(func(b *board) error {
		for len(b.Tasks) < 150 {
			b.Tasks = append(b.Tasks, taskItem{ID: runID(), Task: "x", Phase: "iptal"})
		}
		return nil
	}))
	fix := submitTest(t, a, toolArgs{ID: id, Task: "sürdür", RequestID: "cycle.016", MaxCalls: 6})
	mustApply(t, a.runDelegation(fix, writes(onePart, map[string]string{"part-1.txt": "two\n"}, approved), verifyCombined))
	if job := jobStatus(t, a, fix); job["seed_state"] != "applied" {
		t.Fatal(job)
	}
}

func TestQuickJobRefusesWhatNobodyCanRead(t *testing.T) {
	for _, body := range []string{"a\x00b\n", "caf\xe9\n"} {
		a := gitFixture(t)
		allowDelegate(t, a)
		id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "cycle.017", codeArgs: codeArgs{Quick: true}})
		if a.runDelegation(id, writes("", map[string]string{"part-1.txt": body}, approved), verifyCombined) == nil {
			t.Fatalf("quick delivered %q", body)
		}
	}
}

func TestResultThatCannotBeSavedBecomesADraft(t *testing.T) {
	a := folderFixture(t)
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "cycle.018", PatchOnly: true, MaxCalls: 6})
	if a.runDelegation(id, writes(onePart, map[string]string{"part-1.txt": "one\n", "-x.txt": "x\n"}, approved), verifyCombined) == nil {
		t.Fatal("a name that looks like an option passed")
	}
	if job := jobStatus(t, a, id); job["unverified_patch"] != true && job["draft_problem"] == nil {
		t.Fatal("the work is gone without a word", job)
	}
}

func TestVerifiedCopyResultSurvivesACrashBeforeTheEnd(t *testing.T) {
	a := folderFixture(t)
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "cycle.019", PatchOnly: true, MaxCalls: 6})
	mustApply(t, a.runDelegation(id, writes(onePart, map[string]string{"part-1.txt": "one\n"}, approved), verifyCombined))
	// The computer stopped while the temporary copy was being removed.
	mustApply(t, a.update(id, "", func(x *taskItem) { x.Phase, x.Owner = "Denetim geçti", strings.Repeat("7", 32) }))
	job := jobStatus(t, a, id)
	if job["phase"] != "kesildi" || job["patch_available"] != true || job["unverified_patch"] != nil {
		t.Fatal(job)
	}
	if r := toolCall(t, a, "neon_apply", object{"id": id}); r["applied"] != true {
		t.Fatal(r)
	}
}

func TestDraftKeepsUnusualFilesForTheCorrection(t *testing.T) {
	for _, git := range []bool{false, true} {
		a := folderFixture(t)
		if git {
			a = gitFixture(t)
			allowDelegate(t, a)
			mustApply(t, runGit(a.project, "config", "core.autocrlf", "false"))
		}
		put(t, a.cwd, "Şube notu.txt", "bir\r\niki\r\nüç")
		put(t, a.cwd, "gidecek ığdır.txt", "x\n")
		put(t, a.cwd, "boş.txt", "")
		put(t, a.cwd, "Ad.txt", "ad\n")
		put(t, a.cwd, "yol", "dosya\n")
		if git {
			gitCommit(t, a.cwd, ".")
		}
		id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "cycle.020", PatchOnly: !git, MaxCalls: 20})
		files := map[string]string{"Şube notu.txt": "bir\r\nİKİ\r\nüç", "yeni klasör/ğ.txt": "", "boş.txt": "dolu", "son.txt": "satır sonu yok"}
		edit := func(w *App, role, prompt string) (string, error) {
			if role == "swarm" {
				for _, gone := range []string{"gidecek ığdır.txt", "Ad.txt"} {
					mustApply(t, os.Remove(filepath.Join(w.cwd, gone)))
				}
				put(t, w.cwd, "ad.txt", "ad\n")
			}
			return writes(onePart, files, approved)(w, role, prompt)
		}
		if a.runDelegation(id, edit, func(string) error { return errors.New("kırmızı") }) == nil {
			t.Fatal("expected a failure")
		}
		if job := jobStatus(t, a, id); job["unverified_patch"] != true {
			t.Fatal(git, job)
		}
		fix := submitTest(t, a, toolArgs{ID: id, Task: "sürdür", RequestID: "cycle.021", MaxCalls: 20})
		seen := ""
		mustApply(t, a.runDelegation(fix, func(w *App, role, prompt string) (string, error) {
			if role == "swarm" {
				for _, name := range []string{"Şube notu.txt", "yeni klasör/ğ.txt", "boş.txt", "son.txt", "gidecek ığdır.txt"} {
					seen += bodyOf(t, w.cwd, name) + "|"
				}
			}
			return writes(onePart, nil, approved)(w, role, prompt)
		}, verifyCombined))
		if seen != "bir\r\nİKİ\r\nüç||dolu|satır sonu yok|<yok>|" || jobStatus(t, a, fix)["success"] != true {
			t.Fatalf("%v %q %v", git, seen, jobStatus(t, a, fix))
		}
	}
}

func TestSeveralJobsAndAQueueTaskShareOneProject(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	mustApply(t, runGit(a.project, "config", "core.autocrlf", "false"))
	const jobs = 5
	ids := make([]string, jobs)
	for i := range ids {
		ids[i] = submitTest(t, a, toolArgs{Task: fmt.Sprintf("iş %d", i), RequestID: fmt.Sprintf("cycle.03%d", i), codeArgs: codeArgs{Quick: true}})
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	busy, most := 0, 0
	for i, id := range ids {
		wg.Go(func() {
			c := *a
			err := c.runDelegation(id, func(w *App, role, _ string) (string, error) {
				mu.Lock()
				busy++
				most = max(most, busy)
				mu.Unlock()
				// Wait for company, so that the jobs really overlap.
				for range 600 {
					mu.Lock()
					full := most >= maxProjectJobs
					mu.Unlock()
					if full {
						break
					}
					time.Sleep(100 * time.Millisecond)
				}
				time.Sleep(300 * time.Millisecond)
				mu.Lock()
				busy--
				mu.Unlock()
				return "ok", os.WriteFile(filepath.Join(w.cwd, fmt.Sprintf("is-%d.txt", i)), []byte("x\n"), 0600)
			}, verifyCombined)
			if err != nil {
				t.Error(i, err)
			}
		})
	}
	wg.Wait()
	for i, id := range ids {
		job := jobStatus(t, a, id)
		if job["success"] != true || fmt.Sprint(job["files"]) != fmt.Sprintf("[is-%d.txt]", i) {
			t.Error(job)
		}
	}
	if most != maxProjectJobs {
		t.Error("jobs at once:", most)
	}
	id, err := a.addTaskWithAgents("yerel", 1)
	mustApply(t, err)
	mustApply(t, a.workQueue(id, oneFileAgent, verifyCombined))
	mustApply(t, a.undo(id))
}

func TestLocalBranchTaskStillStopsWhenHeadMoves(t *testing.T) {
	a := gitFixture(t)
	id, err := a.addTaskWithOptions("yerel", 1, true)
	mustApply(t, err)
	err = a.workQueue(id, func(w *App, role, prompt string) (string, error) {
		if role == "review" {
			put(t, a.cwd, "mine.txt", "x\n")
			gitCommit(t, a.cwd, "mine.txt")
		}
		return oneFileAgent(w, role, prompt)
	}, verifyCombined)
	if err == nil || !strings.Contains(err.Error(), "HEAD") {
		t.Fatal(err)
	}
}

func TestQuestionBudgetAndCancelDecideAboutResume(t *testing.T) {
	a := folderFixture(t)
	down := func(*App, string, string) (string, error) { return "", errors.New("down") }
	id := submitTest(t, a, toolArgs{Mode: "consult", Task: "nedir", RequestID: "cycle.040", MaxCalls: 1})
	if a.runDelegation(id, down, nil) == nil {
		t.Fatal("expected a failure")
	}
	if job := jobStatus(t, a, id); job["can_resume"] != false || job["resume_needs_budget"] != true {
		t.Fatal(job)
	}
	launch := func(string) error { return nil }
	if a.resumeDelegation(id, "cycle.040b", 0, launch) == nil {
		t.Fatal("resumed without budget")
	}
	mustApply(t, a.resumeDelegation(id, "cycle.040c", 2, launch))
	mustApply(t, a.runDelegation(id, func(*App, string, string) (string, error) { return "yanıt", nil }, nil))
	if job := jobStatus(t, a, id); job["success"] != true || job["report"] != "yanıt" || job["model_calls"] != float64(2) {
		t.Fatal(job)
	}
	other := submitTest(t, a, toolArgs{Mode: "consult", Task: "nedir", RequestID: "cycle.041", MaxCalls: 4})
	_, err := a.cancelDelegation(other)
	mustApply(t, err)
	if jobStatus(t, a, other)["can_resume"] != false || a.resumeDelegation(other, "cycle.041b", 0, launch) == nil {
		t.Fatal("a cancelled question can be resumed")
	}
}

func TestCrashedBranchJobIsPublishedOnItsOwnCommit(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	first := gitValue(t, a.project, "rev-parse", "HEAD")
	undo := failDelivery(t, a)
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "cycle.050", MaxCalls: 8})
	if a.runDelegation(id, writes(onePart, map[string]string{"part-1.txt": "x\n"}, approved), verifyCombined) == nil {
		t.Fatal("expected a failed delivery")
	}
	undo()
	// The process died after the checked patch was saved.
	mustApply(t, a.update(id, "", func(x *taskItem) { x.Phase, x.Owner = "Uygulama", strings.Repeat("7", 32) }))
	put(t, a.cwd, "mine.txt", "x\n")
	gitCommit(t, a.cwd, "mine.txt")
	mustApply(t, a.resumeDelegation(id, "cycle.050b", 0, func(string) error { return nil }))
	mustApply(t, a.runDelegation(id, func(*App, string, string) (string, error) { return "", errors.New("no new call is needed") }, verifyCombined))
	if job := jobStatus(t, a, id); job["success"] != true || gitValue(t, a.project, "rev-parse", fmt.Sprint(job["branch"])+"^") != first {
		t.Fatal(job)
	}
}

func TestWorkersResumeOnTheirOwnCommitAfterHeadMoved(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	first := gitValue(t, a.project, "rev-parse", "HEAD")
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "cycle.051", MaxCalls: 12})
	plan := planReply(t, "bir", "iki")
	broken := true
	agent := func(w *App, role, prompt string) (string, error) {
		if role != "swarm" {
			return writes(plan, nil, approved)(w, role, prompt)
		}
		if w.workerIndex == 2 && broken {
			return "", errors.New("down")
		}
		if w.workerIndex == 1 && !broken {
			t.Error("a finished worker ran again")
		}
		name := fmt.Sprintf("part-%d.txt", w.workerIndex)
		return "ok", os.WriteFile(filepath.Join(w.cwd, name), []byte("x\n"), 0600)
	}
	if a.runDelegation(id, agent, verifyCombined) == nil {
		t.Fatal("expected a failure")
	}
	put(t, a.cwd, "mine.txt", "x\n")
	gitCommit(t, a.cwd, "mine.txt")
	broken = false
	mustApply(t, a.resumeDelegation(id, "cycle.051b", 0, func(string) error { return nil }))
	mustApply(t, a.runDelegation(id, agent, verifyCombined))
	job := jobStatus(t, a, id)
	if job["success"] != true || fmt.Sprint(job["files"]) != "[part-1.txt part-2.txt]" || gitValue(t, a.project, "rev-parse", fmt.Sprint(job["branch"])+"^") != first {
		t.Fatal(job)
	}
}

func TestJobThatNeverReachedAModelCanBeResumed(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	// Something stands where the worktrees should go.
	block := filepath.Join(a.root, "swarm")
	mustApply(t, os.RemoveAll(block))
	mustApply(t, os.WriteFile(block, nil, 0600))
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "cycle.052", MaxCalls: 8})
	agent := writes(onePart, map[string]string{"part-1.txt": "x\n"}, approved)
	if a.runDelegation(id, agent, verifyCombined) == nil {
		t.Fatal("expected a failure")
	}
	if job := jobStatus(t, a, id); job["model_calls"] != float64(0) || job["can_resume"] != true {
		t.Fatal(job)
	}
	mustApply(t, os.Remove(block))
	mustApply(t, a.resumeDelegation(id, "cycle.052b", 0, func(string) error { return nil }))
	mustApply(t, a.runDelegation(id, agent, verifyCombined))
	if job := jobStatus(t, a, id); job["success"] != true {
		t.Fatal(job)
	}
}

func TestCorrectionCopySeesWhatTheFirstJobChanged(t *testing.T) {
	a := folderFixture(t)
	put(t, a.cwd, "kaynak/eski.py", "x = 1\n")
	put(t, a.cwd, "kaynak/ana.py", "y = 1\n")
	put(t, a.cwd, "baska/uzak.py", "z = 1\n")
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "cycle.053", PatchOnly: true, MaxCalls: 6, Paths: []string{"kaynak/eski.py", "kaynak/ana.py"}})
	plan := `{"tasks":["a"],"files":[["kaynak","testler"]],"models":["neon"]}`
	mustApply(t, a.runDelegation(id, func(w *App, role, prompt string) (string, error) {
		if role == "swarm" {
			mustApply(t, os.Remove(filepath.Join(w.cwd, "kaynak", "eski.py")))
		}
		return writes(plan, map[string]string{"testler/yeni.py": "t = 1\n"}, approved)(w, role, prompt)
	}, verifyCombined))
	if r := toolCall(t, a, "neon_apply", object{"id": id}); r["applied"] != true {
		t.Fatal(r)
	}
	args := toolArgs{ID: id, Task: "testi düzelt", RequestID: "cycle.054", MaxCalls: 6}
	fix := submitTest(t, a, args)
	seen := ""
	mustApply(t, a.runDelegation(fix, func(w *App, role, prompt string) (string, error) {
		if role == "swarm" {
			seen = bodyOf(t, w.cwd, "testler/yeni.py") + bodyOf(t, w.cwd, "kaynak/eski.py") + bodyOf(t, w.cwd, "baska/uzak.py")
		}
		return writes(plan, map[string]string{"testler/yeni.py": "t = 2\n"}, approved)(w, role, prompt)
	}, verifyCombined))
	if job := jobStatus(t, a, fix); seen != "t = 1\n<yok><yok>" || job["seed_state"] != "already_applied" {
		t.Fatal(seen, job)
	}
	if r := toolCall(t, a, "neon_apply", object{"id": fix}); r["applied"] != true || bodyOf(t, a.cwd, "testler/yeni.py") != "t = 2\n" {
		t.Fatal(r)
	}
	if again, err := a.acceptDelegation(args, func(string) error { return errors.New("started twice") }); err != nil || again != fix {
		t.Fatal(again, err)
	}
}

func TestFollowUpQuestionKeepsTheQuestionBudget(t *testing.T) {
	a := folderFixture(t)
	id := submitTest(t, a, toolArgs{Mode: "consult", Task: "nedir", RequestID: "cycle.055"})
	mustApply(t, a.runDelegation(id, func(*App, string, string) (string, error) { return "yanıt", nil }, nil))
	next := submitTest(t, a, toolArgs{ID: id, Task: "neden", RequestID: "cycle.056"})
	if first, second := jobStatus(t, a, id)["call_limit"], jobStatus(t, a, next)["call_limit"]; first != second {
		t.Fatal(first, second)
	}
}

func TestFinishedWorkersOfAFailedCopyJobBecomeADraft(t *testing.T) {
	a := folderFixture(t)
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "cycle.057", PatchOnly: true, MaxCalls: 12})
	plan := planReply(t, "bir", "iki")
	if a.runDelegation(id, func(w *App, role, prompt string) (string, error) {
		if role == "swarm" && w.workerIndex == 2 {
			return "", errors.New("down")
		}
		return writes(plan, map[string]string{"part-1.txt": "x\n"}, approved)(w, role, prompt)
	}, verifyCombined) == nil {
		t.Fatal("expected a failure")
	}
	if job := jobStatus(t, a, id); job["unverified_patch"] != true || fmt.Sprint(job["files"]) != "[part-1.txt]" || !strings.Contains(fmt.Sprint(job["draft_reason"]), "2 uzmandan 1") {
		t.Fatal(job)
	}
}

func TestCorrectionOfADraftResumesItsWorkers(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	mustApply(t, runGit(a.project, "config", "core.autocrlf", "false"))
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "cycle.060", MaxCalls: 20})
	if a.runDelegation(id, writes(onePart, map[string]string{"ilk.txt": "taslak\n"}, approved), func(string) error { return errors.New("kırmızı") }) == nil {
		t.Fatal("expected a failure")
	}
	fix := submitTest(t, a, toolArgs{ID: id, Task: "sürdür", RequestID: "cycle.061", MaxCalls: 20})
	plan, broken := planReply(t, "bir", "iki"), true
	agent := func(w *App, role, prompt string) (string, error) {
		if role != "swarm" {
			return writes(plan, nil, approved)(w, role, prompt)
		}
		if bodyOf(t, w.cwd, "ilk.txt") != "taslak\n" {
			t.Error("the worker lost the draft")
		}
		if w.workerIndex == 2 && broken {
			return "", errors.New("down")
		}
		return "ok", os.WriteFile(filepath.Join(w.cwd, fmt.Sprintf("part-%d.txt", w.workerIndex)), []byte("x\n"), 0600)
	}
	if a.runDelegation(fix, agent, verifyCombined) == nil {
		t.Fatal("expected a failure")
	}
	put(t, a.cwd, "mine.txt", "x\n")
	gitCommit(t, a.cwd, "mine.txt")
	broken = false
	mustApply(t, a.resumeDelegation(fix, "cycle.061b", 0, func(string) error { return nil }))
	mustApply(t, a.runDelegation(fix, agent, verifyCombined))
	if job := jobStatus(t, a, fix); job["success"] != true || fmt.Sprint(job["files"]) != "[ilk.txt part-1.txt part-2.txt]" {
		t.Fatal(job)
	}
}

func TestCancelDuringReviewKeepsOnlyADraft(t *testing.T) {
	for _, git := range []bool{false, true} {
		a := folderFixture(t)
		if git {
			a = gitFixture(t)
			allowDelegate(t, a)
		}
		id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "cycle.062", PatchOnly: !git, MaxCalls: 20})
		if a.runDelegation(id, func(w *App, role, prompt string) (string, error) {
			if role == "review" {
				_, err := a.cancelDelegation(id)
				mustApply(t, err)
			}
			return writes(onePart, map[string]string{"part-1.txt": "x\n"}, approved)(w, role, prompt)
		}, verifyCombined) == nil {
			t.Fatal("a cancelled job reported success")
		}
		job := jobStatus(t, a, id)
		if job["success"] == true || job["can_resume"] == true || job["patch_available"] == true || job["unverified_patch"] != true || job["phase"] != "iptal" {
			t.Fatal(git, job)
		}
		if err := a.resumeDelegation(id, "cycle.062b", 0, func(string) error { return nil }); err == nil {
			t.Fatal("a cancelled job was resumed")
		}
		if git {
			if _, err := gitText(a.project, "rev-parse", "--verify", "refs/heads/neon/"+id); err == nil {
				t.Fatal("a cancelled job made a branch")
			}
		}
	}
}
