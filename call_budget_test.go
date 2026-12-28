package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTaskBudgetAcrossWorkersResumeAndReview(t *testing.T) {
	a := gitFixture(t)
	for _, n := range []string{"-1", "1.1", "201", "ok", ""} {
		if a.projectOptions([]string{"butce", n}) == nil {
			t.Errorf("invalid budget accepted: %q", n)
		}
	}
	mustApply(t, a.projectOptions([]string{"butce", "3"}))
	mustApply(t, a.projectOptions([]string{"devam", "ac"}))
	id, e := a.addTaskWithOptions("three files in one transaction", 3, false)
	mustApply(t, e)
	next, e := a.addTaskWithOptions("do not continue after spending limit", 1, false)
	mustApply(t, e)
	s := &stepFixture{}
	e = a.workQueue("", s.run, verifyCombined)
	if e == nil || !strings.Contains(e.Error(), "çağrı sınırı") || s.plans != 1 || s.reviews != 0 || s.calls[0]+s.calls[1]+s.calls[2] != 2 {
		t.Fatalf("fan-out limit failed: plans=%d workers=%v reviews=%d err=%v", s.plans, s.calls, s.reviews, e)
	}
	checkPending := func(want int, workers bool) {
		t.Helper()
		b, x := a.view()
		mustApply(t, x)
		task := b.find(id)
		raw, x := json.Marshal(task)
		mustApply(t, x)
		var counts struct{ ModelCalls int }
		mustApply(t, json.Unmarshal(raw, &counts))
		if counts.ModelCalls != want || task.WorkersPending != workers || b.find(next).Phase != "sırada" || gitValue(t, a.project, "status", "--porcelain") != "" {
			t.Fatalf("wrong progress: %s", raw)
		}
	}
	checkPending(3, true)
	prev := s.calls
	if e = a.resumeTask(id, s.run, verifyCombined); e == nil || s.calls != prev || s.reviews != 0 || s.plans != 1 {
		t.Fatal("resume bypassed cap")
	}
	mustApply(t, a.projectOptions([]string{"butce", "4"}))
	if e = a.resumeTask(id, s.run, verifyCombined); e == nil || !strings.Contains(e.Error(), "çağrı sınırı") || s.calls != [3]int{1, 1, 1} || s.reviews != 0 || s.plans != 1 {
		t.Fatalf("review bypassed limit: %v %v %d", e, s.calls, s.reviews)
	}
	checkPending(4, false)
	mustApply(t, a.projectOptions([]string{"butce", "5"}))
	mustApply(t, a.resumeTask(id, s.run, verifyCombined))
	b, e := a.view()
	mustApply(t, e)
	if s.calls != [3]int{1, 1, 1} || s.reviews != 1 || s.plans != 1 || b.find(id).Phase != "tamamlandı" || b.find(next).Phase != "sırada" {
		t.Fatal("extra model runs or queue execution after resume")
	}
	mustApply(t, a.projectOptions([]string{"butce", "0"}))
}

func TestTaskBudgetRejectsRepairAndFurtherChunks(t *testing.T) {
	for _, mode := range []string{"repair", "chunks"} {
		t.Run(mode, func(t *testing.T) {
			a := gitFixture(t)
			mustApply(t, a.projectOptions([]string{"butce", "2"}))
			id, e := a.addTaskWithAgents("verify limit", 1)
			mustApply(t, e)
			reviews, repairs := 0, 0
			e = a.workQueue(id, func(w *App, role, task string) (string, error) {
				switch role {
				case "swarm":
					var buf strings.Builder
					for i := range 2_000 {
						fmt.Fprintf(&buf, "hello world %06d\n", i)
					}
					return "done", os.WriteFile(filepath.Join(w.cwd, "long.txt"), []byte(buf.String()), 0600)
				case "review":
					reviews++
					if mode == "repair" {
						return `{"approved":false,"report":"problem"}`, nil
					}
					return `{"approved":true,"report":"ok"}`, nil
				case "repair":
					repairs++
				}
				return "", errors.New("unexpected call")
			}, verifyCombined)
			if e == nil || !strings.Contains(e.Error(), "çağrı sınırı") || reviews != 1 || repairs != 0 {
				t.Fatalf("calls: review=%d repair=%d, %v", reviews, repairs, e)
			}
			if gitValue(t, a.project, "status", "--porcelain") != "" {
				t.Fatal("partial review published")
			}
		})
	}
}
