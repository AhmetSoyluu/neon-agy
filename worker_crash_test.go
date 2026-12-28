package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The subprocess points only at a disposable fixture with fake identities.
func TestWorkerCheckpointSurvivesProcessExit(t *testing.T) {
	if id := os.Getenv("NEON_STEP_CRASH_TEST"); checkpointID.MatchString(id) {
		root, e := os.Getwd()
		mustApply(t, e)
		project := filepath.Join(root, "proje dizini")
		a := &App{root: root, user: filepath.Join(root, "windows"), cwd: project, project: project}
		mustApply(t, a.load())
		if a.cfg.IDs[0] != fingerprint("slot0@example.invalid") {
			t.Fatal("not a test app")
		}
		s := &stepFixture{fail: 2}
		s.barrier = func() error {
			until := time.Now().Add(10 * time.Second)
			for time.Now().Before(until) {
				b, e := a.view()
				if e == nil {
					item := b.find(id)
					if item != nil && item.WorkersPending && len(item.Specialists) == 3 && item.Specialists[0].State == "kaydedildi" && item.Specialists[2].State == "kaydedildi" {
						os.Exit(79)
					}
				}
				time.Sleep(25 * time.Millisecond)
			}
			return errors.New("deadline waiting for persisted peers")
		}
		t.Fatal(a.workQueue(id, s.run, verifyCombined))
	}
	a := gitFixture(t)
	id, e := a.addTaskWithOptions("real exit", 3, false)
	mustApply(t, e)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWorkerCheckpointSurvivesProcessExit$")
	cmd.Dir = a.root
	cmd.Env = append(os.Environ(), "NEON_STEP_CRASH_TEST="+id)
	hideConsole(cmd)
	out, e := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(e, &exit) || exit.ExitCode() != 79 {
		t.Fatalf("unexpected subprocess result %v %s", e, out)
	}
	b, e := a.view()
	mustApply(t, e)
	task := b.find(id)
	if task.Owner != "" || task.Phase != "kesildi" || !task.WorkersPending {
		t.Fatalf("not recoverable: %+v", task)
	}
	// Even deep cleanup must keep a recoverable checkpoint and the worktree
	// that may contain uncollected work by the interrupted specialist.
	_, e = a.cleanup(false, true)
	mustApply(t, e)
	if _, e = os.Stat(filepath.Join(a.root, "swarm", task.WorkerDir, "agent-2")); e != nil {
		t.Fatalf("lost pending worker directory: %v", e)
	}
	s := &stepFixture{}
	mustApply(t, a.resumeTask(id, s.run, verifyCombined))
	if s.calls != [3]int{0, 1, 0} || s.plans != 0 || s.reviews != 1 {
		t.Fatalf("wrong resumed roles: %v %d %d", s.calls, s.plans, s.reviews)
	}
	for _, name := range []string{"file-1.txt", "file-2.txt", "file-3.txt"} {
		data, e := os.ReadFile(filepath.Join(a.project, name))
		if e != nil || strings.TrimSpace(string(data)) != "safely completed "+name {
			t.Errorf("missing %s: %v", name, e)
		}
	}
}

func TestPendingWorkerRecordsSurvivePruneUntilExplicitCancellation(t *testing.T) {
	a, id, _ := interruptedSpecialists(t, false)
	b, e := a.view()
	mustApply(t, e)
	checkpoint := b.find(id).Checkpoint
	for i := 0; i < 7; i++ {
		ref := checkpointPrefix + "20991231-12000" + string(rune('0'+i)) + "-0000000000"
		gitValue(t, a.project, "update-ref", ref, "HEAD", "")
	}
	_, e = a.cleanup(false, true)
	mustApply(t, e)
	if _, e := gitText(a.project, "rev-parse", "--verify", checkpointPrefix+checkpoint); e != nil {
		t.Error("recovery checkpoint pruned")
	}
	n, e := a.pruneTasks()
	if e != nil || n != 0 {
		t.Fatalf("unfinished task discarded: %d %v", n, e)
	}
	if e = a.queue([]string{"iptal", id}); e != nil {
		t.Fatal("explicit cancellation refused", e)
	}
	_, e = a.cleanup(false, true)
	mustApply(t, e)
	if _, e = os.Stat(a.stepFile(id)); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("stale encrypted journal after cancellation")
	}
	n, e = a.pruneTasks()
	if e != nil || n != 1 {
		t.Fatal("cancelled task cannot be pruned", n, e)
	}
}
