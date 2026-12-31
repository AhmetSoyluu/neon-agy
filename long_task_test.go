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

	"golang.org/x/sys/windows"
)

func planReply(t *testing.T, tasks ...string) string {
	t.Helper()
	var files [][]string
	var models []string
	for i := range tasks {
		files = append(files, []string{fmt.Sprintf("part-%d.txt", i+1)})
		models = append(models, "neon")
	}
	raw, err := json.Marshal(object{"tasks": tasks, "files": files, "models": models})
	mustApply(t, err)
	return string(raw)
}

// A plain folder with a delegate-ready project, as used by patch_only.
func folderFixture(t *testing.T) *App {
	t.Helper()
	a := boundTestApp(t)
	a.project = a.cwd
	mustApply(t, os.MkdirAll(a.cwd, 0700))
	mustApply(t, os.WriteFile(filepath.Join(a.cwd, "base.txt"), []byte("original\n"), 0600))
	allowDelegate(t, a)
	return a
}

type longRun struct {
	plans, workers, reviews []string
	replies                 []string
}

func (r *longRun) agent(w *App, role, prompt string) (string, error) {
	switch role {
	case "plan":
		r.plans = append(r.plans, prompt)
		return r.replies[min(len(r.plans), len(r.replies))-1], nil
	case "swarm":
		r.workers = append(r.workers, prompt)
		return "ok", os.WriteFile(filepath.Join(w.cwd, "part-1.txt"), []byte("done\n"), 0600)
	case "review":
		r.reviews = append(r.reviews, prompt)
		return `{"approved":true,"report":"ok"}`, nil
	}
	return "", errors.New("unexpected role " + role)
}

func jobStatus(t *testing.T, a *App, id string) map[string]any {
	t.Helper()
	raw, err := a.waitDelegation(id, 0)
	mustApply(t, err)
	var out map[string]any
	mustApply(t, json.Unmarshal([]byte(raw), &out))
	return out
}

func longGoal(size int) string {
	const tail = " SON-KOSUL: çıktı part-1.txt olsun."
	text := "BAS-KOSUL. "
	for i := 0; len(text)+len(tail)+24 < size; i++ {
		text += fmt.Sprintf("Madde %03d ölçüt. ", i)
	}
	return text + strings.Repeat("x", size-len(text)-len(tail)) + tail
}

func TestLongTaskReachesWorkersAndReviewUncut(t *testing.T) {
	for _, size := range []int{5000, 6000, maxCodeTask} {
		a := folderFixture(t)
		goal := longGoal(size)
		if len(goal) != size {
			t.Fatal(len(goal))
		}
		r := &longRun{replies: []string{planReply(t, strings.Repeat("a", 3500))}}
		id := submitTest(t, a, toolArgs{Task: goal, RequestID: "long.0001", PatchOnly: true, MaxCalls: 6})
		mustApply(t, a.runDelegation(id, r.agent, verifyCombined))
		if len(r.plans) != 1 || len(r.workers) != 1 || len(r.reviews) != 1 {
			t.Fatal(len(r.plans), len(r.workers), len(r.reviews))
		}
		for _, prompt := range []string{r.plans[0], r.workers[0], r.reviews[0]} {
			if !strings.Contains(prompt, goal) {
				t.Fatalf("goal of %d bytes was cut", size)
			}
		}
		if job := jobStatus(t, a, id); job["success"] != true || job["patch_available"] != true {
			t.Fatal(job)
		}
	}
}

func TestLongTaskLimit(t *testing.T) {
	a := folderFixture(t)
	_, err := a.acceptDelegation(toolArgs{Task: longGoal(maxCodeTask + 1), RequestID: "long.0002", PatchOnly: true}, func(string) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "task_size") || !strings.Contains(err.Error(), fmt.Sprint(maxCodeTask+1)) {
		t.Fatal(err)
	}
	// Consultation prompts keep the smaller limit.
	if _, err = a.acceptDelegation(toolArgs{Mode: "consult", Task: longGoal(6001), RequestID: "long.0003"}, func(string) error { return nil }); err == nil {
		t.Fatal("consult limit changed")
	}
}

func TestLongTaskPromptsFitWindowsCommandLine(t *testing.T) {
	goal := strings.Repeat("ş\"", maxCodeTask/3)
	limit := reviewChunkSize(goal)
	if limit < 8000 || limit > 18000 || reviewChunkSize("kısa") != 18000 {
		t.Fatal(limit)
	}
	worst := workerInstruction + goal + strings.Repeat("\"", maxPlanPart/2) + strings.Repeat("y", maxPlanPart/2)
	if n := commandUnits(worst); n > 30000 {
		t.Fatal(n)
	}
	if err := checkPromptSize(strings.Repeat("x", 40000)); err == nil || !strings.Contains(err.Error(), "40000") {
		t.Fatal(err)
	}
}

func TestInvalidPlanIsCorrectedWithReason(t *testing.T) {
	good := planReply(t, "yaz")
	for _, tc := range []struct{ name, bad, reason string }{
		{"json", "bölemedim", "JSON"},
		{"empty", `{"tasks":[],"files":[],"models":[]}`, "0 görev"},
		{"many", planReply(t, "a", "b", "c", "d"), "4 görev"},
		{"blank", planReply(t, "  "), "boş"},
		{"long", planReply(t, strings.Repeat("a", maxPlanPart+7)), fmt.Sprint(maxPlanPart + 7)},
		{"model", strings.Replace(good, `"neon"`, `"other"`, 1), "neon"},
		{"files", `{"tasks":["a"],"files":[],"models":["neon"]}`, "files"},
		{"overlap", `{"tasks":["a","b"],"files":[["src"],["src/a.txt"]],"models":["neon","neon"]}`, "çakışan"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := folderFixture(t)
			r := &longRun{replies: []string{tc.bad, good}}
			id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "plan.fix1", PatchOnly: true, MaxCalls: 6})
			mustApply(t, a.runDelegation(id, r.agent, verifyCombined))
			if len(r.plans) != 2 || strings.Contains(r.plans[0], "reddedildi") || !strings.Contains(r.plans[1], "reddedildi") || !strings.Contains(r.plans[1], tc.reason) {
				t.Fatalf("%d plans, last %q", len(r.plans), r.plans[len(r.plans)-1])
			}
		})
	}
}

func TestFencedPlanIsAccepted(t *testing.T) {
	a := folderFixture(t)
	r := &longRun{replies: []string{"```json\n" + planReply(t, "yaz") + "\n```"}}
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "plan.fence", PatchOnly: true, MaxCalls: 4})
	mustApply(t, a.runDelegation(id, r.agent, verifyCombined))
	if len(r.plans) != 1 {
		t.Fatal(len(r.plans))
	}
}

func TestFailedPlanningCanResume(t *testing.T) {
	for _, git := range []bool{false, true} {
		var a *App
		if git {
			a = gitFixture(t)
			allowDelegate(t, a)
		} else {
			a = folderFixture(t)
		}
		long := planReply(t, strings.Repeat("a", maxPlanPart+7))
		r := &longRun{replies: []string{long}}
		id := submitTest(t, a, toolArgs{Task: longGoal(5500), RequestID: "plan.res1", PatchOnly: !git, MaxCalls: 8})
		if err := a.runDelegation(id, r.agent, verifyCombined); err == nil {
			t.Fatal("invalid plan accepted")
		}
		job := jobStatus(t, a, id)
		text := fmt.Sprint(job["error"])
		if len(r.plans) != 3 || len(r.workers) != 0 || job["can_resume"] != true || !strings.Contains(text, fmt.Sprint(maxPlanPart+7)) || !strings.Contains(text, fmt.Sprint(maxPlanPart)) {
			t.Fatal(len(r.plans), job)
		}
		if e := a.resumeDelegation(id, "plan.res0", 0, func(string) error { return errors.New("no launch") }); e == nil {
			t.Fatal("launch error lost")
		}
		if jobStatus(t, a, id)["can_resume"] != true {
			t.Fatal("failed launch closed the job")
		}
		launched := 0
		launch := func(string) error { launched++; return nil }
		mustApply(t, a.resumeDelegation(id, "plan.res2", 0, launch))
		mustApply(t, a.resumeDelegation(id, "plan.res2", 0, launch))
		if launched != 1 {
			t.Fatal("resume was replayed")
		}
		r.replies = []string{planReply(t, "yaz")}
		mustApply(t, a.runDelegation(id, r.agent, verifyCombined))
		job = jobStatus(t, a, id)
		if job["success"] != true || job["can_resume"] != false || job["model_calls"] != float64(6) || fmt.Sprint(job["error"]) != "" && job["error"] != nil {
			t.Fatal(job)
		}
	}
}

func TestPlanningStopsAtCallBudgetAndNamesReason(t *testing.T) {
	a := folderFixture(t)
	r := &longRun{replies: []string{"bölemedim"}}
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "plan.cap1", PatchOnly: true, MaxCalls: 1})
	err := a.runDelegation(id, r.agent, verifyCombined)
	if !errors.Is(err, errCallLimit) || !strings.Contains(err.Error(), "JSON") || len(r.plans) != 1 {
		t.Fatal(err, len(r.plans))
	}
	job := jobStatus(t, a, id)
	if job["can_resume"] != false || job["resume_needs_budget"] != true {
		t.Fatal(job)
	}
	mustApply(t, a.resumeDelegation(id, "plan.cap2", 5, func(string) error { return nil }))
	r.replies = []string{planReply(t, "yaz")}
	mustApply(t, a.runDelegation(id, r.agent, verifyCombined))
}

func TestCancelledPlanningStaysClosed(t *testing.T) {
	a := folderFixture(t)
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "plan.stop", PatchOnly: true, MaxCalls: 6})
	err := a.runDelegation(id, func(w *App, role, _ string) (string, error) {
		_, e := a.cancelDelegation(id)
		return "", errors.Join(e, errors.New("stopped"))
	}, verifyCombined)
	if err == nil || jobStatus(t, a, id)["can_resume"] != false {
		t.Fatal(err)
	}
}

func TestPatchCopyReportsSkippedFilesAndKeepsDotnetProjects(t *testing.T) {
	a := folderFixture(t)
	for name, body := range map[string]string{
		"App.sln": "solution\n", "src/App.csproj": "<Project/>\n", "src/View.xaml": "<Grid/>\n", "Directory.Build.props": "<Project/>\n",
		"tools/PresentMon.exe": "MZ\x00\x01", "data.txt": "a\x00b", "pass.md": "parola=kedicik1", "secret.md": "x", "api-key.exe": "x", "obj/cache.txt": "x",
	} {
		file := filepath.Join(a.cwd, name)
		mustApply(t, os.MkdirAll(filepath.Dir(file), 0700))
		mustApply(t, os.WriteFile(file, []byte(body), 0600))
	}
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "skip.0001", PatchOnly: true, TestCommand: "python -m unittest", MaxCalls: 6})
	r := &longRun{replies: []string{planReply(t, "yaz")}}
	seen := map[string]bool{}
	mustApply(t, a.runDelegation(id, func(w *App, role, prompt string) (string, error) {
		if role == "swarm" {
			for _, name := range []string{"App.sln", "src/App.csproj", "src/View.xaml", "Directory.Build.props", "tools/PresentMon.exe"} {
				_, e := os.Stat(filepath.Join(w.cwd, name))
				seen[name] = e == nil
			}
		}
		return r.agent(w, role, prompt)
	}, nil))
	if !seen["App.sln"] || !seen["src/App.csproj"] || !seen["src/View.xaml"] || !seen["Directory.Build.props"] || seen["tools/PresentMon.exe"] {
		t.Fatal(seen)
	}
	job := jobStatus(t, a, id)
	groups, _ := job["skipped_by_reason"].(map[string]any)
	files := func(reason string) string {
		g, _ := groups[reason].(map[string]any)
		return fmt.Sprint(g["count"], g["files"])
	}
	if files("binary") != "2 [data.txt tools/PresentMon.exe]" || files("secret") != "1 [pass.md]" || files("unsupported") != "1 [obj/]" || !strings.HasPrefix(files("protected"), "2") {
		t.Fatal(groups)
	}
	if job["files_skipped"] != float64(6) || strings.Contains(fmt.Sprint(groups), "secret.md") || strings.Contains(fmt.Sprint(groups), "api-key") {
		t.Fatal(job)
	}
}

func TestWaitSummaryNamesFailures(t *testing.T) {
	a := folderFixture(t)
	good := submitTest(t, a, toolArgs{Task: "yap", RequestID: "wait.good", PatchOnly: true, MaxCalls: 6})
	bad := submitTest(t, a, toolArgs{Task: "yap", RequestID: "wait.bad1", PatchOnly: true, MaxCalls: 6})
	r := &longRun{replies: []string{planReply(t, "yaz")}}
	mustApply(t, a.runDelegation(good, r.agent, verifyCombined))
	if a.runDelegation(bad, func(*App, string, string) (string, error) { return "", errors.New("down") }, verifyCombined) == nil {
		t.Fatal("bad job passed")
	}
	raw, ok, err := a.waitMany(nil, []string{good, bad}, "all", 0, true, true)
	mustApply(t, err)
	var out struct{ Succeeded, Failed []string }
	mustApply(t, json.Unmarshal([]byte(raw), &out))
	if ok || !slices.Equal(out.Succeeded, []string{good}) || !slices.Equal(out.Failed, []string{bad}) {
		t.Fatal(raw)
	}
	for _, tc := range []struct {
		ids  []string
		code int
	}{{[]string{good}, 0}, {[]string{bad}, 1}, {[]string{good, bad}, 3}} {
		err := a.waitCommand(append([]string{a.project}, tc.ids...))
		var code mediaExit
		if errors.As(err, &code); int(code) != tc.code || tc.code == 0 && err != nil {
			t.Fatal(tc.ids, err)
		}
	}
}

func TestLongRevisionKeepsPriorGoal(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	goal := longGoal(5000)
	r := &longRun{replies: []string{planReply(t, "yaz")}}
	id := submitTest(t, a, toolArgs{Task: goal, RequestID: "rev.00001", MaxCalls: 6})
	mustApply(t, a.runDelegation(id, r.agent, verifyCombined))
	next := submitTest(t, a, toolArgs{ID: id, Task: "düzelt", RequestID: "rev.00002", MaxCalls: 6})
	b, err := a.view()
	mustApply(t, err)
	if task := b.find(next).Task; !strings.Contains(task, goal) {
		t.Fatal("prior goal was cut without notice")
	}
	last := submitTest(t, a, toolArgs{ID: id, Task: longGoal(9000), RequestID: "rev.00003", MaxCalls: 6})
	b, err = a.view()
	mustApply(t, err)
	if task := b.find(last).Task; len(task) > maxCodeTask || !strings.Contains(task, "kısaltıldı") || strings.Count(task, "SON-KOSUL") != 2 || strings.Count(task, "BAS-KOSUL") != 2 {
		t.Fatal(len(task))
	}
	if n, _ := jobStatus(t, a, last)["prior_goal_truncated_bytes"].(float64); n < 1000 {
		t.Fatal("cut was not reported", n)
	}
	if jobStatus(t, a, next)["prior_goal_truncated_bytes"] != nil {
		t.Fatal("false cut report")
	}
}

func TestDotnetIsListedInTestCommandError(t *testing.T) {
	if _, err := explicitTest("dotnet run"); err == nil || !strings.Contains(err.Error(), "dotnet test") {
		t.Fatal(err)
	}
}

func scanDotnet(text string) *dotnetLog {
	l := &dotnetLog{}
	for _, part := range strings.SplitAfter(text, " ") {
		_, _ = l.Write([]byte(part))
	}
	l.flush()
	return l
}

func TestDotnetResultClassification(t *testing.T) {
	missing := "a.csproj : error MSB3030: Could not copy the file because it was not found."
	filler := strings.Repeat("noise line\n", 1000)
	// want: excused when the unchanged copy prints the same. Without that
	// proof, or when the unchanged copy is fine, it is always a failure.
	for log, want := range map[string]bool{
		missing: true, "error NU1301: Unable to load the service index": true, "": false,
		"error MSB4236: The SDK 'x' could not be found":                                                  true,
		"wpf error BG1002: File 'Assets\\logo.png' cannot be found.":                                     true,
		"A compatible .NET SDK was not found.\n\nRequested SDK version: 99.0.100":                        true,
		"No .NET SDKs were found.":                                                                       true,
		"MSBUILD : error : something else":                                                               false,
		"Failed!  - Failed: 1, Passed: 2, Skipped: 0\n" + missing:                                        false,
		"K.cs(1,1): error CS0103: The name\n" + filler + missing:                                         false,
		"Test run summary: Failed!\n  total: 2\n  failed: 1\n  succeeded: 1\n  duration: 1s\n" + missing: false,
	} {
		same := func() (*dotnetLog, string) { return scanDotnet(log), "C:/x" }
		clean := func() (*dotnetLog, string) { return &dotnetLog{}, "C:/x" }
		if (scanDotnet(log).setupProblem("C:/x", false, same) != "") != want {
			t.Errorf("%.120q", log)
		}
		if scanDotnet(log).setupProblem("C:/x", true, clean) != "" || scanDotnet(log).setupProblem("C:/x", true, nil) != "" {
			t.Errorf("excused without proof: %.120q", log)
		}
	}
	for log, want := range map[string]int{
		"Passed!  - Failed:     0, Passed:     3, Skipped: 0\nPassed!  - Failed: 0, Passed:    14, Skipped: 0":                     17,
		"Test run summary: Passed!\n  total: 3\n  failed: 0\n  succeeded: 3\n  skipped: 0\n  duration: 1s 2ms\n":                   3,
		"Passed!  - Failed: 0, Passed: 4, Skipped: 0\nTest summary: total: 4, failed: 0, succeeded: 4, skipped: 0, duration: 1.0s": 4,
		"succeeded: 9": 0,
		"Failed!  - Failed: 1, Passed: 0, Skipped: 0, Total: 1":                              1,
		"Test run summary: Failed!\n  total: 3\n  failed: 1\n  succeeded: 2\n  duration: 1s": 3,
	} {
		if n := scanDotnet(log).tests(); n != want {
			t.Errorf("%d for %q", n, log)
		}
	}
}

// The same missing library stops both builds: env_error. An error that only
// the change has stays a failure.
func TestDotnetBaselineComparison(t *testing.T) {
	base := scanDotnet(`C:\t\baseline\A.cs(1,7): error CS0246: The type 'Vendor' could not be found [C:\t\baseline\a.csproj]`)
	calls := 0
	again := func() (*dotnetLog, string) { calls++; return base, `C:\t\baseline` }
	same := scanDotnet(`C:\t\trees\x\B.cs(9,2): error CS0246: The type 'Vendor' could not be found [C:\t\trees\x\a.csproj]`)
	if same.setupProblem(`c:/t/trees/x`, true, again) == "" {
		t.Fatal("existing error blamed on the change")
	}
	own := scanDotnet(`C:\t\trees\x\B.cs(9,2): error CS0103: The name 'q' does not exist [C:\t\trees\x\a.csproj]`)
	if own.setupProblem(`C:\t\trees\x`, true, again) != "" || calls != 2 {
		t.Fatal("new error hidden", calls)
	}
	// With nothing left out, only setup codes are worth a second run.
	if same.setupProblem(`C:\t\trees\x`, false, again) != "" || calls != 2 {
		t.Fatal("own compile error excused", calls)
	}
	lost := `C:\t\trees\x\a.csproj : error MSB3030: Could not copy "C:\t\trees\x\config.json".`
	if scanDotnet(lost).setupProblem(`C:\t\trees\x`, false, again) != "" || calls != 3 {
		t.Fatal("file missing only after the change excused", calls)
	}
	base = scanDotnet(strings.ReplaceAll(lost, `trees\x`, "baseline"))
	if scanDotnet(lost).setupProblem(`C:\t\trees\x`, false, again) == "" {
		t.Fatal("file missing before the change blamed on it")
	}
	// A crash or a hang must not hide behind an old build error.
	crashed := scanDotnet(lost + "\nTest Run Aborted.")
	if crashed.setupProblem(`C:\t\trees\x`, true, again) != "" {
		t.Fatal("crash hidden")
	}
	hung := scanDotnet(lost)
	hung.timedOut = true
	if hung.setupProblem(`C:\t\trees\x`, true, again) != "" {
		t.Fatal("hang hidden")
	}
	base.aborted, base.timedOut = true, true
	if crashed.setupProblem(`C:\t\trees\x`, true, again) == "" || hung.setupProblem(`C:\t\trees\x`, true, again) == "" {
		t.Fatal("old crash blamed on the change")
	}
}

// The change names a file that does not exist. The unchanged copy builds.
// The long test folder name also checks that the error line reaches repair.
func TestDotnetLostFile(t *testing.T) {
	project := `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><TargetFramework>net10.0</TargetFramework><IsTestProject>true</IsTestProject></PropertyGroup><ItemGroup>%s</ItemGroup></Project>`
	missing := fmt.Sprintf(project, `<None Include="config.json" CopyToOutputDirectory="Always" />`)
	for _, git := range []bool{false, true} {
		for _, old := range []bool{false, true} {
			t.Run(fmt.Sprintf("%v %v", git, old), func(t *testing.T) {
				t.Parallel()
				body := fmt.Sprintf(project, "")
				if old {
					body = missing
				}
				a := dotnetFixture(t, map[string]string{"App.csproj": body, "K.cs": "public class K {}", ".gitignore": "bin/\nobj/\n"})
				if git {
					for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-qm", "initial"}} {
						_, err := gitText(a.cwd, args...)
						mustApply(t, err)
					}
				}
				r := &longRun{replies: []string{planReply(t, "yaz")}}
				id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "dotnet.05", PatchOnly: !git, MaxCalls: 6, TestCommand: "dotnet test"})
				repairs := ""
				err := a.runDelegation(id, func(w *App, role, prompt string) (string, error) {
					if role == "repair" {
						repairs += prompt
						return "", errors.New("repair asked")
					}
					out, e := r.agent(w, role, prompt)
					if role == "swarm" {
						e = errors.Join(e, os.WriteFile(filepath.Join(w.cwd, "App.csproj"), []byte(missing+"\n"), 0600))
					}
					return out, e
				}, nil)
				state := jobStatus(t, a, id)["test_state"]
				if old && (err != nil || state != "env_error") || !old && (err == nil || state != "failed" || !strings.Contains(repairs, "MSB3030")) {
					t.Fatal(err, state, repairs)
				}
				left, err := gitText(a.cwd, "worktree", "list")
				if git && (err != nil || strings.Contains(left, "baseline")) {
					t.Fatal(err, left)
				}
			})
		}
	}
}

// Stand-in for dotnet: prints a summary and exits with the given code.
func TestDotnetEmptyRunNeedsItsExitCode(t *testing.T) {
	bin := t.TempDir()
	source := filepath.Join(bin, "main.go")
	mustApply(t, os.WriteFile(source, []byte(`package main
import ("fmt"; "os"; "strconv"; "time")
func main() {
	if os.Getenv("FAKE_WAIT") != "" { time.Sleep(time.Minute) }
	fmt.Println("Test run summary: Zero tests ran\n  error: 1\n  total: 0\n  failed: 0\n  succeeded: 0\n  duration: 1ms")
	n, _ := strconv.Atoi(os.Getenv("FAKE_EXIT"))
	os.Exit(n)
}`), 0600))
	if out, err := exec.Command("go", "build", "-o", filepath.Join(bin, "dotnet.exe"), source).CombinedOutput(); err != nil {
		t.Skip("go yok", string(out))
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for code, want := range map[string]string{"8": "not_found", "3": "failed", "-2146232797": "failed"} {
		t.Setenv("FAKE_EXIT", code)
		got, err := verifyCommands(t.TempDir(), "", "dotnet test")
		if got.state != want || (err != nil) != (want == "failed") {
			t.Error(code, got.state, err)
		}
	}
	t.Setenv("FAKE_WAIT", "1")
	old := checkTimeout
	checkTimeout = 300 * time.Millisecond
	defer func() { checkTimeout = old }()
	if got, err := verifyCommands(t.TempDir(), "", "dotnet test"); got.state != "timeout" || err != nil || !strings.Contains(got.note, "test_timeout_seconds") {
		t.Error(got.state, got.note, err)
	}
}

const dotnetApp = `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><TargetFramework>net10.0</TargetFramework><IsTestProject>true</IsTestProject></PropertyGroup><ItemGroup><Reference Include="Vendor"><HintPath>lib\Vendor.dll</HintPath></Reference></ItemGroup></Project>`

func needDotnet10(t *testing.T) {
	t.Helper()
	out, err := exec.Command("dotnet", "--list-sdks").Output()
	if err != nil || !strings.Contains("\n"+string(out), "\n10.") {
		t.Skip(".NET 10 SDK yok")
	}
}

func dotnetFixture(t *testing.T, files map[string]string) *App {
	t.Helper()
	needDotnet10(t)
	a := folderFixture(t)
	for name, body := range files {
		file := filepath.Join(a.cwd, filepath.FromSlash(name))
		mustApply(t, os.MkdirAll(filepath.Dir(file), 0700))
		mustApply(t, os.WriteFile(file, []byte(body), 0600))
	}
	return a
}

func TestDotnetSkippedLibraryStillDeliversPatch(t *testing.T) {
	a := dotnetFixture(t, map[string]string{"App.csproj": dotnetApp, "K.cs": "public class K { Vendor.Api a; }", "lib/Vendor.dll": "MZ\x00"})
	r := &longRun{replies: []string{planReply(t, "yaz")}}
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "dotnet.02", PatchOnly: true, MaxCalls: 6})
	mustApply(t, a.runDelegation(id, r.agent, nil))
	job := jobStatus(t, a, id)
	if job["patch_available"] != true || job["tests_passed"] != false || job["test_state"] != "env_error" || !strings.Contains(fmt.Sprint(job["skipped_by_reason"]), "lib/Vendor.dll") {
		t.Fatal(job)
	}
}

func TestDotnetOwnErrorIsStillFailure(t *testing.T) {
	a := dotnetFixture(t, map[string]string{"App.csproj": dotnetApp, "K.cs": "public class K { Vendor.Api a; }", "lib/Vendor.dll": "MZ\x00"})
	r := &longRun{replies: []string{planReply(t, "yaz")}}
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "dotnet.03", PatchOnly: true, MaxCalls: 6})
	repairs := ""
	err := a.runDelegation(id, func(w *App, role, prompt string) (string, error) {
		if role == "repair" {
			repairs += prompt
			return "", errors.New("repair asked")
		}
		out, e := r.agent(w, role, prompt)
		if role == "swarm" {
			e = errors.Join(e, os.WriteFile(filepath.Join(w.cwd, "part-1.cs"), []byte("class Q { Yok x; }\n"), 0600))
		}
		return out, e
	}, nil)
	if err == nil || !strings.Contains(repairs, "'Yok'") {
		t.Fatal(err, repairs)
	}
}

func TestDotnetCustomOutputStaysOutOfPatch(t *testing.T) {
	a := dotnetFixture(t, map[string]string{
		"App.csproj":            `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><TargetFramework>net10.0</TargetFramework></PropertyGroup></Project>`,
		"Directory.Build.props": `<Project><PropertyGroup><UseArtifactsOutput>true</UseArtifactsOutput></PropertyGroup></Project>`,
		"K.cs":                  "public class K {}"})
	r := &longRun{replies: []string{planReply(t, "yaz")}}
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "dotnet.04", PatchOnly: true, MaxCalls: 6, TestCommand: "dotnet test"})
	mustApply(t, a.runDelegation(id, r.agent, nil))
	patch, err := a.taskDiff(id)
	mustApply(t, err)
	if !slices.Equal(patch.Files, []string{"part-1.txt"}) {
		t.Fatal(patch.Files)
	}
}

func TestDotnetSolutionFormatsAreDetected(t *testing.T) {
	for _, name := range []string{"App.sln", "App.slnx", "App.fsproj", "App.vbproj", "App.csproj"} {
		dir := t.TempDir()
		mustApply(t, os.WriteFile(filepath.Join(dir, name), []byte("x"), 0600))
		cmds, err := detectChecks(dir)
		if err != nil || len(cmds) != 1 || cmds[0].Argv[0] != "dotnet" {
			t.Error(name, cmds, err)
		}
	}
}

// Uses the real SDK where installed. No test package means no network.
func TestDotnetBuildOutputStaysOutOfPatch(t *testing.T) {
	needDotnet10(t)
	a := folderFixture(t)
	mustApply(t, os.MkdirAll(filepath.Join(a.cwd, "src [x]"), 0700))
	project := `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><TargetFramework>net10.0</TargetFramework></PropertyGroup></Project>`
	mustApply(t, os.WriteFile(filepath.Join(a.cwd, "src [x]", "App.csproj"), []byte(project), 0600))
	mustApply(t, os.WriteFile(filepath.Join(a.cwd, "src [x]", "K.cs"), []byte("namespace A; public class K{}"), 0600))
	mustApply(t, os.WriteFile(filepath.Join(a.cwd, "Root.csproj"), []byte(strings.Replace(project, "</PropertyGroup>", "<EnableDefaultItems>false</EnableDefaultItems></PropertyGroup>", 1)), 0600))
	r := &longRun{replies: []string{planReply(t, "yaz")}}
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "dotnet.01", PatchOnly: true, MaxCalls: 6})
	mustApply(t, a.runDelegation(id, r.agent, nil))
	job := jobStatus(t, a, id)
	if job["success"] != true || job["tests_passed"] != false || job["test_state"] == "passed" || !strings.Contains(fmt.Sprint(job["checks"]), "dotnet test") {
		t.Fatal(job)
	}
	patch, err := a.taskDiff(id)
	mustApply(t, err)
	if !slices.Equal(patch.Files, []string{"part-1.txt"}) {
		t.Fatal(patch.Files)
	}
}

func TestDenseDiffReviewFitsCommandLine(t *testing.T) {
	line := "+" + strings.Repeat(`\\"`, 40) + "\n"
	diff := []byte("diff --git a/x.txt b/x.txt\n--- a/x.txt\n+++ b/x.txt\n@@ -0,0 +1,250 @@\n" + strings.Repeat(line, 250))
	goal := longGoal(maxCodeTask)
	total := 0
	for _, c := range reviewChunks(goal, diff) {
		if err := checkPromptSize(reviewPrompt(goal, c)); err != nil {
			t.Fatal(err)
		}
		total += strings.Count(string(c), line)
	}
	if total != 250 {
		t.Fatalf("%d of 250 lines reviewed", total)
	}
	plain := []byte("diff --git a/x b/x\n" + strings.Repeat("+ordinary line\n", 1000))
	if n := len(reviewChunks("kısa", plain)); n != 1 {
		t.Fatal(n)
	}
}

func TestFollowupQuestionKeepsSmallLimit(t *testing.T) {
	a := folderFixture(t)
	id := submitTest(t, a, toolArgs{Mode: "consult", Task: "soru", RequestID: "ask.00001"})
	mustApply(t, a.runDelegation(id, func(*App, string, string) (string, error) { return "yanıt", nil }, nil))
	_, err := a.acceptDelegation(toolArgs{ID: id, Task: longGoal(6001), RequestID: "ask.00002"}, func(string) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "task_size") {
		t.Fatal(err)
	}
	submitTest(t, a, toolArgs{ID: id, Task: "devam", RequestID: "ask.00003"})
}

func TestJobStaysResumableUntilWorkersStart(t *testing.T) {
	a := folderFixture(t)
	r := &longRun{replies: []string{planReply(t, "yaz")}}
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "gap.00001", PatchOnly: true, MaxCalls: 6})
	mustApply(t, a.runDelegation(id, func(w *App, role, prompt string) (string, error) {
		b, err := a.view()
		mustApply(t, err)
		if d := b.find(id).Delegate; d.Unplanned != (role == "plan") {
			t.Errorf("%s: %v", role, d.Unplanned)
		}
		return r.agent(w, role, prompt)
	}, verifyCombined))
}

func TestOversizedWorkerPromptIsReturnedToPlanner(t *testing.T) {
	a := folderFixture(t)
	goal := strings.Repeat("\"", maxCodeTask-3000) + strings.Repeat("a", 3000)
	big := planReply(t, strings.Repeat("\"", maxPlanPart))
	r := &longRun{replies: []string{big, planReply(t, "yaz")}}
	id := submitTest(t, a, toolArgs{Task: goal, RequestID: "fit.00001", PatchOnly: true, MaxCalls: 9})
	mustApply(t, a.runDelegation(id, r.agent, verifyCombined))
	if len(r.plans) != 2 || !strings.Contains(r.plans[1], "komut satırı sınırını") || len(r.workers) != 1 {
		t.Fatal(len(r.plans), len(r.workers))
	}
}

func TestLongGoalReachesRepairUncutAndCountsChunks(t *testing.T) {
	a := folderFixture(t)
	goal := longGoal(maxCodeTask)
	r := &longRun{replies: []string{planReply(t, "yaz")}}
	id := submitTest(t, a, toolArgs{Task: goal, RequestID: "fix.00001", PatchOnly: true, MaxCalls: 20})
	repairs, reviews := "", 0
	body := strings.Repeat("ordinary content line\n", 700)
	mustApply(t, a.runDelegation(id, func(w *App, role, prompt string) (string, error) {
		switch role {
		case "swarm":
			return "ok", os.WriteFile(filepath.Join(w.cwd, "part-1.txt"), []byte(body), 0600)
		case "repair":
			repairs = prompt
			return "ok", os.WriteFile(filepath.Join(w.cwd, "part-1.txt"), []byte(body+"fixed\n"), 0600)
		case "review":
			if repairs == "" {
				return `{"approved":false,"report":"son satır eksik"}`, nil
			}
			reviews++
		}
		return r.agent(w, role, prompt)
	}, verifyCombined))
	if !strings.Contains(repairs, goal) {
		t.Fatal("repair goal was cut")
	}
	if job := jobStatus(t, a, id); reviews < 2 || job["approved_chunks"] != float64(reviews) {
		t.Fatal(reviews, job["approved_chunks"])
	}
}

func TestSkippedNamesInDeepFoldersStayVisible(t *testing.T) {
	for name, want := range map[string]bool{
		"assets/images/characters/player/idle.png": true, "obj/": true,
		"a/ghp0123456789abcdefghijklmnopqrstuvwxyz.bin": false, "a/parola.bin": false, "kisi@example.com/a.png": false,
	} {
		if publicName(name) != want {
			t.Error(name)
		}
	}
}

func TestFolderReviewReportsUnsafeFiles(t *testing.T) {
	a := folderFixture(t)
	for name, body := range map[string]string{"once/a.txt": "one\n", "sonra/a.txt": "two\n", "once/Form.resx": "<value>ok</value>\n", "sonra/Form.resx": "<value>Password: kedicik1</value>\n"} {
		file := filepath.Join(a.cwd, name)
		mustApply(t, os.MkdirAll(filepath.Dir(file), 0700))
		mustApply(t, os.WriteFile(file, []byte(body), 0600))
	}
	diff, skips, err := a.compareFolders("once", "sonra", pathSet{})
	if err != nil || !strings.Contains(string(diff), "+two") || strings.Contains(string(diff), "Form.resx") || strings.Contains(string(diff), "kedicik1") {
		t.Fatal(err, string(diff))
	}
	if g := skips["unsafe_content"]; g.Count != 1 || !slices.Equal(g.Files, []string{"Form.resx"}) {
		t.Fatal(skips)
	}
}

// A change nobody could read is never approved. Unchanged unsafe files do not
// matter, and an emptied file is an ordinary change.
func TestFolderReviewNeverApprovesUnreadChange(t *testing.T) {
	secret := "<value>Password: kedicik1</value>\n"
	for _, tc := range []struct {
		name          string
		before, after map[string]string
		approved      string
		reviews       int
		want          string
	}{
		{"only unsafe", map[string]string{"F.resx": "<value>ok</value>\n"}, map[string]string{"F.resx": secret}, "null", 0, "1 dosya veya klasör incelenemedi"},
		{"added unsafe", map[string]string{"a.txt": "x\n"}, map[string]string{"a.txt": "y\n", "F.resx": secret}, "null", 1, "1 dosya veya klasör incelenemedi"},
		{"same unsafe", map[string]string{"a.txt": "x\n", "F.resx": secret}, map[string]string{"a.txt": "y\n", "F.resx": secret}, "true", 1, "ok"},
		{"emptied", map[string]string{"auth.go": "package auth\n", "e.py": ""}, map[string]string{"auth.go": "", "e.py": ""}, "true", 1, "ok"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := folderFixture(t)
			for side, files := range map[string]map[string]string{"once": tc.before, "sonra": tc.after} {
				for name, body := range files {
					mustApply(t, os.MkdirAll(filepath.Join(a.cwd, side), 0700))
					mustApply(t, os.WriteFile(filepath.Join(a.cwd, side, name), []byte(body), 0600))
				}
			}
			id := submitTest(t, a, toolArgs{Mode: "review", Task: "incele", RequestID: "folder.01", BeforeDir: "once", AfterDir: "sonra", AllowUpload: true, MaxCalls: 4})
			r := &longRun{}
			mustApply(t, a.runDelegation(id, r.agent, nil))
			job := jobStatus(t, a, id)
			raw, _ := json.Marshal(job["report"])
			if len(r.reviews) != tc.reviews || !strings.Contains(string(raw), fmt.Sprintf("approved\\\":%s", tc.approved)) && !strings.Contains(string(raw), fmt.Sprintf(`"approved":%s`, tc.approved)) || !strings.Contains(string(raw), tc.want) {
				t.Fatal(len(r.reviews), string(raw))
			}
			if tc.name == "emptied" && !strings.Contains(r.reviews[0], "-package auth") {
				t.Fatal(r.reviews[0])
			}
			if tc.name == "added unsafe" && !strings.Contains(r.reviews[0], "1 dosya veya klasör güvenle okunamadığı") {
				t.Fatal("reviewer not told")
			}
		})
	}
}

func TestRejectionIsNeverLost(t *testing.T) {
	no := `{"approved":false,"report":""}`
	yes := `{"approved":true,"report":"ok"}`
	for _, tc := range []struct {
		name    string
		replies []string
		want    string
		calls   int
	}{
		{"approved later", []string{no, yes}, "gerekçe yazmadan reddetti", 2},
		{"reason later", []string{no, `{"approved":false,"report":"X bozuk"}`}, "X bozuk", 2},
		{"no reason", []string{no}, "gerekçe yazmadan reddetti", verdictTries},
		{"inside text", []string{`Sorun var: {"approved":false,"report":"X bozuk"} bitti`}, "X bozuk", 1},
	} {
		a := folderFixture(t)
		n := 0
		ok, report, err := a.reviewChunk(a.cwd, "hedef", []byte("diff"), func(_ *App, _, prompt string) (string, error) {
			n++
			if n > 1 && !strings.Contains(prompt, "reddettin") {
				t.Error(tc.name, "reason not asked")
			}
			return tc.replies[min(n, len(tc.replies))-1], nil
		})
		if ok || err != nil || n != tc.calls || !strings.Contains(report, tc.want) {
			t.Error(tc.name, ok, report, err, n)
		}
	}
	if ok, _, err := parseVerdict("Bence iyi: " + yes); ok || err == nil {
		t.Error("approval inside text accepted")
	}
}

func TestUnreadableReviewIsAskedAgain(t *testing.T) {
	good := `{"approved":true,"report":"ok"}`
	for _, tc := range []struct {
		name    string
		replies []string
		calls   int
		pass    bool
	}{
		{"fenced", []string{"```json\n" + good + "\n```"}, 1, true},
		{"prose", []string{"Kod iyi görünüyor.", good}, 2, true},
		{"conflict", []string{`{"approved":false,"report":"x"}` + good, good}, 2, true},
		{"never", []string{"onaylıyorum"}, verdictTries, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := folderFixture(t)
			r := &longRun{replies: []string{planReply(t, "yaz")}}
			id := submitTest(t, a, toolArgs{Task: longGoal(maxCodeTask), RequestID: "ver.00001", PatchOnly: true, MaxCalls: 9})
			n := 0
			err := a.runDelegation(id, func(w *App, role, prompt string) (string, error) {
				if role != "review" {
					return r.agent(w, role, prompt)
				}
				n++
				if (n > 1) != strings.Contains(prompt, "okunamadı") {
					t.Error("reason missing or misplaced", n)
				}
				return tc.replies[min(n, len(tc.replies))-1], nil
			}, verifyCombined)
			if n != tc.calls || (err == nil) != tc.pass || (jobStatus(t, a, id)["patch_available"] == true) != tc.pass {
				t.Fatal(n, err)
			}
			if !tc.pass && !strings.Contains(err.Error(), "geçerli JSON raporu vermedi") {
				t.Fatal(err)
			}
		})
	}
}

func TestPythonIdentifiersAreNotSecrets(t *testing.T) {
	for text, blocked := range map[string]bool{
		"+    anahtar: str,": false,
		"+def grupla(satirlar: list, anahtar: str) -> dict:": false,
		"    anahtar: str | None = None,":                    false,
		"+        anahtar = tr_kucuk(satir.strip())\n":       false,
		"token = next_token(stream, state)":                  false,
		"anahtar: strawberry":                                true,
		"anahtar: str0ngPass":                                true,
		"anahtar: str kedicik":                               true,
		"anahtar = kedicik":                                  true,
		"anahtar = kedicik(1234)":                            true,
		`anahtar = oku("kedicik99")`:                         true,
		"anahtar = kedi(mama) parola":                        true,
		"x anahtar = kedi(mama)":                             true,
		"parola: str = kedicik":                              true,
		"password = kedi(mama)":                              true,
		"anahtar: str\nparola=kedicik99":                     true,
		"anahtar = oku(x)\napi_key=kedicik99":                true,
		"token = Jwts.builder()\n    .setSubject(user)\n    .signWith(HS, \"kedicik99Uzun\")": true,
		"token = Jwts.builder()\r\n\r\n  // not\r\n    .signWith(\"kedicik99Uzun\")":          true,
		"+token = oku(ad)\n+    || 'kedicik99'":                                               true,
		"token = oku(ad)\n  ?? 'kedicik99'":                                                   true,
		"token = oku(ad)\n    + 'kedicik99'":                                                  true,
		"token = oku(ad)\n  or 'kedicik99'":                                                   true,
		"let token: string\n    = \"kedicik99\"":                                              true,
		"token = oku(ad)" + strings.Repeat("\n", 500) + ".x('k99')":                           true,
		"let token: string\n    let b: number":                                                false,
		"+    anahtar = oku(x)\n+\n+    # not\n+    if anahtar:":                              false,
		"-token = oku(x)\n+token = oku(y)\n }":                                                false,
		"```\ntoken = oku(x)\n```\n":                                                          false,
	} {
		if (credentialRule(text) != "") != blocked {
			t.Errorf("%q: %q", text, credentialRule(text))
		}
	}
}

func TestXMLCredentialsAreBlocked(t *testing.T) {
	for text, blocked := range map[string]bool{
		"<SigningPassword>kedicik99</SigningPassword>":                                                         true,
		"<Password>\n+    kedicik99\n+  </Password>":                                                           true,
		"<Password Condition=\"'$(X)'==''\">$ecret99</Password>":                                               true,
		"<NuGetToken>kedicik</NuGetToken>":                                                                     true,
		`<add key="ApiKey" value="kedicik99" />`:                                                               true,
		`<add value='kedicik99' key='DbPassword' />`:                                                           true,
		"<data name=\"DbPassword\" xml:space=\"preserve\">\n    <value>kedicik99</value>":                      true,
		`{"text":"<add key=\"ApiKey\" value=\"kedicik99\" />"}`:                                                true,
		"<Password><![CDATA[kedicik99]]></Password>":                                                           true,
		"<Password><!-- not -->kedicik99</Password>":                                                           true,
		"<!-- <Password>kedicik99</Password> -->":                                                              true,
		"<Password>\n  <Value>kedicik99</Value>\n  <PlainText>true</PlainText>\n</Password>":                   true,
		"<Password>mavi kedi masa</Password>":                                                                  true,
		"<Password>{kedicik99}</Password>":                                                                     true,
		"<data name=\"DbPassword\">\n-  <value>Parola:</value>\n+  <value>kedicik99</value>\n </data>":         true,
		"<data name=\"DbPassword\"><value>mavi kedi masa</value></data>":                                       true,
		"<data name=\"LoginPassword\"><value>Parola?</value></data><data name=\"x\"><value>k99</value></data>": false,
		"<Password>{password}</Password>":                                                                      false,
		"<add key=\"Token\" value=\"{Binding Oturum}\" />":                                                     false,
		"<Password>$(SigningPassword)</Password>":                                                              false,
		"<Password>${DB_PASS}</Password>":                                                                      false,
		"<RequirePassword>true</RequirePassword>":                                                              false,
		"<PublicKeyToken>b77a5c561934e089</PublicKeyToken>":                                                    false,
		"<data name=\"LoginPassword\">\n  <value>Parolanızı girin:</value>":                                    false,
		`<data name="LoginPassword"><value>Parola</value>`:                                                     false,
		"Task<CancellationToken> Al(List<Token> liste) { return x; }":                                          false,
		`<input type="password" name="password" value="">`:                                                     false,
		`<PackageReference Include="Microsoft.IdentityModel.JsonWebTokens" Version="8.0.1" />`:                 false,
		`<PasswordBox x:Name="Password" Width="200" /><TextBlock Text="{Binding Token}" />`:                    false,
	} {
		if (credentialRule(text) != "") != blocked {
			t.Errorf("%q: %q", text, credentialRule(text))
		}
	}
	// The project copy uses the same rule.
	a := folderFixture(t)
	mustApply(t, os.WriteFile(filepath.Join(a.cwd, "App.props"), []byte("<Project><PropertyGroup><SigningPassword>kedicik99</SigningPassword></PropertyGroup></Project>"), 0600))
	if _, err := sourceText(a.cwd, "App.props"); err == nil || strings.Contains(err.Error(), "kedicik99") {
		t.Fatal(err)
	}
}

func TestShortAndLongFolderNamesAreTheSame(t *testing.T) {
	long := filepath.Join(t.TempDir(), "uzun klasor adi burada")
	mustApply(t, os.MkdirAll(filepath.Join(long, "combined"), 0700))
	from, err := windows.UTF16PtrFromString(long)
	mustApply(t, err)
	buf := make([]uint16, 1024)
	n, err := windows.GetShortPathName(from, &buf[0], uint32(len(buf)))
	mustApply(t, err)
	short := windows.UTF16ToString(buf[:n])
	if short == long {
		t.Skip("kısa ad kapalı")
	}
	full, err := filepath.EvalSymlinks(long)
	mustApply(t, err)
	for _, name := range []string{"combined", "baseline"} { // the second one does not exist
		drop := dropFolder(filepath.Join(short, name))
		for _, dir := range []string{short, full, strings.ToUpper(full)} {
			if got := drop(filepath.Join(dir, name) + `\K.cs(1,1)`); got != `.\K.cs(1,1)` {
				t.Error(name, got)
			}
		}
	}
}
