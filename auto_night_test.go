package main

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestNightResumeChecksMergedAndVerifiedState(t *testing.T) {
	a := gitFixture(t)
	id, e := a.addTaskWithAgents("recovery", 1)
	mustApply(t, e)
	e = a.workQueue(id, func(w *App, role, prompt string) (string, error) {
		if role == "review" {
			return "", errors.New("interrupted review")
		}
		return oneFileAgent(w, role, prompt)
	}, verifyCombined)
	if e == nil || !strings.Contains(e.Error(), "interrupted review") {
		t.Fatal(e)
	}
	reject := func() {
		t.Helper()
		before, e := a.view()
		mustApply(t, e)
		old := before.find(id)
		for _, mode := range []string{"mismatch", "paused", "race", "cutoff"} {
			if mode == "paused" {
				mustApply(t, a.alter(func(b *board) error { b.Paused = true; return nil }))
			}
			worker := *a
			seen := 0
			worker.nightMatch = func(task taskItem) bool {
				seen++
				return mode != "mismatch" && (mode != "race" || seen == 1)
			}
			worker.nightGate = func() error {
				if mode == "cutoff" {
					return context.DeadlineExceeded
				}
				return nil
			}
			e = worker.resumeTask(id, oneFileAgent, verifyCombined)
			if e == nil {
				t.Fatal("dispatched despite " + mode)
			}
			b, err := a.view()
			mustApply(t, err)
			item := b.find(id)
			if item.Owner != "" || item.Phase != old.Phase || item.ModelCalls != old.ModelCalls || gitValue(t, a.project, "status", "--porcelain") != "" {
				t.Fatal("changed task", mode, item)
			}
			if mode == "paused" {
				mustApply(t, a.alter(func(b *board) error { b.Paused = false; return nil }))
			}
		}
	}
	reject()
	mustApply(t, a.resumeTask(id, oneFileAgent, verifyCombined))
	mustApply(t, a.undo(id))
	mustApply(t, a.update(id, "", func(t *taskItem) { t.Phase = "kesildi" }))
	reject()
	a.nightMatch = func(task taskItem) bool { return task.ID == id && task.Phase == "kesildi" }
	mustApply(t, a.resumeTask(id, oneFileAgent, verifyCombined))
	if gitValue(t, a.project, "status", "--porcelain") == "" {
		t.Fatal("verified result missing")
	}
}

func TestNightQueueStopsBeforeDispatch(t *testing.T) {
	a := gitFixture(t)
	id, e := a.addTaskWithAgents("pending", 1)
	mustApply(t, e)
	a.nightMatch = func(task taskItem) bool { return task.ID == id }
	a.nightGate = func() error { return context.DeadlineExceeded }
	if e = a.workQueue(id, oneFileAgent, verifyCombined); !errors.Is(e, context.DeadlineExceeded) {
		t.Fatal("missed cutoff", e)
	}
	b, e := a.view()
	mustApply(t, e)
	if item := b.find(id); item.ModelCalls != 0 || item.Phase != "sırada" {
		t.Fatal(item)
	}
}
