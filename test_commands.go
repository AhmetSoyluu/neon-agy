package main

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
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
func pythonTests(dir string) ([]string, error) {
	raw, e := gitOutput(dir, "", nil, 16<<20, "ls-files", "-z")
	if e != nil {
		return nil, e
	}
	var paths []string
	for _, p := range strings.Split(string(raw), "\x00") {
		if strings.HasSuffix(p, ".py") && mapIsTest(p) && mapAllowed(p) && filepath.IsLocal(p) && !strings.Contains("/"+p, "/-") && unredirected(filepath.Join(dir, p)) {
			name := filepath.Base(p)
			if strings.HasPrefix(name, "test") || strings.HasSuffix(name, "_test.py") {
				paths = append(paths, p)
			}
		}
	}
	return paths, nil
}

func unittestChecks(dir string, paths []string) []checkCmd {
	if len(paths) == 0 {
		return nil
	}
	if allRootTests(paths) {
		return []checkCmd{{Dir: dir, Argv: append([]string{"python", "-m", "unittest"}, paths...), Files: len(paths), Part: true}}
	}
	return directoryChecks(dir, paths)
}

var (
	pytestImport = regexp.MustCompile(`(?m)^\s*(?:import|from)\s+pytest\b`)
	pytestTest   = regexp.MustCompile(`(?m)^(?:async\s+)?def\s+(test[\pL\pN_]*)\s*\(\s*(\S)`)
	pytestClass  = regexp.MustCompile(`(?m)^class\s+Test[\pL\pN_]*\s*(?:\(\s*(?:object)?\s*\)\s*)?:`)
	scriptStart  = regexp.MustCompile(`(?m)^if\s+__name__\s*==`)
	unittestCase = regexp.MustCompile(`(?m)^\s*class\s.*TestCase`)
	pytestLimit  = regexp.MustCompile(`testpaths|norecursedirs|--ignore|--deselect|collect_ignore|python_files`)
)

func readTest(dir, p string) []byte {
	path := filepath.Join(dir, p)
	if st, err := os.Stat(path); err != nil || st.Size() > 2<<20 {
		return nil
	}
	text, _ := os.ReadFile(path)
	return text
}

// needsPytest tells that unittest would miss tests in this file. pytest reads
// the classes of unittest too.
func needsPytest(text []byte) bool {
	imported, cases := pytestImport.Match(text), unittestCase.Match(text)
	plain := pytestClass.Match(text)
	// A script or a helper may have a function test_speed(url) that is no test.
	strict := !imported && (cases || scriptStart.Match(text))
	for _, m := range pytestTest.FindAllSubmatch(text, -1) {
		plain = plain || string(m[1]) != "test_suite" && (!strict || m[2][0] == ')')
	}
	return plain || imported && (!cases || bytes.Contains(text, []byte("fixture")))
}

// limitsPytest tells that the settings of a folder may keep pytest from a file.
func limitsPytest(dir string) bool {
	return slices.ContainsFunc(append([]string{"conftest.py"}, pytestSettings...), func(name string) bool {
		return pytestLimit.Match(readTest(dir, name))
	})
}

// pytest takes a file with another name only if a setting or the command says so.
func pytestFinds(p string) bool {
	name := filepath.Base(p)
	return strings.HasPrefix(name, "test_") || strings.HasSuffix(name, "_test.py")
}

// pythonCommands completes the detected commands. Each test file gets the runner
// that can read it. A folder with pytest settings runs as a whole.
func (c *checker) pythonCommands(detected []checkCmd) ([]checkCmd, error) {
	tests, err := pythonTests(c.dir)
	if err != nil {
		return nil, err
	}
	below := func(dir, p string) bool {
		rel, e := filepath.Rel(dir, filepath.Join(c.dir, p))
		return e == nil && filepath.IsLocal(rel)
	}
	runs := func(cmd checkCmd, tool string) bool {
		return cmd.Argv[0] == "python" && len(cmd.Argv) > 2 && cmd.Argv[2] == tool
	}
	for _, cmd := range detected {
		if !runs(cmd, "pytest") {
			continue
		}
		limited := limitsPytest(cmd.Dir)
		tests = slices.DeleteFunc(tests, func(p string) bool {
			if !below(cmd.Dir, p) {
				return false
			}
			// In a subfolder the files that pytest leaves out run on their own.
			text := readTest(c.dir, p)
			left := !pytestFinds(p) || limited && !needsPytest(text)
			return cmd.Dir == c.dir || !left || !bytes.Contains(text, []byte("class ")) && !pytestTest.Match(text)
		})
	}
	var out []checkCmd
	suites := map[string]bool{} // folders with a detected unittest command
	for _, cmd := range detected {
		if runs(cmd, "unittest") && slices.ContainsFunc(tests, func(p string) bool { return below(cmd.Dir, p) }) {
			rel, _ := filepath.Rel(c.dir, cmd.Dir)
			suites[rel] = true
			continue
		}
		out = append(out, cmd)
	}
	plain, special := map[string][]string{}, map[[2]string][]string{}
	for _, p := range tests {
		pytest := needsPytest(readTest(c.dir, p))
		home := c.pythonHome(p, pytest, suites)
		rel, _ := filepath.Rel(home, p)
		if rel = filepath.ToSlash(rel); pytest {
			// Equal names in two folders would stop a common run.
			key := [2]string{home, filepath.Dir(p)}
			special[key] = append(special[key], rel)
		} else {
			plain[home] = append(plain[home], rel)
		}
	}
	for _, home := range slices.Sorted(maps.Keys(plain)) {
		out = append(out, unittestChecks(filepath.Join(c.dir, home), plain[home])...)
	}
	for _, key := range slices.SortedFunc(maps.Keys(special), func(a, b [2]string) int { return slices.Compare(a[:], b[:]) }) {
		for files := range slices.Chunk(special[key], 100) { // Windows limits the length of a command
			out = append(out, checkCmd{Dir: filepath.Join(c.dir, key[0]), Argv: append([]string{"python", "-m", "pytest", "-q"}, files...), Files: len(files), Part: true})
		}
	}
	return out, nil
}

var pytestSettings = []string{"pyproject.toml", "pytest.ini", ".pytest.ini", "tox.ini", "setup.cfg", "setup.py"}

// pythonHome is the folder from which the tests of a file start: for pytest that
// of its own virtual environment or settings, or else the root.
func (c *checker) pythonHome(p string, pytest bool, suites map[string]bool) string {
	for r := filepath.Dir(p); r != "."; r = filepath.Dir(r) {
		if suites[r] || pytest && ownPython(c.project, r) != "" {
			return r
		}
		if name := strings.ToLower(filepath.Base(r)); !pytest || name == "tests" || name == "test" {
			continue
		}
		for _, name := range pytestSettings {
			if st, err := os.Stat(filepath.Join(c.dir, r, name)); err == nil && st.Mode().IsRegular() {
				return r
			}
		}
	}
	return "."
}

// withoutPytest lets unittest try the same files. lost tells that it could read
// none of the tests in one of them.
func (c *checker) withoutPytest(cmd checkCmd) (more []checkCmd, lost bool, err error) {
	var tests []string
	if cmd.Files > 0 {
		tests = slices.Clone(cmd.Argv[len(cmd.Argv)-cmd.Files:])
	} else if tests, err = pythonTests(cmd.Dir); c.explicit == "" && cmd.Dir != c.dir {
		// The others have a command of their own.
		tests = slices.DeleteFunc(tests, func(p string) bool { return !pytestFinds(p) })
	}
	tests = slices.DeleteFunc(tests, func(p string) bool {
		text := readTest(cmd.Dir, p)
		unread := needsPytest(text) && !unittestCase.Match(text)
		lost = lost || unread
		return unread
	})
	return unittestChecks(cmd.Dir, tests), lost, err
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
		cmds = append(cmds, checkCmd{Dir: dir, Argv: []string{"python", "-m", "unittest", "discover", "-s", filepath.Dir(p), "-p", name}, Part: true})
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
		// The packages of a subfolder are only found from there.
		home := "."
		for r := filepath.Dir(p); r != "."; r = filepath.Dir(r) {
			if st, e := os.Stat(filepath.Join(dir, r, "package.json")); e == nil && st.Mode().IsRegular() {
				home = r
				break
			}
		}
		rel, _ := filepath.Rel(home, p)
		commands = append(commands, checkCmd{Dir: filepath.Join(dir, home), Argv: []string{"node", "--test", "--test-reporter=tap", filepath.ToSlash(rel)}})
	}
	return commands, nil
}
