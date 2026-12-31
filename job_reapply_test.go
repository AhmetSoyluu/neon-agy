package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Three equal blocks. A patch for the first one also fits the second.
func equalBlocks() string {
	return "head\n" + strings.Repeat("x:\n  one\n  two\n  three\n  end\n", 3) + "tail\n"
}

// A new file gets the line ends of the project.
func plainBody(t *testing.T, a *App, name string) string {
	t.Helper()
	return strings.ReplaceAll(bodyOf(t, a.cwd, name), "\r\n", "\n")
}

func addLine(text string) string { return strings.Replace(text, "two\n", "two\n  NEW\n", 1) }

// The next copy leaves out logo.svg, so only that file is added to it. The
// other files are in the copy already and must not count as given up.
func TestCorrectionKeepsAppliedFilesThatItDidNotTouch(t *testing.T) {
	a := folderFixture(t)
	one := madeJob(t, a, "keep.00001", func(dir string) {
		put(t, dir, "index.html", "<h1>oyun</h1>\n")
		put(t, dir, "style.css", "h1 { color: red }\n")
		put(t, dir, "logo.svg", "<svg/>\n")
		put(t, dir, "base.txt", "changed by the first job\n")
	})
	toolCall(t, a, "neon_apply", object{"id": one})
	two := correctJob(t, a, one, "keep.00002", func(dir string) { put(t, dir, "style.css", "h1 { color: blue }\n") })
	r := toolCall(t, a, "neon_apply", object{"id": two})
	if r["applied"] != true || r["restored"] != nil || bodyOf(t, a.cwd, "index.html") != "<h1>oyun</h1>\n" || bodyOf(t, a.cwd, "base.txt") != "changed by the first job\n" || bodyOf(t, a.cwd, "style.css") != "h1 { color: blue }\n" {
		t.Fatal(r, bodyOf(t, a.cwd, "index.html"), bodyOf(t, a.cwd, "base.txt"))
	}
	toolCall(t, a, "neon_apply", object{"id": two, "undo": true})
	if bodyOf(t, a.cwd, "style.css") != "h1 { color: red }\n" || bodyOf(t, a.cwd, "index.html") != "<h1>oyun</h1>\n" {
		t.Fatal("undo went further than the correction")
	}
}

func TestCorrectionAfterAPartialApplyKeepsThatFile(t *testing.T) {
	for _, mode := range []string{"folder", "uncommitted"} {
		t.Run(mode, func(t *testing.T) {
			a := folderFixture(t)
			if mode != "folder" {
				a = gitProject(t, nil)
			}
			put(t, a.cwd, "a.txt", "a\n")
			put(t, a.cwd, "b.txt", "b\n")
			one := submitTest(t, a, toolArgs{Task: "yap", RequestID: "part.0001", PatchOnly: mode == "folder", IncludeUncommitted: mode != "folder", codeArgs: codeArgs{Quick: true}})
			mustApply(t, a.runDelegation(one, func(w *App, _, _ string) (string, error) {
				put(t, w.cwd, "a.txt", "A by neon\n")
				put(t, w.cwd, "b.txt", "B by neon\n")
				return "ok", nil
			}, func(string) error { return nil }))
			toolCall(t, a, "neon_apply", object{"id": one, "files": []string{"a.txt"}})
			two := correctJob(t, a, one, "part.0002", func(dir string) { put(t, dir, "b.txt", "B better\n") })
			r := toolCall(t, a, "neon_apply", object{"id": two})
			if r["applied"] != true || bodyOf(t, a.cwd, "a.txt") != "A by neon\n" || bodyOf(t, a.cwd, "b.txt") != "B better\n" {
				t.Fatal(r, bodyOf(t, a.cwd, "a.txt"), bodyOf(t, a.cwd, "b.txt"))
			}
		})
	}
}

func TestEditedResultIsNotAddedToASecondBlock(t *testing.T) {
	lines := func(a *App) int { return strings.Count(bodyOf(t, a.cwd, "f.txt"), "NEW") }
	edit := func(a *App, from, to string) {
		put(t, a.cwd, "f.txt", strings.Replace(bodyOf(t, a.cwd, "f.txt"), from, to, 1))
	}
	t.Run("same job again", func(t *testing.T) {
		a := folderFixture(t)
		put(t, a.cwd, "f.txt", equalBlocks())
		one := madeJob(t, a, "again.0001", func(dir string) { put(t, dir, "f.txt", addLine(equalBlocks())) })
		toolCall(t, a, "neon_apply", object{"id": one})
		edit(a, "tail", "my tail")
		if r := toolCall(t, a, "neon_apply", object{"id": one}); lines(a) != 1 || r["already_applied"] != true {
			t.Fatal(r, lines(a))
		}
	})
	t.Run("correction of another file", func(t *testing.T) {
		a := gitProject(t, map[string]string{"f.txt": equalBlocks()})
		one := madeJob(t, a, "again.0002", func(dir string) { put(t, dir, "f.txt", addLine(equalBlocks())) })
		toolCall(t, a, "neon_apply", object{"id": one})
		edit(a, "tail", "my tail")
		two := correctJob(t, a, one, "again.0003", func(dir string) { put(t, dir, "other.txt", "o\n") })
		if r := toolCall(t, a, "neon_apply", object{"id": two}); lines(a) != 1 || plainBody(t, a, "other.txt") != "o\n" {
			t.Fatal(r, lines(a))
		}
	})
	t.Run("correction starts from an edited line", func(t *testing.T) {
		a := folderFixture(t)
		put(t, a.cwd, "f.txt", equalBlocks())
		one := madeJob(t, a, "again.0004", func(dir string) { put(t, dir, "f.txt", addLine(equalBlocks())) })
		toolCall(t, a, "neon_apply", object{"id": one})
		edit(a, "NEW", "MY NEW LINE")
		two := submitTest(t, a, toolArgs{Task: "düzelt", RequestID: "again.0005", ID: one})
		err := a.runDelegation(two, func(w *App, _, _ string) (string, error) {
			put(t, w.cwd, "other.txt", "o\n")
			return "ok", nil
		}, func(string) error { return nil })
		if err == nil || !strings.Contains(err.Error(), "f.txt") {
			t.Fatal(err)
		}
	})
}

func TestResumedResultAsksForUndoOfItsDraft(t *testing.T) {
	a := gitProject(t, map[string]string{"a.txt": "1\n2\n3\n", "b.txt": "b\n"})
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "own.00001", MaxCalls: 40})
	plan := `{"tasks":["a"],"files":[["a.txt"]],"models":["neon"]}`
	if a.runDelegation(id, writes(plan, map[string]string{"a.txt": "1\nTWO\n3\n", "b.txt": "B wrong\n"}, approved), func(string) error { return errors.New("kırmızı") }) == nil {
		t.Fatal("expected failure")
	}
	toolCall(t, a, "neon_apply", object{"id": id, "allow_unverified": true})
	mustApply(t, a.resumeDelegation(id, "own.00001b", 0, func(string) error { return nil }))
	asked := 0
	mustApply(t, a.runDelegation(id, func(w *App, role, _ string) (string, error) {
		if role == "review" {
			if asked++; asked == 1 {
				return `{"approved":false,"report":"b.txt yanlış, geri al"}`, nil
			}
			return approved, nil
		}
		put(t, w.cwd, "b.txt", "b\n")
		put(t, w.cwd, "c.txt", "c\n")
		return "ok", nil
	}, func(string) error { return nil }))
	_, err := a.applyJob(toolArgs{ID: id}, ptr(mustView(t, a)))
	if err == nil || !strings.Contains(err.Error(), "b.txt") || !strings.Contains(err.Error(), "undo=true") || plainBody(t, a, "c.txt") == "c\n" {
		t.Fatal(err)
	}
	toolCall(t, a, "neon_apply", object{"id": id, "undo": true})
	r := toolCall(t, a, "neon_apply", object{"id": id})
	if r["applied"] != true || plainBody(t, a, "a.txt") != "1\nTWO\n3\n" || plainBody(t, a, "b.txt") != "b\n" || plainBody(t, a, "c.txt") != "c\n" {
		t.Fatal(r)
	}
}

const waitingTest = `import os, time, unittest

class T(unittest.TestCase):
    def test_a(self):
        os.makedirs("rapor", exist_ok=True)
        with open("rapor/sonuc.txt", "w") as f:
            f.write("test output\\n")
        while os.path.exists(FLAG):
            time.sleep(0.2)
`

func TestStoppedTestsLeaveNoOutputInTheResult(t *testing.T) {
	needTool(t, "python")
	for _, mode := range []string{"git", "folder"} {
		t.Run(mode, func(t *testing.T) {
			flag := filepath.Join(t.TempDir(), "wait")
			mustApply(t, os.WriteFile(flag, nil, 0600))
			body := strings.Replace(waitingTest, "FLAG", fmt.Sprintf("%q", filepath.ToSlash(flag)), 1)
			a := folderFixture(t)
			if mode == "git" {
				a = gitProject(t, map[string]string{"test_a.py": body})
			} else {
				put(t, a.cwd, "test_a.py", body)
			}
			id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "stop.0001", PatchOnly: mode != "git", TestCommand: "python -m unittest", codeArgs: codeArgs{Quick: true}})
			stop := stopWith(t)
			tree := make(chan string, 1)
			go func() {
				combined := filepath.Join(filepath.Dir(<-tree), "combined", "rapor", "sonuc.txt")
				for range 600 {
					if _, err := os.Stat(combined); err == nil {
						break
					}
					time.Sleep(100 * time.Millisecond)
				}
				stop(errors.New("45 dakikalık çalışma süresi doldu"))
			}()
			if a.runDelegation(id, func(w *App, role, _ string) (string, error) {
				if role == "swarm" {
					put(t, w.cwd, "kod.py", "x = 1\n")
					tree <- w.cwd
				}
				return "ok", nil
			}, nil) == nil {
				t.Fatal("a stopped job reported success")
			}
			mustApply(t, os.Remove(flag))
			lifetime = t.Context()
			if files := fmt.Sprint(jobStatus(t, a, id)["files"]); files != "[kod.py]" {
				t.Fatal("draft", files)
			}
			if mode != "git" {
				return
			}
			// A crash during the tests leaves the file and the mark of a run.
			work := filepath.Join(a.root, "swarm", jobOf(t, a, id).Workspace, "combined")
			put(t, work, "rapor/cokme.txt", "test output\n")
			mustApply(t, a.update(id, "", func(t *taskItem) { t.Delegate.Checking = true }))
			mustApply(t, a.resumeDelegation(id, "stop.0001b", 0, func(string) error { return nil }))
			mustApply(t, a.runDelegation(id, func(*App, string, string) (string, error) { return approved, nil }, nil))
			job := jobStatus(t, a, id)
			if fmt.Sprint(job["files"]) != "[kod.py]" || job["test_state"] != "passed" || jobOf(t, a, id).Delegate.Checking {
				t.Fatal(job["files"], job["test_state"])
			}
		})
	}
}

func TestOwnReworkedLineIsNotAddedToASecondBlock(t *testing.T) {
	a := folderFixture(t)
	block := "- name: x\n  a: 1\n  b: 2\n  c: 3\n  d: 4\n  e: 5\n  f: 6\n"
	put(t, a.cwd, "f.txt", block+block+block)
	id := madeJob(t, a, "rework.001", func(dir string) {
		put(t, dir, "f.txt", strings.Replace(bodyOf(t, dir, "f.txt"), "  c: 3\n", "  c: 3\n  NEW\n", 1))
		put(t, dir, "g.txt", "g\n")
	})
	toolCall(t, a, "neon_apply", object{"id": id, "files": []string{"f.txt"}})
	put(t, a.cwd, "f.txt", strings.Replace(bodyOf(t, a.cwd, "f.txt"), "NEW", "NEW # mine", 1))
	if r := toolCall(t, a, "neon_apply", object{"id": id}); r["conflicts"] == nil || strings.Count(bodyOf(t, a.cwd, "f.txt"), "NEW") != 1 {
		t.Fatal(r, bodyOf(t, a.cwd, "f.txt"))
	}
	if r := toolCall(t, a, "neon_apply", object{"id": id, "files": []string{"g.txt"}}); r["applied"] != true {
		t.Fatal(r)
	}
}

func TestCorrectionNamesFilesOfAnUndoneResult(t *testing.T) {
	a := folderFixture(t)
	put(t, a.cwd, "main.css", "a\n")
	one := madeJob(t, a, "undone.001", func(dir string) { put(t, dir, "index.html", "<h1>\n"); put(t, dir, "main.css", "b\n") })
	toolCall(t, a, "neon_apply", object{"id": one})
	two := correctJob(t, a, one, "undone.002", func(dir string) { put(t, dir, "app.js", "x\n") })
	three := correctJob(t, a, two, "undone.003", func(dir string) { put(t, dir, "last.js", "y\n") })
	if r := toolCall(t, a, "neon_apply", object{"id": three, "dry_run": true}); r["missing_from_earlier"] != nil {
		t.Fatal(r)
	}
	toolCall(t, a, "neon_apply", object{"id": one, "undo": true})
	r := toolCall(t, a, "neon_apply", object{"id": three})
	if got := textList(r["missing_from_earlier"]); r["applied"] != true || !strings.Contains(got, one) || !strings.Contains(got, `["index.html","main.css"]`) {
		t.Fatal(r)
	}
	toolCall(t, a, "neon_apply", object{"id": one, "files": []string{"index.html", "main.css"}})
	for name, want := range map[string]string{"index.html": "<h1>\n", "main.css": "b\n", "app.js": "x\n", "last.js": "y\n"} {
		if got := strings.ReplaceAll(bodyOf(t, a.cwd, name), "\r", ""); got != want {
			t.Errorf("%s %q", name, got)
		}
	}
	if r = toolCall(t, a, "neon_apply", object{"id": three}); r["already_applied"] != true || r["missing_from_earlier"] != nil {
		t.Fatal(r)
	}
}

func TestCorrectionNamesFilesWhenBothResultsAreUndone(t *testing.T) {
	a := folderFixture(t)
	one := madeJob(t, a, "both.00001", func(dir string) { put(t, dir, "index.html", "<h1>\n"); put(t, dir, "base.txt", "b\n") })
	toolCall(t, a, "neon_apply", object{"id": one})
	two := correctJob(t, a, one, "both.00002", func(dir string) { put(t, dir, "index.html", "<h2>\n"); put(t, dir, "base.txt", "c\n") })
	toolCall(t, a, "neon_apply", object{"id": two})
	three := correctJob(t, a, two, "both.00003", func(dir string) { put(t, dir, "last.js", "y\n") })
	for _, id := range []string{two, one} {
		toolCall(t, a, "neon_apply", object{"id": id, "undo": true})
		got := textList(toolCall(t, a, "neon_apply", object{"id": three, "dry_run": true})["missing_from_earlier"])
		if !strings.Contains(got, id) || !strings.Contains(got, "index.html") || !strings.Contains(got, "base.txt") {
			t.Fatal(id, got)
		}
	}
}

func TestMovedLineIsNotAddedAgain(t *testing.T) {
	a := folderFixture(t)
	block := "- name: x\n  a: 1\n  b: 2\n  c: 3\n  d: 4\n  e: 5\n  f: 6\n"
	with := strings.Replace(block, "  c: 3\n", "  c: 3\n  NEW\n", 1)
	put(t, a.cwd, "f.txt", block+block+block)
	id := madeJob(t, a, "moved.0001", func(dir string) { put(t, dir, "f.txt", block+with+block); put(t, dir, "g.txt", "g\n") })
	put(t, a.cwd, "f.txt", block+block+block+block)
	toolCall(t, a, "neon_apply", object{"id": id, "files": []string{"f.txt"}})
	put(t, a.cwd, "f.txt", block+block+with+block)
	r := toolCall(t, a, "neon_apply", object{"id": id})
	if n := strings.Count(bodyOf(t, a.cwd, "f.txt"), "NEW"); n != 1 {
		t.Fatal(n, r)
	}
}

func TestCorrectionNamesTheChangeThatStays(t *testing.T) {
	body := "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12\n"
	a := gitProject(t, map[string]string{"a.txt": "a\n", "b.txt": body})
	one := madeJob(t, a, "stays.0001", func(dir string) {
		put(t, dir, "a.txt", "A\n")
		put(t, dir, "b.txt", strings.Replace(body, "2\n", "WRONG\n", 1))
	})
	toolCall(t, a, "neon_apply", object{"id": one})
	put(t, a.cwd, "b.txt", strings.Replace(bodyOf(t, a.cwd, "b.txt"), "11", "mine", 1))
	two := correctJob(t, a, one, "stays.0002", func(dir string) { put(t, dir, "b.txt", body); put(t, dir, "c.txt", "c\n") })
	if r := toolCall(t, a, "neon_apply", object{"id": two}); r["applied"] != true || fmt.Sprint(r["still_from_earlier"]) != "[b.txt]" || !strings.Contains(bodyOf(t, a.cwd, "b.txt"), "mine") {
		t.Fatal(r)
	}
	// Taken back by hand, with an edit of another line or without.
	for _, now := range []string{body, strings.Replace(body, "11", "mine", 1)} {
		put(t, a.cwd, "b.txt", now)
		if r := toolCall(t, a, "neon_apply", object{"id": two}); r["still_from_earlier"] != nil {
			t.Fatal(r)
		}
	}
}

// Text output would join the draft. Binary output would make it impossible.
func TestStoppedDotnetTestsLeaveNoOutputInTheDraft(t *testing.T) {
	bin := t.TempDir()
	source := filepath.Join(bin, "main.go")
	mustApply(t, os.WriteFile(source, []byte(`package main
import ("os"; "time")
func main() {
	os.MkdirAll("TestResults", 0755)
	os.WriteFile("TestResults/run.pdb", []byte("BSJB\x00\x01\x02"), 0644)
	os.WriteFile("TestResults/run.log", []byte("test output\n"), 0644)
	for { if _, e := os.Stat(os.Getenv("NEON_TEST_FLAG")); e != nil { break }; time.Sleep(100*time.Millisecond) }
}`), 0600))
	if out, err := exec.Command("go", "build", "-o", filepath.Join(bin, "dotnet.exe"), source).CombinedOutput(); err != nil {
		t.Skip("go yok", string(out))
	}
	flag := filepath.Join(t.TempDir(), "wait")
	mustApply(t, os.WriteFile(flag, nil, 0600))
	t.Setenv("NEON_TEST_FLAG", flag)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	a := folderFixture(t)
	put(t, a.cwd, "App.csproj", "<Project Sdk=\"Microsoft.NET.Sdk\"></Project>\n")
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "stop.0002", PatchOnly: true, TestCommand: "dotnet test", codeArgs: codeArgs{Quick: true}})
	stop := stopWith(t)
	tree := make(chan string, 1)
	go func() {
		made := filepath.Join(filepath.Dir(<-tree), "combined", "TestResults", "run.log")
		for range 600 {
			if _, err := os.Stat(made); err == nil {
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
		stop(errors.New("45 dakikalık çalışma süresi doldu"))
	}()
	if a.runDelegation(id, func(w *App, role, _ string) (string, error) {
		if role == "swarm" {
			put(t, w.cwd, "K.cs", "class K {}\n")
			tree <- w.cwd
		}
		return "ok", nil
	}, nil) == nil {
		t.Fatal("a stopped job reported success")
	}
	mustApply(t, os.Remove(flag))
	lifetime = t.Context()
	if files := fmt.Sprint(jobStatus(t, a, id)["files"]); files != "[K.cs]" {
		t.Fatal(files, jobOf(t, a, id).Delegate.DraftProblem)
	}
}
