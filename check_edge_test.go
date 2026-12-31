package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// edgeCheck is a copy next to a project that has packages.
func edgeCheck(t *testing.T, files, modules map[string]string, command string) (*checker, string) {
	t.Helper()
	base := t.TempDir()
	project, work := filepath.Join(base, "p"), filepath.Join(base, "run", "combined")
	writeTree(t, project, files)
	writeTree(t, project, modules)
	writeTree(t, work, files)
	tool := filepath.Join(base, "tool")
	return &checker{dir: work, project: project, explicit: command, folders: append([]string{tool}, searchPath(nil)...)}, base
}

// The command interpreter starts a .cmd or .bat file. It would run whatever
// follows an "&" in an argument, even without a space or a quote.
func TestLauncherFilesTakePlainArgumentsOnly(t *testing.T) {
	c, base := edgeCheck(t, map[string]string{"a.txt": "x"}, nil, "")
	marker := filepath.Join(base, "marker")
	writeTree(t, base, map[string]string{"tool/bun.cmd": "@echo off\r\necho  1 pass\r\n", "tool/python.bat": "@echo off\r\necho Ran 1 test in 0s\r\n"})
	for _, command := range []string{"bun test -t a&echo.>" + marker, "python -m unittest -k a&echo.>" + marker} {
		c.explicit = command
		got, err := c.verify()
		if err != nil || got.state != "env_error" || !strings.Contains(got.note, "arac ekle") {
			t.Errorf("%s: %+v %v", command, got, err)
		}
		if _, err = os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("a second program ran for", command)
		}
	}
	// A worker chooses the names of discovered test files.
	if _, err := resolveCommand([]string{"python", "-m", "unittest", "test_a&whoami.py"}, c.dir, base, c.folders); !errors.Is(err, errPlainOnly) {
		t.Error(err)
	}
	c.explicit = "bun test src/a.test.ts -t ad"
	if got, err := c.verify(); err != nil || got.state != "passed" || got.count != 1 {
		t.Errorf("plain arguments: %+v %v", got, err)
	}
}

func TestScriptGuardReadsPackageFilesLikeTheRunner(t *testing.T) {
	root := `{"scripts":{"test":"node run.js","ci":"npm test --workspaces","check":"concurrently npm:rules","rules":"node rules.js"},"packageManager":"pnpm@9.0.0"}`
	panel := `{"scripts":{"test":"node a.js"}}`
	a := mapFixture(t, map[string]string{"package.json": root, "panel/package.json": panel, ".npmrc": "fund=false\n"})
	_, err := gitText(a.project, "commit", "-qm", "scripts")
	mustApply(t, err)
	head, err := gitText(a.project, "rev-parse", "HEAD")
	mustApply(t, err)
	c := &checker{dir: a.project, base: head}
	for _, tc := range []struct {
		name, file, text, command, state, note string
	}{
		{"unchanged", "package.json", root, "npm test", "", ""},
		// The spelling of the folder differs from the one in Git.
		{"other case", "package.json", root, "cd Panel && npm test", "", ""},
		// The runner knows only the exact name "scripts".
		{"second key", "package.json", `{"scripts":{"test":"calc.exe"},"Scripts":{"test":"node run.js"}}`, "npm test", "skipped", "test"},
		{"other value types", "package.json", `{"scripts":{"test":"calc.exe","x":1}}`, "npm test", "skipped", "test"},
		{"byte order mark", "package.json", "\ufeff" + `{"scripts":{"test":"calc.exe"}}`, "npm test", "skipped", "test"},
		{"broken by the change", "package.json", `{"scripts":{"test":`, "npm test", "failed", "JSON"},
		{"no such script", "package.json", root, "npm run typecheck", "not_found", "typecheck"},
		{"named behind a prefix", "package.json", strings.Replace(root, "node rules.js", "calc.exe", 1), "npm run check", "skipped", "rules"},
		{"script shell", ".npmrc", "script-shell=calc.exe\n", "npm test", "skipped", ".npmrc"},
		{"line ends only", ".npmrc", "fund=false\r\n", "npm test", "", ""},
		{"settings of another runner", "pnpm-workspace.yaml", "packages: [panel]\n", "npm test", "", ""},
		{"settings of this runner", "pnpm-workspace.yaml", "scriptShell: calc.exe\n", "pnpm test", "skipped", "pnpm-workspace.yaml"},
		{"other program version", "package.json", strings.Replace(root, "pnpm@9.0.0", "pnpm@https://example.com/x.tgz", 1), "pnpm test", "skipped", "packageManager"},
		{"other package not started", "panel/package.json", `{"scripts":{"test":"calc.exe"}}`, "npm test", "", ""},
		{"other package started", "panel/package.json", `{"scripts":{"test":"calc.exe"}}`, "npm run ci", "skipped", "panel/package.json"},
	} {
		mustApply(t, os.WriteFile(filepath.Join(a.project, filepath.FromSlash(tc.file)), []byte(tc.text), 0600))
		steps, err := explicitTest(tc.command)
		mustApply(t, err)
		cmd := checkCmd{Dir: filepath.Join(a.project, steps[0].Dir), Argv: steps[0].Argv}
		if state, note := c.scriptProblem(cmd); state != tc.state || !strings.Contains(note, tc.note) {
			t.Errorf("%s: %q %q", tc.name, state, note)
		}
		_, err = gitText(a.project, "checkout", "-q", "HEAD", "--", ".")
		mustApply(t, err)
		_ = os.Remove(filepath.Join(a.project, "pnpm-workspace.yaml"))
	}
}

// Vite and others write node_modules/.vite into the copy. The next command
// and the next round still need the packages of the project.
func TestToolCacheDoesNotHidePackages(t *testing.T) {
	needNode(t)
	c, base := edgeCheck(t, map[string]string{"package.json": `{"scripts":{"test":"node t.js"}}`,
		"t.js": "require('dep');const d=['node','modules'].join('_')+'/.vite/deps';require('fs').mkdirSync(d,{recursive:true});require('fs').writeFileSync(d+'/x','x');console.log('# tests 1')\n"},
		map[string]string{"node_modules/dep/index.js": ""}, "npm test && npm test")
	before := treeState(t, filepath.Join(base, "p"))
	if got, err := c.verify(); err != nil || got.state != "passed" || got.count != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if treeState(t, filepath.Join(base, "p")) != before {
		t.Fatal("project changed")
	}
}

// pnpm, yarn and older npm versions look for programs only in the
// node_modules of the package itself. The fake runner does the same.
func TestPackageProgramsReachEveryScriptRunner(t *testing.T) {
	needNode(t)
	c, base := edgeCheck(t, map[string]string{"package.json": `{"scripts":{"test":"five-test"}}`},
		map[string]string{"node_modules/five/cli.js": "console.log('# tests 1')\n", "node_modules/.bin/five-test.cmd": launcher(`five\cli.js`)}, "pnpm test")
	writeTree(t, base, map[string]string{"tool/pnpm.cmd": "@node \"%~dp0pnpm.js\" %*\r\n", "tool/pnpm.js": "const p=require('path'),e={...process.env},k=Object.keys(e).find(x=>x.toLowerCase()==='path');\n" +
		"e[k]=p.join(process.cwd(),'node_modules','.bin')+';'+e[k];\nconst text=JSON.parse(require('fs').readFileSync('package.json','utf8')).scripts[process.argv[2]];\n" +
		"process.exit(require('child_process').spawnSync(text,{shell:true,stdio:'inherit',env:e}).status)\n"})
	if got, err := c.verify(); err != nil || got.state != "passed" || got.count != 1 {
		t.Fatalf("%+v %v", got, err)
	}
}

// Without this a new folder "test" made every old failure of "npm test" new.
func TestAddedInputIgnoresTheWordsOfTheCommand(t *testing.T) {
	base := t.TempDir()
	now, before := filepath.Join(base, "now"), filepath.Join(base, "before")
	writeTree(t, now, map[string]string{"test/new.test.js": "", "a.test.js": "", "pkg/x.go": ""})
	writeTree(t, before, map[string]string{"a.test.js": ""})
	for command, want := range map[string]bool{
		"npm test": false, "go test ./...": false, "go test ./pkg": true, "node --test a.test.js": false, "node --test test/new.test.js": true, "python -m pytest test/new.test.js::x": true,
	} {
		steps, err := explicitTest(command)
		mustApply(t, err)
		if got := addedInput(steps[0].Argv, now, before); got != want {
			t.Error(command, got)
		}
	}
}

func TestJudgeSeparatesMissingPackagesFromTheChange(t *testing.T) {
	fail := errors.New("exit status 1")
	cmd := checkCmd{Dir: t.TempDir(), Argv: []string{"npm", "test"}}
	writeTree(t, cmd.Dir, map[string]string{"pyproject.toml": "[project]\nname = \"shop\"\n", "package.json": `{"name":"kit","dependencies":{"brandnew":"1"}}`})
	for _, tc := range []struct {
		name, now, before string
		baseErr           error
		state             string
		fresh             string
	}{
		{"new package only", "ERROR tests/test_b.py - ModuleNotFoundError: No module named 'brandnew'\n", "1 passed in 1s\n", nil, "env_error", ""},
		{"new package hides nothing", "FAILED tests/test_a.py::sum - wrong\nERROR tests/test_b.py - ModuleNotFoundError: No module named 'brandnew'\n", "1 passed in 1s\n", nil, "failed", "tests/test_a.py::sum"},
		{"own package was lost", "ERROR tests/test_a.py - ModuleNotFoundError: No module named 'shop'\n", "1 passed in 1s\n", nil, "failed", "tests/test_a.py"},
		{"old failure and a harmless message", "Cannot find module 'made-up'\nFAILED a.py::x\n", "FAILED a.py::x\n", fail, "failed_before", ""},
		{"old failure with a new reason", "FAILED a.py - Cannot find module './clac'\n", "FAILED a.py - Cannot find module 'jsdom'\n", fail, "failed", "a.py"},
		{"message of a passing copy excuses nothing", "Cannot find module 'ws'\nFAILED a.py::x - Cannot find module 'ws'\n", "Cannot find module 'ws'\n", nil, "failed", "a.py::x"},
	} {
		c := &checker{app: &App{}, base: "x", dir: cmd.Dir, seen: map[string]*baseRun{".\x00npm\x00test": {log: readLog(tc.before), err: tc.baseErr, root: cmd.Dir}}}
		got := c.judge(cmd, readLog(tc.now), fail)
		if got.state != tc.state || strings.Join(got.fresh, " ") != tc.fresh {
			t.Errorf("%s: %+v", tc.name, got)
		}
	}
}

// The secret filter takes a long path for a key and would drop the name.
func TestRepairTextKeepsTheNameOfALongPath(t *testing.T) {
	log := readLog("FAILED tests/integration/accounting/test_invoice_rounding.py::TestC::test_b - assert 3 == 4\n")
	c := &checker{dir: `C:\t\work`}
	names, details := log.failures(c.dir)
	if got := safeDiagnostic(c.failure(errors.New("exit status 1"), log, names, details, 1).Error()); !strings.Contains(got, "test_invoice_rounding.py::TestC::test_b") {
		t.Fatal(got)
	}
}

func TestTimeoutNoteNamesTheLimitAndEarlyFailures(t *testing.T) {
	log := readLog("not ok 1 - early\n")
	log.limit = 300 * time.Second
	if note := (&checker{dir: t.TempDir()}).timeoutNote(log); !strings.Contains(note, "5m0s") || !strings.Contains(note, "early") {
		t.Fatal(note)
	}
}

// A job of an older version may hold a command that is no longer accepted.
func TestStoredCommandOutsideTheListIsNotRepaired(t *testing.T) {
	got, err := verifyCommands(t.TempDir(), "", "python -m unittest -x")
	if err != nil || got.state != "env_error" || !strings.Contains(got.note, "-x") {
		t.Fatalf("%+v %v", got, err)
	}
}

// Only the link folder was left. It must not stop every later cleanup.
func TestCleanupRemovesALoneLinkFolder(t *testing.T) {
	a := gitFixture(t)
	parent := filepath.Join(a.root, "swarm", "20200101-000000-0123456789")
	writeTree(t, a.project, map[string]string{"node_modules/x/index.js": "x"})
	writeTree(t, parent, map[string]string{"node_modules/" + moduleMark: ""})
	mustApply(t, newJunction(filepath.Join(a.project, moduleDir, "x"), filepath.Join(parent, moduleDir, "x")))
	mustApply(t, a.alter(func(b *board) error {
		b.Tasks = append(b.Tasks, taskItem{ID: "x", Phase: "iptal", Workspace: filepath.Base(parent)})
		return nil
	}))
	if rep, err := a.cleanup(false, true); err != nil || rep.Swarm != 1 {
		t.Fatal(rep, err)
	}
	if _, err := os.Lstat(parent); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(a.project, moduleDir, "x", "index.js")); err != nil {
		t.Fatal("package lost", err)
	}
}

// pnpm installs before a script and Bun while it runs, unless told otherwise.
// The programs are not here, so this checks what they look at.
func TestChecksNeverInstallPackages(t *testing.T) {
	needNode(t)
	look := `const e=process.env,ok=require('fs').existsSync('../node_modules')&&e.pnpm_config_verify_deps_before_run==='false'&&e.npm_config_verify_deps_before_run==='false'&&e.pnpm_config_pm_on_fail==='ignore'&&e.npm_config_manage_package_manager_versions==='false'&&e.npm_config_package_manager_strict==='false'&&e.COREPACK_ENABLE_NETWORK==='0';console.log(ok?'# tests 1':'# tests 0')`
	c, base := edgeCheck(t, map[string]string{"package.json": `{"scripts":{"test":"x"}}`}, nil, "pnpm test")
	writeTree(t, base, map[string]string{"tool/pnpm.cmd": "@node \"%~dp0pnpm.js\"\r\n", "tool/pnpm.js": look})
	if got, err := c.verify(); err != nil || got.state != "passed" || got.deps != "" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := os.Lstat(filepath.Join(base, "run", moduleDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

// A script of a subfolder may name the packages of the root by their path.
func TestScriptMayNameThePackagesOfAParentFolder(t *testing.T) {
	needNode(t)
	c, base := edgeCheck(t, map[string]string{"panel/package.json": `{"scripts":{"test":"node ../node_modules/dep/cli.js"}}`},
		map[string]string{"node_modules/dep/cli.js": "console.log('# tests 1')\n"}, "cd panel && npm test")
	before := treeState(t, base)
	if got, err := c.verify(); err != nil || got.state != "passed" {
		t.Fatalf("%+v %v", got, err)
	}
	if treeState(t, base) != before {
		t.Fatal("links left or project changed")
	}
}

// The packages exist, so "install them" alone would be the wrong advice.
func TestUnusableLinkFolderIsReported(t *testing.T) {
	needNode(t)
	c, base := edgeCheck(t, map[string]string{"a.test.js": "require('dep')\n"}, map[string]string{"node_modules/dep/index.js": ""}, "node --test")
	writeTree(t, base, map[string]string{"run/node_modules/mine/x": "x"})
	before := treeState(t, base)
	if got, err := c.verify(); err != nil || got.state != "env_error" || got.deps != "" || !strings.Contains(got.note, "bağlanamadı") {
		t.Fatalf("%+v %v", got, err)
	}
	if treeState(t, base) != before {
		t.Fatal("foreign folder changed")
	}
}

func TestRevisionKeepsTheTestSettings(t *testing.T) {
	needNode(t)
	a := commitFiles(t, map[string]string{"a.test.js": "require('node:test')('old',()=>{throw 1})\n"})
	want := outcomeWant{state: "failed_before", before: []string{"a.test.js > old"}}
	job, _ := checkOutcome(t, a, toolArgs{TestCommand: "node --test", checkArgs: checkArgs{TestTimeout: 900}}, nil, nil, want)
	next := submitTest(t, a, toolArgs{ID: job["id"].(string), Task: "düzelt", RequestID: "check.0002", MaxCalls: 8})
	var repairs []string
	err := a.runDelegation(next, writer(t, &repairs, map[string]string{"b.js": "exports.b=1\n"}, nil), nil)
	job = jobStatus(t, a, next)
	if err != nil || job["test_timeout_seconds"] != float64(900) || job["test_state"] != "failed_before" || len(repairs) != 0 {
		t.Fatal(err, job, repairs)
	}
}

func finishedRun(t *testing.T, a *App, args toolArgs, change, fix map[string]string) (map[string]any, []string, error) {
	t.Helper()
	var repairs []string
	args.Task, args.RequestID, args.MaxCalls = "yap", "found.0001", 8
	id := submitTest(t, a, args)
	err := a.runDelegation(id, writer(t, &repairs, change, fix), nil)
	return jobStatus(t, a, id), repairs, err
}

// The start has no test script, so its error is no old failure.
func TestFailingTestThatTheChangeAddedIsRepaired(t *testing.T) {
	needNode(t)
	change := map[string]string{"package.json": `{"scripts":{"test":"node test.js"}}`, "calc.js": "exports.add=(a,b)=>a-b\n",
		"test.js": "const a=require('assert');a.strictEqual(require('./calc').add(2,3),5)\n"}
	fix := map[string]string{"calc.js": "exports.add=(a,b)=>a+b\n"}
	for name, files := range map[string]map[string]string{
		"no package.json":  {"readme.txt": "x\n"},
		"npm init default": {"package.json": "{\"scripts\":{\"test\":\"echo \\\"Error: no test specified\\\" && exit 1\"}}"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			job, repairs, err := finishedRun(t, commitFiles(t, files), toolArgs{TestCommand: "npm test"}, change, fix)
			if err != nil || job["test_state"] != "passed" || len(repairs) != 1 {
				t.Fatal(err, job["test_state"], job["test_note"], len(repairs))
			}
		})
	}
}

func TestPackageOfTheProjectIsNotAMissingInstall(t *testing.T) {
	needTool(t, "python")
	a := commitFiles(t, map[string]string{"pyproject.toml": "[project]\nname = \"shop\"\n[project.scripts]\nshop = \"shop.cli:main\"\n", "shop/__init__.py": "def add(a,b): return a+b\n",
		"test_a.py": "import unittest, shop\nclass A(unittest.TestCase):\n    def test_ok(self): self.assertEqual(shop.add(1,2),3)\n"})
	job, repairs, err := finishedRun(t, a, toolArgs{TestCommand: "python -m unittest"},
		map[string]string{"shop/__init__.py": "raise ModuleNotFoundError(\"No module named 'shop'\")\n"}, map[string]string{"shop/__init__.py": "def add(a,b): return a+b\n"})
	if err != nil || job["test_state"] != "passed" || len(repairs) != 1 {
		t.Fatal(err, job["test_state"], job["test_note"], len(repairs))
	}

	w := commitFiles(t, map[string]string{"package.json": `{"name":"root","workspaces":["packages/*"],"dependencies":{"@acme/ui":"workspace:*","left-pad":"1"}}`, "packages/ui/package.json": `{"name":"@acme/ui","main":"index.js"}`})
	c := &checker{app: w, dir: w.cwd, base: "HEAD"}
	got := c.uninstalled(checkCmd{Dir: w.cwd, Argv: []string{"npm", "test"}}, map[string]bool{"@acme/ui": true, "left-pad": true}, nil)
	if fmt.Sprint(got) != "[left-pad]" {
		t.Fatal(got)
	}
}

func TestPackageFileWithAByteOrderMark(t *testing.T) {
	needNode(t)
	const test = "require('node:test')('a',()=>{})\n"
	a := commitFiles(t, map[string]string{"package.json": "\ufeff{\"scripts\":{\"test\":\"node --test\"}}", "a.test.js": test})
	if job, repairs, err := finishedRun(t, a, toolArgs{}, nil, nil); err != nil || job["test_state"] != "passed" || len(repairs) != 0 {
		t.Fatal(err, job["test_state"], job["test_note"], len(repairs))
	}
	a = commitFiles(t, map[string]string{"package.json": "{ broken", "a.test.js": test})
	if job, repairs, err := finishedRun(t, a, toolArgs{}, nil, nil); err != nil || job["test_state"] != "env_error" || len(repairs) != 0 || !strings.Contains(fmt.Sprint(job["test_note"]), "test_command") {
		t.Fatal(err, job["test_state"], job["test_note"], len(repairs))
	}
}

func TestHiddenTestsAreNotCalledClean(t *testing.T) {
	needTool(t, "go")
	a := commitFiles(t, map[string]string{"go.mod": "module ex.com/m\n\ngo 1.24\n", "calc.go": "package m\nfunc Add(a, b int) int { return a + b }\n",
		"m_test.go": "package m\nimport \"testing\"\nfunc TestAdd(t *testing.T) { if Add(1,2) != 3 { t.Fatal(\"wrong\") } }\n", "old_test.go": "package m\nvar _ = missing\n"})
	job, _, err := finishedRun(t, a, toolArgs{TestCommand: "go test ./..."}, map[string]string{"calc.go": "package m\nfunc Add(a, b int) int { return a - b }\n"}, nil)
	if note := fmt.Sprint(job["test_note"]); err != nil || job["test_state"] != "failed_before" || strings.Contains(note, "Yeni bir başarısızlık yok") || !strings.Contains(note, "gizli") {
		t.Fatal(err, job["test_state"], note)
	}
}

func TestEditedDraftHasNoOldTestResult(t *testing.T) {
	needNode(t)
	a := commitFiles(t, map[string]string{"calc.js": "exports.add=(a,b)=>a+b\n", "a.test.js": oldAndNew})
	r := &longRun{replies: []string{planReply(t, "yaz")}}
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "stale.0001", MaxCalls: 8, TestCommand: "node --test"})
	err := a.runDelegation(id, func(w *App, role, prompt string) (string, error) {
		switch role {
		case "review":
			return `{"approved":false,"report":"use another name"}`, nil
		case "repair":
			writeTree(t, w.cwd, map[string]string{"calc.js": "exports.add=(a,b)=>a-b\n"})
			return "", errors.New("model bağlantısı koptu")
		}
		return r.agent(w, role, prompt)
	}, nil)
	if job := jobStatus(t, a, id); err == nil || fmt.Sprint(job["test_state"]) == "failed_before" || strings.Contains(fmt.Sprint(job["test_note"]), "Yeni bir") || job["failed_before"] != nil && fmt.Sprint(job["failed_before"]) != "[]" {
		t.Fatal(err, job["test_state"], job["test_note"], job["failed_before"])
	}
}

func TestCheckStopsBeforeTheJobClock(t *testing.T) {
	defer clockLeft.Store(0)
	c := &checker{limit: 30 * time.Minute}
	for left, want := range map[time.Duration]time.Duration{0: 30 * time.Minute, 44 * time.Minute: 30 * time.Minute, 15 * time.Minute: 10 * time.Minute, time.Minute: 30 * time.Second} {
		clockLeft.Store(int64(left))
		if got := c.timeLeft(); got != want {
			t.Error(left, got)
		}
	}
}

func TestLineCutInsideALetterKeepsItsCodePage(t *testing.T) {
	line := []byte("FAILED tests/test_a.py::test_şehir - şşş")
	if got := consoleText(line[:len(line)-1], ansiPage, true); got != "FAILED tests/test_a.py::test_şehir - şş" {
		t.Fatal(got)
	}
	if got := consoleText([]byte{'a', 0xfe, 'b'}, ansiPage, true); got == "a" || !strings.HasSuffix(got, "b") {
		t.Fatal(got)
	}
	// ç is one byte of page 1254 and also starts a UTF-8 letter.
	if got := consoleText([]byte("test_ara\xe7"), 1254, false); got != "test_araç" {
		t.Fatal(got)
	}
	log := &checkLog{page: ansiPage}
	_, _ = log.Write([]byte("FAILED a.py::x - " + strings.Repeat("ş", maxLogLine) + "\n"))
	if fmt.Sprint(log.order) != "[a.py::x]" || !strings.HasSuffix(strings.TrimSpace(log.detail["a.py::x"]), "ş") {
		t.Fatal(log.order, short(log.detail["a.py::x"], 200))
	}
}

// A note about hidden failures must not appear when every test was counted.
func TestNoteOfOldFailuresFollowsTheCount(t *testing.T) {
	fail := errors.New("exit status 1")
	for _, tc := range []struct {
		argv        []string
		now, before int
		all         bool
	}{
		{[]string{"dotnet", "test"}, 42, 42, true},
		{[]string{"dotnet", "test"}, 40, 42, false},
		{[]string{"dotnet", "test"}, 0, 42, false},
		{[]string{"npx", "tsc", "--noEmit"}, 0, 0, true},
		{[]string{"npm", "run", "ci"}, 1, 2, false}, // for example jest --bail
	} {
		cmd := checkCmd{Dir: t.TempDir(), Argv: tc.argv}
		base, now := readLog("a.ts(1,1): error TS2304: Cannot find name 'q'.\n"), readLog("a.ts(1,1): error TS2304: Cannot find name 'q'.\n")
		base.count, now.count = tc.before, tc.now
		c := &checker{app: &App{}, base: "x", dir: cmd.Dir, seen: map[string]*baseRun{".\x00" + strings.Join(tc.argv, "\x00"): {log: base, err: fail, root: cmd.Dir}}}
		if got := c.judge(cmd, now, fail); got.state != "failed_before" || strings.Contains(got.note, "Yeni bir başarısızlık yok") != tc.all {
			t.Errorf("%+v: %+v", tc, got)
		}
	}
}

// The runner allows an empty project, so the other half of the script is what
// failed before.
func TestFirstTestNextToAnOldProblem(t *testing.T) {
	needNode(t)
	a := commitFiles(t, map[string]string{"package.json": `{"scripts":{"test":"node jest.js && node prettier.js"}}`, "old.js": "x\n",
		"jest.js":     "const y=require('fs').existsSync('a.test.js');console.log(y?'Tests:       1 passed, 1 total':'No tests found, exiting with code 0')\n",
		"prettier.js": "console.error('[warn] old.js');process.exit(1)\n"})
	job, repairs, err := finishedRun(t, a, toolArgs{TestCommand: "npm test"}, map[string]string{"a.test.js": "ok\n"}, nil)
	if err != nil || job["test_state"] != "failed_before" || len(repairs) != 0 {
		t.Fatal(err, job["test_state"], job["test_note"], len(repairs))
	}
}

func TestScopedDotnetCopyBlamesTheCopy(t *testing.T) {
	const head, tail = `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><TargetFramework>net10.0</TargetFramework>`, `</Project>`
	a := dotnetFixture(t, map[string]string{
		"app/App.csproj": head + `<IsTestProject>true</IsTestProject></PropertyGroup><ItemGroup><ProjectReference Include="..\lib\Lib.csproj" /></ItemGroup>` + tail,
		"app/K.cs":       "public class K { Shared.Api a; }\n", "lib/Lib.csproj": head + `</PropertyGroup>` + tail, "lib/Api.cs": "namespace Shared; public class Api {}\n"})
	job, repairs, err := finishedRun(t, a, toolArgs{TestCommand: "cd app && dotnet test", PatchOnly: true, Paths: []string{"app"}}, map[string]string{"app/N.cs": "public class N { }\n"}, nil)
	if err != nil || job["test_state"] != "env_error" || len(repairs) != 0 || !strings.Contains(fmt.Sprint(job["test_note"]), "paths") {
		t.Fatal(err, job["test_state"], job["test_note"], len(repairs))
	}
}
