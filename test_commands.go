package main

import (
	"os"
	"path/filepath"
	"strings"
)

type verification struct {
	state, note string
	count       int
	commands    []string
	before      []string // failed in the unchanged copy too
	fresh       []string // fails only with the change
	deps        string   // "project" if packages of the user's folder were used
}

// Use the map's test naming rules on the index including the worker patch.
// Keep discovery inside each test directory, without importing unrelated files.
func pythonChecks(dir string) ([]checkCmd, error) {
	raw, e := gitOutput(dir, "", nil, 16<<20, "ls-files", "-z")
	if e != nil {
		return nil, e
	}
	var paths []string
	for _, p := range strings.Split(string(raw), "\x00") {
		if strings.HasSuffix(p, ".py") && mapIsTest(p) && mapAllowed(p) && filepath.IsLocal(p) && !strings.HasPrefix(filepath.Base(p), "-") && unredirected(filepath.Join(dir, p)) {
			name := filepath.Base(p)
			if strings.HasPrefix(name, "test") || strings.HasSuffix(name, "_test.py") {
				paths = append(paths, p)
			}
		}
	}
	if len(paths) == 0 {
		return nil, nil
	}
	if allRootTests(paths) {
		return []checkCmd{{Dir: dir, Argv: append([]string{"python", "-m", "unittest"}, paths...)}}, nil
	}
	return directoryChecks(dir, paths), nil
}
func allRootTests(paths []string) bool {
	for _, p := range paths {
		if filepath.Dir(p) != "." {
			return false
		}
	}
	return true
}
func directoryChecks(dir string, paths []string) []checkCmd {
	var cmds []checkCmd
	for _, p := range paths {
		name := filepath.Base(p)
		if !strings.HasSuffix(name, ".py") || !mapIsTest(p) || !mapAllowed(p) || !filepath.IsLocal(p) || (!strings.HasPrefix(name, "test") && !strings.HasSuffix(name, "_test.py")) || !unredirected(filepath.Join(dir, p)) {
			continue
		}
		cmds = append(cmds, checkCmd{Dir: dir, Argv: []string{"python", "-m", "unittest", "discover", "-s", filepath.Dir(p), "-p", name}})
	}
	return cmds
}

func standaloneNodeTests(dir string) ([]checkCmd, error) {
	raw, e := gitOutput(dir, "", nil, 16<<20, "ls-files", "-z", "--", "*.js", "*.mjs", "*.cjs")
	if e != nil {
		return nil, e
	}
	var commands []checkCmd
	for _, p := range strings.Split(string(raw), "\x00") {
		path := filepath.Join(dir, p)
		if !mapAllowed(p) || !mapIsTest(p) || strings.HasPrefix(p, "-") || !unredirected(path) {
			continue
		}
		if st, e := os.Stat(path); e != nil || !st.Mode().IsRegular() || st.Size() > 2<<20 {
			continue
		}
		buf, e := os.ReadFile(path)
		if e != nil || !strings.Contains(string(buf), "node:test") {
			continue
		}
		commands = append(commands, checkCmd{Dir: dir, Argv: []string{"node", "--test", "--test-reporter=tap", p}})
	}
	return commands, nil
}
