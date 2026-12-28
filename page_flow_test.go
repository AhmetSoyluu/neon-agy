package main

import (
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const demoFlow = `{"steps":[
  {"action":"visible","selector":"#q"},
  {"action":"hidden","selector":"#later"},
  {"action":"fill","selector":"#q","value":"defter <kalem>"},
  {"action":"select","selector":"select","value":"a"},
  {"action":"click","selector":"button"},
  {"action":"text","selector":"output","value":"defter <kalem> • a"},
  {"action":"value","selector":"#q","value":"defter <kalem>"},
  {"action":"visible","selector":"#later"}
]}`

const demoPage = `<!doctype html><meta charset="utf-8">
<style>body {margin: 0} @media(max-width:500px){input{width:80px}}</style>
<input id="q"><select><option value="x">-</option><option value="a">A</option></select>
<button>Bul</button><output></output><div hidden id="later">Tamam</div>
<script>
let typed='',chosen='';
document.querySelector('input').addEventListener('input',e=>typed=e.target.value);
document.querySelector('select').addEventListener('change',e=>chosen=e.target.value);
document.querySelector('button').addEventListener('click',()=>{
  setTimeout(()=>{
    document.querySelector('output').textContent=typed+' • '+chosen;
    document.querySelector('#later').hidden=false;
    document.body.style.background='rgb(80,220,175)';
  },110);
});
</script>`

func flowExample(t *testing.T, html, cfg string) *App {
	t.Helper()
	a := testApp(t)
	a.cwd = t.TempDir()
	a.project = a.cwd
	mustApply(t, os.WriteFile(filepath.Join(a.cwd, "index.html"), []byte(html), 0600))
	if cfg != "" {
		mustApply(t, os.WriteFile(filepath.Join(a.cwd, "neon.akis.json"), []byte(cfg), 0600))
	}
	return a
}

type flowResultTest struct {
	OK      bool
	Output  string
	Steps   int
	Screens []struct {
		Name, Reason                         string
		Width, Height, Completed, FailedStep int
		OK                                   bool
	}
}

func runFlowCommand(t *testing.T, a *App, args ...string) (flowResultTest, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stdout.txt")
	out, e := os.Create(path)
	mustApply(t, e)
	saved := os.Stdout
	defer func() { os.Stdout = saved }()
	os.Stdout = out
	err := a.studioCommand("akis", args)
	os.Stdout = saved
	mustApply(t, out.Close())
	b, e := os.ReadFile(path)
	mustApply(t, e)
	var r flowResultTest
	if len(b) > 0 {
		if strings.Contains(string(b), "defter") || strings.Contains(string(b), "#q") {
			t.Fatalf("reported test data: %s", b)
		}
		mustApply(t, json.Unmarshal(b, &r))
	}
	return r, err
}

func TestLocalPageFlowExercisesThreeRealViewports(t *testing.T) {
	if browser() == "" {
		t.Skip("Windows browser missing")
	}
	a := flowExample(t, demoPage, demoFlow)
	result, err := runFlowCommand(t, a, "--json")
	mustApply(t, err)
	if !result.OK || result.Steps != 8 || len(result.Screens) != 3 || !strings.HasPrefix(result.Output, filepath.Join(a.root, "previews")+string(os.PathSeparator)) {
		t.Fatalf("expected a successful interactive report: %+v", result)
	}
	sizes := map[string][2]int{"masaustu": {1440, 960}, "tablet": {768, 1024}, "mobil": {390, 844}}
	for _, row := range result.Screens {
		if !row.OK || row.Completed != 8 || row.FailedStep != 0 || sizes[row.Name] != [2]int{row.Width, row.Height} {
			t.Fatalf("unexpected screen %+v", row)
		}
		delete(sizes, row.Name)
		f, e := os.Open(filepath.Join(result.Output, row.Name+".png"))
		mustApply(t, e)
		m, e := png.Decode(f)
		f.Close()
		mustApply(t, e)
		r, g, b, _ := m.At(120, 550).RGBA()
		if m.Bounds().Dx() != row.Width || m.Bounds().Dy() != row.Height || r>>8 != 80 || g>>8 != 220 || b>>8 != 175 {
			t.Fatal("screenshot must show the state after actions", row, m.Bounds(), r>>8, g>>8, b>>8)
		}
	}
}

func TestLocalPageFlowReportsOnlyBrokenViewportAndFirstStep(t *testing.T) {
	if browser() == "" {
		t.Skip("Windows browser missing")
	}
	a := flowExample(t, demoPage+`<style>@media(min-width:600px) and (max-width:850px){#q{display:none}}</style>`, demoFlow)
	report, e := runFlowCommand(t, a, "--json")
	if e == nil || report.OK || len(report.Screens) != 3 || strings.Contains(e.Error(), "defter") {
		t.Fatal("unverified result", report, e)
	}
	for _, r := range report.Screens {
		if r.Name == "tablet" {
			if r.OK || r.Completed != 0 || r.FailedStep != 1 || r.Reason == "" {
				t.Fatal("tablet did not identify step", r)
			}
		} else if !r.OK || r.Completed != 8 {
			t.Fatal("unrelated viewport failed", r)
		}
	}
}

func TestLocalPageFlowFindsOverflowWithoutSteps(t *testing.T) {
	if browser() == "" {
		t.Skip("Windows browser missing")
	}
	a := flowExample(t, `<!doctype html><main style="width:620px">Deneme</main>`, "")
	report, e := runFlowCommand(t, a, "--json")
	if e == nil || report.OK || len(report.Screens) != 3 || report.Steps != 0 {
		t.Fatal("missing width check", report, e)
	}
	for _, r := range report.Screens {
		if r.Name == "mobil" {
			if r.OK || r.FailedStep != 0 || !strings.Contains(r.Reason, "taşma") {
				t.Fatal("mobile overflow not detected", r)
			}
		} else if !r.OK {
			t.Fatal("other viewport failed", r)
		}
	}
}

func TestLocalPageFlowValidatesBeforeLaunchingBrowser(t *testing.T) {
	for _, raw := range []string{
		"{}", "null", `{"steps":[]}`, demoFlow + "{}",
		`{"steps":[{"action":"exec","selector":"#app"}]}`,
		`{"steps":[{"action":"fill","selector":"input"}]}`,
		`{"steps":[{"action":"text","selector":"","value":"defter"}]}`,
		`{"steps":[{"action":"click","selector":"button","unexpected":"x"}]}`,
		`{"steps":[{"action":"click","selector":"button","value":"oops"}]}`,
		`{"steps":[{"action":"fill","selector":"input","value":"secret"}]}`,
		`{"steps":[{"action":"fill","selector":"input","value":"https://example.invalid"}]}`,
		`{"steps":[` + strings.Repeat(`{"action":"click","selector":"#ok"},`, 24) + `{"action":"click","selector":"#ok"}]}`,
		strings.Repeat(" ", (32<<10)+1) + demoFlow,
	} {
		a := flowExample(t, demoPage, raw)
		_, err := runFlowCommand(t, a, "--json")
		if err == nil || !strings.Contains(err.Error(), "neon.akis.json") || strings.Contains(err.Error(), "defter") || strings.Contains(err.Error(), "https://") {
			t.Fatalf("invalid config returned %v", err)
		}
		if _, e := os.Stat(filepath.Join(a.root, "previews")); !os.IsNotExist(e) {
			t.Fatal("allocated previews for invalid configuration")
		}
	}
	a := flowExample(t, demoPage, demoFlow)
	for _, bad := range [][]string{{".."}, {"--json", "--json"}, {"--write"}, {"--json", "..", "child"}} {
		if e := a.studioCommand("akis", bad); e == nil {
			t.Fatal("unsafe path or argument", bad)
		}
	}
}

func projectFlow(t *testing.T) *App {
	t.Helper()
	a := gitFixture(t)
	mustApply(t, a.projectOptions([]string{"gorsel", "kapat"}))
	mustApply(t, os.WriteFile(filepath.Join(a.cwd, "neon.akis.json"), []byte(demoFlow), 0600))
	_ = gitValue(t, a.cwd, "add", "neon.akis.json")
	_ = gitValue(t, a.cwd, "commit", "-qm", "project checks")
	return a
}

func TestAutoCannotModifyItsExistingFlowTest(t *testing.T) {
	a := projectFlow(t)
	id, err := a.addTaskWithAgents("do not weaken existing test", 1)
	mustApply(t, err)
	count := 0
	err = a.workQueue(id, func(w *App, role, task string) (string, error) {
		count++
		if role == "swarm" {
			return "ok", os.WriteFile(filepath.Join(w.cwd, "neon.akis.json"), []byte(`{"steps":[{"action":"visible","selector":"main"}]}`), 0600)
		}
		return `{"approved":true,"report":"looks good"}`, nil
	}, func(string) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "neon.akis.json") || count != 1 {
		t.Fatalf("allowed test mutation: calls=%d error=%v", count, err)
	}
	if gitValue(t, a.project, "status", "--porcelain") != "" {
		t.Fatal("user flow changed")
	}
}

func TestAutoFlowBeforeReviewAndOnlyGenericFailureSentToRepair(t *testing.T) {
	if browser() == "" {
		t.Skip("Windows browser missing")
	}
	a := projectFlow(t)
	id, err := a.addTaskWithAgents("produce a searchable form", 1)
	mustApply(t, err)
	var order []string
	err = a.workQueue(id, func(w *App, role, task string) (string, error) {
		order = append(order, role)
		html := demoPage
		switch role {
		case "swarm":
			html += `<style>@media(max-width:450px){#q{display:none}}</style>`
		case "repair":
			if !strings.Contains(task, "mobil") || !strings.Contains(task, "1. adım") || strings.Contains(task, "defter") || strings.Contains(task, "#q") || strings.Contains(task, "kalem") {
				return "", fmt.Errorf("unexpected flow feedback: %q", task)
			}
		case "review":
			return `{"approved":true,"report":"looks good"}`, nil
		default:
			return "", fmt.Errorf("unexpected role: %s", role)
		}
		return "ok", os.WriteFile(filepath.Join(w.cwd, "index.html"), []byte(html+"\n"), 0600)
	}, func(string) error { return nil })
	mustApply(t, err)
	if strings.Join(order, ",") != "swarm,repair,review" {
		t.Fatalf("expected local test and repair before review, got %v", order)
	}
	b, err := a.view()
	mustApply(t, err)
	data, err := json.Marshal(b.find(id))
	mustApply(t, err)
	var saved struct{ PageTest flowResultTest }
	mustApply(t, json.Unmarshal(data, &saved))
	if !saved.PageTest.OK || len(saved.PageTest.Screens) != 3 || saved.PageTest.Output != "" {
		t.Fatalf("missing local validation report %+v", saved)
	}
	content, err := os.ReadFile(filepath.Join(a.project, "index.html"))
	mustApply(t, err)
	if strings.Contains(string(content), "display:none") {
		t.Fatal("broken version applied")
	}
}
