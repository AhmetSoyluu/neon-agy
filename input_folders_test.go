package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInputFoldersNeedAPersonAndStayNarrow(t *testing.T) {
	a := gitFixture(t)
	dir := filepath.Join(t.TempDir(), "çıktı")
	mustApply(t, os.MkdirAll(filepath.Join(dir, ".gizli"), 0700))
	shot := filepath.Join(dir, "ekran.png")
	hidden := filepath.Join(dir, ".gizli", "x.png")
	for _, p := range []string{shot, hidden, filepath.Join(a.project, "ic.png")} {
		mustApply(t, os.WriteFile(p, []byte("x"), 0600))
	}
	if e := a.projectOptions([]string{"mcp", "klasor", "ekle", dir}); e == nil {
		t.Fatal("folder added without MCP permission")
	}
	mustApply(t, a.projectOptions([]string{"mcp", "ac"}))
	if _, _, e := localInput(a.inputRoots(), shot); e == nil || !strings.Contains(e.Error(), "klasor ekle") {
		t.Fatal("outside file without approval", e)
	}
	mustApply(t, a.projectOptions([]string{"mcp", "klasor", "ekle", dir}))
	mustApply(t, a.projectOptions([]string{"mcp", "klasor", "ekle", dir}))
	if roots := a.inputRoots(); len(roots) != 2 {
		t.Fatal(roots)
	}
	path, label, e := localInput(a.inputRoots(), shot)
	if e != nil || !strings.EqualFold(path, canonical(shot)) || label != "çıktı/ekran.png" {
		t.Fatal(path, label, e)
	}
	if _, label, e = localInput(a.inputRoots(), "ic.png"); e != nil || label != "ic.png" {
		t.Fatal(label, e)
	}
	for name, want := range map[string]string{hidden: "gizli", filepath.Join(dir, "yok.png"): "bulunamadı", "../dis.png": "içinde"} {
		if _, _, e := localInput(a.inputRoots(), name); e == nil || !strings.Contains(e.Error(), want) {
			t.Error(name, e)
		}
	}
	home, _ := os.UserHomeDir()
	for _, wide := range []string{filepath.VolumeName(dir) + `\`, home, os.TempDir(), filepath.Join(dir, "yok")} {
		if e := a.projectOptions([]string{"mcp", "klasor", "ekle", wide}); e == nil {
			t.Error("accepted", wide)
		}
	}
	mustApply(t, a.projectOptions([]string{"mcp", "klasor", "sil", dir}))
	if _, _, e := localInput(a.inputRoots(), shot); e == nil {
		t.Fatal("removed folder still open")
	}
}

func TestInputFoldersRefusePrivateData(t *testing.T) {
	a := testApp(t)
	mustApply(t, os.MkdirAll(filepath.Join(a.root, "exports"), 0700))
	for _, dir := range []string{a.root, filepath.Join(a.root, "exports"), filepath.Dir(a.root)} {
		if a.privateFolder(canonical(dir)) == nil {
			t.Error("accepted", dir)
		}
	}
	home, err := os.UserHomeDir()
	mustApply(t, err)
	if a.privateFolder(filepath.Join(home, ".ssh", "alt")) == nil {
		t.Error("accepted a key folder")
	}
	mustApply(t, a.privateFolder(canonical(t.TempDir())))
}
