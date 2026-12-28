package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func continuityRow(t *testing.T, a *App) doctorCheck {
	t.Helper()
	report := a.diagnose()
	for _, row := range report.Checks {
		if row.ID != "handoff" {
			continue
		}
		if row.Status == "error" && report.Ready {
			t.Fatal("failed handoff incorrectly marked ready")
		}
		if row.Fix != "" {
			t.Fatal("must not repair conversation directories automatically")
		}
		for _, private := range []string{a.root, a.user, a.cfg.IDs[0], a.cfg.IDs[1], a.cfg.IDs[2], "@", "private-local"} {
			if private != "" && strings.Contains(row.Detail, private) {
				t.Fatal("path or private identifier in shared storage check")
			}
		}
		return row
	}
	t.Fatal("no local handoff health check")
	return doctorCheck{}
}

func TestDoctorChecksSharedDirectoriesWithoutChangingProfiles(t *testing.T) {
	a := boundTestApp(t)
	a.cfg.IDs[2] = ""
	if r := continuityRow(t, a); r.Status != "warn" || !strings.Contains(r.Detail, "Hesap 2") {
		t.Fatal("missing profile not reported", r)
	}
	if _, err := os.Stat(a.data(2)); !os.IsNotExist(err) {
		t.Fatal("diagnosis created a profile")
	}
	mustApply(t, os.MkdirAll(a.data(2), 0700))
	for _, rel := range []string{"conversations", "brain", "media_cas"} {
		target := filepath.Join(a.data(1), rel)
		mustApply(t, os.MkdirAll(target, 0700))
		mustApply(t, ensureJunction(target, filepath.Join(a.data(2), rel)))
	}
	if r := continuityRow(t, a); r.Status != "ok" || !strings.Contains(r.Detail, "2 hesap") {
		t.Fatal("healthy junctions rejected", r)
	}
	a.cfg.IDs[2] = fingerprint("doctor-fixture@example.invalid")
	badPath := filepath.Join(a.data(3), "conversations")
	mustApply(t, os.MkdirAll(badPath, 0700))
	sentinel := filepath.Join(badPath, "private-local.db")
	mustApply(t, os.WriteFile(sentinel, []byte("do not touch"), 0600))
	if r := continuityRow(t, a); r.Status != "error" || !strings.Contains(r.Detail, "Hesap 3") || !strings.Contains(strings.ToLower(r.Detail), "konuşma") {
		t.Fatal("a separate conversation directory looks ready", r)
	}
	if b, e := os.ReadFile(sentinel); e != nil || string(b) != "do not touch" {
		t.Fatal("modified profile while diagnosing", e)
	}
}

func TestDoctorDistinguishesSingleAndDuplicateSlots(t *testing.T) {
	a := boundTestApp(t)
	a.cfg.IDs[1], a.cfg.IDs[2] = "", ""
	if row := continuityRow(t, a); row.Status != "info" {
		t.Fatal("single account is not a broken link", row)
	}
	a.cfg.IDs[1] = a.cfg.IDs[0]
	if row := continuityRow(t, a); row.Status != "error" || !strings.Contains(row.Detail, "aynı") {
		t.Fatal("duplicate identity", row)
	}
}

func TestDoctorFieldsMatchPanelContract(t *testing.T) {
	report := doctorReport{Version: currentVersion, Checks: []doctorCheck{{ID: "hooks", Label: "CLI", Status: "warn", Detail: "test", Fix: "hooks"}}}
	data, e := json.Marshal(report)
	mustApply(t, e)
	var raw map[string]json.RawMessage
	mustApply(t, json.Unmarshal(data, &raw))
	for _, key := range []string{"version", "ready", "checks"} {
		if raw[key] == nil {
			t.Fatalf("wrong desktop report key %q", key)
		}
	}
	var rows []map[string]string
	mustApply(t, json.Unmarshal(raw["checks"], &rows))
	for _, key := range []string{"id", "status", "label", "detail", "fix"} {
		if len(rows) != 1 || rows[0][key] == "" {
			t.Fatalf("wrong desktop check key %q", key)
		}
	}
}
