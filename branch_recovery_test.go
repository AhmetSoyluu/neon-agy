package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func gitValue(t *testing.T, dir string, args ...string) string {
	t.Helper()
	value, err := gitText(dir, args...)
	mustApply(t, err)
	return value
}

func oneFileAgent(w *App, role, task string) (string, error) {
	switch role {
	case "swarm":
		return "ok", os.WriteFile(filepath.Join(w.cwd, "feature.txt"), []byte("branch feature\n"), 0600)
	case "review":
		return `{"approved":true,"report":"passed"}`, nil
	}
	return "", errors.New("unexpected agent: " + role)
}

func assertIsolated(t *testing.T, a *App, id string) {
	t.Helper()
	if status := gitValue(t, a.project, "status", "--porcelain"); status != "" {
		t.Fatalf("branch-only task changed the working tree: %q", status)
	}
	b, err := a.view()
	mustApply(t, err)
	item := b.find(id)
	if item == nil || item.Phase != "tamamlandı" || item.Branch != "neon/"+id {
		t.Fatalf("branch record missing after recovery: %+v", item)
	}
	if got := gitValue(t, a.project, "show", item.Branch+":feature.txt"); got != "branch feature" {
		t.Fatalf("wrong branch output %q", got)
	}
}

func TestBranchRecheckStaysIsolated(t *testing.T) {
	a := gitFixture(t)
	id, e := a.addTaskWithOptions("check branch", 1, true)
	mustApply(t, e)
	e = a.workQueue(id, func(w *App, role, task string) (string, error) {
		if role == "review" {
			return "", errors.New("review unavailable")
		}
		return oneFileAgent(w, role, task)
	}, verifyCombined)
	if e == nil || !strings.Contains(e.Error(), "review unavailable") {
		t.Fatalf("unexpected result: %v", e)
	}
	mustApply(t, a.recheck(id, "", oneFileAgent, verifyCombined))
	assertIsolated(t, a, id)
}

func TestBranchCrashRecoveryStaysIsolated(t *testing.T) {
	for _, created := range []bool{false, true} {
		label := "before-ref"
		if created {
			label = "after-ref"
		}
		t.Run(label, func(t *testing.T) {
			a := gitFixture(t)
			id, e := a.addTaskWithOptions("save only to branch", 1, true)
			mustApply(t, e)
			mustApply(t, a.workQueue(id, oneFileAgent, verifyCombined))
			ref := "refs/heads/neon/" + id
			commit := gitValue(t, a.project, "rev-parse", ref)
			if !created {
				gitValue(t, a.project, "update-ref", "-d", ref, commit)
			}
			mustApply(t, a.update(id, "", func(item *taskItem) {
				item.Owner = strings.Repeat("7", 32)
				item.Branch = ""
				item.Phase = "Uygulama"
			}))
			mustApply(t, a.restoreRun(id))
			assertIsolated(t, a, id)
			if created && gitValue(t, a.project, "rev-parse", ref) != commit {
				t.Fatal("recreated published commit")
			}
		})
	}
}

func TestBranchExcludesPrivateUncommittedFiles(t *testing.T) {
	a := gitFixture(t)
	id, e := a.addTaskWithOptions("save feature", 1, true)
	mustApply(t, e)
	path := filepath.Join(a.project, "base.txt")
	mustApply(t, os.WriteFile(path, []byte("private staged work\n"), 0600))
	gitValue(t, a.project, "add", "--", "base.txt")
	mustApply(t, os.WriteFile(path, []byte("private working copy\n"), 0600))
	mustApply(t, a.workQueue(id, oneFileAgent, verifyCombined))
	if got := gitValue(t, a.project, "show", "neon/"+id+":base.txt"); got != "original" {
		t.Fatalf("private work leaked into branch: %q", got)
	}
	if gitValue(t, a.project, "show", ":base.txt") != "private staged work" {
		t.Error("index changed")
	}
	data, e := os.ReadFile(path)
	mustApply(t, e)
	if string(data) != "private working copy\n" {
		t.Fatal("working copy changed")
	}
}

func TestAutoRefusesHeadMoveEvenWithIdenticalFiles(t *testing.T) {
	for _, branch := range []bool{false, true} {
		label := "local"
		if branch {
			label = "branch"
		}
		t.Run(label, func(t *testing.T) {
			a := gitFixture(t)
			id, e := a.addTaskWithOptions("finish on original head", 1, branch)
			mustApply(t, e)
			e = a.workQueue(id, oneFileAgent, func(string) error {
				_, e := gitText(a.project, "commit", "--allow-empty", "-qm", "user checkpoint")
				return e
			})
			if e == nil || !strings.Contains(e.Error(), "HEAD") {
				t.Errorf("published to another HEAD: %v", e)
			}
			if gitValue(t, a.project, "status", "--porcelain") != "" {
				t.Fatal("modified project")
			}
			if _, e = gitText(a.project, "rev-parse", "--verify", "refs/heads/neon/"+id); e == nil {
				t.Fatal("unexpected branch")
			}
		})
	}
}
