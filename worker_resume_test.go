package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type stepFixture struct {
	mu             sync.Mutex
	plans, reviews int
	calls          [3]int
	fail           int
	barrier        func() error
}

func (s *stepFixture) run(w *App, role, prompt string) (string, error) {
	switch role {
	case "plan":
		s.plans++
		return `{"tasks":["alpha","beta","gamma"],"files":[["file-1.txt"],["file-2.txt"],["file-3.txt"]]}`, nil
	case "review":
		s.reviews++
		return `{"approved":true,"report":"all parts checked"}`, nil
	case "swarm":
		n := 0
		if _, e := fmt.Sscanf(filepath.Base(w.cwd), "agent-%d", &n); e != nil || n < 1 || n > 3 {
			return "", errors.New("bad worker index")
		}
		s.mu.Lock()
		s.calls[n-1]++
		s.mu.Unlock()
		if !strings.Contains(prompt, []string{"alpha", "beta", "gamma"}[n-1]) {
			return "", errors.New("lost assignment")
		}
		if s.fail == n {
			if s.barrier != nil {
				if e := s.barrier(); e != nil {
					return "", e
				}
			}
			return "", errors.New("lost connection in worker")
		}
		name := fmt.Sprintf("file-%d.txt", n)
		return "part complete", os.WriteFile(filepath.Join(w.cwd, name), []byte("safely completed "+name+"\n"), 0600)
	default:
		return "", errors.New("unexpected agent: " + role)
	}
}

func interruptedSpecialists(t *testing.T, branch bool) (*App, string, *stepFixture) {
	t.Helper()
	a := gitFixture(t)
	id, e := a.addTaskWithOptions("make three files", 3, branch)
	mustApply(t, e)
	s := &stepFixture{fail: 2}
	e = a.workQueue(id, s.run, verifyCombined)
	if e == nil || !strings.Contains(e.Error(), "lost connection") {
		t.Fatalf("unexpected failure: %v", e)
	}
	return a, id, s
}

func TestWorkerResultsDurableWhilePeerStillRuns(t *testing.T) {
	a := gitFixture(t)
	id, e := a.addTaskWithOptions("three independent tasks", 3, false)
	mustApply(t, e)
	s := &stepFixture{fail: 2}
	s.barrier = func() error {
		deadline := time.Now().Add(40 * time.Second) // reached only when it fails
		for time.Now().Before(deadline) {
			b, e := a.view()
			if e != nil {
				return e
			}
			current := b.find(id)
			if current != nil && current.Owner != "" && len(current.Specialists) == 3 && len(current.Specialists[0].Files) == 1 && len(current.Specialists[2].Files) == 1 {
				return nil
			}
			time.Sleep(50 * time.Millisecond)
		}
		return errors.New("did not persist finished peers until all returned")
	}
	e = a.workQueue(id, s.run, verifyCombined)
	if e == nil || !strings.Contains(e.Error(), "lost connection") {
		t.Fatalf("completion not recorded in time: %v", e)
	}
	b, e := a.view()
	mustApply(t, e)
	item := b.find(id)
	if item.Phase != "başarısız" || len(item.Specialists) != 3 || len(item.Specialists[0].Files) != 1 || len(item.Specialists[2].Files) != 1 || item.Specialists[1].Error == "" {
		t.Fatalf("missing worker checkpoint: %+v", item)
	}
	encrypted, e := os.ReadFile(filepath.Join(a.root, "steps", projectHash(a.project), id+".bin"))
	mustApply(t, e)
	if len(encrypted) == 0 || bytes.Contains(encrypted, []byte("safely completed")) || bytes.Contains(encrypted, []byte("alpha")) {
		t.Fatal("saved plan or patch not encrypted")
	}
	if gitValue(t, a.project, "status", "--porcelain") != "" {
		t.Fatal("published partial data")
	}
}

func TestQueueResumeChoosesVerifiedPatchWithoutAnotherAgent(t *testing.T) {
	a := gitFixture(t)
	id, e := a.addTaskWithAgents("one file ready", 1)
	mustApply(t, e)
	mustApply(t, a.workQueue(id, oneFileAgent, verifyCombined))
	mustApply(t, a.undo(id))
	mustApply(t, a.update(id, "", func(item *taskItem) {
		item.Phase = "Uygulama"
		item.Owner = strings.Repeat("3", 32)
	}))
	mustApply(t, a.queue([]string{"surdur", id}))
	raw, e := os.ReadFile(filepath.Join(a.project, "feature.txt"))
	mustApply(t, e)
	if strings.TrimSpace(string(raw)) != "branch feature" {
		t.Fatal("verified patch not delivered")
	}
	if e := a.queue([]string{"surdur", id}); e == nil {
		t.Fatal("completed task resumed again")
	}
	if e := a.queue([]string{"surdur", "../unsafe"}); e == nil {
		t.Fatal("resume accepted unsafe ID")
	}
}

func TestResumeSkipsSuccessfulWorkersAndPlanner(t *testing.T) {
	for _, tc := range []struct {
		name   string
		branch bool
	}{{"interrupted", false}, {"branch", true}} {
		t.Run(tc.name, func(t *testing.T) {
			a, id, s := interruptedSpecialists(t, tc.branch)
			if !tc.branch {
				mustApply(t, a.update(id, "", func(item *taskItem) {
					item.Phase = "3 uzman çalışıyor"
					item.Owner = strings.Repeat("8", 32)
				}))
			}
			s.fail = 0
			other := *a
			other.flow = nil
			mustApply(t, other.resumeTask(id, s.run, verifyCombined))
			if s.plans != 1 || s.reviews != 1 || s.calls != [3]int{1, 2, 1} {
				t.Fatalf("work was replayed: %d plans, %d reviews, workers %v", s.plans, s.reviews, s.calls)
			}
			b, e := a.view()
			mustApply(t, e)
			item := b.find(id)
			if item.Phase != "tamamlandı" || item.WorkersPending || len(item.Files) != 3 || item.Owner != "" || len(item.Specialists) != 3 {
				t.Fatalf("unexpected resumed task %+v", item)
			}
			for i := 1; i <= 3; i++ {
				name := fmt.Sprintf("file-%d.txt", i)
				got := ""
				if tc.branch {
					if item.Branch != "neon/"+id || gitValue(t, a.project, "status", "--porcelain") != "" {
						t.Fatal("lost branch isolation")
					}
					got = gitValue(t, a.project, "show", item.Branch+":"+name)
				} else {
					data, x := os.ReadFile(filepath.Join(a.project, name))
					mustApply(t, x)
					got = strings.TrimSpace(string(data))
				}
				if got != "safely completed "+name {
					t.Errorf("lost part %d %q", i, got)
				}
			}
			if _, err := os.Stat(a.stepFile(id)); !os.IsNotExist(err) {
				t.Fatal("merged step data not retired")
			}
			if err := a.resumeTask(id, s.run, verifyCombined); err == nil {
				t.Fatal("second replay accepted")
			}
			if !tc.branch {
				mustApply(t, a.undo(id))
				if gitValue(t, a.project, "status", "--porcelain") != "" {
					t.Error("undo after recovery changed base")
				}
			}
		})
	}
}

func TestResumeRejectsChangedOrDamagedContextBeforeSpending(t *testing.T) {
	a, id, s := interruptedSpecialists(t, false)
	s.fail = 0
	reject := func(why string) {
		t.Helper()
		if e := a.resumeTask(id, s.run, verifyCombined); e == nil || !strings.Contains(e.Error(), why) {
			t.Fatalf("expected %q, got %v", why, e)
		}
		if s.calls != [3]int{1, 1, 1} || s.plans != 1 || s.reviews != 0 {
			t.Fatal("called model after failed precheck")
		}
	}
	mustApply(t, a.alter(func(b *board) error { b.Blocked = true; return nil }))
	reject("görev")
	mustApply(t, a.alter(func(b *board) error { b.Blocked = false; return nil }))
	path := filepath.Join(a.project, "base.txt")
	mustApply(t, os.WriteFile(path, []byte("must preserve edits\n"), 0600))
	reject("değişti")
	data, _ := os.ReadFile(path)
	if string(data) != "must preserve edits\n" {
		t.Fatal("manual work overwritten")
	}
	mustApply(t, os.WriteFile(path, []byte("original\n"), 0600))
	record := a.stepFile(id)
	data, e := os.ReadFile(record)
	mustApply(t, e)
	mustApply(t, os.WriteFile(record, []byte("bad journal"), 0600))
	reject("kayıt")
	mustApply(t, os.WriteFile(record, data, 0600))
	mustApply(t, a.update(id, "", func(item *taskItem) { item.Task = "swapped goal" }))
	reject("eşleşmiyor")
	mustApply(t, a.update(id, "", func(item *taskItem) { item.Task = "make three files" }))
	gitValue(t, a.project, "commit", "--allow-empty", "-qm", "user checkpoint")
	reject("HEAD")
}
