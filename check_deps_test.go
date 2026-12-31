package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		file := filepath.Join(root, filepath.FromSlash(name))
		mustApply(t, os.MkdirAll(filepath.Dir(file), 0700))
		mustApply(t, os.WriteFile(file, []byte(body), 0600))
	}
}

// treeState lists every entry with its content, and a link with its target.
func treeState(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	mustApply(t, filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		switch {
		case isLink(path):
			target, _ := os.Readlink(path)
			fmt.Fprintln(&b, "link", rel, target)
		case d.IsDir():
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			fmt.Fprintln(&b, "dir", rel)
		default:
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			fmt.Fprintf(&b, "file %s %x\n", rel, sha256.Sum256(raw))
		}
		return nil
	}))
	return b.String()
}

func needNode(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node yok")
	}
}

// The launcher that npm writes for a package program.
func launcher(target string) string {
	return "@ECHO off\r\nGOTO start\r\n:find_dp0\r\nSET dp0=%~dp0\r\nEXIT /b\r\n:start\r\nSETLOCAL\r\nCALL :find_dp0\r\nendLocal & goto #_undefined_# 2>NUL || title %COMSPEC% & node \"%dp0%\\..\\" + target + "\" %*\r\n"
}

func TestModuleLinksLeaveTheProjectIntact(t *testing.T) {
	base := t.TempDir()
	project, run := filepath.Join(base, "proje klasörü"), filepath.Join(base, "run")
	work := filepath.Join(run, "combined")
	writeTree(t, project, map[string]string{
		"node_modules/left/index.js": "left", "node_modules/@s/one/index.js": "one", "node_modules/.bin/left.cmd": "x", "node_modules/.cache/old": "x",
		"web/node_modules/left/index.js": "web left", "web/node_modules/deep/index.js": "deep", "web/node_modules/.bin/deep.cmd": "y",
		"packages/shared/index.js": "old source", "packages/shared/node_modules/inner/index.js": "inner",
	})
	mustApply(t, newJunction(filepath.Join(project, "packages", "shared"), filepath.Join(project, "node_modules", "@s", "shared")))
	mustApply(t, newJunction(filepath.Join(project, "node_modules", "left"), filepath.Join(project, "node_modules", "alias")))
	writeTree(t, work, map[string]string{"web/package.json": `{"scripts":{"test":"node node_modules/deep/index.js"}}`, "packages/shared/index.js": "new source"})
	before := treeState(t, project)

	m, err := linkModules(project, work, filepath.Join(work, "web"))
	mustApply(t, err)
	for name, want := range map[string]string{"left": "web left", "deep": "deep", "@s/one": "one", "@s/shared": "new source", "inner": "inner", "alias": "left"} {
		raw, err := os.ReadFile(filepath.Join(run, moduleDir, filepath.FromSlash(name), "index.js"))
		if err != nil || string(raw) != want {
			t.Errorf("%s: %q %v", name, raw, err)
		}
	}
	for _, name := range []string{"left.cmd", "deep.cmd"} {
		if _, err := os.Stat(filepath.Join(run, moduleDir, ".bin", name)); err != nil {
			t.Error(err)
		}
	}
	// A config names the folder by its path, so the worktree has links too.
	if !isLink(filepath.Join(work, "web", moduleDir)) || !isLink(filepath.Join(work, moduleDir)) || len(m.inside) != 2 {
		t.Fatal(m.inside)
	}
	// A tool writes its cache. It must not reach the project.
	mustApply(t, os.MkdirAll(filepath.Join(work, "web", moduleDir, ".cache", "tool"), 0700))
	mustApply(t, os.WriteFile(filepath.Join(work, "web", moduleDir, ".cache", "tool", "x"), []byte("x"), 0600))
	mustApply(t, m.remove())
	if after := treeState(t, project); after != before {
		t.Fatalf("project changed\n%s\n---\n%s", before, after)
	}
	for _, path := range []string{filepath.Join(run, moduleDir), filepath.Join(work, moduleDir), filepath.Join(work, "web", moduleDir)} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Error("left behind", path, err)
		}
	}
	// Without a config that names it, nothing is placed in the worktree.
	mustApply(t, os.WriteFile(filepath.Join(work, "web", "package.json"), []byte(`{"scripts":{"test":"node --test"}}`), 0600))
	m, err = linkModules(project, work, filepath.Join(work, "web"))
	mustApply(t, err)
	if len(m.inside) != 0 || strings.Contains(treeState(t, work), moduleDir) {
		t.Fatal("link inside the worktree")
	}
	mustApply(t, m.remove())
}

// A folder that Neon did not make is never used or deleted.
func TestModuleLinksRefuseForeignFolders(t *testing.T) {
	base := t.TempDir()
	project, run := filepath.Join(base, "p"), filepath.Join(base, "run")
	writeTree(t, project, map[string]string{"node_modules/a/index.js": "a"})
	writeTree(t, run, map[string]string{"combined/x.js": "x", "node_modules/mine/index.js": "mine"})
	before := treeState(t, base)
	m, err := linkModules(project, filepath.Join(run, "combined"), filepath.Join(run, "combined"))
	if err == nil {
		t.Fatal("foreign folder accepted")
	}
	mustApply(t, m.remove())
	mustApply(t, dropModuleLinks(filepath.Join(run, "combined")))
	// The copy lies directly in the project or next to it.
	writeTree(t, project, map[string]string{"copy/x.js": "x"})
	if m, err = linkModules(project, filepath.Join(project, "copy"), filepath.Join(project, "copy")); err == nil || m != nil {
		t.Fatal("copy inside the project accepted")
	}
	if m, err = linkModules(project, project, project); err == nil || m != nil {
		t.Fatal("project itself accepted")
	}
	mustApply(t, os.RemoveAll(filepath.Join(project, "copy")))
	if after := treeState(t, base); after != before {
		t.Fatalf("%s\n---\n%s", before, after)
	}
}

func TestLinksOfAKilledRunAreCleared(t *testing.T) {
	base := t.TempDir()
	project, work := filepath.Join(base, "p"), filepath.Join(base, "run", "combined")
	writeTree(t, project, map[string]string{"node_modules/a/index.js": "a"})
	writeTree(t, work, map[string]string{"tsconfig.json": `{"compilerOptions":{"typeRoots":["./node_modules/@types"]}}`, "x.js": "x"})
	before, clean := treeState(t, project), treeState(t, work)
	_, err := linkModules(project, work, work)
	mustApply(t, err)
	if !isLink(filepath.Join(work, moduleDir)) {
		t.Fatal("no link to test with")
	}
	mustApply(t, dropModuleLinks(work))
	if treeState(t, project) != before || treeState(t, work) != clean {
		t.Fatal("links left or project changed")
	}
	if _, err := os.Lstat(filepath.Join(base, "run", moduleDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	// Even a plain recursive deletion of the run folder stops at the links.
	_, err = linkModules(project, work, work)
	mustApply(t, err)
	mustApply(t, os.RemoveAll(filepath.Join(base, "run")))
	if treeState(t, project) != before {
		t.Fatal("project lost files")
	}
}

func BenchmarkModuleLinks(b *testing.B) {
	base := b.TempDir()
	project, work := filepath.Join(base, "p"), filepath.Join(base, "run", "combined")
	for i := range 1000 {
		_ = os.MkdirAll(filepath.Join(project, moduleDir, fmt.Sprintf("pkg-%d", i)), 0700)
	}
	_ = os.MkdirAll(work, 0700)
	for b.Loop() {
		m, err := linkModules(project, work, work)
		if err = errors.Join(err, m.remove()); err != nil {
			b.Fatal(err)
		}
	}
}

// nodeProject is a Git project whose test needs an installed package.
func nodeProject(t *testing.T, script string) *App {
	t.Helper()
	needNode(t)
	a := gitFixture(t)
	allowDelegate(t, a)
	writeTree(t, a.project, map[string]string{
		".gitignore": "node_modules/\n", "package.json": `{"name":"x","scripts":{"test":"` + script + `"}}`,
		"calc.js": "exports.add=(a,b)=>a+b\n", "calc.test.js": "const {test}=require('node:test');const five=require('five');\ntest('adds',()=>{if(require('./calc').add(2,3)!==five)throw new Error('sum is wrong')})\n",
		"node_modules/five/package.json": `{"name":"five","version":"1.0.0","bin":{"five-test":"cli.js"}}`, "node_modules/five/index.js": "module.exports=5\n",
		"node_modules/five/cli.js": "require('child_process').execFileSync(process.execPath,['--test'],{stdio:'inherit'})\n", "node_modules/.bin/five-test.cmd": launcher(`five\cli.js`),
	})
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", "node"}} {
		_, err := gitText(a.project, args...)
		mustApply(t, err)
	}
	return a
}

// writer is a fake model. Every role except repair answers as usual.
func writer(t *testing.T, repairs *[]string, files map[string]string, fix map[string]string) swarmAgent {
	r := &longRun{replies: []string{planReply(t, "yaz")}}
	put := func(dir string, files map[string]string) error {
		for name, body := range files {
			file := filepath.Join(dir, filepath.FromSlash(name))
			if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0700), os.WriteFile(file, []byte(body), 0600)); err != nil {
				return err
			}
		}
		return nil
	}
	return func(w *App, role, prompt string) (string, error) {
		if role == "repair" {
			*repairs = append(*repairs, prompt)
			if fix == nil {
				return "", errors.New("repair asked")
			}
			return "ok", put(w.cwd, fix)
		}
		out, err := r.agent(w, role, prompt)
		if role == "swarm" {
			err = errors.Join(err, put(w.cwd, files))
		}
		return out, err
	}
}

func TestDelegatedNodeTestsUseProjectPackages(t *testing.T) {
	for _, tc := range []struct{ name, script, command string }{
		{"npm", "node --test", "npm test"},
		{"npm finds a package program", "five-test", "npm test"},
		{"script names the folder", "node node_modules/five/cli.js", "npm test"},
		{"node", "x", "node --test calc.test.js"},
		{"discovered", "node --test", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			a := nodeProject(t, tc.script)
			before := treeState(t, a.project)
			var repairs []string
			id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "deps.0001", MaxCalls: 6, TestCommand: tc.command})
			err := a.runDelegation(id, writer(t, &repairs, nil, nil), nil)
			job := jobStatus(t, a, id)
			if err != nil || job["test_state"] != "passed" || job["tests_passed"] != true || job["test_count"] != float64(1) || job["deps"] != "project" || len(repairs) != 0 {
				t.Fatal(err, job, repairs)
			}
			if after := treeState(t, a.project); after != before {
				t.Fatalf("project changed\n%s\n---\n%s", before, after)
			}
			patch, err := a.taskDiff(id)
			mustApply(t, err)
			if !slices.Equal(patch.Files, []string{"part-1.txt"}) {
				t.Fatal(patch.Files)
			}
			if left, _ := os.ReadDir(filepath.Join(a.root, "swarm")); len(left) != 0 {
				t.Fatal("run folder left behind", left)
			}
		})
	}
}

// A real failure still reaches repair, and the packages are gone while the
// repair model works.
func TestRepairRunsWithoutPackageLinks(t *testing.T) {
	a := nodeProject(t, "node node_modules/five/cli.js")
	before := treeState(t, a.project)
	var repairs []string
	linked := false
	inner := writer(t, &repairs, map[string]string{"calc.js": "exports.add=(a,b)=>a-b\n"}, map[string]string{"calc.js": "exports.add=(a,b)=>b+a\n"})
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "deps.0002", MaxCalls: 8, TestCommand: "npm test"})
	err := a.runDelegation(id, func(w *App, role, prompt string) (string, error) {
		if role == "repair" {
			_, e1 := os.Lstat(filepath.Join(w.cwd, moduleDir))
			_, e2 := os.Lstat(filepath.Join(filepath.Dir(w.cwd), moduleDir))
			linked = e1 == nil || e2 == nil
		}
		return inner(w, role, prompt)
	}, nil)
	job := jobStatus(t, a, id)
	if err != nil || job["test_state"] != "passed" || len(repairs) != 1 || !strings.Contains(repairs[0], "sum is wrong") || linked {
		t.Fatal(err, job, repairs, linked)
	}
	if treeState(t, a.project) != before {
		t.Fatal("project changed")
	}
}

func TestPatchOnlyCopyUsesProjectPackages(t *testing.T) {
	needNode(t)
	a := folderFixture(t)
	writeTree(t, a.cwd, map[string]string{
		"package.json": `{"name":"x","scripts":{"test":"node --test"}}`, "a.test.js": "const five=require('five');require('node:test')('five',()=>{if(five!==5)throw 1;require('fs').writeFileSync('report.txt','x')})\n",
		"node_modules/five/index.js": "module.exports=5\n",
	})
	before := treeState(t, a.cwd)
	var repairs []string
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "deps.0003", PatchOnly: true, MaxCalls: 6, TestCommand: "npm test"})
	mustApply(t, a.runDelegation(id, writer(t, &repairs, nil, nil), nil))
	job := jobStatus(t, a, id)
	if job["test_state"] != "passed" || job["deps"] != "project" {
		t.Fatal(job)
	}
	patch, err := a.taskDiff(id)
	mustApply(t, err)
	if !slices.Equal(patch.Files, []string{"part-1.txt"}) || treeState(t, a.cwd) != before {
		t.Fatal(patch.Files)
	}
}

// Cancellation kills the test in the middle. The links must be gone and the
// project must be whole.
func TestCancelledCheckRemovesLinks(t *testing.T) {
	a := nodeProject(t, "node node_modules/five/cli.js")
	ready := filepath.Join(t.TempDir(), "ready")
	t.Setenv("NEON_READY", ready)
	writeTree(t, a.project, map[string]string{"node_modules/five/cli.js": "require('fs').writeFileSync(process.env.NEON_READY,'x');setInterval(()=>{},1000)\n"})
	before := treeState(t, a.project)
	old := lifetime
	ctx, cancel := context.WithCancel(old)
	lifetime = ctx
	defer func() { lifetime = old }()
	defer cancel()
	go func() {
		for range 600 {
			if _, err := os.Stat(ready); err == nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		cancel()
	}()
	work := filepath.Join(t.TempDir(), "run", "combined")
	writeTree(t, work, map[string]string{"package.json": `{"scripts":{"test":"node node_modules/five/cli.js"}}`})
	c := &checker{dir: work, project: a.project, explicit: "npm test", folders: searchPath(nil)}
	got, err := c.verify()
	if err == nil || got.state != "failed" {
		t.Fatal(got, err)
	}
	if _, e := os.Stat(ready); e != nil {
		t.Fatal("the test never started")
	}
	for _, path := range []string{filepath.Join(work, moduleDir), filepath.Join(filepath.Dir(work), moduleDir)} {
		if _, e := os.Lstat(path); !errors.Is(e, os.ErrNotExist) {
			t.Error("left behind", path)
		}
	}
	if treeState(t, a.project) != before {
		t.Fatal("project changed")
	}
}

func TestEditableInstallTestsTheCopy(t *testing.T) {
	base := t.TempDir()
	project, work := filepath.Join(base, "p"), filepath.Join(base, "run", "combined")
	python := filepath.Join(project, ".venv", "Scripts", "python.exe")
	writeTree(t, project, map[string]string{
		".venv/Scripts/python.exe": "x", "src/shop/__init__.py": "", "lib/tool/__init__.py": "",
		".venv/Lib/site-packages/__editable__.shop-1.pth":       filepath.Join(project, "src") + "\r\n",
		".venv/Lib/site-packages/__editable___tool_1_finder.py": "MAPPING = {'tool': '" + strings.ReplaceAll(filepath.Join(project, "lib", "tool"), `\`, `\\`) + "'}",
		".venv/Lib/site-packages/other.pth":                     base + "\nimport os\n",
	})
	writeTree(t, work, map[string]string{"src/shop/__init__.py": "", "lib/tool/__init__.py": "", "backend/x.py": ""})
	if got := projectPython(project, "backend"); got != python {
		t.Fatal(got)
	}
	got := editablePaths(project, python, work)
	slices.Sort(got)
	if !slices.Equal(got, []string{filepath.Join(work, "lib"), filepath.Join(work, "src")}) {
		t.Fatal(got)
	}
	if got := projectPython(filepath.Join(base, "run"), "."); got != "" {
		t.Fatal(got)
	}
}

func TestChecksUseTheProjectVenv(t *testing.T) {
	needTool(t, "python")
	a := commitFiles(t, map[string]string{".gitignore": ".venv/\n", "src/shop/__init__.py": "VALUE = 1\n", "test_a.py": "import unittest, five, shop\nclass A(unittest.TestCase):\n    def test_a(self): self.assertEqual((five.FIVE, shop.VALUE), (5, 2))\n"})
	if out, err := exec.Command("python", "-m", "venv", "--without-pip", filepath.Join(a.project, ".venv")).CombinedOutput(); err != nil {
		t.Skip("venv kurulamadı", string(out))
	}
	site := ".venv/Lib/site-packages/"
	writeTree(t, a.project, map[string]string{site + "five.py": "FIVE = 5\n", site + "__editable__.shop-1.pth": filepath.Join(a.project, "src") + "\n"})
	before := treeState(t, filepath.Join(a.project, "src"))
	// The project is installed in editable mode. The changed copy must be tested.
	job, _ := checkOutcome(t, a, toolArgs{TestCommand: "python -m unittest"}, map[string]string{"src/shop/__init__.py": "VALUE = 2\n"}, nil, outcomeWant{state: "passed", passed: true})
	if job["deps"] != "project" || treeState(t, filepath.Join(a.project, "src")) != before {
		t.Fatal(job)
	}
}
