package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDelegateMediaBoundaryAndProof(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	file := filepath.Join(a.project, "test.mp4")
	mustApply(t, os.WriteFile(file, []byte("dummy"), 0600))
	for _, source := range []string{file, "../test.mp4", "C:\\test.mp4:ads", "//remote/file.mp4", "https://youtube.com.attacker.tld/watch?v=AbCdEf012_3", "https://youtube.com@other.test/video", "https://www.youtube.com/watch?v=bad", "file:///C:/test.mp4"} {
		if _, err := mediaInput([]string{a.project}, toolArgs{Source: source, Kind: "video", AllowUpload: source != file}); err == nil {
			t.Errorf("accepted %s", source)
		}
	}
	for _, source := range []string{file, "test.mp4", "https://youtu.be/AbCdEf012_3", "https://www.youtube.com/watch?v=AbCdEf012_3&t=1s"} {
		if _, err := mediaInput([]string{a.project}, toolArgs{Source: source, Kind: "video", AllowUpload: true}); err != nil {
			t.Fatal(err)
		}
	}
	var rep mediaReport
	const payload = `{"durum":"tamam","okundu":true,"dilimler":[{"no":1,"aralik":"00-01","okundu":true,"durum":"tamam","hesap":1,"ozet":"hello","kanit":{"ses":true,"goruntu":false,"kaynak_baslangic_ms":0,"kaynak_bitis_ms":1000,"sure_ms":1000,"okuma_sayisi":1}}]}`
	mustApply(t, json.Unmarshal([]byte(payload), &rep))
	if rep.complete("video") {
		t.Fatal("missing frames")
	}
	if !rep.complete("audio") {
		t.Fatal("audio only")
	}
	rep.Chunks[0].Proof.Frames = true
	if !rep.complete("video") {
		t.Fatal("missing media result")
	}
	rep.Chunks[0].Read = false
	if rep.complete("video") {
		t.Fatal("unverified")
	}
}
func TestConsultOutsideGitAndCallBudget(t *testing.T) {
	a := gitFixture(t)
	a.project = t.TempDir()
	a.cwd = a.project
	allowDelegate(t, a)
	req := toolArgs{RequestID: "talk.001", Task: "draft", Mode: "consult", MaxCalls: 1}
	id := submitTest(t, a, req)
	f := func(c *App, role, goal string) (string, error) {
		if role != "consult" || !strings.Contains(goal, "draft") || c.cwd == a.project {
			t.Fatal("wrong consult")
		}
		mustApply(t, c.noteDispatch("consult", 1, neonBoss))
		if !errors.Is(c.reserveCall("retry"), errCallLimit) {
			t.Fatal("budget")
		}
		return "some result", nil
	}
	mustApply(t, a.runDelegation(id, f, nil))
	msg, e := a.waitDelegation(id, 0)
	mustApply(t, e)
	if !strings.Contains(msg, "some result") || !strings.Contains(msg, "\"success\":true") {
		t.Fatal(msg)
	}
	if _, e = a.acceptDelegation(toolArgs{RequestID: "code.002", Task: "code"}, nil); e == nil {
		t.Fatal("non-git code")
	}
}

func TestPythonChecksLeavePatchUnchanged(t *testing.T) {
	if _, e := exec.LookPath("python"); e != nil {
		t.Skip("Python not available")
	}
	a := gitFixture(t)
	dir := a.project
	mustApply(t, os.Mkdir(filepath.Join(dir, "tests"), 0700))
	for n, body := range map[string]string{"tests/test_example.py": "import unittest\nfrom alpha import x\nclass Check(unittest.TestCase):\n    def test_value(self): self.assertEqual(x,1)\n", "setup.py": "# demo\n", "alpha.py": "x = 1\n"} {
		mustApply(t, os.WriteFile(filepath.Join(dir, n), []byte(body), 0600))
	}
	orig := gitValue(t, dir, "rev-parse", "HEAD")
	first, _, e := collectPatch(dir, orig)
	mustApply(t, e)
	mustApply(t, verifyCombined(dir))
	last, names, e := collectPatch(dir, orig)
	mustApply(t, e)
	if !bytes.Equal(first, last) {
		t.Fatal(names)
	}
}

func TestNeonPersonalSkill(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", home)
	target := filepath.Join(home, "skills", "neon", "SKILL.md")
	for _, act := range []string{"kur", "durum", "kur"} {
		mustApply(t, neonSkill([]string{act}))
	}
	raw, e := os.ReadFile(target)
	mustApply(t, e)
	if !bytes.Contains(raw, []byte("model: claude-opus-5-6")) || bytes.Contains(raw, []byte("allowed-tools:")) {
		t.Fatal("incorrect permission/model")
	}
	mustApply(t, neonSkill([]string{"kaldir"}))
	if _, e = os.Stat(target); !os.IsNotExist(e) {
		t.Fatal("remove failed")
	}
	mustApply(t, neonSkill([]string{"kur"}))
	mustApply(t, os.WriteFile(target, []byte("custom"), 0600))
	for _, act := range []string{"kur", "durum", "kaldir"} {
		if neonSkill([]string{act}) == nil {
			t.Fatal("overwrote custom skill")
		}
	}
	if _, e = os.Stat(filepath.Join(home, "settings.json")); !os.IsNotExist(e) {
		t.Fatal("changed settings")
	}
}

func TestYouTubeEvidenceRejectsHolesAndDropsUnverifiedFindings(t *testing.T) {
	c := mediaChunk{No: 1, Range: "00-01", Read: true, Status: "tamam", Slot: 1}
	c.Proof.Audio = true
	c.Proof.Frames = true
	c.Proof.Reads = 1
	c.Proof.Length = 1000
	c.Proof.End = 1000
	next := c
	next.No = 2
	next.Range = "02-03"
	next.Proof.Start = 2000
	next.Proof.End = 3000
	r := mediaReport{Read: true, State: "tamam", Chunks: []mediaChunk{c, next}}
	if r.complete("video") {
		t.Fatal("gap in source")
	}
	r.Chunks[1].Read = false
	mustApply(t, json.Unmarshal([]byte(`[{"dilim":[1],"not":"safe","baglanti":"https://www.youtube.com/watch?v=AbCdEf012_3&t=0s"},{"dilim":[2],"not":"unverified"}]`), &r.Findings))
	r.cleanFindings("video")
	raw, e := json.Marshal(r)
	mustApply(t, e)
	if hasSecret(string(raw)) || bytes.Contains(raw, []byte("unverified")) || !bytes.Contains(raw, []byte("safe")) {
		t.Fatal(string(raw))
	}
}
