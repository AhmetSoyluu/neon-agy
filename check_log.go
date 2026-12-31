package main

import (
	"cmp"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// checkLog reads the output of one check while it runs. It keeps the names of
// failing tests and of compile, type and lint errors, so two runs compare by
// name and not by their output. An early failure is not lost behind later
// lines, as it would be with only the tail.
type checkLog struct {
	page    uint32 // code page of output that is not UTF-8
	tail    tailLog
	line    []byte
	order   []string
	detail  map[string]string
	current string // the failure that the next lines belong to
	missing map[string]bool
	count   int
	empty   bool // the runner said that it found no tests
	allowed bool // and it counts that as a success
	over    bool // too many failures to compare
	limit   time.Duration
	cause   string // first line that looks like the reason of a crash
	last    string // last line with text

	file     string            // last file heading of jest, eslint or Node
	summary  bool              // inside the closing failure list of Node
	unitText bool              // inside a unittest failure
	sections map[string]string // pytest prints details before the name
	section  string
	goOutput map[string]string

	lastMissing string
	stack       bool              // inside the "Require stack" of Node
	usage       bool              // pytest did not accept its own options
	blocked     map[string]string // test file to the package that it lacks
}

const (
	maxLogLine       = 64 << 10
	maxFailures      = 5000
	maxFailureDetail = 1000
)

var (
	ansiCode      = regexp.MustCompile("\x1b\\[[0-9;?]*[a-zA-Z]")
	positionError = regexp.MustCompile(`^\s*(.*?)(?:\(\d+(?:,\d+)*\)|:\d+:\d+ -)?\s*:?\s*error ([A-Z]+[0-9]+): (.*)$`)
	goError       = regexp.MustCompile(`^(?:vet(?:\.exe)?: )?((?:[A-Za-z]:)?[^\s:][^:]*\.go):\d+(?::\d+)?: (.*)$`)
	goFailure     = regexp.MustCompile(`^\s*--- FAIL: (\S+)`)
	unitFailure   = regexp.MustCompile(`^(?:FAIL|ERROR): (.+)$`)
	unitTotal     = regexp.MustCompile(`^Ran ([0-9]+) tests? in `)
	pytestSection = regexp.MustCompile(`^_{3,} (.+?) _{3,}$`)
	pytestStage   = regexp.MustCompile(`^ERROR (?:collecting|at setup of|at teardown of) `)
	pytestFailure = regexp.MustCompile(`^(?:FAILED|ERROR) (.+?\.py(?:::.*?)?)(?: - .*)?$`)
	pytestTotal   = regexp.MustCompile(`\bin [0-9.]+s\b`)
	pytestPart    = regexp.MustCompile(`([0-9]+) (?:passed|failed)\b`)
	tapFailure    = regexp.MustCompile(`^\s*not ok [0-9]+ - (.+)$`)
	tapSkipped    = regexp.MustCompile(`(?i) # (?:todo|skip)\b`)
	tapPlace      = regexp.MustCompile(`^\s*location: '(.+):[0-9]+:[0-9]+'$`)
	nodeTotal     = regexp.MustCompile(`^(?:#|\x{2139}) tests ([0-9]+)$`)
	nodePlace     = regexp.MustCompile(`^test at (.+):[0-9]+:[0-9]+$`)
	nodeFailure   = regexp.MustCompile(`^\x{2716} (.+?)(?: \([0-9.]+ms\))?$`)
	rustFailure   = regexp.MustCompile(`^(?:test )?(\S.*?) \.\.\. FAILED(?: \(.*\))?$`)
	rustDetail    = regexp.MustCompile(`^---- (.+) stdout ----$`)
	rustTotal     = regexp.MustCompile(`^test result: \S+ ([0-9]+) passed; ([0-9]+) failed`)
	rustError     = regexp.MustCompile(`^error(?:\[(E[0-9]+)\])?: (.+)$`)
	rustPlace     = regexp.MustCompile(`^\s*--> (.+?):[0-9]+:[0-9]+$`)
	vitestFailure = regexp.MustCompile(`^\s*FAIL  (\S.*)$`)
	vitestTotal   = regexp.MustCompile(`^\s*Tests  .*\(([0-9]+)\)$`)
	jestFile      = regexp.MustCompile(`^FAIL (\S+)(?: \(.*\))?$`)
	jestFailure   = regexp.MustCompile(`^\s{1,4}\x{25cf} (.+)$`)
	jestTotal     = regexp.MustCompile(`^Tests: .*?([0-9]+) total$`)
	mochaFailure  = regexp.MustCompile(`^\s{2,}[0-9]+\) (.+?):?$`)
	mochaTotal    = regexp.MustCompile(`^\s+([0-9]+) (?:passing|failing)\b`)
	bunFailure    = regexp.MustCompile(`^\(fail\) (.+?)(?: \[[0-9.]+ms\])?$`)
	bunTotal      = regexp.MustCompile(`^\s+([0-9]+) (?:pass|fail)$`)
	denoTotal     = regexp.MustCompile(`\| ([0-9]+) passed\b.*\| ([0-9]+) failed`)
	mavenTotal    = regexp.MustCompile(`Tests run: ([0-9]+), Failures: [0-9]+, Errors: [0-9]+, Skipped: [0-9]+$`)
	dotnetTest    = regexp.MustCompile(`^\s*[Ff]ailed (\S.*?) [\[(][^\])]*[\])]$`)
	lintFile      = regexp.MustCompile(`^(?:[A-Za-z]:[\\/]|/|\.{0,2}[\\/])?[^\s:*?"<>|][^:*?"<>|]*\.[a-zA-Z]{1,6}$`)
	lintFailure   = regexp.MustCompile(`^\s+[0-9]+:[0-9]+\s+error\s+(\S.*)$`)
	zeroTests     = regexp.MustCompile(`(?i)^(?:no tests ran\b.*|=+ no tests ran\b.*|no test files found\b.*|no tests found\b.*|error: no test specified|"error: no test specified".*|ran 0 tests\b.*|no tests ran\.?)$`)
)

// A missing package or program. The same line can come from a wrong import in
// the change, so the caller compares it with the unchanged copy.
var missingPart = []*regexp.Regexp{
	regexp.MustCompile(`Cannot find (?:package|module) ['"]([^'"]+)['"]`),
	regexp.MustCompile(`Failed to resolve (?:import|entry for package) ['"]([^'"]+)['"]`),
	regexp.MustCompile(`ModuleNotFoundError: No module named ['"]([^'"]+)['"]`),
	regexp.MustCompile(`\bNo module named ['"]?([\w.]+)['"]?`),
	regexp.MustCompile(`no required module provides package ([^\s;:]+)`),
	regexp.MustCompile(`no matching package named .([\w-]+). found`),
	regexp.MustCompile(`can't find crate for .([\w-]+).`),
	regexp.MustCompile(`couldn't find (?:the |an? )?(?:plugin|config) "([^"]+)"`),
}

// A setting of a pytest plugin that is not installed. A program under test may
// print such a line too, so it only counts right after pytest's own usage line.
var missingPlugin = regexp.MustCompile(`: error: unrecognized arguments: (--?[\w-]+)`)

// The command interpreter reports an unknown program in the language of
// Windows, and its letters may arrive in an old code page.
var missingProgram = []*regexp.Regexp{
	regexp.MustCompile(`^'?"?([\w@.\\/:-]+)"?'? is not recognized as `),
	regexp.MustCompile(`^'([\w@.\\/-]+)' i.{1,2} ya da d`),
	regexp.MustCompile(`(?:sh|bash): (?:line [0-9]+: )?([\w@./-]+): (?:command )?not found`),
	regexp.MustCompile("^error: linker [`'\"]?([\\w.-]+)[`'\"]? not found"),
	regexp.MustCompile(`^(Python) was not found`),
}

func (l *checkLog) Write(p []byte) (int, error) {
	for _, c := range p {
		if c == '\n' {
			l.flush()
		} else if len(l.line) < maxLogLine {
			l.line = append(l.line, c)
		}
	}
	return len(p), nil
}

func (l *checkLog) flush() {
	raw := strings.TrimRight(consoleText(l.line, l.page, len(l.line) == maxLogLine), "\r")
	l.line = l.line[:0]
	if strings.HasPrefix(raw, `{"`) && l.goEvent(raw) {
		return
	}
	l.text(ansiCode.ReplaceAllString(raw, ""))
}

// One line of "go test -json".
func (l *checkLog) goEvent(raw string) bool {
	var e struct{ Action, Package, ImportPath, Test, Output string }
	if json.Unmarshal([]byte(raw), &e) != nil || e.Action == "" || e.Package == "" && e.ImportPath == "" {
		return false
	}
	key := e.Package + "." + e.Test
	switch e.Action {
	case "output", "build-output":
		if e.Test == "" {
			for line := range strings.SplitSeq(strings.TrimSuffix(e.Output, "\n"), "\n") {
				l.text(line)
			}
			return true
		}
		line := strings.TrimSpace(e.Output)
		if strings.HasPrefix(line, "=== ") || strings.HasPrefix(line, "--- PASS") || strings.HasPrefix(line, "--- SKIP") {
			return true
		}
		if l.goOutput == nil {
			l.goOutput = map[string]string{}
		}
		if n := len(l.goOutput[key]); n < maxFailureDetail {
			l.goOutput[key] += e.Output[:min(len(e.Output), maxFailureDetail-n)]
		}
		_, _ = l.tail.Write([]byte(e.Output))
	case "pass", "fail", "skip":
		if e.Test == "" {
			if e.Action == "fail" && !slices.ContainsFunc(l.order, func(s string) bool { return strings.HasPrefix(s, e.Package+".") }) {
				l.fail(e.Package, "")
				l.current = ""
			}
			return true
		}
		if !strings.Contains(e.Test, "/") {
			if e.Action != "skip" {
				l.count++
			}
		}
		if e.Action == "fail" {
			l.fail(key, l.goOutput[key])
			l.current = ""
		}
		delete(l.goOutput, key)
	}
	return true
}

func (l *checkLog) fail(name, detail string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return
	}
	if _, old := l.detail[name]; !old {
		if len(l.order) >= maxFailures {
			l.over = true
			return
		}
		if l.detail == nil {
			l.detail = map[string]string{}
		}
		l.order = append(l.order, name)
		l.detail[name] = ""
	}
	l.current = name
	if detail != "" {
		l.add(detail)
	}
}

// A file name that follows the test name makes the name unique.
func (l *checkLog) place(file string) {
	name := l.current
	if name == "" || strings.HasPrefix(name, file+" > ") {
		return
	}
	next := file + " > " + name
	if slash := strings.NewReplacer(`\\`, "/", `\`, "/"); strings.HasSuffix("/"+slash.Replace(file), "/"+slash.Replace(name)) {
		next = file // the whole file failed
	}
	if next == name {
		return
	}
	text := l.detail[name]
	if _, taken := l.detail[next]; taken {
		l.order = slices.DeleteFunc(l.order, func(s string) bool { return s == name })
	} else {
		l.order[slices.Index(l.order, name)] = next
		l.detail[next] = text
	}
	delete(l.detail, name)
	l.current = next
}

func (l *checkLog) add(text string) {
	if l.current == "" {
		return
	}
	old := l.detail[l.current]
	if room := maxFailureDetail - len(old); room > 1 {
		l.detail[l.current] = old + text[:min(len(text), room-1)] + "\n"
	}
}

func (l *checkLog) text(s string) {
	if strings.TrimSpace(s) != "" {
		l.last = s
		if l.cause == "" && causeLine.MatchString(s) {
			l.cause = s
		}
	}
	_, _ = l.tail.Write([]byte(s + "\n"))
	// No pattern needs more of a line than this.
	s = s[:min(len(s), 2000)]
	l.look(s)
	add := func(pattern *regexp.Regexp) bool {
		m := pattern.FindStringSubmatch(s)
		for _, n := range m[min(1, len(m)):] {
			v, _ := strconv.Atoi(n)
			l.count += v
		}
		return m != nil
	}
	for _, total := range []*regexp.Regexp{unitTotal, nodeTotal, rustTotal, vitestTotal, jestTotal, mochaTotal, bunTotal, denoTotal, mavenTotal} {
		if add(total) {
			l.current, l.unitText = "", false
			l.empty = l.empty || l.count == 0
			return
		}
	}
	if zeroTests.MatchString(strings.TrimSpace(s)) {
		l.empty = true
		l.allowed = l.allowed || strings.Contains(s, "exiting with code 0")
	}
	if pytestTotal.MatchString(s) {
		for _, m := range pytestPart.FindAllStringSubmatch(s, -1) {
			n, _ := strconv.Atoi(m[1])
			l.count += n
		}
	}
	first := func(pattern *regexp.Regexp) string {
		if m := pattern.FindStringSubmatch(s); m != nil {
			return m[len(m)-1]
		}
		return ""
	}
	switch {
	case l.unitText && !strings.HasPrefix(s, "====="):
		l.add(s)
		return
	case strings.HasPrefix(s, "====="):
		l.current, l.section, l.unitText = "", "", false
	case first(unitFailure) != "" && !strings.HasPrefix(first(unitFailure), "usage: "):
		l.fail(first(unitFailure), "")
		l.unitText = true
	case first(pytestSection) != "":
		l.section, l.current = pytestStage.ReplaceAllString(first(pytestSection), ""), ""
		if l.sections == nil {
			l.sections = map[string]string{}
		}
	case first(pytestFailure) != "":
		name := first(pytestFailure)
		_, title, node := strings.Cut(name, "::")
		if title = strings.ReplaceAll(title, "::", "."); !node {
			title = name
		}
		text := l.sections[title]
		if text == "" {
			text = s
		}
		l.section = ""
		l.fail(name, text)
		l.current = ""
	case l.section != "":
		if old := l.sections[l.section]; len(old) < maxFailureDetail && len(l.sections) < maxFailures {
			l.sections[l.section] = old + s[:min(len(s), maxFailureDetail-len(old))] + "\n"
		}
	case first(tapFailure) != "":
		name := first(tapFailure)
		if tapSkipped.MatchString(name) {
			l.current = ""
			return
		}
		l.fail(strings.ReplaceAll(name, `\\`, `\`), "")
	case first(tapPlace) != "" && l.current != "":
		l.place(strings.ReplaceAll(first(tapPlace), `\\`, `\`))
	case strings.HasPrefix(s, "\u2716 failing tests:"):
		l.summary = true
	case first(nodePlace) != "":
		l.file, l.current = first(nodePlace), ""
	case first(nodeFailure) != "":
		if l.current = ""; l.summary {
			l.fail(first(nodeFailure), "")
			if l.file != "" {
				l.place(l.file)
			}
		}
	case first(rustFailure) != "":
		l.fail(first(rustFailure), "")
		l.current = ""
	case first(rustDetail) != "":
		l.fail(first(rustDetail), "")
	case s == "failures:":
		l.current = ""
	case rustError.MatchString(s):
		m := rustError.FindStringSubmatch(s)
		if l.current = ""; strings.HasPrefix(m[2], "could not compile") || strings.HasPrefix(m[2], "test failed") || strings.HasPrefix(m[2], "aborting due") {
			return
		}
		l.fail(strings.TrimSpace(m[1]+" "+m[2]), s)
	case first(rustPlace) != "" && l.current != "":
		l.add(s)
		l.place(first(rustPlace))
	case first(vitestFailure) != "":
		l.fail(first(vitestFailure), "")
	case first(jestFile) != "":
		l.file, l.current = first(jestFile), ""
	case first(jestFailure) != "":
		if l.current = ""; !strings.HasPrefix(first(jestFailure), "Console") {
			l.fail(first(jestFailure), "")
			if l.file != "" {
				l.place(l.file)
			}
		}
	case first(bunFailure) != "":
		l.fail(first(bunFailure), "")
		l.current = ""
	case first(dotnetTest) != "":
		l.fail(first(dotnetTest), "")
	case strings.Contains(s, "error ") && positionError.MatchString(s):
		m := positionError.FindStringSubmatch(s)
		l.fail(m[1]+": "+m[2]+" "+m[3], s)
		l.current = ""
	case goError.MatchString(s):
		m := goError.FindStringSubmatch(s)
		l.fail(m[1]+": "+m[2], s)
		l.current = ""
	case first(goFailure) != "":
		l.fail(first(goFailure), "")
	case first(lintFailure) != "" && l.file != "":
		l.fail(l.file+": "+strings.Join(strings.Fields(first(lintFailure)), " "), l.file+s)
		l.current = ""
	case first(mochaFailure) != "":
		l.fail(first(mochaFailure), "")
	case l.current != "":
		l.add(s)
	case lintFile.MatchString(s):
		l.file = s
	}
}

// Node prints the reason before it names the failed file. Tie both together.
func (l *checkLog) block(file string) {
	file = strings.Trim(strings.ReplaceAll(strings.TrimSpace(file), `\\`, `\`), "'\"")
	if l.blocked == nil {
		l.blocked = map[string]string{}
	}
	if len(l.blocked) < maxFailures {
		l.blocked[file] = l.lastMissing
	}
}

func (l *checkLog) look(s string) {
	line := strings.TrimPrefix(s, "# ")
	switch {
	case line == "Require stack:":
		l.stack = l.lastMissing != ""
		return
	case l.stack && strings.HasPrefix(line, "- "):
		l.block(line[2:])
		return
	}
	l.stack = false
	if m := missingPlugin.FindStringSubmatch(s); m != nil && l.usage && l.count == 0 {
		if l.missing == nil {
			l.missing = map[string]bool{}
		}
		l.missing[m[1]] = true
	}
	l.usage = strings.HasPrefix(s, "ERROR: usage: ")
	for _, group := range [][]*regexp.Regexp{missingPart, missingProgram} {
		for _, pattern := range group {
			if m := pattern.FindStringSubmatch(s); m != nil {
				if l.missing == nil {
					l.missing = map[string]bool{}
				}
				if len(l.missing) < 200 {
					l.missing[m[1]] = true
				}
				l.lastMissing = m[1]
				if _, file, ok := strings.Cut(s, " imported from "); ok {
					l.block(file)
				}
				return
			}
		}
	}
	if strings.Contains(s, "t seem to have been installed - running an install there might help") {
		if l.missing == nil {
			l.missing = map[string]bool{}
		}
		l.missing["node_modules"] = true
	}
	if strings.Contains(s, "Network access disabled by the environment") {
		if l.missing == nil {
			l.missing = map[string]bool{}
		}
		l.missing["packageManager alanındaki sürüm"] = true // Corepack may not download it
	}
}

// failures and absent drop the run folder, so two runs compare.
var causeLine = regexp.MustCompile(`(?i)^\s*(panic|fatal|error|hata|uncaught|unhandled|[\w.]*(error|exception))\b.*[:!]`)

// reason quotes the line that says why a tool stopped, or else its last one.
func (l *checkLog) reason(folders ...string) string {
	line := cmp.Or(l.cause, l.last)
	for _, dir := range folders {
		if dir != "" {
			line = dropFolder(dir)(line)
		}
	}
	// A cut secret would no longer look like one, so check the whole line.
	if line == "" || hasSecret(line) || credentialRule(line) != "" || emailRE.MatchString(line) {
		return ""
	}
	return " Çıktıdan: " + short(line, 200)
}

func (l *checkLog) failures(root string) ([]string, map[string]string) {
	drop := dropFolder(root)
	details := map[string]string{}
	relative := func(s string) string {
		return strings.ReplaceAll(strings.ReplaceAll(drop(s), `\`, "/"), "./", "")
	}
	blocked := map[string]string{}
	for file, name := range l.blocked {
		blocked[relative(file)] = drop(name)
	}
	var names []string
	for _, name := range l.order {
		plain := relative(name)
		if _, old := details[plain]; !old {
			names = append(names, plain)
		}
		details[plain] += drop(l.detail[name])
		file, _, _ := strings.Cut(plain, " > ")
		for path, name := range blocked {
			// A runner in a subfolder names files from there.
			if strings.HasSuffix("/"+path, "/"+file) {
				details[plain] += "Eksik: " + name + "\n"
			}
		}
	}
	return names, details
}

func (l *checkLog) absent(root string) map[string]bool {
	drop := dropFolder(root)
	out := map[string]bool{}
	for name := range l.missing {
		out[drop(name)] = true
	}
	return out
}
