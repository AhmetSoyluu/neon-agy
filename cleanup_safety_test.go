package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCleanupRespectsProtectedCheckpointsAndForeignRefs(t *testing.T) {
	a := gitFixture(t)
	head := gitValue(t, a.project, "rev-parse", "HEAD")
	ref := checkpointPrefix + "my-local-backup"
	gitValue(t, a.project, "update-ref", ref, head, "")
	var ids []string
	for i := 0; i < 8; i++ {
		id := "20261216-00000" + string(rune('0'+i)) + "-0000000000"
		gitValue(t, a.project, "update-ref", checkpointPrefix+id, head, "")
		ids = append(ids, id)
	}
	mustApply(t, a.alter(func(b *board) error {
		// More protected records than the aggressive retention target.
		for _, id := range ids[:6] {
			b.Tasks = append(b.Tasks, taskItem{ID: runID(), Checkpoint: id, Phase: "kesildi"})
		}
		return nil
	}))
	dry, e := a.cleanup(true, true)
	mustApply(t, e)
	if dry.Checkpoints != 2 {
		t.Errorf("expected two unprotected refs, got %d", dry.Checkpoints)
	}
	done, e := a.cleanup(false, true)
	mustApply(t, e)
	if done.Checkpoints != dry.Checkpoints {
		t.Fatal("dry-run differs from cleanup")
	}
	if gitValue(t, a.project, "rev-parse", "--verify", ref) != head {
		t.Fatal("foreign ref lost")
	}
	for _, id := range ids[:6] {
		if gitValue(t, a.project, "rev-parse", "--verify", checkpointPrefix+id) != head {
			t.Fatal("lost protected checkpoint")
		}
	}
	got := gitValue(t, a.project, "for-each-ref", "--format=%(refname)", checkpointPrefix)
	if strings.Contains(got, ids[7]) || strings.Contains(got, ids[6]) {
		t.Fatalf("unprotected refs not trimmed: %s", got)
	}
}

func TestCleanupPreservesManualRestoreAndUnknownData(t *testing.T) {
	a := gitFixture(t)
	base := gitValue(t, a.project, "rev-parse", "HEAD")
	parent := filepath.Join(a.root, "restore")
	mustApply(t, os.MkdirAll(parent, 0700))
	restored, e := a.worktree(parent, runID(), base)
	mustApply(t, e)
	clean, e := a.worktree(parent, runID(), base)
	mustApply(t, e)
	unknown := filepath.Join(a.root, "swarm", runID(), "personal")
	mustApply(t, os.MkdirAll(unknown, 0700))
	missingGit := filepath.Join(parent, runID())
	mustApply(t, os.MkdirAll(missingGit, 0700))
	for _, dir := range []string{restored, unknown, missingGit} {
		mustApply(t, os.WriteFile(filepath.Join(dir, "mine.txt"), []byte("keep this\n"), 0600))
	}
	old := time.Now().Add(-30 * 24 * time.Hour)
	for _, dir := range []string{restored, clean, filepath.Dir(unknown), missingGit} {
		mustApply(t, os.Chtimes(dir, old, old))
	}
	for _, all := range []bool{false, true} {
		preview, e := a.cleanup(true, all)
		mustApply(t, e)
		if preview.Restore != 1 || preview.Swarm != 0 {
			t.Errorf("unsafe preview %+v", preview)
		}
	}
	rep, e := a.cleanup(false, true)
	mustApply(t, e)
	if rep.Restore != 1 || rep.Swarm != 0 {
		t.Errorf("unsafe cleanup %+v", rep)
	}
	if _, e := os.Stat(clean); !os.IsNotExist(e) {
		t.Errorf("unused clean restore remains: %v", e)
	}
	for _, dir := range []string{restored, unknown, missingGit} {
		raw, e := os.ReadFile(filepath.Join(dir, "mine.txt"))
		if e != nil || string(raw) != "keep this\n" {
			t.Errorf("manual work lost at %s", dir)
		}
	}
}

func TestCleanupKeepsLockedCopiesAndLocalCommits(t *testing.T) {
	a := gitFixture(t)
	parent := filepath.Join(a.root, "restore")
	mustApply(t, os.MkdirAll(parent, 0700))
	head := gitValue(t, a.project, "rev-parse", "HEAD")
	locked, e := a.worktree(parent, runID(), head)
	mustApply(t, e)
	gitValue(t, a.project, "worktree", "lock", locked)
	committed, e := a.worktree(parent, runID(), head)
	mustApply(t, e)
	gitValue(t, committed, "commit", "--allow-empty", "-qm", "local only")
	for _, dry := range []bool{true, false} {
		report, e := a.cleanup(dry, true)
		mustApply(t, e)
		if report.Restore != 0 {
			t.Errorf("would remove a locked or privately committed copy: %+v", report)
		}
	}
	for _, dir := range []string{locked, committed} {
		if _, e := os.Stat(dir); e != nil {
			t.Error(e)
		}
	}
}
