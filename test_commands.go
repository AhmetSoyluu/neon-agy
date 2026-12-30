package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type verification struct {
	state, note string
	count       int
	commands    []string
}

var safeTestArg = regexp.MustCompile("^[a-zA-Z0-9._/=-]+$")

func explicitTest(command string) ([]string, error) {
	invalid := errors.New("test_command desteklenen bir test komutu olmalı, örneğin python -m unittest, python -m pytest -q, go test ./..., npm test, node --test, cargo test veya dotnet test (dotnet test için yalnız --nologo eklenebilir)")
	v := strings.Fields(command)
	if len(v) == 0 || len(command) > 512 || strings.ContainsAny(command, "\r\n") {
		return nil, invalid
	}
	for _, arg := range v {
		if !safeTestArg.MatchString(arg) || strings.HasPrefix(arg, "/") || strings.Contains("/"+arg+"/", "/../") || strings.Contains(arg, "=") {
			return nil, invalid
		}
	}
	name := strings.Join(v, " ")
	switch name {
	case "go test ./...", "go test", "go test -v ./...", "npm test", "npm run test", "pnpm test", "yarn test", "cargo test", "node --test", "dotnet test", "dotnet test --nologo":
		return v, nil
	}
	if v[0] == "pytest" {
		v = append([]string{"python", "-m"}, v...)
	}
	if len(v) < 3 || (v[0] != "python" && v[0] != "python3" && v[0] != "py") || v[1] != "-m" || (v[2] != "unittest" && v[2] != "pytest") {
		return nil, invalid
	}
	for _, a := range v[3:] {
		if strings.HasPrefix(a, "-") && (a != "-q" && a != "-v" && a != "-s" && a != "-x" && a != "--verbose") {
			return nil, invalid
		}
	}
	return v, nil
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
		return []checkCmd{{dir, append([]string{"python", "-m", "unittest"}, paths...)}}, nil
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
		cmds = append(cmds, checkCmd{dir, []string{"python", "-m", "unittest", "discover", "-s", filepath.Dir(p), "-p", name}})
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
		commands = append(commands, checkCmd{dir, []string{"node", "--test", "--test-reporter=tap", p}})
	}
	return commands, nil
}

var tapCount = regexp.MustCompile("(?m)^# tests ([0-9]+)")
var runCount = regexp.MustCompile("(?m)^Ran ([0-9]+) tests? in ")
var pytestCount = regexp.MustCompile("([0-9]+) passed")

func countedTests(pattern *regexp.Regexp, out string) int {
	m := pattern.FindStringSubmatch(out)
	if len(m) != 2 {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}
func testCommands(dir, profile, explicit string) ([]checkCmd, error) {
	if explicit != "" {
		argv, e := explicitTest(explicit)
		if e != nil {
			return nil, e
		}
		return []checkCmd{{dir, argv}}, nil
	}
	detected, e := detectChecksWithProfile(dir, profile, exec.LookPath)
	if e != nil {
		return nil, e
	}
	fallback, e := pythonChecks(dir)
	if e != nil {
		return nil, e
	}
	var result []checkCmd
	covered := false
	for _, c := range detected {
		if c.Argv[0] == "python" && c.Dir == dir {
			if c.Argv[2] == "pytest" {
				covered = true
			}
			if c.Argv[2] == "unittest" && len(fallback) > 0 {
				continue
			}
		}
		result = append(result, c)
	}
	if !covered {
		result = append(result, fallback...)
	}
	// An unconfigured Node project may still contain built-in node:test
	// suites. Do not guess an external runner for Jest/Vitest scripts.
	if len(detected) == 0 {
		tests, err := standaloneNodeTests(dir)
		if err != nil {
			return nil, err
		}
		result = append(result, tests...)
	}
	return result, nil
}

func verifyCommands(dir, profile, explicit string) (verification, error) {
	return verifyCommandsWith(dir, profile, explicit, false, nil)
}
func verifyCommandsWith(dir, profile, explicit string, leftOut bool, baseline func(checkCmd) (*dotnetLog, string)) (verification, error) {
	result := verification{state: "not_found", commands: []string{}}
	cmds, e := testCommands(dir, profile, explicit)
	if e != nil {
		if errors.Is(e, exec.ErrNotFound) || errors.Is(e, os.ErrNotExist) {
			result.state = "env_error"
			result.note = "Test aracı bulunamadı"
			return result, nil
		}
		result.state = "failed"
		return result, e
	}
	noTests, missingPytest := false, false
	for len(cmds) > 0 {
		cmd := cmds[0]
		cmds = cmds[1:]
		name := strings.Join(cmd.Argv, " ")
		result.commands = append(result.commands, name)
		var tail tailLog
		var build dotnetLog
		var out io.Writer = &tail
		dotnet := strings.HasPrefix(name, "dotnet test")
		if dotnet {
			out = &build
		}
		err := runCheckList([]checkCmd{cmd}, out)
		if dotnet {
			build.flush()
			tail = build.tail
		}
		log := string(tail)
		unittest := strings.Contains(name, " -m unittest")
		pytest := strings.Contains(name, " -m pytest")
		if pytest && err != nil && strings.Contains(log, "No module named pytest") {
			fallback, x := pythonChecks(cmd.Dir)
			if x == nil && len(fallback) > 0 {
				missingPytest = true
				result.note = "pytest kurulu değil, unittest denendi"
				cmds = append(fallback, cmds...)
				continue
			}
		}
		if err != nil && (errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) || strings.Contains(log, "No module named ") || strings.Contains(log, "ModuleNotFoundError:") || strings.Contains(log, "is not recognized as an internal or external command")) {
			result.state = "env_error"
			result.note = "Test aracı veya bağımlılık eksik. Testler doğrulanmadı."
			continue
		}
		if err != nil && dotnet && !errors.Is(err, context.Canceled) {
			var again func() (*dotnetLog, string)
			if baseline != nil {
				again = func() (*dotnetLog, string) { return baseline(cmd) }
			}
			build.timedOut = errors.Is(err, errCheckTimeout)
			if note := build.setupProblem(dir, leftOut, again); note != "" {
				result.state = "env_error"
				result.note = note
				continue
			}
			// Exit code 8 means "no tests". A test process that crashed early
			// prints the same summary with another code.
			var exit *exec.ExitError
			if build.empty && !build.failed && len(build.errors) == 0 && errors.As(err, &exit) && exit.ExitCode() == 8 {
				noTests = true
				continue
			}
		}
		count := countedTests(runCount, log) + countedTests(pytestCount, log) + countedTests(tapCount, log)
		if dotnet {
			count += build.tests()
		}
		result.count += count
		if (strings.HasPrefix(name, "node --test") && strings.Contains(log, "# tests 0")) || (unittest && strings.Contains(log, "Ran 0 tests")) || (pytest && strings.Contains(log, "no tests ran")) || strings.Contains(log, "[no test files]") && !strings.Contains(log, "ok  ") {
			noTests = true
			continue
		}
		if err != nil {
			result.state = "failed"
			// Relative paths are enough for a repair. A long folder name would
			// look like a key and hide the error line.
			return result, fmt.Errorf("%w %s", err, strings.ReplaceAll(log, filepath.Clean(dir), "."))
		}
		if (unittest || pytest || dotnet) && count == 0 {
			noTests = true
			continue
		}
		if result.state != "env_error" {
			result.state = "passed"
		}
	}
	if result.state != "env_error" && noTests {
		result.state = "not_found"
	}
	if missingPytest && result.state == "not_found" {
		result.state = "env_error"
		result.note = "pytest eksik ve alternatif unittest test çalıştıramadı"
	}
	if result.state == "not_found" && result.note == "" {
		result.note = "Çalıştırılabilir test bulunamadı"
	}
	return result, nil
}

func (a *App) delegatedChecks(profile string) func(string) error {
	seen := map[string]*dotnetLog{}
	return func(dir string) error {
		var before map[string]bool
		leftOut := false
		if a.flow.delegation.PatchOnly {
			err := ignoreDotnetOutput(dir)
			if err == nil {
				before, err = untrackedFiles(dir)
			}
			if err != nil {
				return err
			}
			// With nothing left out, a compile error is the code's own.
			if t, e := a.view(); e == nil {
				if item := t.find(a.flow.id); item != nil && item.Delegate != nil && item.Delegate.Skipped > 0 {
					leftOut = true
				}
			}
		}
		outcome, err := verifyCommandsWith(dir, profile, a.flow.delegation.TestCommand, leftOut, a.dotnetBaseline(dir, seen))
		if before != nil && slices.ContainsFunc(outcome.commands, func(c string) bool { return strings.HasPrefix(c, "dotnet ") }) {
			if e := ignoreNewFiles(dir, before); e != nil {
				return e
			}
		}
		a.flow.checkState = outcome.state
		e := a.update(a.flow.id, "", func(t *taskItem) {
			d := t.Delegate
			d.TestState = outcome.state
			d.Checks = outcome.commands
			d.TestCount = outcome.count
			d.TestNote = outcome.note
		})
		if e != nil {
			return e
		}
		return err
	}
}
