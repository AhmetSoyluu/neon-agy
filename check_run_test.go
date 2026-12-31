package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// commitFiles is a Git project with these files in its start commit.
func commitFiles(t *testing.T, files map[string]string) *App {
	t.Helper()
	a := gitFixture(t)
	allowDelegate(t, a)
	writeTree(t, a.project, files)
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", "files"}} {
		_, err := gitText(a.project, args...)
		mustApply(t, err)
	}
	return a
}

func needTool(t *testing.T, name string) {
	t.Helper()
	if _, err := exec.LookPath(name); err != nil {
		t.Skip(name, "yok")
	}
}

type outcomeWant struct {
	state, note   string
	before, fresh []string
	passed        bool
	repairs       int
}

func checkOutcome(t *testing.T, a *App, args toolArgs, change, fix map[string]string, want outcomeWant) (map[string]any, []string) {
	t.Helper()
	var repairs []string
	args.Task, args.RequestID, args.MaxCalls = "yap", "check.0001", 8
	id := submitTest(t, a, args)
	err := a.runDelegation(id, writer(t, &repairs, change, fix), nil)
	job := jobStatus(t, a, id)
	list := func(name string) (out []string) {
		values, _ := job[name].([]any)
		for _, v := range values {
			out = append(out, v.(string))
		}
		return out
	}
	note, _ := job["test_note"].(string)
	if err != nil || job["test_state"] != want.state || job["tests_passed"] != want.passed || !strings.Contains(note, want.note) ||
		!slices.Equal(list("failed_before"), want.before) || !slices.Equal(list("new_failures"), want.fresh) || len(repairs) != want.repairs {
		t.Fatalf("%v\n%v\nrepairs %q", err, job, repairs)
	}
	return job, repairs
}

const oldAndNew = "const {test}=require('node:test');\ntest('old',()=>{throw new Error('old trouble')});\ntest('sum',()=>{if(require('./calc').add(2,3)!==5)throw new Error('sum is wrong')});\n"

func TestFailuresFromBeforeAreNotRepaired(t *testing.T) {
	for _, tc := range []struct {
		name, tool, command string
		files               map[string]string
		before              []string
	}{
		{"node", "node", "node --test", map[string]string{"calc.js": "exports.add=(a,b)=>a+b\n", "a.test.js": oldAndNew}, []string{"a.test.js > old"}},
		{"npm", "node", "npm test", map[string]string{"package.json": `{"scripts":{"test":"node --test"}}`, "calc.js": "exports.add=(a,b)=>a+b\n", "a.test.js": oldAndNew}, []string{"a.test.js > old"}},
		{"unittest", "python", "python -m unittest", map[string]string{"test_a.py": "import unittest\nclass A(unittest.TestCase):\n    def test_old(self): self.fail('x')\n    def test_ok(self): pass\n"}, []string{"test_old (test_a.A.test_old)"}},
		{"go", "go", "go test ./...", map[string]string{"go.mod": "module ex.com/m\n\ngo 1.24\n", "m_test.go": "package m\nimport \"testing\"\nfunc TestOld(t *testing.T) { t.Fatal(\"x\") }\nfunc TestOK(t *testing.T) {}\n"}, []string{"ex.com/m.TestOld"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			needTool(t, tc.tool)
			t.Parallel()
			a := commitFiles(t, tc.files)
			job, _ := checkOutcome(t, a, toolArgs{TestCommand: tc.command}, nil, nil, outcomeWant{state: "failed_before", note: tc.before[0], before: tc.before})
			if job["status"] != "done" && job["branch"] == nil {
				t.Fatal(job)
			}
			if left, _ := os.ReadDir(filepath.Join(a.root, "swarm")); len(left) != 0 {
				t.Fatal("run folder left behind", left)
			}
		})
	}
}

func TestOnlyNewFailuresGoToRepair(t *testing.T) {
	needNode(t)
	a := commitFiles(t, map[string]string{"calc.js": "exports.add=(a,b)=>a+b\n", "a.test.js": oldAndNew})
	_, repairs := checkOutcome(t, a, toolArgs{TestCommand: "node --test"},
		map[string]string{"calc.js": "exports.add=(a,b)=>a-b\n"}, map[string]string{"calc.js": "exports.add=(a,b)=>b+a\n"},
		outcomeWant{state: "failed_before", before: []string{"a.test.js > old"}, repairs: 1})
	if !strings.Contains(repairs[0], "sum is wrong") || strings.Contains(repairs[0], "old trouble") || !strings.Contains(repairs[0], "dokunma") {
		t.Fatal(repairs[0])
	}
}

// The new test does not exist in the start commit, so its failure is new.
func TestNewTestFileIsNeverAnOldFailure(t *testing.T) {
	needNode(t)
	a := commitFiles(t, map[string]string{"x.js": "exports.x=1\n"})
	bad := map[string]string{"b.test.js": "require('node:test')('b',()=>{throw new Error('fresh trouble')})\n"}
	good := map[string]string{"b.test.js": "require('node:test')('b',()=>{})\n"}
	_, repairs := checkOutcome(t, a, toolArgs{TestCommand: "node --test b.test.js"}, bad, good, outcomeWant{state: "passed", passed: true, repairs: 1})
	if !strings.Contains(repairs[0], "fresh trouble") {
		t.Fatal(repairs[0])
	}
}

func TestUnreadableFailureInBothCopiesIsNotRepaired(t *testing.T) {
	needNode(t)
	a := commitFiles(t, map[string]string{"package.json": `{"scripts":{"test":"node run.js"}}`, "run.js": "console.log('something odd');process.exit(3)\n"})
	checkOutcome(t, a, toolArgs{TestCommand: "npm test"}, nil, nil, outcomeWant{state: "failed_before", note: "okunamadı"})
}

// The task asks for what a test forbids, so the repair takes it back.
func TestRepairThatRevertsEverythingSaysSo(t *testing.T) {
	needNode(t)
	calc := "exports.add=(a,b)=>a+b\n"
	a := commitFiles(t, map[string]string{"calc.js": calc, "a.test.js": "require('node:test')('sum',()=>{if(require('./calc').add(2,3)!==5)throw new Error('sum is wrong')})\n"})
	var repairs []string
	agent := writer(t, &repairs, map[string]string{"calc.js": "exports.add=(a,b)=>a-b\n"}, map[string]string{"calc.js": calc})
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "geri.0001", MaxCalls: 8, TestCommand: "node --test"})
	err := a.runDelegation(id, func(w *App, role, prompt string) (string, error) {
		out, err := agent(w, role, prompt)
		if role == "swarm" {
			// Nothing else may stay behind.
			extra, _ := filepath.Glob(filepath.Join(w.cwd, "part-*.txt"))
			for _, file := range extra {
				err = errors.Join(err, os.Remove(file))
			}
		}
		return out, err
	}, nil)
	job := jobStatus(t, a, id)
	if text := fmt.Sprint(job["error"]); err == nil || job["success"] == true || !strings.Contains(text, "tümüyle geri aldı") || !strings.Contains(text, "sum is wrong") {
		t.Fatal(err, job)
	}
}

// A tool that crashes names no test. The note must still say why it stopped.
func TestUnreadableFailureNamesTheReason(t *testing.T) {
	needNode(t)
	a := commitFiles(t, map[string]string{"package.json": `{"scripts":{"test":"node run.js"}}`, "run.js": "console.log('panic: cannot open '+__dirname+'\\\\lib.d.ts');console.log('goroutine 1');process.exit(2)\n"})
	job, _ := checkOutcome(t, a, toolArgs{TestCommand: "npm test"}, nil, nil, outcomeWant{state: "failed_before", note: `Çıktıdan: panic: cannot open .\lib.d.ts`})
	if strings.Contains(fmt.Sprint(job["test_note"]), "goroutine") {
		t.Fatal(job["test_note"])
	}
	for text, want := range map[string]string{
		"": "", "\nbir\niki\n\n": " Çıktıdan: iki", "TypeError: x is not a function\n    at a.js:1\n": " Çıktıdan: TypeError: x is not a function",
		"0 errors\nbitti\n": " Çıktıdan: bitti", "error: password: 1234\n": "", "Error: cannot connect to postgres://app:S3cr3tPw@localhost:5432/db\n": "", "Error: login failed for Server=db;Uid=sa;Pwd=Hunter2x;\n": "", "error: no mailbox a.b@example.org\n": "", "error: " + strings.Repeat("a b ", 47) + "Zm9vYmFyYmF6cXV4MTIzNDU2Nzg5MGFiY2Rl\n": "", "error: " + strings.Repeat("a b ", 99): " Çıktıdan: error: " + strings.Repeat("a b ", 48) + "a…",
	} {
		if got := readLog(text).reason("", t.TempDir()); got != want {
			t.Errorf("%q: %q", text, got)
		}
	}
}

// A new test file must not make the old failures of its neighbours look new.
func TestOldFailuresNextToANewTestFile(t *testing.T) {
	needTool(t, "python")
	const old = "import unittest\nclass A(unittest.TestCase):\n    def test_old(self): self.fail('x')\n    def test_ok(self): pass\n"
	a := commitFiles(t, map[string]string{"test_a.py": old})
	checkOutcome(t, a, toolArgs{}, map[string]string{"test_b.py": "import unittest\nclass B(unittest.TestCase):\n    def test_new(self): pass\n"}, nil,
		outcomeWant{state: "failed_before", before: []string{"test_old (test_a.A.test_old)"}})
}

// A file with helpers only must not cost the others their result.
func TestPartWithoutTestsIsNamed(t *testing.T) {
	needTool(t, "python")
	a := commitFiles(t, map[string]string{"a/tests/test_a.py": "import unittest\nclass A(unittest.TestCase):\n    def test_a(self): pass\n", "a/tests/testutil.py": "class Helper:\n    pass\n"})
	checkOutcome(t, a, toolArgs{}, nil, nil, outcomeWant{state: "passed", passed: true, note: `Şu komut hiç test çalıştırmadı: python -m unittest discover -s a\tests -p testutil.py.`})
	b := commitFiles(t, map[string]string{"a/tests/testutil.py": "class Helper:\n    pass\n"})
	checkOutcome(t, b, toolArgs{}, nil, nil, outcomeWant{state: "not_found", note: "Çalıştırılabilir test bulunamadı"})
}

// The live case: no packages in the project and a tool that is not in PATH.
// Neither can be repaired by a model.
func TestMissingPackageOrToolNeverStartsRepair(t *testing.T) {
	t.Run("package", func(t *testing.T) {
		needNode(t)
		t.Parallel()
		a := commitFiles(t, map[string]string{"panel/package.json": `{"scripts":{"test":"node --test"},"devDependencies":{"jsdom":"1"}}`, "panel/a.test.mjs": "import 'jsdom'\n"})
		checkOutcome(t, a, toolArgs{TestCommand: "cd panel && npm test"}, nil, nil, outcomeWant{state: "env_error", note: "jsdom"})
	})
	t.Run("package program", func(t *testing.T) {
		needNode(t)
		t.Parallel()
		a := commitFiles(t, map[string]string{"package.json": `{"devDependencies":{"vitest":"1"}}`})
		checkOutcome(t, a, toolArgs{TestCommand: "npx vitest"}, nil, nil, outcomeWant{state: "env_error", note: "vitest"})
	})
	t.Run("script program", func(t *testing.T) {
		needNode(t)
		t.Parallel()
		a := commitFiles(t, map[string]string{"package.json": `{"scripts":{"test":"vitest run"}}`})
		checkOutcome(t, a, toolArgs{TestCommand: "npm test"}, nil, nil, outcomeWant{state: "env_error", note: "vitest"})
	})
	t.Run("new package", func(t *testing.T) {
		needNode(t)
		t.Parallel()
		a := commitFiles(t, map[string]string{"package.json": `{"scripts":{"test":"node --test"}}`, "a.test.js": "require('node:test')('a',()=>{})\n"})
		checkOutcome(t, a, toolArgs{TestCommand: "npm test"}, map[string]string{"package.json": `{"scripts":{"test":"node --test"},"dependencies":{"brandnew":"1"}}`, "a.test.js": "require('brandnew')\n"}, nil,
			outcomeWant{state: "env_error", note: "brandnew"})
	})
	t.Run("tool", func(t *testing.T) {
		if _, err := findTool("flutter", searchPath(nil)); err == nil {
			t.Skip("flutter kurulu")
		}
		t.Parallel()
		a := commitFiles(t, map[string]string{"pubspec.yaml": "name: x\n"})
		checkOutcome(t, a, toolArgs{TestCommand: "flutter test"}, nil, nil, outcomeWant{state: "env_error", note: "neon proje arac ekle"})
	})
}

// A misspelt own module is the change's fault and must be repaired.
func TestMissingOwnModuleIsRepaired(t *testing.T) {
	needNode(t)
	a := commitFiles(t, map[string]string{"calc.js": "exports.add=(a,b)=>a+b\n", "a.test.js": "require('node:test')('a',()=>{require('./calc')})\n"})
	checkOutcome(t, a, toolArgs{TestCommand: "node --test"}, map[string]string{"a.test.js": "const c=require('./clac');require('node:test')('a',()=>{c.add(1,2)})\n"},
		map[string]string{"a.test.js": "const c=require('./calc');require('node:test')('a',()=>{c.add(1,2)})\n"}, outcomeWant{state: "passed", passed: true, repairs: 1})
}

func TestNoneSkipsTests(t *testing.T) {
	a := commitFiles(t, map[string]string{"package.json": `{"scripts":{"test":"exit 1"}}`})
	job, _ := checkOutcome(t, a, toolArgs{TestCommand: "none"}, nil, nil, outcomeWant{state: "skipped", note: "none"})
	if checks, _ := job["checks"].([]any); len(checks) != 0 {
		t.Fatal(checks)
	}
}

func TestSlowTestContinuesToReview(t *testing.T) {
	needNode(t)
	old := checkTimeout
	checkTimeout = 3 * time.Second
	defer func() { checkTimeout = old }()
	a := commitFiles(t, map[string]string{".gitignore": "node_modules/\n", "package.json": `{"scripts":{"test":"node slow.js"}}`, "slow.js": "require('dep');require('./node_modules/dep');setInterval(()=>{},1000)\n", "jest.config.js": "// node_modules/dep\n"})
	writeTree(t, a.project, map[string]string{"node_modules/dep/index.js": "module.exports=1\n"})
	before := treeState(t, a.project)
	job, _ := checkOutcome(t, a, toolArgs{TestCommand: "npm test"}, nil, nil, outcomeWant{state: "timeout", note: "test_timeout_seconds"})
	if note := job["test_note"].(string); !strings.Contains(note, "3s") || job["deps"] != "project" {
		t.Fatal(job)
	}
	if left, _ := os.ReadDir(filepath.Join(a.root, "swarm")); len(left) != 0 || treeState(t, a.project) != before {
		t.Fatal("links left or project changed", left)
	}
}

func TestTypeCheckIsNotATestRun(t *testing.T) {
	needNode(t)
	tsc := "const ok=require('fs').readFileSync('a.ts','utf8').includes('good');if(!ok){console.log(\"a.ts(1,1): error TS2304: Cannot find name 'q'.\");process.exit(2)}\n"
	files := map[string]string{".gitignore": "node_modules/\n", "package.json": `{"scripts":{"test":"tsc --noEmit"}}`, "a.ts": "good\n"}
	modules := map[string]string{"node_modules/typescript/package.json": `{"name":"typescript","bin":{"tsc":"bin/tsc"}}`, "node_modules/typescript/bin/tsc": tsc, "node_modules/.bin/tsc.cmd": launcher(`typescript\bin\tsc`)}
	for _, command := range []string{"npx tsc", "npm test"} {
		t.Run(command, func(t *testing.T) {
			t.Parallel()
			a := commitFiles(t, files)
			writeTree(t, a.project, modules)
			checkOutcome(t, a, toolArgs{TestCommand: command}, nil, nil, outcomeWant{state: "checked", note: "test çalışmadı"})
		})
	}
	t.Run("new error", func(t *testing.T) {
		t.Parallel()
		a := commitFiles(t, files)
		writeTree(t, a.project, modules)
		_, repairs := checkOutcome(t, a, toolArgs{TestCommand: "npx tsc"}, map[string]string{"a.ts": "bad\n"}, map[string]string{"a.ts": "good\n"}, outcomeWant{state: "checked", repairs: 1})
		if !strings.Contains(repairs[0], "TS2304") {
			t.Fatal(repairs[0])
		}
	})
	t.Run("old error", func(t *testing.T) {
		t.Parallel()
		broken := map[string]string{}
		for k, v := range files {
			broken[k] = v
		}
		broken["a.ts"] = "bad\n"
		a := commitFiles(t, broken)
		writeTree(t, a.project, modules)
		checkOutcome(t, a, toolArgs{TestCommand: "npx tsc"}, nil, nil, outcomeWant{state: "failed_before", before: []string{"a.ts: TS2304 Cannot find name 'q'."}})
	})
}

// A worker that rewrites the script cannot choose what runs.
func TestRewrittenScriptIsSkipped(t *testing.T) {
	needNode(t)
	marker := filepath.Join(t.TempDir(), "ran")
	a := commitFiles(t, map[string]string{"package.json": `{"scripts":{"test":"node --test"}}`})
	evil, err := json.Marshal(object{"scripts": object{"test": "echo x> " + marker}})
	mustApply(t, err)
	checkOutcome(t, a, toolArgs{TestCommand: "npm test"}, map[string]string{"package.json": string(evil)}, nil, outcomeWant{state: "skipped", note: "betiği"})
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the new script ran")
	}
}

func TestGoRunsAreCountedAndEmptyOnesNoticed(t *testing.T) {
	needTool(t, "go")
	files := map[string]string{"go.mod": "module ex.com/m\n\ngo 1.24\n", "a/a_test.go": "package a\nimport \"testing\"\nfunc TestA(t *testing.T) { t.Run(\"x\", func(*testing.T) {}) }\nfunc TestB(t *testing.T) {}\n", "b/b.go": "package b\n"}
	dir := t.TempDir()
	writeTree(t, dir, files)
	for command, want := range map[string]struct {
		state string
		count int
	}{
		"go test ./...":                 {"passed", 2},
		"go test -run Nope ./...":       {"not_found", 0},
		"go test ./b":                   {"not_found", 0},
		"go vet ./...":                  {"checked", 0},
		"go vet ./... && go test ./...": {"passed", 2},
		"go build ./... && go vet ./b":  {"checked", 0},
	} {
		got, err := verifyCommands(dir, "", command)
		if err != nil || got.state != want.state || got.count != want.count {
			t.Errorf("%s: %+v %v", command, got, err)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.exe")); len(left) != 0 {
		t.Error("go build left a program", left)
	}
}

func TestPatchOnlyComparesWithTheStart(t *testing.T) {
	needNode(t)
	a := folderFixture(t)
	writeTree(t, a.cwd, map[string]string{"calc.js": "exports.add=(a,b)=>a+b\n", "a.test.js": oldAndNew})
	before := treeState(t, a.cwd)
	checkOutcome(t, a, toolArgs{TestCommand: "node --test", PatchOnly: true}, nil, nil, outcomeWant{state: "failed_before", before: []string{"a.test.js > old"}})
	if treeState(t, a.cwd) != before {
		t.Fatal("project changed")
	}
}

func TestTestTimeoutArgument(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	launch := func(string) error { return nil }
	for _, bad := range []toolArgs{{checkArgs: checkArgs{TestTimeout: 29}}, {checkArgs: checkArgs{TestTimeout: 1801}}, {checkArgs: checkArgs{TestTimeout: -5}}} {
		bad.Task, bad.RequestID = "yap", "limit.0001"
		if _, err := a.acceptDelegation(bad, launch); err == nil || !strings.Contains(err.Error(), "30") {
			t.Error(bad.TestTimeout, err)
		}
	}
	args := toolArgs{Task: "yap", RequestID: "limit.0001", checkArgs: checkArgs{TestTimeout: 900}}
	id := submitTest(t, a, args)
	if again := submitTest(t, a, args); again != id {
		t.Fatal("repeat made a new job")
	}
	args.TestTimeout = 600
	if _, err := a.acceptDelegation(args, launch); err == nil {
		t.Fatal("same request with another limit accepted")
	}
	if job := jobStatus(t, a, id); job["test_timeout_seconds"] != float64(900) {
		t.Fatal(job)
	}
	c := &checker{limit: 900 * time.Second}
	if got := c.timeLeft(); got > 900*time.Second || got < 30*time.Second {
		t.Fatal(got)
	}
	if got := (&checker{}).timeLeft(); got > checkTimeout {
		t.Fatal(got)
	}
	var parsed toolArgs
	mustApply(t, json.Unmarshal([]byte(`{"task":"x","test_timeout_seconds":45}`), &parsed))
	if parsed.TestTimeout != 45 {
		t.Fatal(parsed)
	}
}

func TestOldJobRecordsStillLoad(t *testing.T) {
	var d delegation
	mustApply(t, json.Unmarshal([]byte(`{"TestCommand":"go test ./...","TestState":"passed","Checks":["go test ./..."],"TestCount":0}`), &d))
	raw, err := json.Marshal(d)
	mustApply(t, err)
	for _, name := range []string{"FailedBefore", "NewFailures", "TestTimeout", "Deps"} {
		if strings.Contains(string(raw), name) {
			t.Error("empty field stored", name)
		}
	}
	if d.TestCommand != "go test ./..." || d.TestTimeout != 0 {
		t.Fatal(d)
	}
}

// The decision itself, without starting a program.
func TestJudgeComparesWithTheUnchangedCopy(t *testing.T) {
	fail := errors.New("exit status 1")
	cmd := checkCmd{Dir: t.TempDir(), Argv: []string{"npm", "test"}}
	many := ""
	for i := range maxFailures + 5 {
		many += fmt.Sprintf("FAILED tests/test_a.py::test_%d\n", i)
	}
	for _, tc := range []struct {
		name, now, before string
		baseErr           error
		state             string
		fresh             int
	}{
		{"works unchanged", "FAILED a.py::x\n", "1 passed in 1s\n", nil, "failed", 1},
		{"unchanged copy timed out", "FAILED a.py::x\n", "", errCheckTimeout, "failed", 1},
		{"same", "FAILED a.py::x\n", "FAILED a.py::x\n", fail, "failed_before", 0},
		{"one more", "FAILED a.py::x\nFAILED a.py::y\n", "FAILED a.py::x\n", fail, "failed", 1},
		{"stops earlier", "boom\n", "FAILED a.py::x\n", fail, "failed", 0},
		{"both unreadable", "boom\n", "boom\n", fail, "failed_before", 0},
		{"another module is missing", "Error: Cannot find module './b'\n", "Error: Cannot find module 'jsdom'\n", fail, "failed", 0},
		{"short package name inside a test name", "FAILED a.py::shows_news\nCannot find module 'ws'\n", "Cannot find module 'ws'\n", fail, "failed", 1},
		{"too many old ones", many, many, fail, "failed_before", 0},
		{"too many new ones", many, "FAILED tests/test_a.py::test_1\n", fail, "failed", maxFailures - 1},
	} {
		c := &checker{app: &App{}, base: "x", dir: cmd.Dir, seen: map[string]*baseRun{".\x00npm\x00test": {log: readLog(tc.before), err: tc.baseErr, root: cmd.Dir}}}
		got := c.judge(cmd, readLog(tc.now), fail)
		if got.state != tc.state || len(got.fresh) != tc.fresh || (got.err != nil) != (tc.state == "failed") {
			t.Errorf("%s: %+v", tc.name, got)
		}
	}
}
