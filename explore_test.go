package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestExploreRanksAndChecksLocalLines(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "src", "logic")
	mustApply(t, os.MkdirAll(dir, 0700))
	for i := 0; i < 235; i++ {
		mustApply(t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("s%d.go", i)), []byte("package example"), 0600))
	}
	for name, body := range map[string]string{"z.go": "package example\r\nfunc PricingDelta() int {return 9}\r\n", "danger.go": "token=abc000", ".env": "text", "secrets.go": "not for upload"} {
		mustApply(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0600))
	}
	inv, e := indexSources([]string{root}, []string{"src"})
	mustApply(t, e)
	rows := inv.pick("Where is PricingDelta?", searchPlan{}, nil)
	skipped := append(slices.Clone(inv.Skips["secret"]), inv.Skips["protected"]...)
	if len(rows) == 0 || rows[0].Name != "src/logic/z.go" || !slices.Contains(skipped, "src/logic/danger.go") || !slices.Contains(skipped, "src/logic/.env") {
		t.Fatal(rows, skipped)
	}
	quotes := []evidence{{File: "document-01", Start: 2, End: 2, Quote: "func PricingDelta() int {return 9}"}, {File: "document-01", Start: 1, End: 1, Quote: "false", Verified: true}}
	mustApply(t, verifyEvidence([]string{root}, rows, quotes))
	if !quotes[0].Verified || quotes[1].Verified {
		t.Fatal(quotes)
	}
	for _, p := range []string{"../outside", "D:/other", `\\host\share`, ".git", "dir/../other", "src:stream"} {
		if _, e := compilePaths([]string{p}); e == nil {
			t.Fatal(p)
		}
	}
	for _, p := range []string{"src/**/*.go", "src/logic/*.go", "**/*.go", "src", "src/**", "src/logic/z.go"} {
		set, e := compilePaths([]string{p})
		if e != nil || !set.matches(rows[0].Name) {
			t.Fatal(p, e)
		}
	}
	mustApply(t, os.WriteFile(filepath.Join(dir, "z.go"), []byte("changed"), 0600))
	if e := verifyEvidence([]string{root}, rows, quotes); e == nil || !strings.Contains(e.Error(), "değişti") {
		t.Fatal(e)
	}
}

func TestExploreScopeExcludesUnrelatedAndDuplicateRoots(t *testing.T) {
	roots, patterns := scopeRoots([]string{"app/core/mod*/part_??.py", "app/core/mod05/part_02.py", "docs/readme.md"})
	if len(roots) != 2 || !slices.Contains(roots, "app/core") || !slices.Contains(roots, "docs/readme.md") {
		t.Fatal(roots)
	}
	for name, want := range map[string]bool{"app/core/mod05": true, "app/core/mod05/unrelated": false, "app/core/more": false, "other": false} {
		if relevantDir(patterns, name) != want {
			t.Errorf("directory %q wanted %t", name, want)
		}
	}
	root := t.TempDir()
	for _, name := range []string{"app/core/mod05/part_02.py", "app/core/mod05/b.py", "app/core/mod05/part_01.txt", "app/core/mod05/nested/part_03.py", "app/core/mod05/build/part_04.py", "app/core/mod05/yedek-2026/part_05.py", "app/core/mod05/node_modules/x.py", "app/core/mod05/private-repo/.git/config", "app/core/mod05/private-repo/x.py", "app/other/test.py"} {
		p := filepath.Join(root, name)
		mustApply(t, os.MkdirAll(filepath.Dir(p), 0700))
		mustApply(t, os.WriteFile(p, []byte("def example(): pass\n"), 0600))
	}
	for _, tc := range []struct {
		paths []string
		total int
	}{
		{[]string{"app/core/mod*/part_??.py", "app/core/mod05/part_02.py"}, 1},
		{[]string{"app/core/**/*.py", "app/core/mod05/**"}, 4},
		{[]string{"app/core/mod05/node_modules/x.py", "app/core/mod05/private-repo/x.py", "app/core/mod05/yedek-2026"}, 0},
		{[]string{"app/core/mod05", "app/core/mod05/*"}, 4},
	} {
		inv, err := indexSources([]string{root}, tc.paths)
		mustApply(t, err)
		if inv.Total != tc.total || len(inv.Files) != tc.total {
			t.Errorf("%v matched %d/%d, expected %d", tc.paths, len(inv.Files), inv.Total, tc.total)
		}
	}
}
