package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestProtectedBackupAndSafeRecovery(t *testing.T) {
	a := testApp(t)
	mustApply(t, os.MkdirAll(a.cwd, 0700))
	mustApply(t, exec.Command("git", "init", "--quiet", a.cwd).Run())
	mustApply(t, os.WriteFile(filepath.Join(a.cwd, "changed file.txt"), []byte("do not copy"), 0600))
	path := filepath.Join(a.data(1), "conversations", testID+".db")
	private := []byte("private task and outstanding steps")
	mustApply(t, os.WriteFile(path, private, 0600))
	mustApply(t, a.backup(Bookmark{ID: testID, Model: "model-private", Pending: true}, true))
	cp, data, err := a.readBackup(testID, true)
	mustApply(t, err)
	if !bytes.Equal(data, private) || !slices.Equal(cp.Paths, []string{"changed file.txt"}) {
		t.Fatal("backup mismatch", cp.Paths)
	}
	encrypted, err := os.ReadFile(filepath.Join(a.archiveDir(), testID+".ncb"))
	mustApply(t, err)
	for _, secret := range []string{a.cwd, string(private), "model-private", "changed file.txt", "do not copy"} {
		if bytes.Contains(encrypted, []byte(secret)) {
			t.Fatal("cleartext persisted")
		}
	}
	newer := []byte("newer session")
	mustApply(t, os.WriteFile(path, newer, 0600))
	_, err = a.recoverOptions(testID)
	mustApply(t, err)
	b, _ := os.ReadFile(path)
	if !bytes.Equal(b, newer) {
		t.Fatal("overwrote newer local history")
	}
	mustApply(t, os.Remove(path))
	other := *a
	other.cwd = filepath.Dir(a.cwd)
	if _, err = other.recoverOptions(testID); err == nil {
		t.Fatal("wrong project")
	}
	var lease conversationLease
	mustApply(t, lease.claim(testID))
	_, err = a.recoverOptions(testID)
	lease.close()
	if err == nil {
		t.Fatal("duplicated active conversation")
	}
	o, err := a.recoverOptions(testID)
	mustApply(t, err)
	if o.ID != testID || o.Prompt != "" || !o.normalPermissions || !slices.Contains(o.Args, "--sandbox") {
		t.Fatal(o)
	}
	b, err = os.ReadFile(path)
	mustApply(t, err)
	if !bytes.Equal(b, private) {
		t.Fatal("recovery failed")
	}
}

func TestRecoveryFailsClosed(t *testing.T) {
	a := testApp(t)
	path := filepath.Join(a.data(1), "conversations", testID+".db")
	mustApply(t, os.WriteFile(path+"-wal", []byte("pending"), 0600))
	if err := a.backup(Bookmark{ID: testID}, false); err == nil {
		t.Fatal("unsafe journal")
	}
	mustApply(t, os.Remove(path+"-wal"))
	mustApply(t, a.backup(Bookmark{ID: testID}, false))
	arc := filepath.Join(a.archiveDir(), testID+".ncb")
	encrypted, err := os.ReadFile(arc)
	mustApply(t, err)
	mustApply(t, os.Remove(path))
	encrypted[len(encrypted)-1] ^= 0x80
	mustApply(t, os.WriteFile(arc, encrypted, 0600))
	for _, id := range []string{testID, "../outside", "", strings.Repeat("1", 200)} {
		if _, err := a.recoverOptions(id); err == nil {
			t.Fatal("damaged or invalid backup accepted")
		}
	}
	if a.saved(testID) {
		t.Fatal("restored damaged record")
	}
}

func TestRecoveryBoundAndOptOut(t *testing.T) {
	a := testApp(t)
	mustApply(t, a.savePrefs(Preferences{NoBackup: true, Refresh: 60}))
	mustApply(t, a.execute(Options{}, func(n int, o Options) Outcome {
		return Outcome{Quota: n == 1, Input: true, ID: testID, Finished: n == 2}
	}, available))
	if list := a.recoveryList(); len(list) > 0 {
		t.Fatal("opt out ignored")
	}
	for i := range keepArchives + 2 {
		id := fmt.Sprintf("00000000-1111-4222-bbbb-%012d", i)
		mustApply(t, os.WriteFile(filepath.Join(a.data(1), "conversations", id+".pb"), []byte("test"), 0600))
		mustApply(t, a.backup(Bookmark{ID: id}, false))
	}
	if n := len(a.recoveryList()); n != keepArchives {
		t.Fatal(n)
	}
}

func TestArchiveRetentionProtectsOpenConversations(t *testing.T) {
	a := testApp(t)
	var leases [keepArchives + 1]conversationLease
	defer func() {
		for i := range leases {
			leases[i].close()
		}
	}()
	for i := range leases {
		id := randomConversation()
		writeDummyConversation(t, a, id)
		mustApply(t, leases[i].claim(id))
		mustApply(t, a.backup(Bookmark{ID: id, Pending: true}, false))
	}
	fresh := randomConversation()
	writeDummyConversation(t, a, fresh)
	mustApply(t, a.backup(Bookmark{ID: fresh}, false))
	if _, _, err := a.readBackup(fresh, true); err != nil {
		t.Fatal("newest backup was discarded", err)
	}
	for i := range leases {
		if _, _, err := a.readBackup(leases[i].id, true); err != nil {
			t.Fatalf("active conversation %d lost its archive: %v", i, err)
		}
	}
	for i := range leases {
		leases[i].close()
	}
	mustApply(t, a.backup(Bookmark{ID: fresh}, false))
	if all := a.recoveryList(); len(all) != keepArchives {
		t.Fatalf("retention after release: %d", len(all))
	}
	if _, _, err := a.readBackup(fresh, true); err != nil {
		t.Fatal("published archive was evicted", err)
	}
}
