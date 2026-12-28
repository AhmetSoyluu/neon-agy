package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestNightGitHubDraftBudgetRestartAndReview(t *testing.T) {
	a := gitFixture(t)
	_, err := gitText(a.project, "remote", "add", "origin", "https://github.com/demo/example.git")
	mustApply(t, err)
	id, e := a.importIssue("42", func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"number":42,"title":"three files in one transaction","body":"Create alpha, beta, gamma"}`))}, nil
	})
	mustApply(t, e)
	mustApply(t, a.gitHubCommand([]string{"onayla", id}))
	if a.gitHubCommand([]string{"onayla", id}) == nil {
		t.Fatal("approved twice")
	}
	s := &stepFixture{}
	opts := nightOptions{until: time.Now().Add(time.Minute), limit: 3}
	err = a.runNight(opts, func(w *App, t taskItem) error { return w.workQueue(t.ID, s.run, verifyCombined) })
	if err == nil || s.calls[0]+s.calls[1]+s.calls[2] != 2 || s.plans != 1 {
		t.Fatal(err, s.calls, s.plans)
	}
	b, e := a.view()
	mustApply(t, e)
	if !b.find(id).WorkersPending || b.find(id).ModelCalls != 3 {
		t.Fatal("wrong checkpoint")
	}
	next := *a
	opts.limit = 2
	opts.resume = true
	mustApply(t, next.runNight(opts, func(w *App, t taskItem) error { return w.resumeTask(t.ID, s.run, verifyCombined) }))
	patch, e := a.reviewIssueBranch(id)
	mustApply(t, e)
	if s.calls != [3]int{1, 1, 1} || s.reviews != 1 || s.plans != 1 || !strings.Contains(patch, "demo/example#42") || !strings.Contains(patch, "diff --git") || gitValue(t, a.project, "status", "--porcelain") != "" {
		t.Fatal("unexpected retry or branch")
	}

	state, err := a.view()
	mustApply(t, err)
	it := state.find(id)
	tree := gitValue(t, a.project, "rev-parse", it.StartHead+"^{tree}")
	forged := gitValue(t, a.project, "commit-tree", tree, "-p", it.StartHead, "-m", "another result")
	gitValue(t, a.project, "update-ref", "refs/heads/"+it.Branch, forged)
	if _, err := a.reviewIssueBranch(id); err == nil {
		t.Fatal("changed branch accepted")
	}
}
