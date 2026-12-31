package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestToolFoldersNeedAPersonAndStayNarrow(t *testing.T) {
	a := gitFixture(t)
	dir := filepath.Join(t.TempDir(), "araç", "bin")
	mustApply(t, os.MkdirAll(dir, 0700))
	if e := a.projectOptions([]string{"arac", "ekle", dir}); e == nil {
		t.Fatal("folder added without MCP permission")
	}
	mustApply(t, a.projectOptions([]string{"mcp", "ac"}))
	mustApply(t, a.projectOptions([]string{"arac", "ekle", dir}))
	mustApply(t, a.projectOptions([]string{"araç", "ekle", dir}))
	mustApply(t, a.projectOptions([]string{"arac", "liste"}))
	b, err := a.view()
	mustApply(t, err)
	if len(b.ToolFolders) != 1 || !sameLocalPath(b.ToolFolders[0], dir) || len(b.InputFolders) != 0 {
		t.Fatal(b.ToolFolders, b.InputFolders)
	}
	home, _ := os.UserHomeDir()
	for _, args := range [][]string{{"ekle", home}, {"ekle", filepath.VolumeName(dir) + `\`}, {"ekle", filepath.Join(dir, "yok")}, {"ekle"}, {"ekle", dir, "x"}, {"calistir", dir}, {"sil", home}} {
		if e := a.projectOptions(append([]string{"arac"}, args...)); e == nil {
			t.Error("accepted", args)
		}
	}
	mustApply(t, a.projectOptions([]string{"arac", "sil", dir}))
	if b, err = a.view(); err != nil || len(b.ToolFolders) != 0 {
		t.Fatal(b.ToolFolders, err)
	}
}

func TestToolsAreFoundOutsidePath(t *testing.T) {
	base := t.TempDir()
	mine, path, reg := filepath.Join(base, "mine"), filepath.Join(base, "path"), filepath.Join(base, "reg")
	writeTree(t, base, map[string]string{"mine/go.exe": "x", "path/go.exe": "x", "path/node.exe": "x", "reg/node.exe": "x", "reg/cargo.exe": "x", "WindowsApps/python.exe": "x", "reg/py.exe": "x", "path/pnpm.cmd": "x"})
	old := registryPath
	registryPath = func() []string { return []string{reg, "", "relative"} }
	defer func() { registryPath = old }()
	t.Setenv("PATH", strings.Join([]string{".", path, filepath.Join(base, "WindowsApps"), `"` + path + `"`}, ";"))
	for _, name := range []string{"ProgramFiles", "SystemDrive", "LOCALAPPDATA", "USERPROFILE", "APPDATA"} {
		t.Setenv(name, filepath.Join(base, "none"))
	}
	folders := searchPath([]string{mine})
	if !slices.Equal(folders, []string{mine, path, filepath.Join(base, "WindowsApps"), reg}) {
		t.Fatal(folders)
	}
	for name, want := range map[string]string{"go": mine + `\go.exe`, "node": path + `\node.exe`, "cargo": reg + `\cargo.exe`, "python": reg + `\py.exe`, "pnpm": path + `\pnpm.cmd`} {
		if got, err := findTool(name, folders); err != nil || got != want {
			t.Error(name, got, err)
		}
	}
	if _, err := findTool("flutter", folders); !errors.Is(err, exec.ErrNotFound) {
		t.Fatal(err)
	}
	// The change to PATH stays with the check.
	if strings.Contains(os.Getenv("PATH"), "mine") {
		t.Fatal("own PATH changed")
	}
}

// A tool in an approved folder is used, and the check sees that folder first.
func TestApprovedToolFolderIsUsedForChecks(t *testing.T) {
	needTool(t, "go")
	a := commitFiles(t, map[string]string{"go.mod": "module ex.com/m\n\ngo 1.24\n", "m_test.go": "package m\nimport (\n\"os\"\n\"strings\"\n\"testing\"\n)\nfunc TestPath(t *testing.T) { if !strings.Contains(strings.ToLower(os.Getenv(\"PATH\")), \"onayli\") { t.Fatal(os.Getenv(\"PATH\")) } }\n"})
	dir := filepath.Join(t.TempDir(), "onayli")
	mustApply(t, os.MkdirAll(dir, 0700))
	mustApply(t, a.projectOptions([]string{"arac", "ekle", dir}))
	job, _ := checkOutcome(t, a, toolArgs{TestCommand: "go test ./..."}, nil, nil, outcomeWant{state: "passed", passed: true})
	if job["test_count"] != float64(1) {
		t.Fatal(job)
	}
}

func TestCleanupClearsLinksOfAKilledCheck(t *testing.T) {
	a := gitFixture(t)
	writeTree(t, a.project, map[string]string{".gitignore": "node_modules/\n", "node_modules/a/index.js": "a", "package.json": `{"scripts":{"test":"node node_modules/a/index.js"}}`})
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", "x"}} {
		_, err := gitText(a.project, args...)
		mustApply(t, err)
	}
	before := treeState(t, a.project)
	head, err := gitText(a.project, "rev-parse", "HEAD")
	mustApply(t, err)
	parent := filepath.Join(a.root, "swarm", "20200101-000000-0123456789")
	mustApply(t, os.MkdirAll(parent, 0700))
	work, err := a.worktree(parent, "combined", head)
	mustApply(t, err)
	_, err = linkModules(a.project, work, work)
	mustApply(t, err)
	mustApply(t, a.alter(func(b *board) error {
		b.Tasks = append(b.Tasks, taskItem{ID: "x", Phase: "iptal", Workspace: filepath.Base(parent)})
		return nil
	}))
	rep, err := a.cleanup(true, true)
	if err != nil || rep.Swarm != 1 || !isLink(filepath.Join(work, moduleDir)) {
		t.Fatal("dry run", rep, err)
	}
	rep, err = a.cleanup(false, true)
	if err != nil || rep.Swarm != 1 {
		t.Fatal(rep, err)
	}
	if _, err = os.Lstat(parent); !errors.Is(err, os.ErrNotExist) || treeState(t, a.project) != before {
		t.Fatal("left behind or project changed", err)
	}
}

func TestPythonTestsPickTheirRunner(t *testing.T) {
	const plain, class = "from x import f\n\n\ndef test_f():\n    assert f()\n", "import unittest\n\n\nclass TestF(unittest.TestCase):\n    def test_f(self): pass\n\n\ndef test_suite():\n    return None\n"
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{"functions", map[string]string{"test_a.py": plain}, []string{"python -m pytest -q test_a.py"}},
		{"Turkish names", map[string]string{"test_a.py": "def test_çarpma():\n    assert 1\n", "test_b.py": "class TestÖlçü(object):\n    def test_x(self): pass\n"}, []string{"python -m pytest -q test_a.py test_b.py"}},
		{"classes of unittest", map[string]string{"test_a.py": class}, []string{"python -m unittest test_a.py"}},
		{"both kinds", map[string]string{"test_a.py": class, "tests/test_b.py": "from unittest.mock import patch\n\nclass TestB:\n    def test_b(self): pass\n"}, []string{"python -m unittest test_a.py", "python -m pytest -q tests/test_b.py"}},
		{"unittest with a helper of pytest", map[string]string{"test_a.py": "import pytest\nfrom unittest import TestCase\n\nclass TestF(TestCase):\n    def test_f(self): pass\n"}, []string{"python -m unittest test_a.py"}},
		{"a fixture in a class", map[string]string{"test_a.py": class + "import pytest\n@pytest.fixture\ndef x(): pass\n"}, []string{"python -m pytest -q test_a.py"}},
		{"a script", map[string]string{"test_a.py": class, "test_speed.py": "def test_speed(url, count):\n    pass\n\nif __name__ == '__main__':\n    test_speed('x', 1)\n"}, []string{"python -m unittest test_a.py test_speed.py"}},
		{"equal names", map[string]string{"a/tests/test_main.py": plain, "b/tests/test_main.py": plain}, []string{"python -m pytest -q a/tests/test_main.py", "python -m pytest -q b/tests/test_main.py"}},
		{"own environment", map[string]string{"test_a.py": plain, "py/tests/test_b.py": plain, "py/.venv/Scripts/python.exe": "x"}, []string{"python -m pytest -q test_a.py", "cd py && python -m pytest -q tests/test_b.py"}},
		{"configured folder", map[string]string{"backend/pytest.ini": "[pytest]\n", "backend/tests/test_b.py": plain, "test_a.py": class}, []string{"cd backend && python -m pytest -q", "python -m unittest test_a.py"}},
		{"a name that pytest skips", map[string]string{"backend/pytest.ini": "[pytest]\n", "backend/tests/test_b.py": plain, "backend/tests/testCalc.py": class, "backend/tests/testutil.py": "def helper(): pass\n"}, []string{"cd backend && python -m pytest -q", `python -m unittest discover -s backend\tests -p testCalc.py`}},
		{"settings elsewhere", map[string]string{"services/a/pytest.ini": "[pytest]\npythonpath = src\n", "services/a/tests/test_b.py": plain, "lib/tests/pytest.ini": "[pytest]\n", "lib/tests/test_c.py": plain}, []string{"python -m pytest -q lib/tests/test_c.py", "cd services/a && python -m pytest -q tests/test_b.py"}},
		{"limited settings", map[string]string{"backend/pyproject.toml": "[tool.pytest.ini_options]\ntestpaths = ['tests']\n", "backend/tests/test_b.py": plain, "backend/app/test_calc.py": class}, []string{"cd backend && python -m pytest -q", `python -m unittest discover -s backend\app -p test_calc.py`}},
		{"own base class", map[string]string{"backend/pytest.ini": "[pytest]\n", "backend/tests/test_b.py": plain, "backend/tests/testCalc.py": "from base import Base\n\nclass TestCalc(Base):\n    def test_f(self): pass\n"}, []string{"cd backend && python -m pytest -q", `python -m unittest discover -s backend\tests -p testCalc.py`}},
		{"a name like an option", map[string]string{"test_a.py": plain, "a/-pevil/test_b.py": plain, "-c/test_c.py": plain}, []string{"python -m pytest -q test_a.py"}},
		{"the word alone", map[string]string{"test_a.py": "# TestCase: positive numbers\ndef test_add():\n    assert 1\n"}, []string{"python -m pytest -q test_a.py"}},
		{"class and function", map[string]string{"test_a.py": class + "\ndef test_g():\n    assert 1\n", "test_b.py": class + "\ndef test_helper(x):\n    return x\n"}, []string{"python -m unittest test_b.py", "python -m pytest -q test_a.py"}},
		{"unittest beside an environment", map[string]string{"backend/tests/test_b.py": class, "backend/.venv/Scripts/python.exe": "x"}, []string{`python -m unittest discover -s backend\tests -p test_b.py`}},
		{"setup.py with functions", map[string]string{"backend/setup.py": "", "backend/tests/test_b.py": plain}, []string{"cd backend && python -m pytest -q tests/test_b.py"}},
		{"setup.py with classes", map[string]string{"backend/setup.py": "", "backend/tests/test_b.py": class}, []string{"cd backend && python -m unittest discover -s tests -p test_b.py"}},
	} {
		a := commitFiles(t, tc.files)
		c := &checker{app: a, dir: a.project, project: a.project, profile: "test"}
		cmds, err := c.commands()
		mustApply(t, err)
		var got []string
		for _, cmd := range cmds {
			got = append(got, c.title(cmd))
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q", tc.name, got)
		}
	}
}

func TestSinglePnpmProgramIsFound(t *testing.T) {
	look := func(name string) (string, error) {
		if name == "pnpm.exe" {
			return `C:\tools\pnpm.exe`, nil
		}
		return "", exec.ErrNotFound
	}
	argv, err := nodeScriptArgv(".", func(name string) bool { return name == "pnpm-lock.yaml" }, look, "test")
	if err != nil || !slices.Equal(plainScript(argv), []string{"pnpm", "test"}) {
		t.Fatal(argv, err)
	}
}

func TestPytestOutputStaysReadable(t *testing.T) {
	venv := filepath.Join(t.TempDir(), "python.exe")
	mustApply(t, os.WriteFile(venv, nil, 0600))
	if got, err := resolveCommand([]string{venv, "-m", "pytest"}, "", "", nil); err != nil || len(got) != 6 {
		t.Fatal(got, err)
	}
	for in, want := range map[string]string{
		"-m pytest":                    "-m pytest --verbosity=0 -rfE --continue-on-collection-errors",
		"-m pytest -q tests/a_test.py": "-m pytest -q tests/a_test.py --verbosity=0 -rfE --continue-on-collection-errors",
		"-m pytest -xvs --tb short":    "-m pytest -xvs --tb short -rfE --continue-on-collection-errors",
		"-m pytest -rA":                "-m pytest -rA --verbosity=0 --continue-on-collection-errors",
	} {
		if got := strings.Join(readablePytest(strings.Fields(in)), " "); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}

func TestManyTestFilesAreSplit(t *testing.T) {
	files := map[string]string{}
	for i := range 230 {
		files[fmt.Sprintf("tests/test_%03d.py", i)] = "def test_x(): pass\n"
	}
	a := commitFiles(t, files)
	cmds, err := (&checker{app: a, dir: a.project, project: a.project, profile: "test"}).commands()
	if err != nil || len(cmds) != 3 || cmds[2].Files != 30 || cmds[2].Argv[len(cmds[2].Argv)-1] != "tests/test_229.py" {
		t.Fatal(len(cmds), err)
	}
}

func TestPytestUsageErrorIsNoTest(t *testing.T) {
	for _, name := range []string{"python.exe -m pytest", "__main__.py"} {
		own := name + ": error: unrecognized arguments: --cov=calc --cov-report=xml\n"
		l := readLog("ERROR: usage: " + name + " [options] [file_or_dir] [...]\n" + own + "  inifile: setup.cfg\n")
		if names, _ := l.failures(""); len(names) != 0 || !l.missing["--cov"] {
			t.Error(names, l.missing)
		}
		// The program under test may print the same line.
		if l = readLog("usage: " + name + " [-h]\n" + own); len(l.missing) != 0 {
			t.Error(l.missing)
		}
	}
	if l := readLog("Usage Error: Network access disabled by the environment; can't reach https://registry.npmjs.org/pnpm/-/pnpm-9.0.0.tgz\n"); len(l.missing) != 1 {
		t.Error(l.missing)
	}
}

func TestMissingPytestLeavesNoFileOut(t *testing.T) {
	const class, plain = "import unittest\nclass T(unittest.TestCase):\n    def test_f(self): pass\n", "def test_f():\n    assert 1\n"
	a := commitFiles(t, map[string]string{"test_a.py": class, "tests/testCalc.py": class, "tests/test_b.py": plain})
	c := &checker{app: a, dir: a.project, project: a.project, profile: "test"}
	names := func(cmds []checkCmd) (out []string) {
		for _, cmd := range cmds {
			out = append(out, c.title(cmd))
		}
		return out
	}
	more, lost, err := c.withoutPytest(checkCmd{Dir: c.dir, Argv: []string{"python", "-m", "pytest", "-q"}})
	if err != nil || !lost || !slices.Equal(names(more), []string{"python -m unittest discover -s . -p test_a.py", "python -m unittest discover -s tests -p testCalc.py"}) {
		t.Error(names(more), lost, err)
	}
	more, lost, err = c.withoutPytest(checkCmd{Dir: c.dir, Argv: []string{"python", "-m", "pytest", "-q", "test_a.py"}, Files: 1})
	if err != nil || lost || !slices.Equal(names(more), []string{"python -m unittest test_a.py"}) {
		t.Error(names(more), lost, err)
	}
}

// The older check path starts the same programs.
func TestNoCheckPathDownloadsPnpm(t *testing.T) {
	needNode(t)
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"package.json": `{"packageManager":"pnpm@9.0.0"}`, "look.js": "const e=process.env;process.exit(e.pnpm_config_pm_on_fail==='ignore'&&e.npm_config_manage_package_manager_versions==='false'&&e.COREPACK_ENABLE_NETWORK==='0'?0:1)\n"})
	mustApply(t, runCheckList([]checkCmd{{Dir: dir, Argv: []string{"node", "look.js"}}}, io.Discard))
}
