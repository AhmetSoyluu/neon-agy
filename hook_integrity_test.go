package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A hooks.json in this directory belongs to the user. Two terminals may
// leave in either order, and their App values share only on-disk state.
func hookFixture(t *testing.T, a *App, body []byte) string {
	t.Helper()
	file := filepath.Join(a.config(1), "hooks.json")
	mustApply(t, os.MkdirAll(filepath.Dir(file), 0700))
	mustApply(t, os.WriteFile(file, body, 0600))
	return file
}

func checkExactHooks(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("user hooks changed (%v), %d vs %d bytes", err, len(got), len(want))
	}
}

func TestHookRoundTripPreservesExactUserFile(t *testing.T) {
	for _, body := range [][]byte{
		[]byte(" \r\n{\r\n  \"Z-last\": {\"Stop\":[]},\r\n  \"A-first\":{\"message\":\"<a>&\"}\r\n}\r\n"),
		[]byte("{   }\n"), hookData(),
	} {
		a := testApp(t)
		path := hookFixture(t, a, body)
		first, ok := a.installHook(1)
		if !ok {
			t.Fatal("first terminal could not install")
		}
		other := *a
		last, ok := other.installHook(1)
		if !ok {
			t.Fatal("second terminal could not join")
		}
		first()
		active, e := os.ReadFile(path)
		if e != nil || !bytes.Contains(active, []byte(neonHookKey)) || !json.Valid(active) {
			t.Fatal("lost hook while active")
		}
		last()
		checkExactHooks(t, path, body)
		if _, err := os.Stat(a.hookMergedPath(1)); !os.IsNotExist(err) {
			t.Fatal("stale ownership marker")
		}
	}
}

func TestHookPreservesEditsWhileTerminalsAreOpen(t *testing.T) {
	a := testApp(t)
	p := hookFixture(t, a, []byte(`{"lint":{"Stop":[]}}`))
	cleanup, ok := a.installHook(1)
	if !ok {
		t.Fatal("install failed")
	}
	spec, e := json.Marshal(neonHookSpec())
	mustApply(t, e)
	edited := []byte(`{"new":{"note":"keep <a>&"},"neon-agy-stop":` + string(spec) + `,"lint":{"Stop":[1,2]}}` + "\r\n")
	mustApply(t, os.WriteFile(p, edited, 0600))
	cleanup()
	checkExactHooks(t, p, []byte(`{"new":{"note":"keep <a>&"},"lint":{"Stop":[1,2]}}`+"\r\n"))
}

func TestHookRejectsDuplicateObjectKeysWithoutLosingUserData(t *testing.T) {
	a := testApp(t)
	for _, s := range []string{`{"lint":{"A":[]},"lint":{"B":[]}}`, `{"lint":{},"l\u0069nt":{}}`} {
		p := hookFixture(t, a, []byte(s))
		release, ok := a.installHook(1)
		release()
		if ok {
			t.Error("ambiguous top-level keys were merged")
		}
		checkExactHooks(t, p, []byte(s))
	}
}

func TestDoctorHookRepairKeepsEachOriginalAndRefusesBusyProfile(t *testing.T) {
	a := testApp(t)
	one := []byte(`{"neon-agy-stop":{"Stop":[]},"user":{"before":"<x>&"}}` + "\n")
	p := hookFixture(t, a, one)
	release, e := a.rangeLock(hookUserBase+1, 0)
	mustApply(t, e)
	n, err := a.repairHooks()
	release()
	if n != 0 || err == nil || !strings.Contains(err.Error(), "Hesap 1") {
		t.Error("repair allowed on busy profile", n, err)
	}
	checkExactHooks(t, p, one)
	backupGlob := p + ".*.bak"
	if files, _ := filepath.Glob(backupGlob); len(files) != 0 {
		t.Fatal("created backup before acquiring lock")
	}
	for _, raw := range [][]byte{one, []byte("{broken-a"), []byte("{broken-b")} {
		mustApply(t, os.WriteFile(p, raw, 0600))
		n, err = a.repairHooks()
		mustApply(t, err)
		if n != 1 {
			t.Fatal("expected one repaired slot", n)
		}
		if bytes.Equal(raw, one) {
			checkExactHooks(t, p, []byte(`{"user":{"before":"<x>&"}}`+"\n"))
		} else if _, e := os.Stat(p); !errors.Is(e, os.ErrNotExist) {
			t.Fatal("corrupt original remained")
		}
	}
	files, e := filepath.Glob(backupGlob)
	mustApply(t, e)
	seen := map[string]bool{}
	for _, f := range files {
		b, e := os.ReadFile(f)
		mustApply(t, e)
		seen[string(b)] = true
	}
	if len(files) != 3 || !seen[string(one)] || !seen["{broken-a"] || !seen["{broken-b"] {
		t.Fatal("missing or overwritten repair backup", len(files))
	}
}

func TestDoctorOffersRepairOnlyForRecoverableHooks(t *testing.T) {
	a := testApp(t)
	manual := []byte(`{"first":{},"fi\u0072st":{}}`)
	p := hookFixture(t, a, manual)
	verify := func(report doctorReport, wantFix string) {
		t.Helper()
		for _, row := range report.Checks {
			if row.ID == "hooks" {
				if row.Status != "warn" || row.Fix != wantFix {
					t.Fatalf("expected repair action %q in %+v", wantFix, row)
				}
				return
			}
		}
		t.Fatal("no hook diagnosis")
	}
	verify(a.diagnose(), "")
	other := filepath.Join(a.config(2), "hooks.json")
	mustApply(t, os.MkdirAll(filepath.Dir(other), 0700))
	mustApply(t, os.WriteFile(other, []byte("{bad"), 0600))
	verify(a.diagnose(), "hooks")
	res, err := a.doctorFix("hooks")
	mustApply(t, err)
	if len(res.Actions) != 1 {
		t.Fatal("safe fix in next profile was skipped")
	}
	verify(res.Report, "")
	checkExactHooks(t, p, manual)
	if _, e := os.Stat(other); !os.IsNotExist(e) {
		t.Fatal("malformed profile remains", e)
	}
	if files, _ := filepath.Glob(p + ".*.bak"); len(files) != 0 {
		t.Fatal("manual profile was touched")
	}
}
