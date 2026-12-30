package main

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	dotnetError   = regexp.MustCompile(`\berror(?: ([A-Z]+[0-9]+))?\s*:\s*(.*)`)
	dotnetProject = regexp.MustCompile(`^\s*(Passed|Failed|Skipped)!\s+-\s+Failed:\s+([0-9]+),\s+Passed:\s+([0-9]+)`)
	dotnetSummary = regexp.MustCompile(`^\s*Test (?:run )?summary:`)
	dotnetFailed  = regexp.MustCompile(`\bfailed:\s*([0-9]+)`)
	dotnetGood    = regexp.MustCompile(`\bsucceeded:\s*([0-9]+)`)
)

// Missing SDK or workload, unreachable package source, missing file, ambiguous
// folder or a newer target. The machine or the copy can lack it, but the change
// can cause these too. Only the unchanged copy can tell.
var dotnetSetup = []string{"NETSDK1147", "MSB4236", "NU1301", "NETSDK1045", "MSB1003", "MSB1011", "MSB3030", "MSB3103", "MSB3554", "BG1002", "CS1566", "CS7064"}

const maxDotnetErrors = 2000

// Read the whole output, not only its tail: an early compile error or test
// failure must not disappear behind a later setup error.
type dotnetLog struct {
	tail              tailLog
	line              []byte
	errors            map[string]string
	overflow          bool
	missingSDK, empty bool
	failed, inSummary bool
	aborted, timedOut bool
	projects, summary int
}

func (l *dotnetLog) Write(p []byte) (int, error) {
	_, _ = l.tail.Write(p)
	for _, c := range p {
		if c == '\n' {
			l.flush()
		} else if len(l.line) < 16<<10 {
			l.line = append(l.line, c)
		}
	}
	return len(p), nil
}

func (l *dotnetLog) flush() {
	s := strings.TrimRight(string(l.line), "\r")
	l.line = l.line[:0]
	if strings.Contains(s, "A compatible .NET SDK was not found") || strings.Contains(s, "No .NET SDKs were found") {
		l.missingSDK = true
	}
	if strings.Contains(s, "Test Run Aborted") || strings.Contains(s, "The active test run was aborted") {
		l.aborted = true
	}
	if m := dotnetProject.FindStringSubmatch(s); m != nil {
		n, _ := strconv.Atoi(m[3])
		l.projects += n
		if m[1] == "Failed" || m[2] != "0" {
			l.failed = true
		}
		return
	}
	if dotnetSummary.MatchString(s) {
		l.inSummary = true
		l.empty = l.empty || strings.Contains(s, "Zero tests ran")
	}
	if l.inSummary {
		if m := dotnetFailed.FindStringSubmatch(s); m != nil && m[1] != "0" {
			l.failed = true
		}
		if m := dotnetGood.FindStringSubmatch(s); m != nil {
			n, _ := strconv.Atoi(m[1])
			l.summary += n
		}
		if strings.Contains(s, "duration:") {
			l.inSummary = false
		}
		return
	}
	if m := dotnetError.FindStringSubmatch(s); m != nil {
		if len(l.errors) >= maxDotnetErrors {
			l.overflow = true
			return
		}
		if l.errors == nil {
			l.errors = map[string]string{}
		}
		l.errors[m[1]+" "+strings.TrimSpace(m[2])] = m[1]
	}
}

// Some runners print a line per project and a total. Do not add them up.
func (l *dotnetLog) tests() int { return max(l.projects, l.summary) }

// Errors name absolute paths. Drop the run folder so two runs compare.
func (l *dotnetLog) relative(dir string) map[string]bool {
	drop := dropFolder(dir)
	out := map[string]bool{}
	for text := range l.errors {
		out[drop(strings.ReplaceAll(text, "/", `\`))] = true
	}
	return out
}

// Windows may hand out a short path such as C:\Users\RUNNER~1\Temp while the
// tools print the long one. Replace both with a dot.
func dropFolder(dir string) func(string) string {
	dir = filepath.Clean(dir)
	forms := []string{dir}
	if long, err := filepath.EvalSymlinks(dir); err == nil {
		forms = append(forms, long)
	} else if long, err = filepath.EvalSymlinks(filepath.Dir(dir)); err == nil {
		// The unchanged copy is already removed. Its parent is not.
		forms = append(forms, filepath.Join(long, filepath.Base(dir)))
	}
	for i, f := range forms {
		forms[i] = regexp.QuoteMeta(filepath.FromSlash(f))
	}
	re := regexp.MustCompile("(?i)" + strings.Join(forms, "|"))
	return func(text string) string { return re.ReplaceAllLiteralString(text, ".") }
}

// Decide whether a failed run says anything about the change. A real test
// failure always wins. baseline runs the same command on the untouched copy:
// if every error was already there, the copy lacks something the build needs.
// leftOut tells that files are missing from the copy, so any error may be old.
func (l *dotnetLog) setupProblem(dir string, leftOut bool, baseline func() (*dotnetLog, string)) string {
	if l.failed || l.overflow || !l.missingSDK && len(l.errors) == 0 {
		return ""
	}
	setup := true
	for _, code := range l.errors {
		setup = setup && slices.Contains(dotnetSetup, code)
	}
	if baseline == nil || !leftOut && !setup {
		return ""
	}
	base, root := baseline()
	if base == nil || base.failed || base.overflow || l.missingSDK && !base.missingSDK || l.aborted && !base.aborted || l.timedOut && !base.timedOut {
		return ""
	}
	before := base.relative(root)
	for text := range l.relative(dir) {
		if !before[text] {
			return ""
		}
	}
	if l.missingSDK {
		return "dotnet için gereken SDK bu bilgisayarda yok. Testler doğrulanmadı."
	}
	return "Derleme, değişiklik yapılmamış geçici kopyada da aynı hatalarla duruyor. Kopyaya alınmayan dosyalar için skipped_by_reason alanına bakın ve testi asıl projede çalıştırın. Bu hatalar yeni hataları gizleyebilir. Testler doğrulanmadı."
}

// Run a failed command once more on an unchanged worktree of the start commit.
func (a *App) dotnetBaseline(dir string, seen map[string]*dotnetLog) func(checkCmd) (*dotnetLog, string) {
	d := a.flow.delegation
	if d.Head == "" {
		return nil
	}
	return func(cmd checkCmd) (*dotnetLog, string) {
		rel, err := filepath.Rel(dir, cmd.Dir)
		if err != nil || !filepath.IsLocal(rel) {
			return nil, ""
		}
		root := filepath.Join(filepath.Dir(dir), "baseline")
		key := rel + "\x00" + strings.Join(cmd.Argv, " ")
		if old := seen[key]; old != nil {
			return old, root
		}
		if _, err = os.Lstat(root); err != nil {
			if _, err = a.worktree(filepath.Dir(root), "baseline", d.Head); err != nil {
				return nil, ""
			}
		}
		defer func() {
			if unredirected(root) {
				_, _ = gitText(a.project, "worktree", "remove", "--force", root)
			}
		}()
		log := &dotnetLog{}
		if err = runCheckList([]checkCmd{{filepath.Join(root, rel), cmd.Argv}}, log); err == nil {
			// It builds unchanged, so the errors come from the change.
			log = &dotnetLog{}
		}
		log.timedOut = errors.Is(err, errCheckTimeout)
		log.flush()
		seen[key] = log
		return log, root
	}
}

func untrackedFiles(dir string) (map[string]bool, error) {
	raw, err := gitOutput(dir, "", nil, 16<<20, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, name := range strings.Split(string(raw), "\x00") {
		if name != "" {
			out[name] = true
		}
	}
	return out, nil
}

func ignorePattern(name string) string {
	return "/" + strings.NewReplacer(`\`, `\\`, "[", `\[`, "*", `\*`, "?", `\?`, " ", `\ `).Replace(name)
}

// The temporary repository has no ignore file. Keep known build folders out
// of the proposed patch.
func ignoreDotnetOutput(dir string) error {
	raw, err := gitOutput(dir, "", nil, 16<<20, "ls-files", "-z")
	if err != nil {
		return err
	}
	var lines []string
	for _, name := range strings.Split(string(raw), "\x00") {
		switch strings.ToLower(path.Ext(name)) {
		case ".csproj", ".fsproj", ".vbproj":
			parent := ""
			if d := path.Dir(name); d != "." {
				parent = d + "/"
			}
			lines = append(lines, ignorePattern(parent+"bin/"), ignorePattern(parent+"obj/"))
		}
	}
	return addExcludes(dir, lines)
}

// A project may build elsewhere, such as artifacts/. Worker files are staged
// before the check, so a file that appeared during it is build output.
func ignoreNewFiles(dir string, before map[string]bool) error {
	after, err := untrackedFiles(dir)
	if err != nil {
		return err
	}
	var lines []string
	for name := range after {
		if !before[name] {
			lines = append(lines, ignorePattern(name))
		}
	}
	slices.Sort(lines)
	return addExcludes(dir, lines)
}

func addExcludes(dir string, lines []string) error {
	if len(lines) == 0 {
		return nil
	}
	common, err := gitText(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return err
	}
	file := filepath.Join(filepath.FromSlash(common), "info", "exclude")
	if err = os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return err
	}
	old, err := os.ReadFile(file)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	text := string(old)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	have := map[string]bool{}
	for line := range strings.SplitSeq(text, "\n") {
		have[line] = true
	}
	for _, line := range lines {
		if !have[line] {
			have[line] = true
			text += line + "\n"
		}
	}
	return os.WriteFile(file, []byte(text), 0600)
}
