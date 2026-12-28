package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func retiredFixture(t *testing.T, folder, key string) (string, string) {
	t.Helper()
	stage := filepath.Join(folder, ".neon-update-"+strings.Repeat(key, 32))
	mustApply(t, os.MkdirAll(stage, 0700))
	name := "neon.exe.previous"
	data := []byte("old test build")
	file := filepath.Join(stage, name)
	mustApply(t, os.WriteFile(file, data, 0600))
	record := object{"version": 1, "files": map[string]string{name: fmt.Sprintf("%x", sha256.Sum256(data))}}
	raw, e := json.Marshal(record)
	mustApply(t, e)
	mustApply(t, os.WriteFile(filepath.Join(stage, "retired.json"), raw, 0600))
	return stage, file
}

func TestRetiredBinaryCleanupRespectsLocksAndReceipts(t *testing.T) {
	folder := t.TempDir()
	stage, file := retiredFixture(t, folder, "1")
	damaged, bad := retiredFixture(t, folder, "2")
	mustApply(t, os.WriteFile(bad, []byte("unrecognized file"), 0600))
	extra, keep := retiredFixture(t, folder, "3")
	mustApply(t, os.WriteFile(filepath.Join(extra, "other.txt"), []byte("personal"), 0600))
	pending, unfinished := retiredFixture(t, folder, "4")
	mustApply(t, os.Remove(filepath.Join(pending, "retired.json")))
	unknown, untouched := retiredFixture(t, folder, "z")
	oldUserFile := filepath.Join(folder, "neon.exe.previous")
	mustApply(t, os.WriteFile(oldUserFile, []byte("unrelated"), 0600))
	handle, e := windows.CreateFile(winText(file), windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	mustApply(t, e)
	cleanRetired(folder)
	_, e = os.Stat(file)
	mustApply(t, windows.CloseHandle(handle))
	mustApply(t, e)
	cleanRetired(folder)
	if _, e = os.Stat(stage); !os.IsNotExist(e) {
		t.Fatalf("retired file remains after release: %v", e)
	}
	for _, name := range []string{bad, damaged, extra, keep, pending, unfinished, unknown, untouched, oldUserFile} {
		if _, e = os.Stat(name); e != nil {
			t.Errorf("removed unrelated or unverifiable file: %s %v", name, e)
		}
	}
}

func TestRetiredBinaryCleanupNeverFollowsJunction(t *testing.T) {
	folder := t.TempDir()
	outside := t.TempDir()
	stage, file := retiredFixture(t, outside, "a")
	link := filepath.Join(folder, filepath.Base(stage))
	mustApply(t, ensureJunction(stage, link))
	t.Cleanup(func() { _ = os.Remove(link) })
	cleanRetired(folder)
	if _, e := os.Stat(file); e != nil {
		t.Fatal("followed replacement junction")
	}
}
