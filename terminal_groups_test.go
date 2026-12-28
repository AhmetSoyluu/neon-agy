package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTerminalGroupsSaveLaunchAndIsolate(t *testing.T) {
	a := gitFixture(t)
	for _, dir := range []string{"arayüz ekibi", "sunucu", "test"} {
		mustApply(t, os.Mkdir(filepath.Join(a.project, dir), 0700))
	}
	args := []string{"kaydet", "Günlük", "Ön yüz=arayüz ekibi", "API=sunucu", "Sınama=test"}
	mustApply(t, a.groupCommand(args))
	data, err := os.ReadFile(a.groupFile())
	mustApply(t, err)
	if strings.Contains(string(data), "Günlük") || strings.Contains(string(data), "sunucu") {
		t.Fatal("group stored in clear")
	}
	again := *a
	groups, err := again.terminalGroups()
	mustApply(t, err)
	if len(groups) != 1 || len(groups[0].Entries) != 3 || groups[0].Entries[0].Label != "Ön yüz" {
		t.Fatalf("incorrect groups %#v", groups)
	}
	var runs []string
	start := func(path, label string) error { runs = append(runs, filepath.Base(path)+":"+label); return nil }
	mustApply(t, again.launchGroup("Günlük", start))
	if strings.Join(runs, ",") != "arayüz ekibi:Ön yüz,sunucu:API,test:Sınama" {
		t.Fatal(runs)
	}
	if err := again.launchGroup("Günlük", func(path, label string) error { return errors.New("kapalı") }); err == nil {
		t.Fatal("swallowed launch error")
	}
	other := *a
	other.project = t.TempDir()
	if err := other.launchGroup("Günlük", start); err == nil {
		t.Fatal("wrong project allowed")
	}
	mustApply(t, os.Remove(filepath.Join(a.project, "test")))
	if err := again.launchGroup("Günlük", start); err == nil || len(runs) != 3 {
		t.Fatal("partial launch on missing directory")
	}
	mustApply(t, again.groupCommand([]string{"sil", "Günlük"}))
	groups, err = a.terminalGroups()
	if err != nil || len(groups) != 0 {
		t.Fatal("remove failed")
	}
}

func TestTerminalGroupsRefuseEscapesAndInvalidLabels(t *testing.T) {
	a := gitFixture(t)
	for _, bad := range [][]string{
		{"A=.."}, {"A=foo/../../x"}, {"A=//remote/share"}, {"A=C:/test"}, {"A=CON"}, {"A=missing"}, {"=."}, {"A=.", "a=."}, {"A=.", "B=.", "C=.", "D=."}, {"A=\x00foo"}, {"A=.git"}, {"A=/."}, {"A=./.git/objects"},
	} {
		if err := a.groupCommand(append([]string{"kaydet", "Test"}, bad...)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, bad := range [][]string{{"ac"}, {"sil", "x", "extra"}, {"ac", "missing"}, {"kaydet", "x"}, {"kaydet", "x\n", "A=."}} {
		if e := a.groupCommand(bad); e == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if f, _ := a.terminalGroups(); len(f) > 0 {
		t.Fatal("bad group persisted")
	}
	mustApply(t, a.groupCommand([]string{"kaydet", "Yerel", "A=.", "B=."}))
	a.cfg.IDs = [slots]string{}
	if err := a.launchGroup("Yerel", func(string, string) error { t.Fatal("no accounts"); return nil }); err == nil {
		t.Fatal("unbound group")
	}
}
