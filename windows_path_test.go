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

// Git and Windows often use two spellings of the same directory on CI and
// PCs with a long account name. The check must still reject redirected trees.
func shortFixture(t *testing.T, path string) string {
	t.Helper()
	ptr, e := windows.UTF16PtrFromString(path)
	mustApply(t, e)
	buf := make([]uint16, 32768)
	n, e := windows.GetShortPathName(ptr, &buf[0], uint32(len(buf)))
	mustApply(t, e)
	if n == 0 || n >= uint32(len(buf)) {
		t.Fatal("unexpected short path length")
	}
	alias := windows.UTF16ToString(buf[:n])
	if !strings.Contains(alias, "~") || strings.EqualFold(alias, canonical(path)) {
		t.Skip("volume has no short path aliases")
	}
	return alias
}

func TestShortPathsRemainLocalAndReparsePointChecksRemainActive(t *testing.T) {
	base := filepath.Join(t.TempDir(), "Neon Windows Long Directory")
	dir := filepath.Join(base, "safe", "leaf")
	mustApply(t, os.MkdirAll(dir, 0700))
	alias := shortFixture(t, base)
	if _, ok := isRegularDir(filepath.Join(alias, "safe", "leaf")); !ok {
		t.Fatal("ordinary path rejected solely due to its 8.3 alias")
	}
	t.Run("redirected ancestor", func(t *testing.T) {
		mustApply(t, ensureJunction(filepath.Join(base, "safe"), filepath.Join(base, "alias")))
		if _, ok := isRegularDir(filepath.Join(alias, "alias", "leaf")); ok {
			t.Fatal("followed junction while expanding short path")
		}
	})
}

func TestSelectingShortAndLongPathKeepsOneRecentProject(t *testing.T) {
	a := testApp(t)
	dir := filepath.Join(a.root, "Neon App Test Folder")
	mustApply(t, os.MkdirAll(dir, 0700))
	alias := shortFixture(t, dir)
	mustApply(t, a.chooseProject(dir))
	mustApply(t, a.chooseProject(alias))
	prefs := a.preferences()
	if len(prefs.Recent) != 1 || !strings.EqualFold(prefs.Recent[0], canonical(dir)) {
		t.Fatalf("aliased recent paths: %v", prefs.Recent)
	}
}

func TestOldShortFolderBookmarkCoexistsWithLongPath(t *testing.T) {
	a := testApp(t)
	dir := filepath.Join(a.root, "Legacy sessions long folder")
	mustApply(t, os.MkdirAll(dir, 0700))
	alias := shortFixture(t, dir)
	a.cwd = alias
	legacyPath := filepath.Join(a.root, "sessions", fmt.Sprintf("%x.json", sha256.Sum256([]byte(strings.ToLower(alias)))))
	mustApply(t, os.MkdirAll(filepath.Dir(legacyPath), 0700))
	oldID := "85e6c143-3e7f-4a9e-8ac5-000000000011"
	nextID := "85d14b24-3e7f-4a9e-8ac5-000000000012"
	b, err := json.Marshal(Bookmark{ID: oldID, Model: "test", Pending: true})
	mustApply(t, err)
	mustApply(t, os.WriteFile(legacyPath, b, 0600))
	a.cwd = canonical(dir)
	saved, err := a.selectBookmark("")
	mustApply(t, err)
	if saved.ID != oldID || !saved.Pending {
		t.Fatalf("legacy record lost: %+v", saved)
	}
	mustApply(t, a.bookmark(Bookmark{ID: nextID, Model: "next"}))
	a.cwd = alias
	history, err := a.sessionChoices()
	mustApply(t, err)
	if len(history) != 2 || history[0].ID != nextID || history[1].ID != oldID || !history[1].Pending {
		t.Fatalf("split history: %+v", history)
	}
	raw, err := os.ReadFile(legacyPath)
	mustApply(t, err)
	if string(raw) != string(b) {
		t.Fatal("old record was overwritten")
	}
}

func TestShortPathKeyBeforeFolderCreation(t *testing.T) {
	a := testApp(t)
	dir := filepath.Join(a.root, "Parent directory with long name")
	mustApply(t, os.MkdirAll(dir, 0700))
	a.cwd = filepath.Join(shortFixture(t, dir), "future", "folder")
	before := a.bookmarkFile()
	mustApply(t, os.MkdirAll(a.cwd, 0700))
	if before != a.bookmarkFile() {
		t.Fatal("folder creation changed bookmark location")
	}
}

func TestOldPinnedAliasesCollapseAlongsideHistory(t *testing.T) {
	a := testApp(t)
	dir := filepath.Join(a.root, "Neon Long Name To Pin")
	mustApply(t, os.MkdirAll(dir, 0700))
	alias := shortFixture(t, dir)
	mustApply(t, a.savePrefs(Preferences{Refresh: 60, Recent: []string{alias, dir}, Pinned: []string{alias}}))
	got := a.preferences()
	if len(got.Pinned) != 1 || len(got.Recent) != 1 || got.Pinned[0] != canonical(dir) || got.Pinned[0] != got.Recent[0] {
		t.Fatalf("old pins and short paths diverged: %+v", got)
	}
}
