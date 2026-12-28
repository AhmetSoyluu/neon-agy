package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResumeKeepsOnlyMatchingReviewApprovals(t *testing.T) {
	for _, mode := range []string{"resume", "edited", "explicit-recheck", "different-model"} {
		t.Run(mode, func(t *testing.T) {
			a := gitFixture(t)
			id, e := a.addTaskWithAgents("create test data", 1)
			mustApply(t, e)
			firstChunks, total, workers, checks := 0, 0, 0, 0
			agent := func(w *App, role, prompt string) (string, error) {
				if role == "swarm" {
					workers++
					var buf strings.Builder
					for i := range 1300 {
						fmt.Fprintf(&buf, "sample row %04d, more data\n", i)
					}
					return "done", os.WriteFile(filepath.Join(w.cwd, "sample.txt"), []byte(buf.String()), 0600)
				}
				if role != "review" {
					return "", errors.New("wrong role")
				}
				if strings.Contains(prompt, "yalnız 1/") {
					firstChunks++
				}
				total++
				if total == 2 {
					return "", errors.New("connection interrupted during review")
				}
				return `{"approved":true,"report":"checked section"}`, nil
			}
			check := func(dir string) error { checks++; return verifyCombined(dir) }
			if e = a.workQueue(id, agent, check); e == nil || !strings.Contains(e.Error(), "connection interrupted") || firstChunks != 1 {
				t.Fatalf("review did not stop after first chunk: %v", e)
			}
			b, e := a.view()
			mustApply(t, e)
			expected := 2
			switch mode {
			case "resume":
				expected = 1
			case "edited":
				path := filepath.Join(a.root, "swarm", b.find(id).Workspace, "combined", "sample.txt")
				f, e := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
				mustApply(t, e)
				_, e = f.WriteString("manual edit\n")
				mustApply(t, e)
				mustApply(t, f.Close())
			case "different-model":
				mustApply(t, a.update(id, "", func(item *taskItem) { item.Model = "new-model" }))
			}
			if mode == "explicit-recheck" {
				e = a.recheck(id, "", agent, check)
			} else {
				e = a.resumeTask(id, agent, check)
			}
			mustApply(t, e)
			if checks != 2 || workers != 1 || firstChunks != expected || total < 3 {
				t.Fatalf("wrong work: total=%d first=%d worker=%d tests=%d", total, firstChunks, workers, checks)
			}
			b, e = a.view()
			mustApply(t, e)
			if b.find(id).Phase != "tamamlandı" || !strings.Contains(b.find(id).Summary, "checked section") {
				t.Fatal("incomplete review published")
			}
		})
	}
}

func TestPartialReviewCannotAuthorizeDifferentWorkspace(t *testing.T) {
	a := gitFixture(t)
	id, e := a.addTaskWithAgents("blocked", 1)
	mustApply(t, e)
	mustApply(t, a.update(id, "", func(item *taskItem) {
		item.Base = gitValue(t, a.project, "rev-parse", "HEAD")
		item.Phase = "kesildi"
		item.WorkersPending = true
	}))
	base := gitValue(t, a.project, "rev-parse", "HEAD")
	workspace := runID()
	root := filepath.Join(a.root, "swarm", workspace)
	mustApply(t, os.MkdirAll(root, 0700))
	dir, e := a.worktree(root, "combined", base)
	mustApply(t, e)
	mustApply(t, os.WriteFile(filepath.Join(dir, "foreign.txt"), []byte("not this task\n"), 0600))
	var calls int
	agent := func(w *App, role, task string) (string, error) { calls++; return oneFileAgent(w, role, task) }
	if e = a.recheck(id, workspace, agent, verifyCombined); e == nil || calls != 0 {
		t.Fatalf("arbitrary workspace got a review: err=%v calls=%d", e, calls)
	}
}
