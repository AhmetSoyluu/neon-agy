package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMCPLargeVerifiedPatchCanApply(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	id := submitTest(t, a, toolArgs{RequestID: "large-001", Task: "patch export"})
	b, err := a.view()
	mustApply(t, err)
	base, err := gitText(a.cwd, "rev-parse", "HEAD")
	mustApply(t, err)
	expected := []byte(strings.Repeat("lots of ordinary UTF-8 text ğ\n", 6800))
	mustApply(t, os.WriteFile(filepath.Join(a.cwd, "dosya ad.txt"), expected, 0600))
	mustApply(t, os.WriteFile(filepath.Join(a.cwd, "base.txt"), []byte("new content\n"), 0600))
	patch, names, err := collectPatch(a.cwd, base)
	mustApply(t, err)
	if len(patch) <= 144000 || len(names) != 2 {
		t.Fatal(len(patch), names)
	}
	mustApply(t, savePrivate(a.patchFile(id), verifiedPatch{Patch: patch, Files: names, Head: base, Base: base}))
	preview, err := a.taskDiff(id)
	mustApply(t, err)
	if !preview.Truncated {
		t.Fatal("expected a truncated preview")
	}
	saved, err := a.taskDiffOptions(toolArgs{ID: id, Save: true}, &b)
	mustApply(t, err)
	var info struct {
		Path, Sha256 string
		Stats        []diffStat
	}
	mustApply(t, json.Unmarshal([]byte(saved), &info))
	data, err := os.ReadFile(info.Path)
	mustApply(t, err)
	if !bytes.Equal(data, patch) || info.Sha256 != documentDigest(data) || len(info.Stats) != 2 || info.Stats[1].Added != 6800 || info.Stats[0].Deleted != 1 {
		t.Fatal(info)
	}
	// A second temporary repository has the same baseline and no edits.
	clean := gitFixture(t)
	_, err = gitText(clean.cwd, "apply", "--check", info.Path)
	mustApply(t, err)
	single, err := a.taskDiffOptions(toolArgs{ID: id, Save: true, File: "dosya ad.txt"}, &b)
	mustApply(t, err)
	mustApply(t, json.Unmarshal([]byte(single), &info))
	data, err = os.ReadFile(info.Path)
	mustApply(t, err)
	if bytes.Contains(data, []byte("base.txt")) || bytes.Count(data, []byte("diff --git ")) != 1 {
		t.Fatal("mixed patch")
	}
	_, err = gitText(clean.cwd, "apply", "--check", info.Path)
	mustApply(t, err)
	if _, err := a.exportResult(id, "txt", []byte("password=NEVER_SAVE"), object{}); err == nil {
		t.Fatal("unsafe export")
	}
}
