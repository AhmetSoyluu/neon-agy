package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func commitAll(t *testing.T, dir string) {
	t.Helper()
	mustApply(t, runGit(dir, "add", "-A"))
	mustApply(t, runGit(dir, "commit", "-qm", "x"))
}

func reviewFixture(t *testing.T) *App {
	t.Helper()
	a := gitFixture(t)
	allowDelegate(t, a)
	return a
}

// replies returns an agent that gives these answers in turn, then the last.
func replies(list ...string) swarmAgent {
	n := 0
	return func(*App, string, string) (string, error) {
		n++
		return list[min(n, len(list))-1], nil
	}
}

func syncReview(t *testing.T, a *App, agent swarmAgent) (map[string]any, string) {
	t.Helper()
	var m rpcMessage
	m.Params.Name = "neon_review"
	m.Params.Arguments.Project = a.project
	text, err := a.callToolWith(m, nil, agent)
	mustApply(t, err)
	var out map[string]any
	mustApply(t, json.Unmarshal([]byte(text), &out))
	return out, text
}

func lineOf(f *reviewFinding, diff []byte) {
	var m patchLines
	f.locate(m.read(diff))
}

func TestReviewNeverTurnsANoIntoAYes(t *testing.T) {
	a := reviewFixture(t)
	diff := newFilePatch("a.txt", []byte("one\n"))
	yes := `{"approved":true,"report":"ok","findings":[]}`
	for name, list := range map[string][]string{
		"no reason":       {`{"approved":false,"report":"","findings":[]}`, yes},
		"no inside text":  {`Karar: {"approved":false,"report":"bozuk"} bitti`, yes},
		"never a reason":  {`{"approved":false,"report":"","findings":[]}`},
		"serious finding": {`{"approved":true,"report":"ok","findings":[{"file":"a.txt","quote":"one","severity":"high","problem":"veri kaybı","fix":"x"}]}`},
	} {
		r, err := a.reviewAll("g", diff, replies(list...))
		if err != nil || r.Approved == nil || *r.Approved || r.Report == "" {
			t.Error(name, err, fmt.Sprintf("%+v", r))
		}
	}
	for name, reply := range map[string]string{
		"no report":   `{"approved":true}`,
		"no decision": `{"report":"ok","findings":[]}`,
		"two answers": `{"approved":false,"report":"x","findings":[]}` + yes,
		"cut":         `{"approved":true,"report":"ok","findings":[{"file":"a`,
	} {
		if r, _ := a.reviewAll("g", diff, replies(reply)); r.Approved != nil && *r.Approved {
			t.Error(name, "approved")
		}
	}
	// A low remark does not turn an approval over.
	r, err := a.reviewAll("g", diff, replies(`{"approved":true,"report":"ok","findings":[{"file":"a.txt","quote":"one","severity":"low","problem":"p","fix":"x"}]}`))
	if err != nil || r.Approved == nil || !*r.Approved {
		t.Error(err, r)
	}
}

func TestReviewFindingFieldsAreClosedAndClean(t *testing.T) {
	a := reviewFixture(t)
	diff := newFilePatch("a.txt", []byte("mail ali@example.com now\n"))
	r, err := a.reviewAll("g", diff, replies(`{"approved":false,"report":"Yazan ali@example.com","findings":[`+
		`{"file":"a.txt","quote":"mail ali@example.com now","severity":"CRITICAL","problem":"Parola: kedicik99 düz metin","fix":"kaldır"},`+
		`{"file":"b/a.txt","quote":"+mail ali@example.com now","severity":"low","problem":"küçük","fix":"x"}]}`))
	mustApply(t, err)
	raw, err := marshalReply(r)
	mustApply(t, err)
	if len(r.Findings) != 2 || strings.Contains(raw, "example.com") || strings.Contains(raw, "kedicik99") {
		t.Fatal(raw)
	}
	mustApply(t, checkMCPReport(raw, r.Report))
	if f := r.Findings[0]; f.Severity != "high" || f.Line != 1 || f.Fix != "kaldır" {
		t.Fatal(f)
	}
	if f := r.Findings[1]; f.File != "a.txt" || f.Line != 1 {
		t.Fatal(f)
	}
}

func TestFindingLinesForEveryPatchShape(t *testing.T) {
	git := func(body string) string { return "diff --git a/x.go b/x.go\n--- a/x.go\n+++ b/x.go\n" + body }
	for _, tc := range []struct {
		name, diff, file, quote string
		line                    int
	}{
		{"plain", git("@@ -10,2 +20,3 @@ func f() {\n one\n+two\n three\n"), "x.go", "+two", 21},
		{"one line hunk", git("@@ -1 +1 @@\n-old\n+new\n"), "x.go", "new", 1},
		{"second hunk", git("@@ -1,2 +1 @@\n one\n-two\n@@ -90,1 +89,2 @@\n nine\n+ten\n"), "b/x.go", "ten", 90},
		{"space in name", "diff --git a/a b.go b/a b.go\n--- a/a b.go\t\n+++ b/a b.go\t\n@@ -0,0 +1 @@\n+new\n", "a b.go", "new", 1},
		{"quoted name", "diff --git \"a/\\303\\266.go\" \"b/\\303\\266.go\"\n--- \"a/\\303\\266.go\"\n+++ \"b/\\303\\266.go\"\n@@ -0,0 +1 @@\n+new\n", "ö.go", "new", 1},
		{"no Git header", "--- a/x.go\n+++ b/x.go\n@@ -1 +1 @@\n-a\n+b\n--- a/y.go\n+++ b/y.go\n@@ -5 +5,2 @@\n c\n+second\n", "y.go", "second", 6},
		{"no Git header, first file", "--- a/x.go\n+++ b/x.go\n@@ -1 +1 @@\n-a\n+b\n--- a/y.go\n+++ b/y.go\n@@ -5 +5,2 @@\n c\n+second\n", "x.go", "second", 0},
		{"bare context line", git("@@ -1,3 +1,4 @@\n one\n\n+two\n three\n"), "x.go", "two", 3},
		{"line that looks like a header", git("@@ -1,2 +1,2 @@\n-- a/q\n+++ b/q\n end\n"), "x.go", "end", 2},
		{"windows line ends", git("@@ -1 +1,2 @@\r\n one\r\n+two\r\n"), "x.go", "two", 2},
		{"no newline at the end", git("@@ -1 +1,2 @@\n-one\n\\ No newline at end of file\n+one\n+two\n\\ No newline at end of file\n"), "x.go", "two", 2},
		{"plus signs of the line", git("@@ -0,0 +1,2 @@\n+a\n+++i;\n"), "x.go", "++i;", 2},
		{"marker and plus signs", git("@@ -0,0 +1,2 @@\n+a\n+++i;\n"), "x.go", "+++i;", 2},
		{"deleted line", git("@@ -1,2 +1 @@\n-gone\n one\n"), "x.go", "-gone", 0},
		{"deleted here, kept elsewhere", git("@@ -1,2 +1 @@\n-mu.Lock()\n one\n@@ -9 +8,2 @@\n nine\n+mu.Lock()\n"), "x.go", "mu.Lock()", 0},
		{"twice", git("@@ -0,0 +1,2 @@\n+return nil\n+return nil\n"), "x.go", "return nil", 0},
		{"whole line before part of a line", git("@@ -0,0 +1,2 @@\n+call(first, second)()\n+call(first, second)\n"), "x.go", "call(first, second)", 2},
		{"other file", git("@@ -0,0 +1 @@\n+new\n"), "z.go", "new", 0},
	} {
		f := reviewFinding{File: tc.file, Quote: tc.quote}
		lineOf(&f, []byte(tc.diff))
		if f.Line != tc.line || f.Verified != (tc.line > 0) {
			t.Errorf("%s: line %d, verified %v, want %d", tc.name, f.Line, f.Verified, tc.line)
		}
	}
}

// A hunk larger than one part goes on in the next part without an @@ line.
func TestFindingLinesGoOnInALaterPart(t *testing.T) {
	a := reviewFixture(t)
	var body strings.Builder
	for i := range 6000 {
		fmt.Fprintf(&body, "row number %d\n", i+1)
	}
	diff := newFilePatch("a.txt", []byte(body.String()))
	if len(reviewChunks("g", diff)) < 2 {
		t.Fatal("the sample fits one part")
	}
	r, err := a.reviewAll("g", diff, replies(`{"approved":false,"report":"r","findings":[{"file":"a.txt","quote":"row number 5999","severity":"high","problem":"p","fix":"f"}]}`))
	mustApply(t, err)
	found := false
	for _, f := range r.Findings {
		found = found || f.Line == 5999 && f.Verified
		if f.Verified && f.Line != 5999 {
			t.Error(f)
		}
	}
	if !found {
		t.Fatal(r.Findings)
	}
}

// reviewChunks measures the shorter prompt of the coding loop and keeps 500
// units free. The longer text of a review with findings must fit in there.
func TestFindingsPromptFitsTheSpareRoom(t *testing.T) {
	retry := "\n\nÖnceki yanıtın kullanılamadı: denetçi geçerli JSON raporu vermedi (100000 bayt). Yalnız tek bir JSON nesnesi döndür."
	if n := commandUnits(findingsPrompt("g", nil, 99, 99)+retry) - commandUnits(reviewPrompt("g", nil)); n > 500 {
		t.Fatal(n)
	}
}

func TestReviewReadsTrackedNamesAsWritten(t *testing.T) {
	a := reviewFixture(t)
	put(t, a.cwd, "şöyle böyle.txt", "bir\niki\n")
	commitAll(t, a.cwd)
	// A user's own diff settings change the headers.
	mustApply(t, runGit(a.cwd, "config", "diff.noprefix", "true"))
	put(t, a.cwd, "şöyle böyle.txt", "bir\nÜÇ\n")
	diff, _, err := a.reviewRequest(toolArgs{})
	mustApply(t, err)
	f := reviewFinding{File: "şöyle böyle.txt", Quote: "ÜÇ"}
	if lineOf(&f, diff); f.Line != 2 || !strings.Contains(string(diff), "b/şöyle böyle.txt") {
		t.Fatal(f, string(diff))
	}
}

// Files the reviewer cannot read must not stop the review of the rest, and
// text among them must keep the change from being approved.
func TestReviewNamesWhatItCouldNotRead(t *testing.T) {
	yes := `{"approved":true,"report":"ok","findings":[]}`
	picture := "\x89PNG\r\n\x1a\n\x00\x00\x00"
	turkish := "// \xfe\xf0\xfd\nint x = 1;\n" // Windows-1254
	for _, tc := range []struct {
		name     string
		prepare  func(*testing.T, *App)
		reason   string
		approved bool
	}{
		{"tracked picture", func(t *testing.T, a *App) {
			put(t, a.cwd, "logo.png", picture)
			commitAll(t, a.cwd)
			put(t, a.cwd, "logo.png", picture+"\x01")
		}, "binary", true},
		{"new picture", func(t *testing.T, a *App) { put(t, a.cwd, "logo.png", picture) }, "binary", true},
		{"tracked text in another encoding", func(t *testing.T, a *App) {
			put(t, a.cwd, "eski.cs", turkish)
			commitAll(t, a.cwd)
			put(t, a.cwd, "eski.cs", turkish+"x = 2;\n")
		}, "other_encoding", false},
		{"new text in another encoding", func(t *testing.T, a *App) { put(t, a.cwd, "eski.cs", turkish) }, "other_encoding", false},
		{"new UTF-16 text", func(t *testing.T, a *App) { put(t, a.cwd, "eski.cs", "\xff\xfei\x00n\x00t\x00") }, "other_encoding", false},
		{"new file with a secret", func(t *testing.T, a *App) { put(t, a.cwd, "ayar.txt", "parola = kedicik99\n") }, "unsafe_content", false},
		{"submodule", func(t *testing.T, a *App) {
			sub := filepath.Join(a.cwd, "alt")
			put(t, sub, "f.txt", "1\n")
			mustApply(t, runGit(sub, "init", "-q"))
			commitAll(t, sub)
			commitAll(t, a.cwd)
			put(t, sub, "f.txt", "2\n")
			commitAll(t, sub)
		}, "submodule", false},
		{"repository inside", func(t *testing.T, a *App) {
			sub := filepath.Join(a.cwd, "alt")
			put(t, sub, "f.txt", "1\n")
			mustApply(t, runGit(sub, "init", "-q"))
			commitAll(t, sub)
		}, "nested_repository", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := reviewFixture(t)
			tc.prepare(t, a)
			put(t, a.cwd, "base.txt", "changed\n")
			var prompt string
			out, text := syncReview(t, a, func(_ *App, _, p string) (string, error) { prompt = p; return yes, nil })
			if !strings.Contains(prompt, "+changed") {
				t.Fatal("the readable change was not reviewed", text)
			}
			groups, _ := out["skipped_by_reason"].(map[string]any)
			if len(groups) != 1 || groups[tc.reason] == nil {
				t.Error(text)
			}
			if (out["approved"] == true) != tc.approved || out["complete"] != tc.approved {
				t.Error(text)
			}
		})
	}
}

func TestPatchFileWithASubmoduleIsNotApproved(t *testing.T) {
	a := reviewFixture(t)
	module := "diff --git a/alt b/alt\nindex eaf3347..13574e7 160000\n--- a/alt\n+++ b/alt\n@@ -1 +1 @@\n-Subproject commit eaf3347c5b83d043d10e9e11acfd06082d75e9cf\n+Subproject commit 13574e7dc98b2700795a569264550fb2ff3b086b\n"
	for _, text := range []string{module, strings.ReplaceAll(module, "\n", "\r\n")} {
		put(t, a.cwd, "is.patch", text+string(newFilePatch("new.txt", []byte("one\n"))))
		diff, skips, err := a.reviewRequest(toolArgs{PatchFile: "is.patch", AllowUpload: true})
		mustApply(t, err)
		if skips["submodule"].Count != 1 || unread(skips) != 1 || !strings.Contains(string(diff), "+one") || strings.Contains(string(diff), "Subproject") {
			t.Error(skips, string(diff))
		}
	}
}

func TestFolderReviewDoesNotNameProtectedFolders(t *testing.T) {
	a := folderFixture(t)
	for _, side := range []string{"eski", "yeni"} {
		put(t, a.cwd, side+"/a.txt", side+"\n")
		put(t, a.cwd, side+"/.ssh/config", "x\n")
		put(t, a.cwd, side+"/node_modules/x.js", "x\n")
	}
	_, skips, err := a.reviewRequest(toolArgs{BeforeDir: "eski", AfterDir: "yeni", AllowUpload: true})
	mustApply(t, err)
	if g := skips["folder_not_compared"]; g.Count != 2 || fmt.Sprint(g.Files) != "[node_modules/]" {
		t.Fatal(skips)
	}
}

// Code in a folder such as .github that nobody read withdraws an approval.
// Pictures, caches and build output are only listed.
func TestFolderReviewCountsHiddenCode(t *testing.T) {
	a := folderFixture(t)
	look := func(paths ...string) (map[string]skipGroup, int) {
		t.Helper()
		set, err := compilePaths(paths)
		mustApply(t, err)
		_, skips, err := a.compareFolders("eski", "yeni", set)
		mustApply(t, err)
		return skips, unread(skips)
	}
	reset := func() {
		t.Helper()
		for _, side := range []string{"eski", "yeni"} {
			mustApply(t, os.RemoveAll(filepath.Join(a.cwd, side)))
			put(t, a.cwd, side+"/a.txt", side+"\n")
			put(t, a.cwd, side+"/.github/workflows/ci.yml", "on: push\n")
			put(t, a.cwd, side+"/.parcel-cache/data.mdb", side)
			put(t, a.cwd, side+"/bin/x.dll", side)
		}
	}
	for _, c := range []struct {
		name, body string
		paths      []string
		want       int
		reason     string
	}{
		{"", "", nil, 0, "folder_not_compared"},
		{".github/workflows/ci.yml", "on: push\nrun: x\n", nil, 1, "folder_changed"},
		{".github/workflows/ci.yml", "", nil, 1, "folder_changed"},
		{".github/workflows/ci.yml", "x\n", []string{"a.txt"}, 0, "folder_not_compared"},
		{".github/actions/build/action.yml", "run: x\n", nil, 1, "folder_changed"},
		{".husky/bin/x.sh", "x\n", nil, 1, "folder_changed"},
		{".github/assets/ekran.png", "\x89PNG\r\n\x1a\n\x00\x00", nil, 0, "binary"},
		{strings.Repeat("uzun-klasor-adi/", 15) + "a.js", "x\n", nil, 1, "folder_changed"},
		{".github/actions/a/node_modules/x.js", "x\n", nil, 1, "folder_changed"},
		{".github/.git/x", "x\n", nil, 0, "folder_not_compared"},
	} {
		reset()
		if c.name != "" && c.body == "" {
			mustApply(t, os.Remove(filepath.Join(a.cwd, "yeni", c.name)))
		} else if c.name != "" {
			put(t, a.cwd, "yeni/"+c.name, c.body)
		}
		if skips, n := look(c.paths...); n != c.want || skips[c.reason].Count == 0 {
			t.Errorf("%s %v: %d %v", c.name, c.paths, n, skips)
		}
	}
	reset()
	for i := range 1001 {
		for _, side := range []string{"eski", "yeni"} {
			put(t, a.cwd, fmt.Sprintf("%s/.vscode/%d.txt", side, i), "x")
		}
	}
	if skips, n := look(); n != 1 || skips["not_compared"].Count != 1 {
		t.Error("a folder over the limit was not counted", skips)
	}
}

// A link outside the asked paths may still lead to the wanted files.
func TestFolderReviewReportsLinkedFolders(t *testing.T) {
	a := folderFixture(t)
	put(t, a.cwd, "dis/a.js", "x\n")
	for _, side := range []string{"eski", "yeni"} {
		put(t, a.cwd, side+"/a.txt", side+"\n")
		mustApply(t, ensureJunction(filepath.Join(a.cwd, "dis"), filepath.Join(a.cwd, side, "ayni")))
	}
	set, err := compilePaths([]string{"src/a.js"})
	mustApply(t, err)
	look := func(want int) {
		t.Helper()
		_, skips, err := a.compareFolders("eski", "yeni", set)
		mustApply(t, err)
		if unread(skips) != want || skips["folder_not_compared"].Count != 1 {
			t.Fatal(want, skips)
		}
	}
	look(0)
	mustApply(t, ensureJunction(filepath.Join(a.cwd, "dis"), filepath.Join(a.cwd, "yeni", "src")))
	look(1)
}

func TestLargeNewPictureDoesNotWithdrawTheApproval(t *testing.T) {
	a := reviewFixture(t)
	put(t, a.cwd, "buyuk.png", "\x89PNG\r\n\x1a\n\x00\x00"+strings.Repeat("\x00\x01\xfe", 1<<20))
	_, skips, err := a.reviewRequest(toolArgs{})
	mustApply(t, err)
	if unread(skips) != 0 || skips["binary"].Count != 1 {
		t.Fatal(skips)
	}
	put(t, a.cwd, "buyuk.txt", strings.Repeat("satir\n", 1<<19))
	if _, skips, err = a.reviewRequest(toolArgs{}); err != nil || unread(skips) != 1 {
		t.Fatal(skips, err)
	}
}

func TestUnreadCodeIsToldFromBinaryData(t *testing.T) {
	image := "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x01\x00"
	wide := func(s string) string {
		var b strings.Builder
		for _, r := range s {
			b.WriteString(string([]byte{byte(r), 0}))
		}
		return b.String()
	}
	files := map[string]struct {
		body   string
		binary bool
	}{
		"a.png": {image, true}, "level0": {"\x00\x00\x11\x02\x00\x03abc\x00\x04\x05", true}, "seg.ts": {"G@\x00\x10\x00\x00\xb0\r\x00\x01\xc1\x00", true}, "bos.dat": {"\x00\x00\x00", true},
		"x.command": {"echo calisti\n\x00", false}, "e.ts": {"//\x00\x01\x02\x03\nlet a = 1\n", false}, "go.mod": {image, false}, "tema.mod": {image, true}, "Dockerfile": {image, false}, "app.rc": {"\xff\xfe" + wide("IDD_X DIALOG\n"), false}, "b.ps1": {wide("Write-Host 1\n"), false}, "c.py": {image, false}, "unit1.pas": {"// \xfe\xf0\xfd\nprocedure CheckLogin;\n", false}, "d.tscn": {"[gd_scene]\n\x00", false},
	}
	for name, f := range files {
		for _, mode := range []string{"added", "changed", "deleted"} {
			t.Run(name+" "+mode, func(t *testing.T) {
				t.Parallel()
				want := map[bool]int{true: 0, false: 1}[f.binary]
				a, b := reviewFixture(t), folderFixture(t)
				put(t, b.cwd, "eski/a.txt", "1\n")
				put(t, b.cwd, "yeni/a.txt", "2\n")
				if mode != "added" {
					put(t, a.cwd, name, f.body)
					put(t, b.cwd, "eski/"+name, f.body)
					mustApply(t, runGitInput(a.cwd, nil, "add", "."))
					mustApply(t, runGitInput(a.cwd, nil, "commit", "-qm", "x"))
				}
				switch mode {
				case "deleted":
					mustApply(t, os.Remove(filepath.Join(a.cwd, name)))
				case "changed":
					put(t, a.cwd, name, f.body+f.body)
					put(t, b.cwd, "yeni/"+name, f.body+f.body)
				default:
					put(t, a.cwd, name, f.body)
					put(t, b.cwd, "yeni/"+name, f.body)
				}
				_, skips, err := a.reviewRequest(toolArgs{})
				mustApply(t, err)
				if unread(skips) != want {
					t.Error("git", skips)
				}
				_, skips, err = b.compareFolders("eski", "yeni", pathSet{})
				mustApply(t, err)
				if unread(skips) != want {
					t.Error("folders", skips)
				}
			})
		}
	}
}

func TestReviewAcceptsTextAboutBinaryFiles(t *testing.T) {
	a := reviewFixture(t)
	put(t, a.cwd, "base.txt", "Binary files are not shown\nGIT binary patch\n")
	if _, _, err := a.reviewRequest(toolArgs{}); err != nil {
		t.Fatal(err)
	}
}

func TestFolderReviewReportsWhatItLeftOut(t *testing.T) {
	a := folderFixture(t)
	for side, value := range map[string]string{"eski sürüm": "1", "yeni": "2"} {
		put(t, a.cwd, side+"/a.txt", value+"\n")
		put(t, a.cwd, side+"/ayar.ini", "x="+value+"\n")
		put(t, a.cwd, side+"/token_reader.go", "package x // "+value+"\n")
		put(t, a.cwd, side+"/logo.png", "\x89PNG\x00"+value)
		put(t, a.cwd, side+"/same.ini", "x=1\n")
	}
	put(t, a.cwd, "yeni/only.ini", "x=1\n")
	diff, skips, err := a.compareFolders("eski sürüm", "yeni", pathSet{})
	mustApply(t, err)
	if g := skips["unsupported"]; g.Count != 2 || fmt.Sprint(g.Files) != "[ayar.ini only.ini]" {
		t.Error(skips)
	}
	if g := skips["protected"]; g.Count != 1 || len(g.Files) != 0 {
		t.Error(skips)
	}
	if g := skips["binary"]; g.Count != 1 {
		t.Error(skips)
	}
	// A finding must name a file that the caller can open.
	f := reviewFinding{File: "yeni/a.txt", Quote: "2"}
	if lineOf(&f, diff); f.Line != 1 {
		t.Error(f, string(diff))
	}
}

func TestDiffOfAnUnfinishedJobIsNotVerified(t *testing.T) {
	a := reviewFixture(t)
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "early.001", MaxCalls: 6})
	plan := `{"tasks":["a"],"files":[["part-1.txt"]],"models":["neon"]}`
	looked := false
	mustApply(t, a.runDelegation(id, writes(plan, map[string]string{"part-1.txt": "x\n", "base.txt": "y\n"}, approved), func(dir string) error {
		if text, err := callArgs(a, "neon_task_diff", toolArgs{ID: id}); err == nil {
			looked = true
			if !strings.Contains(text, `"verified":false`) || !strings.Contains(text, "draft_reason") {
				t.Error("unchecked work was called verified", text)
			}
		}
		return verifyCombined(dir)
	}))
	if !looked {
		t.Fatal("the unfinished result was not readable")
	}
	if r := toolCall(t, a, "neon_task_diff", object{"id": id}); r["verified"] != true {
		t.Fatal(r)
	}
}

// A draft is newer than a verified patch that could not be delivered. Every
// tool must show the same one.
func TestDiffShowsTheSamePatchAsApply(t *testing.T) {
	a := reviewFixture(t)
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "same.0001", MaxCalls: 6})
	mustApply(t, a.update(id, "", func(x *taskItem) { x.Phase = "başarısız"; x.Delegate.Draft = "test geçmedi" }))
	mustApply(t, savePrivate(a.patchFile(id), verifiedPatch{Patch: newFilePatch("a.txt", []byte("old\n")), Files: []string{"a.txt"}}))
	mustApply(t, savePrivate(a.draftFile(id), verifiedPatch{Patch: newFilePatch("a.txt", []byte("draft\n")), Files: []string{"a.txt"}}))
	for _, args := range []object{{"id": id}, {"id": id, "file": "a.txt"}} {
		if r := toolCall(t, a, "neon_task_diff", args); r["verified"] != false || r["draft_reason"] != "test geçmedi" || !strings.Contains(fmt.Sprint(r["patch"]), "+draft") {
			t.Error(args, r)
		}
	}
}

func TestTaskDetailAgreesWithWait(t *testing.T) {
	a := reviewFixture(t)
	plan := `{"tasks":["a"],"files":[["part-1.txt"]],"models":["neon"]}`
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "detail.01", MaxCalls: 6})
	mustApply(t, a.runDelegation(id, writes(plan, map[string]string{"part-1.txt": "x\n"}, approved), verifyCombined))
	same := func(names ...string) map[string]any {
		t.Helper()
		wait, detail := jobStatus(t, a, id), toolCall(t, a, "neon_task_detail", object{"id": id})
		for _, name := range names {
			if fmt.Sprint(wait[name]) != fmt.Sprint(detail[name]) {
				t.Errorf("%s: wait %v, detail %v", name, wait[name], detail[name])
			}
		}
		return detail
	}
	if d := same("success", "commit", "reviewed", "tests_passed"); d["success"] != true || d["goal"] != "yap" {
		t.Fatal(d)
	}
	mustApply(t, runGit(a.project, "update-ref", "-d", "refs/heads/neon/"+id))
	if d := same("success", "error"); d["success"] != false {
		t.Fatal(d)
	}

	a = folderFixture(t)
	id = submitTest(t, a, toolArgs{Task: "yap", RequestID: "detail.02", PatchOnly: true, MaxCalls: 6})
	mustApply(t, a.runDelegation(id, writes(plan, map[string]string{"part-1.txt": "x\n"}, approved), verifyCombined))
	mustApply(t, os.Remove(a.patchFile(id)))
	if d := same("success", "patch_available", "patch_expired"); d["patch_available"] != false {
		t.Fatal(d)
	}

	id = submitTest(t, a, toolArgs{Task: "yap", RequestID: "detail.03", PatchOnly: true, MaxCalls: 6})
	if a.runDelegation(id, writes(plan, map[string]string{"part-1.txt": "y\n"}, approved), func(string) error { return errors.New("bozuk") }) == nil {
		t.Fatal("expected a failure")
	}
	if d := same("success", "unverified_patch", "draft_reason", "files"); d["unverified_patch"] != true {
		t.Fatal(d)
	}
}

func TestPrivateTextStaysOutOfJobReplies(t *testing.T) {
	a := reviewFixture(t)
	id := submitTest(t, a, toolArgs{Task: "ali@example.com adresini formdan kaldır", RequestID: "quiet.001"})
	mustApply(t, a.update(id, "", func(x *taskItem) {
		x.Phase = "başarısız"
		x.Delegate.DraftProblem = "Taslak saklanmadı: allowed_paths kapsamı dışında dosya: ali@example.com.txt"
	}))
	// A job typed in the panel never left this computer.
	local, err := a.addTask("yerel iş")
	mustApply(t, err)
	mustApply(t, a.update(local, "", func(x *taskItem) {
		x.Phase, x.Error, x.Summary = "başarısız", "parola=kedicik99", "yazan ali@example.com"
		x.Specialists = []specialistRun{{Role: "Test", Error: "ali@example.com", Summary: "parola=kedicik99"}}
	}))
	for _, job := range []string{id, local} {
		for _, tool := range []string{"neon_task_detail", "neon_status"} {
			text, err := callArgs(a, tool, toolArgs{ID: job})
			mustApply(t, err)
			for _, private := range []string{"example.com", "kedicik99", "yerel iş"} {
				if strings.Contains(text, private) {
					t.Error(tool, "leaked", private, text)
				}
			}
		}
	}
	if d := toolCall(t, a, "neon_task_detail", object{"id": id}); d["goal"] != "[email] adresini formdan kaldır" {
		t.Error(d["goal"])
	}
	if job := jobStatus(t, a, id); strings.Contains(fmt.Sprint(job), "example.com") || job["draft_problem"] == nil {
		t.Error(job)
	}
}

func TestReviewJobShowsItsDecision(t *testing.T) {
	a := reviewFixture(t)
	put(t, a.cwd, "base.txt", strings.Repeat("some words on one line\n", 4000))
	id := submitTest(t, a, toolArgs{Mode: "review", Task: "incele", RequestID: "decide.01", MaxCalls: 1})
	mustApply(t, a.runDelegation(id, replies(`{"approved":true,"report":"ok","findings":[]}`), nil))
	text, err := a.waitDelegation(id, 0, true)
	mustApply(t, err)
	if !strings.Contains(text, `"approved":null`) || !strings.Contains(text, `"review_complete":false`) {
		t.Fatal(text)
	}
	put(t, a.cwd, "base.txt", "x\n")
	id = submitTest(t, a, toolArgs{Mode: "review", Task: "incele", RequestID: "decide.02", MaxCalls: 4})
	mustApply(t, a.runDelegation(id, replies(`{"approved":false,"report":"r","findings":[{"file":"base.txt","quote":"x","severity":"high","problem":"p","fix":"f"}]}`), nil))
	if job := jobStatus(t, a, id); job["approved"] != false || job["review_complete"] != true || job["findings_count"] != float64(1) {
		t.Fatal(job)
	}
	// A review stored by 6.3.5 has neither list nor completeness.
	mustApply(t, a.update(id, "", func(x *taskItem) { x.Delegate.Report = `{"approved":true,"report":"ok"}` }))
	if job := jobStatus(t, a, id); job["approved"] != true || job["review_complete"] != nil {
		t.Fatal(job)
	}
}

func TestOnlyUnreadableChangesExplainThemselves(t *testing.T) {
	a := reviewFixture(t)
	put(t, a.cwd, "logo.png", "\x89PNG\x00")
	out, text := syncReview(t, a, func(*App, string, string) (string, error) { t.Error("nothing to read"); return "", nil })
	if out["approved"] != nil || out["report"] == "" || out["skipped_by_reason"] == nil {
		t.Fatal(text)
	}
}

func TestReviewToolIsDescribedAsItWorks(t *testing.T) {
	for _, tool := range mcpTools() {
		props := tool["inputSchema"].(object)["properties"].(object)
		switch tool["name"] {
		case "neon_review":
			text := tool["description"].(string)
			for _, want := range []string{"new files", "findings", "approved", "null"} {
				if !strings.Contains(text, want) {
					t.Error("neon_review does not mention", want)
				}
			}
			for _, name := range []string{"base", "before_dir", "after_dir", "patch_file", "background"} {
				if props[name].(object)["description"] == nil {
					t.Error("no description for", name)
				}
			}
		case "neon_task_diff":
			if !strings.Contains(tool["description"].(string), "verified") {
				t.Error("neon_task_diff does not explain verified")
			}
		}
	}
	a := reviewFixture(t)
	caps := toolCall(t, a, "neon_capabilities", object{})
	if caps["default_code_call_limit"] != float64(defaultCodeCalls) || caps["default_quick_call_limit"] != float64(defaultQuickCalls) || !strings.Contains(fmt.Sprint(caps["workflows"]), "neon_apply") {
		t.Error(caps)
	}
}

// The files change again in a repair. A test result from before that says
// nothing about the draft that is left when the repair breaks off.
func TestDraftDoesNotCarryAnOldTestResult(t *testing.T) {
	a := folderFixture(t)
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "stale.001", PatchOnly: true, MaxCalls: 9})
	plan := `{"tasks":["a"],"files":[["part-1.txt"]],"models":["neon"]}`
	err := a.runDelegation(id, func(w *App, role, prompt string) (string, error) {
		body := "tested\n"
		if role == "repair" {
			body = "not tested\n"
		}
		text, e := writes(plan, map[string]string{"part-1.txt": body}, `{"approved":false,"report":"eksik"}`)(w, role, prompt)
		if role == "repair" {
			e = errors.New("bağlantı koptu")
		}
		return text, e
	}, func(string) error {
		return a.update(id, "", func(x *taskItem) { x.Delegate.TestState, x.Delegate.TestCount = "passed", 3 })
	})
	if err == nil {
		t.Fatal("expected a failure")
	}
	diff := toolCall(t, a, "neon_task_diff", object{"id": id})
	if !strings.Contains(fmt.Sprint(diff["patch"]), "+not tested") {
		t.Fatal(diff)
	}
	if job := jobStatus(t, a, id); job["tests_passed"] != false || job["test_state"] == "passed" || job["test_count"] != float64(0) {
		t.Fatal(job)
	}
	r := toolCall(t, a, "neon_apply", object{"id": id, "allow_unverified": true, "dry_run": true})
	if r["tests_passed"] != false || r["unverified"] != true {
		t.Fatal(r)
	}
}

func TestJobListKnowsABranchThatIsGone(t *testing.T) {
	a := reviewFixture(t)
	plan := `{"tasks":["a"],"files":[["part-1.txt"]],"models":["neon"]}`
	id := submitTest(t, a, toolArgs{Task: "yap", RequestID: "gone.0001", MaxCalls: 6})
	mustApply(t, a.runDelegation(id, writes(plan, map[string]string{"part-1.txt": "x\n"}, approved), verifyCombined))
	for _, want := range []bool{true, false} {
		list := toolCall(t, a, "neon_status", object{})["jobs"].([]any)
		if got := list[0].(map[string]any)["success"]; got != want {
			t.Errorf("success %v, want %v", got, want)
		}
		if want {
			mustApply(t, runGit(a.project, "update-ref", "-d", "refs/heads/neon/"+id))
		}
	}
}

func TestEveryReviewPartHasToAgree(t *testing.T) {
	a := reviewFixture(t)
	diff := newFilePatch("a.txt", []byte(strings.Repeat("a line of text to fill the part\n", 1500)))
	parts := len(reviewChunks("g", diff))
	if parts < 2 {
		t.Fatal("one part only")
	}
	for no := range parts {
		n := 0
		r, err := a.reviewAll("g", diff, func(*App, string, string) (string, error) {
			n++
			return fmt.Sprintf(`{"approved":%v,"report":"r","findings":[]}`, n-1 != no), nil
		})
		mustApply(t, err)
		if !r.Complete || r.Approved == nil || *r.Approved {
			t.Errorf("part %d said no: %+v", no+1, r)
		}
	}
}

func TestReviewCountsAChangedProtectedFile(t *testing.T) {
	a := reviewFixture(t)
	put(t, a.cwd, "auth.json", "{}\n")
	put(t, a.cwd, "a.txt", "one\n")
	commitAll(t, a.cwd)
	put(t, a.cwd, "auth.json", "{\"x\":1}\n")
	put(t, a.cwd, "a.txt", "two\n")
	diff, skips, err := a.reviewRequest(toolArgs{})
	mustApply(t, err)
	if g := skips["protected"]; g.Count != 1 || len(g.Files) != 0 || unread(skips) != 1 || strings.Contains(string(diff), "auth") {
		t.Fatal(skips, string(diff))
	}
}

// A very long line is cut between two parts. Its rest can look like a line.
func TestLineNumbersSurviveACutLine(t *testing.T) {
	const head = "diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n"
	var m patchLines
	m.read([]byte(head + "@@ -0,0 +1,3 @@\n+a long"))
	rows := m.read([]byte(head + " line\n+two\n+three\n"))
	f := reviewFinding{File: "a.txt", Quote: "three"}
	if f.locate(rows); f.Line != 3 {
		t.Fatal(f, rows)
	}
}
