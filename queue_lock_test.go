package main

import (
	"errors"
	"strings"
	"testing"
)

func TestQueueBlocksConcurrentRecheckAndCleanup(t *testing.T) {
	a := gitFixture(t)
	failed, e := a.addTaskWithAgents("review first task", 1)
	mustApply(t, e)
	e = a.workQueue(failed, func(w *App, role, task string) (string, error) {
		if role == "review" {
			return "", errors.New("interrupted review")
		}
		return oneFileAgent(w, role, task)
	}, verifyCombined)
	if e == nil || !strings.Contains(e.Error(), "interrupted review") {
		t.Fatal(e)
	}
	next, e := a.addTaskWithAgents("active task", 1)
	mustApply(t, e)
	called := 0
	e = a.workQueue(next, oneFileAgent, func(dir string) error {
		called++
		if e := a.recheck(failed, "", oneFileAgent, verifyCombined); e == nil || !strings.Contains(e.Error(), "kuyruğu") {
			t.Errorf("recheck ran during another task: %v", e)
		}
		if _, e := a.cleanup(false, true); e == nil || !strings.Contains(e.Error(), "kuyruğu") {
			t.Errorf("destructive cleanup ran during another task: %v", e)
		}
		if _, e := a.cleanup(true, true); e != nil {
			t.Errorf("read-only preview blocked: %v", e)
		}
		return nil
	})
	if e != nil || called != 1 {
		t.Fatalf("active task disrupted: %v, checks %d", e, called)
	}
}
