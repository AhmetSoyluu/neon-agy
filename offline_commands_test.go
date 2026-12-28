package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Simulate a new machine (or an Antigravity reinstall) without touching the
// test runner's real profiles. Never compute quotas or start a model here.
func offlineProfile(t *testing.T) string {
	t.Helper()
	local, user := t.TempDir(), t.TempDir()
	t.Setenv("LOCALAPPDATA", local)
	t.Setenv("USERPROFILE", user)
	t.Setenv("HOME", user)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(user, ".claude"))
	t.Setenv("NEON_AGY_RUN", "")
	t.Setenv("PATH", filepath.Join(os.Getenv("SystemRoot"), "System32"))
	t.Chdir(t.TempDir())
	prev := lifetime
	t.Cleanup(func() { lifetime = prev })
	return filepath.Join(local, "NeonAgy")
}

func localOutput(t *testing.T, args ...string) []byte {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "out")
	mustApply(t, err)
	defer f.Close()
	prev, ctx := os.Stdout, lifetime
	os.Stdout = f
	defer func() { os.Stdout, lifetime = prev, ctx }()
	mustApply(t, dispatch(args))
	mustApply(t, f.Close())
	out, err := os.ReadFile(f.Name())
	mustApply(t, err)
	return out
}

func TestLocalCommandsWithoutAntigravity(t *testing.T) {
	offlineProfile(t)
	for _, cmd := range []string{"oturumlar", "rota", "rapor", "doktor"} {
		t.Run(cmd, func(t *testing.T) {
			out := localOutput(t, cmd, "--json")
			if !json.Valid(out) {
				t.Fatalf("expected offline JSON from %s", cmd)
			}
			if cmd == "doktor" {
				var report doctorReport
				mustApply(t, json.Unmarshal(out, &report))
				if report.Ready || !containsDoctorError(report, "cli") {
					t.Fatal("doctor did not diagnose the missing CLI")
				}
			}
		})
	}
	t.Run("yedekler", func(t *testing.T) { localOutput(t, "yedekler") })
	for _, args := range [][]string{nil, {"devam"}, {"mcp"}, {"kur"}, {"auto", "task"}, {"rota", "--json", "--canli"}, {"doktor", "--duzelt"}} {
		if err := dispatch(args); err == nil || !strings.Contains(err.Error(), "agy.exe") {
			t.Errorf("%v bypassed the CLI prerequisite: %v", args, err)
		}
	}
}

func containsDoctorError(report doctorReport, id string) bool {
	for _, row := range report.Checks {
		if row.ID == id && row.Status == "error" {
			return true
		}
	}
	return false
}

func TestDoctorKeepsCorruptAccountConfig(t *testing.T) {
	root := offlineProfile(t)
	mustApply(t, os.MkdirAll(root, 0700))
	path := filepath.Join(root, "profiles.json")
	broken := `{"active":2,"accounts":["confidential-truncated`
	mustApply(t, os.WriteFile(path, []byte(broken), 0600))
	out := localOutput(t, "doktor", "--json")
	var report doctorReport
	mustApply(t, json.Unmarshal(out, &report))
	if !containsDoctorError(report, "accounts") || !containsDoctorError(report, "cli") ||
		!strings.Contains(string(out), "profiles.json") || strings.Contains(string(out), "confidential") || report.Ready {
		t.Fatal("bad configuration was hidden, used or exposed")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != broken {
		t.Fatal("diagnosis modified the broken configuration")
	}
	if err := dispatch([]string{"rota", "--json"}); err == nil || !strings.Contains(err.Error(), "profiles.json") {
		t.Fatal("routing accepted a partial configuration", err)
	}
}
