package main

import (
	"errors"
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
