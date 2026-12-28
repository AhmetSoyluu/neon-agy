package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func mapFixture(t *testing.T, files map[string]string) *App {
	t.Helper()
	a := gitFixture(t)
	for name, source := range files {
		f := filepath.Join(a.project, name)
		mustApply(t, os.MkdirAll(filepath.Dir(f), 0700))
		mustApply(t, os.WriteFile(f, []byte(source), 0600))
	}
	_, err := gitText(a.project, "add", "--force", "--all", ".")
	mustApply(t, err)
	return a
}

func mapNode(t *testing.T, m projectMap, path string) mapEntry {
	t.Helper()
	for _, node := range m.Files {
		if node.Path == path {
			return node
		}
	}
	t.Fatalf("%s missing in %+v", path, m)
	return mapEntry{}
}

func TestProjectMapPutsTaskFirstEvenInLargeIndex(t *testing.T) {
	files := map[string]string{
		"z/kota/pencere.ts":      "export {remaining} from '../quota/period.js'",
		"z/quota/period.ts":      "export const remaining = 'mock-private-data';",
		"z/panel.tsx":            "import {remaining} from './kota/pencere';",
		"z/kota/pencere.test.ts": "import {remaining} from './pencere';",
		"z/index.html":           `<script type="module" src="panel.tsx"></script>`,
	}
	for i := 0; i < 140; i++ {
		files[fmt.Sprintf("a/docs/coverage_results_component_%03d.md", i)] = "n/a"
	}
	a := mapFixture(t, files)
	m, err := mapProject(a.project, `z\kota\pencere.ts için süreyi düzelt`)
	mustApply(t, err)
	if m.Total != len(files)+1 || len(m.Files) == 0 || m.Files[0].Path != "z/kota/pencere.ts" || !m.Limited || len(m.Files) > 60 {
		t.Fatalf("priority/bounds wrong: %+v", m)
	}
	top := m.Files[0]
	if !slices.Equal(top.Uses, []string{"z/quota/period.ts"}) || !slices.Contains(top.UsedBy, "z/panel.tsx") || !slices.Equal(top.Tests, []string{"z/kota/pencere.test.ts"}) {
		t.Fatalf("incomplete links: %+v", top)
	}
	if !slices.Contains(mapNode(t, m, "z/panel.tsx").UsedBy, "z/index.html") {
		t.Fatal("script src missing")
	}
	output := m.plannerInventory()
	if len(output) > 3800 || !json.Valid([]byte(output)) || !strings.Contains(output, "z/kota/pencere.ts") || !strings.Contains(output, "z/quota/period.ts") || !strings.Contains(output, "z/kota/pencere.test.ts") || strings.Contains(output, "mock-private-data") {
		t.Fatalf("poor bounded inventory: %s", output)
	}
	again, err := mapProject(a.project, `z\kota\pencere.ts için süreyi düzelt`)
	mustApply(t, err)
	if output != again.plannerInventory() {
		t.Fatal("unstable order")
	}
}

func TestProjectMapGoAndPythonUseLocalDefinitions(t *testing.T) {
	a := mapFixture(t, map[string]string{
		"go.mod":                     "module example.org/neon\n\ngo 1.26\n",
		"cmd/main.go":                "package main\nimport apply \"example.org/neon/internal/rate\"\nfunc main() { apply.Calculate() }",
		"internal/rate/const.go":     "package rate\nconst interval = 3",
		"internal/rate/calc.go":      "package rate\nfunc Calculate() int { return interval }",
		"internal/rate/calc_test.go": "package rate\nfunc TestCalculate(){ _=Calculate() }",
		"src/worker.py":              "from .core import run\nrun()",
		"src/core.py":                "def run(): pass",
		"tests/test_worker.py":       "import src.worker",
	})
	m, e := mapProject(a.project, "Calculate")
	mustApply(t, e)
	c := mapNode(t, m, "internal/rate/calc.go")
	if m.Files[0].Path != c.Path || !slices.Contains(c.Uses, "internal/rate/const.go") || !slices.Contains(c.UsedBy, "cmd/main.go") || !slices.Contains(c.Tests, "internal/rate/calc_test.go") {
		t.Fatalf("Go links missing: %+v", m)
	}
	w := mapNode(t, m, "src/worker.py")
	if !slices.Contains(w.Uses, "src/core.py") || !slices.Contains(w.Tests, "tests/test_worker.py") {
		t.Fatalf("Python links missing: %+v", m)
	}
}

func TestProjectMapOnlyShowsLocalTrackedMetadata(t *testing.T) {
	a := mapFixture(t, map[string]string{
		".env":                       "fake",
		"client/credentials.json":    "fake",
		"client/secret.ts":           "export const message = 1;",
		"client/key.pem":             "fake",
		"client/.other/hidden.ts":    "hidden",
		"client/id_rsa":              "fake",
		"private/api-key/info.ts":    "nothing",
		"client/huge.js":             strings.Repeat(" ", 300<<10) + "require('./visible')",
		"client/testdata.js":         "\x00require('./visible')",
		"node_modules/demo/index.js": "hello",
		"client/visible.ts":          "import './secret'; require('../../outside'); import './key.pem'; // dummy-source-word",
		"emails/demo@example.com.ts": "fake",
		"client/pkg.ts":              "export {x} from './visible';",
	})
	mustApply(t, os.WriteFile(filepath.Join(a.project, "client", "missing.ts"), []byte("import './visible';"), 0600))
	m, e := mapProject(a.project, "client/visible.ts")
	mustApply(t, e)
	raw, _ := json.Marshal(m)
	for _, value := range []string{"credentials", "secret", ".env", "key.pem", "hidden", "id_rsa", "api-key", "node_modules", "outside", "dummy-source-word", "missing", "example.com", filepath.VolumeName(a.project)} {
		if strings.Contains(string(raw), value) {
			t.Errorf("exposed %q in %s", value, raw)
		}
	}
	if !slices.Equal(mapNode(t, m, "client/visible.ts").UsedBy, []string{"client/pkg.ts"}) || !m.Limited {
		t.Fatal(m)
	}
	if _, e = mapProject(filepath.Join(a.project, "client"), ""); e == nil {
		t.Fatal("non-root accepted")
	}
}

func TestProjectMapFeedsPlannerWithoutLeakingSensitiveNames(t *testing.T) {
	a := mapFixture(t, map[string]string{
		"accounts/credentials-personal.json": "{}",
		"tokens.ts":                          "ignore",
		"ui/form.ts":                         "import '../quota';",
		"quota.ts":                           "export const limit = 'never-read-by-model';",
	})
	_, err := gitText(a.project, "commit", "-qm", "fixture")
	mustApply(t, err)
	var prompt string
	err = a.swarmWithAgents([]string{"ui/form.ts dosyasını düzelt"}, 2, func(w *App, role, task string) (string, error) {
		if role == "plan" {
			prompt = task
		}
		return "", fmt.Errorf("planned only")
	}, verifyCombined)
	if err == nil || prompt == "" {
		t.Fatalf("missing planner call: %v", err)
	}
	if strings.Contains(prompt, "credentials") || strings.Contains(prompt, "tokens.ts") || strings.Contains(prompt, "never-read-by-model") || !strings.Contains(prompt, `"uses":["quota.ts"]`) {
		t.Fatalf("poor planner data: %s", prompt)
	}
}

func TestProjectMapMCPExplicitPermissionAndNoWrites(t *testing.T) {
	a := mapFixture(t, map[string]string{"src/hello.ts": "console.log('never-output-text')"})
	var m rpcMessage
	m.Params.Name = "neon_project_map"
	m.Params.Arguments.Project = a.project
	m.Params.Arguments.Goal = "src/hello.ts"
	if _, err := a.callToolWith(m, nil, nil); err == nil {
		t.Fatal("project had no opt-in")
	}
	mustApply(t, a.projectOptions([]string{"mcp", "ac"}))
	before, err := gitText(a.project, "status", "--porcelain")
	mustApply(t, err)
	data, err := a.callToolWith(m, nil, nil)
	mustApply(t, err)
	var report projectMap
	mustApply(t, json.Unmarshal([]byte(data), &report))
	if report.Files[0].Path != "src/hello.ts" || strings.Contains(data, "never-output-text") {
		t.Fatal(data)
	}
	m.Params.Arguments.Goal = strings.Repeat("a", 1201)
	if _, err := a.callToolWith(m, nil, nil); err == nil {
		t.Fatal("unbounded goal")
	}
	after, err := gitText(a.project, "status", "--porcelain")
	mustApply(t, err)
	if before != after {
		t.Fatal("modified project")
	}
	if err := a.studioCommand("harita", []string{"hello", "--json"}); err != nil {
		t.Fatal(err)
	}
	if err := a.studioCommand("harita", []string{"--bad"}); err == nil {
		t.Fatal("ignored bad argument")
	}
}

func TestProjectMapRejectsRedirectedSourcesAndLimitsGitOutput(t *testing.T) {
	a := mapFixture(t, map[string]string{"dirs/feature.ts": "", "shared.ts": "export const s=1;"})
	if _, err := gitOutput(a.project, "", nil, 1, "ls-files", "-z"); err == nil {
		t.Fatal("ignored size limit")
	}
	outside := t.TempDir()
	mustApply(t, os.WriteFile(filepath.Join(outside, "feature.ts"), []byte("import '../shared';"), 0600))
	contained := filepath.Join(a.project, "dirs")
	mustApply(t, os.Rename(contained, contained+"-original"))
	mustApply(t, ensureJunction(outside, contained))
	t.Cleanup(func() { _ = os.Remove(contained) })
	m, err := mapProject(a.project, "feature")
	mustApply(t, err)
	if m.Links != 0 || !m.Limited || m.Scanned != 1 {
		t.Fatal("followed junction", m)
	}
}

func TestProjectMapHighlightsClosestTestsEmbedsAndMembers(t *testing.T) {
	files := map[string]string{
		"go.mod": "module mod.example\n",
		"screen.go": `package main
import _ "embed"
//go:embed panel/app.js panel/index.html
var page string
`,
		"panel/app.js":       "window.start=()=>{}",
		"panel/index.html":   "<b>hello</b>",
		"panel/app.test.cjs": "test('ui',()=>{});",
		"session.go":         "package main\ntype App struct{}\nfunc (a *App) execute() { }",
		"session_test.go":    "package main\nfunc TestRun(){}",
		"worker.go":          "package main\nfunc work(a *App){a.execute()}",
		"quota.go":           "package main\ntype Quota struct{}\n",
	}
	for i := 0; i < 12; i++ {
		files[fmt.Sprintf("a%02d_test.go", i)] = fmt.Sprintf("package main\nfunc Test%02d(a *App){a.execute()}", i)
	}
	a := mapFixture(t, files)
	m, err := mapProject(a.project, "panel/app.js")
	mustApply(t, err)
	root := m.Files[0]
	if !slices.Contains(root.UsedBy, "screen.go") || !slices.Contains(root.Tests, "panel/app.test.cjs") {
		t.Fatalf("missing embed or test association: %+v", root)
	}
	x := mapNode(t, m, "session.go")
	if len(x.Tests) == 0 || x.Tests[0] != "session_test.go" || !slices.Contains(x.UsedBy, "worker.go") {
		t.Fatal("lost primary test or method", x)
	}
	m, err = mapProject(a.project, "execute")
	mustApply(t, err)
	if !m.Matched || m.Files[0].Path != "session.go" {
		t.Fatal("method query missed", m.Files[0])
	}
	m, err = mapProject(a.project, "kota penceresi")
	mustApply(t, err)
	if !m.Matched || m.Files[0].Path != "quota.go" {
		t.Fatal("Turkish file lookup missed", m.Files[0])
	}
	m, err = mapProject(a.project, "qwertyzzz")
	mustApply(t, err)
	if m.Matched {
		t.Fatal("incorrect match")
	}
}

func TestProjectMapDoesNotMistakeNamesOrCountUsesAsFunctions(t *testing.T) {
	a := mapFixture(t, map[string]string{
		"inbound.go":       "package main\nimport \"time\"\nfunc readDuration() { _=time.Second }",
		"wrong.go":         "package main\nconst Second = 4",
		"unit/api.test.ts": "const test=true",
		"unit/api.ts":      "true", "unit/api.js": "false",
	})
	m, err := mapProject(a.project, "inbound")
	mustApply(t, err)
	if e := mapNode(t, m, "inbound.go"); len(e.Uses) > 0 {
		t.Fatal("linked an unrelated external selector", e)
	}
	if e := mapNode(t, m, "unit/api.test.ts"); len(e.Uses) > 1 {
		t.Fatal("ambiguous test should prefer same extension", e)
	}
}
