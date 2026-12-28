package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func missingFixtureSession(t *testing.T, a *App, id string) string {
	t.Helper()
	mustApply(t, os.MkdirAll(a.cwd, 0700))
	writeDummyConversation(t, a, id)
	marker := Bookmark{ID: id, Pending: true, Model: "gemini", Sandbox: true, Plan: true}
	mustApply(t, a.bookmark(marker))
	mustApply(t, a.backup(marker, true))
	file := filepath.Join(a.data(1), "conversations", id+".db")
	mustApply(t, os.Remove(file))
	return file
}

func TestProjectHistoryLinksMissingConversationToLocalBackup(t *testing.T) {
	a := boundTestApp(t)
	id := randomConversation()
	file := missingFixtureSession(t, a, id)
	e := a.restore(&Options{Continue: true, selector: id[:8]})
	if e == nil || !strings.Contains(e.Error(), "neon kurtar "+id) {
		t.Errorf("no recovery instruction: %v", e)
	}
	if _, e := os.Stat(file); !os.IsNotExist(e) {
		t.Fatal("restored without explicit request")
	}
	list, e := a.sessionChoices()
	mustApply(t, e)
	raw, e := json.Marshal(list)
	mustApply(t, e)
	var items []struct {
		BackupTime int64
		Available  bool
	}
	mustApply(t, json.Unmarshal(raw, &items))
	if len(items) != 1 || items[0].Available || items[0].BackupTime <= 0 || strings.Contains(string(raw), "Project") || strings.Contains(string(raw), "fixture") {
		t.Errorf("unsafe or missing recovery hint: %s", raw)
	}
	o, e := a.recoverOptions(strings.ToUpper(id[:8]))
	mustApply(t, e)
	if o.ID != id || o.Prompt != "" || o.Pending || !o.normalPermissions || !o.bookmarkFor(id, o.Model, false, Outcome{}).Sandbox {
		t.Fatal("recovery must open quietly", o)
	}
	got, e := os.ReadFile(file)
	if e != nil || string(got) != "local fixture "+id {
		t.Fatal("wrong recovered body", e)
	}
}

func TestProjectRecoveryAmbiguousPrefixAndForeignArchive(t *testing.T) {
	a := boundTestApp(t)
	one := randomConversation()
	two := one[:8] + randomConversation()[8:]
	missingFixtureSession(t, a, one)
	missingFixtureSession(t, a, two)
	if _, e := a.recoverOptions(one[:8]); e == nil || !strings.Contains(e.Error(), "birden fazla") {
		t.Errorf("ambiguous selection: %v", e)
	}
	if a.saved(one) || a.saved(two) {
		t.Fatal("recovered ambiguous conversation")
	}
	other := *a
	other.cwd = t.TempDir()
	mustApply(t, other.bookmark(Bookmark{ID: one}))
	if e := other.restore(&Options{Continue: true}); e == nil || strings.Contains(e.Error(), "neon kurtar") {
		t.Fatal("presented a backup from another project")
	}
	if _, e := other.recoverOptions(one[:8]); e == nil || strings.Contains(e.Error(), "birden fazla") || strings.Contains(e.Error(), a.cwd) {
		t.Fatal("cross-project recovery", e)
	}
	if a.saved(one) || a.saved(two) {
		t.Fatal("recovered foreign conversation")
	}
	o, e := a.recoverOptions(two)
	mustApply(t, e)
	if o.ID != two || !a.saved(two) || a.saved(one) {
		t.Fatal("wrong full ID")
	}
}

func TestHistoryHidesRecoveryActionForOccupiedOrLockedPaths(t *testing.T) {
	a := boundTestApp(t)
	id := randomConversation()
	path := missingFixtureSession(t, a, id)
	for _, suffix := range []string{"", "-journal", "-wal"} {
		var data []byte
		if suffix != "" {
			data = []byte("keep")
		}
		mustApply(t, os.WriteFile(path+suffix, data, 0600))
		list, e := a.sessionChoices()
		mustApply(t, e)
		raw, e := json.Marshal(list)
		mustApply(t, e)
		var items []struct{ BackupTime int64 }
		mustApply(t, json.Unmarshal(raw, &items))
		if len(items) != 1 || items[0].BackupTime != 0 {
			t.Fatal("offered restoration onto a protected path")
		}
		if _, e = a.recoverOptions(id); e == nil {
			t.Fatal("overwrote occupied path")
		}
		mustApply(t, os.Remove(path+suffix))
	}
}

func TestProjectRecoveryRejectsAmbiguousBookmarkAndActiveLease(t *testing.T) {
	a := boundTestApp(t)
	id := randomConversation()
	file := missingFixtureSession(t, a, id)
	otherID := id[:8] + randomConversation()[8:]
	mustApply(t, a.bookmark(Bookmark{ID: otherID}))
	if _, err := a.recoverOptions(id[:8]); err == nil || !strings.Contains(err.Error(), "birden fazla") {
		t.Errorf("ignored bookmark collision: %v", err)
	}
	if _, e := os.Stat(file); !os.IsNotExist(e) {
		t.Fatal("restored ambiguous backup")
	}
	var lease conversationLease
	mustApply(t, lease.claim(id))
	defer lease.close()
	list, e := a.sessionChoices()
	mustApply(t, e)
	raw, e := json.Marshal(list)
	mustApply(t, e)
	var items []struct{ BackupTime int64 }
	mustApply(t, json.Unmarshal(raw, &items))
	if len(items) != 2 || items[1].BackupTime != 0 || !list[1].Active {
		t.Fatal("offered recovery of a busy conversation")
	}
	if _, err := a.recoverOptions(id); err == nil {
		t.Fatal("restored active conversation")
	}
}

func TestRestoredCopyRequiresReviewBeforeAnyAutomaticDispatch(t *testing.T) {
	a := boundTestApp(t)
	id := randomConversation()
	missingFixtureSession(t, a, id)
	o, err := a.recoverOptions(id)
	mustApply(t, err)
	if !o.inspectOnly || !o.normalPermissions || o.Prompt != "" {
		t.Error("recovery is not guarded against old turns")
	}
	// A hard stop immediately after the missing file was restored must not
	// turn a stale pending bookmark back into an automatic prompt.
	fresh := Options{Continue: true, selector: id}
	mustApply(t, a.restore(&fresh))
	if fresh.Prompt != "" || fresh.Pending || !fresh.inspectOnly || !fresh.normalPermissions {
		t.Fatal("the new process would replay an older backup")
	}
	b, e := a.selectBookmark(id)
	mustApply(t, e)
	if !b.NeedsCheck || b.Pending || !b.Plan || !b.Sandbox || !b.Confirm {
		t.Fatal("lost restrictions on the restored conversation", b)
	}
}
