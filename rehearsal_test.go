package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// No CLI, Git executable, logged-in user, home folder or real credentials
// are available to this child. An offline diagnostic must remain useful here.
func TestProvaRunsThreeIsolatedSameProjectSessions(t *testing.T) {
	if os.Getenv("NEON_PROVA_TEST_CHILD") == "1" {
		if e := dispatch([]string{"prova", "--json"}); e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
		os.Exit(0)
	}
	root := t.TempDir()
	dir := filepath.Join(root, "only-temp")
	mustApply(t, os.MkdirAll(dir, 0700))
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestProvaRunsThreeIsolatedSameProjectSessions$")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "NEON_PROVA_TEST_CHILD=1", "LOCALAPPDATA="+root, "USERPROFILE="+root, "TEMP="+dir, "TMP="+dir, "PATH="+dir, "NEON_AGY_RUN=")
	hideConsole(cmd)
	var logs bytes.Buffer
	cmd.Stderr = &logs
	raw, e := cmd.Output()
	if e != nil {
		t.Fatal("standalone simulation unavailable", e, logs.String())
	}
	var report struct {
		Mode                                        string
		Passed, MissingRecordStopped, LocksReleased bool
		Sessions                                    []struct {
			Terminal                   int
			Order                      []int
			Restored, Backup, NoReplay bool
		}
		ModelCalls int
	}
	mustApply(t, json.Unmarshal(raw, &report))
	if report.Mode != "offline" || !report.Passed || !report.MissingRecordStopped || !report.LocksReleased || report.ModelCalls != 0 || len(report.Sessions) != 3 {
		t.Fatalf("incomplete result: %s", raw)
	}
	for i, s := range report.Sessions {
		if s.Terminal != i+1 || !slices.Equal(s.Order, []int{1, 2, 3}) || !s.Restored || !s.Backup || !s.NoReplay {
			t.Fatalf("lost or replayed context: %+v", s)
		}
	}
	if strings.Contains(string(raw), root) || strings.Contains(string(raw), "@") || logs.Len() != 0 {
		t.Fatalf("unexpected output: %s %s", raw, logs.String())
	}
	entries, e := os.ReadDir(root)
	mustApply(t, e)
	tmp, e := os.ReadDir(dir)
	mustApply(t, e)
	if len(entries) != 1 || len(tmp) != 0 {
		t.Fatalf("left a profile or temp files: %v %v", entries, tmp)
	}
}
