package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestImagePromptHidesNamesInQuestion(t *testing.T) {
	spec := imageSpec{Files: []imageSource{{Path: "C:\\example\\demo left.png"}, {Path: "C:\\example\\right.jpg"}}}
	text := spec.prompt("Compare C:/example/demo left.png to RIGHT.JPG and explain.", imageTurn{files: []int{0, 1}, want: []int{0, 1}, parts: 1})
	for _, name := range []string{"example", "demo left.png", "right.jpg"} {
		if strings.Contains(strings.ToLower(text), name) {
			t.Fatalf("leaked name %q", name)
		}
	}
	part := &imagePart{}
	turn := imageTurn{files: []int{0, 1}, want: []int{0, 1}, parts: 1}
	spec.absorb(part, turn, `{"images":[{"index":1,"evidence":"left"},{"index":2,"evidence":"right"}]}`, []bool{true, true})
	if rows, _ := spec.open(part, turn.want); len(rows) != 2 {
		t.Error("missing answer accepted")
	}
}

func TestConsultRejectsKeyNames(t *testing.T) {
	for _, name := range []string{"key.json", "keys.txt", "private/ssh_key.txt", "cert.p12.txt", "prod.env.json", ".env.local", "API-Key.md", "id_rsa.txt", "service-account.json"} {
		if !protectedName(name) {
			t.Error(name)
		}
	}
}
func TestDelegatedTestCommandsBoundaries(t *testing.T) {
	for _, arg := range []string{"python -c print(1)", "python -m pytest ../outside.py", "python -m unittest x/..", "pytest --rootdir=..", "go test ./... && echo 1", "cmd.exe /c foo", "npm run deploy", "python -m unittest\nwhoami"} {
		if _, err := explicitTest(arg); err == nil {
			t.Error(arg)
		}
	}
	for _, arg := range []string{"python -m unittest", "python -m unittest discover -s tests", "python -m pytest -q", "pytest -q", "go test ./...", "node --test"} {
		if _, err := explicitTest(arg); err != nil {
			t.Error(arg, err)
		}
	}
}
func TestDelegatedCheckDistinguishesFailureFromZero(t *testing.T) {
	if _, e := exec.LookPath("python"); e != nil {
		t.Skip("python not installed")
	}
	a := mapFixture(t, map[string]string{"test_sample.py": "import unittest\nclass Example(unittest.TestCase):\n    def test_fail(self): self.fail('broken')\n"})
	result, err := verifyCommands(a.project, "", "")
	if err == nil || result.state != "failed" || result.count != 1 {
		t.Fatal(result, err)
	}
	b := mapFixture(t, map[string]string{"test_ghost.py": "def example(): pass\n"})
	result, err = verifyCommands(b.project, "", "")
	if err != nil || result.state != "not_found" || result.count != 0 {
		t.Fatal(result, err)
	}
}
func TestDelegatedNodeTestMap(t *testing.T) {
	if _, e := exec.LookPath("node"); e != nil {
		t.Skip("node not installed")
	}
	a := mapFixture(t, map[string]string{"src/cart.test.js": "require('node:test')('works',()=>{})\n"})
	result, err := verifyCommands(a.project, "", "")
	if err != nil || result.state != "passed" || len(result.commands) != 1 {
		t.Fatal(result, err)
	}
}
