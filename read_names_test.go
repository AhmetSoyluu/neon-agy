package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// A short 8.3 name must not lead the reading tools past the rules for names.
func TestReadingRefusesShortNamesOfProtectedFiles(t *testing.T) {
	a := folderFixture(t)
	dir := filepath.Join(a.cwd, "credentials-backup")
	mustApply(t, os.MkdirAll(dir, 0700))
	mustApply(t, os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("harmless line one\nharmless line two\n"), 0600))
	if !protectedName("credentials-backup/notes.txt") {
		t.Skip("the folder name is not protected")
	}
	short := filepath.Base(shortFixture(t, dir))
	for _, name := range []string{"credentials-backup/notes.txt", short + "/notes.txt"} {
		if _, err := sourceText(a.cwd, name); err == nil {
			t.Errorf("read %s", name)
		}
		if _, _, _, err := localDocument([]string{a.cwd}, name); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	for _, scope := range []string{short, short + "/notes.txt", short + "/*.txt"} {
		if inv, err := indexSources([]string{a.cwd}, []string{scope}); err == nil && len(inv.Files) > 0 {
			t.Errorf("%s: %+v", scope, inv.Files)
		}
	}
}

func TestAddressAfterAnEscapeKeepsTheAnswerValid(t *testing.T) {
	const text = "{\"answer\":\"Kişi:\\nali@example.com\\tveli@example.com\"}"
	o := &textAnswer{}
	rule, err := parseSchema(`{"type":"object","properties":{"answer":{"type":"string"}},"required":["answer"]}`)
	mustApply(t, err)
	mustApply(t, o.parser(rule)(text))
	var got struct{ Answer string }
	mustApply(t, json.Unmarshal([]byte(o.text), &got))
	if got.Answer != "Kişi:\n[email]\t[email]" {
		t.Fatalf("%q", got.Answer)
	}
}
