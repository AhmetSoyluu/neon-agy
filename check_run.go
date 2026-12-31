package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// checker runs the local checks of one worktree.
type checker struct {
	app               *App
	dir               string // the copy under test
	project           string // the user's folder with node_modules and .venv
	base              string // start commit
	profile, explicit string
	limit             time.Duration
	folders           []string // where programs are looked up
	leftOut           bool     // the copy lacks files of the project
	seen              map[string]*baseRun
	deps              bool
	unlinked          bool // the project has packages, but they could not be offered
}

// baseRun is the same command on an unchanged copy of the start commit.
type baseRun struct {
	log    *checkLog
	dotnet *dotnetLog
	err    error
	root   string
}

func verifyCommands(dir, profile, explicit string) (verification, error) {
	return (&checker{dir: dir, profile: profile, explicit: explicit, folders: searchPath(nil)}).verify()
}

func (c *checker) commands() ([]checkCmd, error) {
	if c.explicit != "" {
		steps, err := explicitTest(c.explicit)
		if err != nil {
			return nil, err
		}
		var out []checkCmd
		for _, s := range steps {
			out = append(out, checkCmd{Dir: filepath.Join(c.dir, s.Dir), Argv: s.Argv})
		}
		return out, nil
	}
	detected, err := detectChecksWithProfile(c.dir, c.profile, func(name string) (string, error) {
		path, err := findTool(name, c.folders)
		if err != nil && name == "npm.cmd" {
			// Report it with the command, next to the other checks.
			return name, nil
		}
		return path, err
	})
	if err != nil {
		return nil, err
	}
	result, err := c.pythonCommands(detected)
	if err != nil {
		return nil, err
	}
	for i := range result {
		result[i].Argv = plainScript(result[i].Argv)
	}
	// An unconfigured Node project may still contain built-in node:test
	// suites. Do not guess an external runner for Jest/Vitest scripts.
	if len(detected) == 0 {
		tests, err := standaloneNodeTests(c.dir)
		if err != nil {
			return nil, err
		}
		result = append(result, tests...)
	}
	return result, nil
}

// plainScript turns the full path of a script runner back into its name.
func plainScript(argv []string) []string {
	if len(argv) > 2 && argv[0] == "node" && filepath.Base(argv[1]) == "npm-cli.js" {
		return append([]string{"npm"}, argv[2:]...)
	}
	name := strings.ToLower(filepath.Base(argv[0]))
	name = strings.TrimSuffix(name, filepath.Ext(name))
	if name == "pnpm" || name == "yarn" {
		return append([]string{name}, argv[1:]...)
	}
	return argv
}

func (c *checker) title(cmd checkCmd) string {
	name := strings.Join(cmd.Argv, " ")
	if rel, err := filepath.Rel(c.dir, cmd.Dir); err == nil && rel != "." {
		return "cd " + filepath.ToSlash(rel) + " && " + name
	}
	return name
}

func (c *checker) verify() (verification, error) {
	result := verification{state: "not_found", commands: []string{}}
	if strings.TrimSpace(c.explicit) == noTestCommand {
		result.state, result.note = "skipped", "Test istenmedi (test_command: none). Testleri kendiniz çalıştırın."
		return result, nil
	}
	cmds, err := c.commands()
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			result.state, result.note = "env_error", "Test aracı bulunamadı"
			return result, nil
		}
		var bad badPackage
		if errors.As(err, &bad) && c.base != "" {
			if raw, e := c.atStart(bad.file); e == nil {
				if _, e = readScripts(raw, nil); e != nil {
					result.state, result.note = "env_error", "package.json bu işten önce de okunamıyordu, bu yüzden test komutu bulunamadı. test_command verin. Testler doğrulanmadı."
					return result, nil
				}
			}
		}
		if c.explicit != "" {
			// An older version stored this command. No repair can change it.
			result.state, result.note = "env_error", err.Error()
			return result, nil
		}
		result.state = "failed"
		return result, err
	}
	// The weakest result of all commands is the result. A real failure ends
	// the run at once.
	rank := []string{"checked", "passed", "not_found", "skipped", "env_error", "failed_before"}
	level := -1
	raise := func(state, note string) {
		if n := slices.Index(rank, state); n > level {
			level, result.state = n, state
			if note != "" {
				result.note = note
			}
		}
	}
	missingPytest := false
	var idle []string
	noTests := func(cmd checkCmd) {
		if cmd.Part {
			idle = append(idle, c.title(cmd))
		} else {
			raise("not_found", "Çalıştırılabilir test bulunamadı")
		}
	}
	for len(cmds) > 0 {
		cmd := cmds[0]
		cmds = cmds[1:]
		result.commands = append(result.commands, c.title(cmd))
		if state, note := c.scriptProblem(cmd); state == "failed" {
			result.state = state
			return result, errors.New(note)
		} else if state != "" {
			raise(state, note)
			continue
		}
		log, build, err := c.execute(cmd, c.dir)
		if c.deps {
			result.deps = "project"
		}
		if errors.Is(err, errCheckSetup) || lifetime.Err() != nil {
			result.state = "failed"
			return result, errors.Join(err, lifetime.Err())
		}
		count := log.count
		if build != nil {
			count = max(count, build.tests())
		}
		log.count = count
		result.count += count
		if err != nil && len(cmd.Argv) > 2 && cmd.Argv[2] == "pytest" && log.missing["pytest"] {
			if more, lost, e := c.withoutPytest(cmd); e == nil && (len(more) > 0 || lost) {
				if missingPytest = true; lost {
					raise("env_error", absentNote(map[string]bool{"pytest": true}))
				}
				cmds = append(more, cmds...)
				continue
			}
		}
		if build != nil && err != nil {
			build.timedOut = errors.Is(err, errCheckTimeout)
			if note := build.setupProblem(c.dir, c.leftOut, c.dotnetBase(cmd)); note != "" {
				raise("env_error", note)
				continue
			}
		}
		switch {
		case errors.Is(err, errCheckTimeout):
			result.state, result.note = "timeout", c.timeoutNote(log)
			return result, nil
		case errors.Is(err, exec.ErrNotFound):
			raise("env_error", c.toolNote(cmd, strings.TrimSuffix(err.Error(), ": "+exec.ErrNotFound.Error())))
			continue
		case errors.Is(err, errPlainOnly):
			raise("env_error", err.Error())
			continue
		case errors.Is(err, os.ErrNotExist):
			raise("env_error", "Test komutunun klasörü veya aracı bulunamadı. Testler doğrulanmadı.")
			continue
		case err == nil && count > 0:
			raise("passed", "")
			continue
		case err == nil && (onlyChecks(cmd.Argv) || c.onlyCheckScript(cmd)):
			raise("checked", "Derleme veya biçim denetimi geçti, test çalışmadı.")
			continue
		case err == nil && (log.empty || alwaysCounts(cmd.Argv)):
			noTests(cmd)
			continue
		case err == nil:
			raise("passed", "")
			continue
		}
		if build != nil {
			// Exit code 8 means "no tests". A test process that crashed early
			// prints the same summary with another code.
			var exit *exec.ExitError
			if build.empty && !build.failed && len(build.errors) == 0 && errors.As(err, &exit) && exit.ExitCode() == 8 {
				raise("not_found", "Çalıştırılabilir test bulunamadı")
				continue
			}
		} else if log.empty && count == 0 && len(log.order) == 0 && len(log.missing) == 0 {
			noTests(cmd)
			continue
		}
		v := c.judge(cmd, log, err)
		result.before = append(result.before, v.before...)
		if v.state == "failed" {
			result.state, result.note, result.fresh = "failed", v.note, v.fresh
			return result, v.err
		}
		raise(v.state, v.note)
	}
	if len(idle) > 0 && result.count == 0 {
		raise("not_found", "")
	}
	if missingPytest {
		switch result.state {
		case "not_found":
			result.state, result.note = "env_error", "pytest eksik ve alternatif unittest test çalıştıramadı"
		case "passed":
			result.note = "pytest kurulu değil, unittest denendi"
		}
	}
	if result.state == "not_found" && result.note == "" {
		result.note = "Çalıştırılabilir test bulunamadı"
	}
	if result.state == "passed" && !missingPytest {
		result.note = ""
		if len(idle) > 0 {
			result.note = "Şu komut hiç test çalıştırmadı: " + listNames(idle) + "."
		}
	}
	if result.state == "env_error" && c.unlinked {
		result.note += " Projenin node_modules klasörü bu kopyaya bağlanamadı."
	}
	return result, nil
}

type checkVerdict struct {
	state, note   string
	before, fresh []string
	err           error
}

// judge decides whether a failed command says anything about the change. The
// same command runs once on the unchanged copy. Only a failure that is not
// there too belongs to the change, and only that one goes to repair.
func (c *checker) judge(cmd checkCmd, log *checkLog, why error) checkVerdict {
	names, details := log.failures(c.dir)
	absent := log.absent(c.dir)
	failed := func(fresh, before []string) checkVerdict {
		return checkVerdict{state: "failed", before: before, fresh: fresh, err: c.failure(why, log, fresh, details, len(before))}
	}
	base := c.unchanged(cmd)
	if base == nil {
		// Without a start commit there is no proof. A missing package or tool
		// is still the likely reason, as a repair cannot install anything.
		if len(absent) > 0 {
			return checkVerdict{state: "env_error", note: absentNote(absent)}
		}
		return failed(names, nil)
	}
	known, gone := map[string]bool{}, map[string]bool{}
	// A runner that found no tests also ends with an error. That is no old
	// failure either.
	noTests := base.log.empty && !base.log.allowed && len(base.log.order) == 0 && len(base.log.missing) == 0
	alsoFails := base.err != nil && !errors.Is(base.err, errCheckTimeout) && !noTests
	if alsoFails {
		if base.log.over {
			// The list of old failures is cut, so a new one cannot be told apart.
			return checkVerdict{state: "failed_before", note: fmt.Sprintf("Değiştirilmemiş kopyada %d'den fazla başarısız test var, bu yüzden yeni bir hata ayırt edilemedi. Daha dar bir test_command seçin.", maxFailures)}
		}
		old, _ := base.log.failures(base.root)
		for _, name := range old {
			known[name] = true
		}
		gone = base.log.absent(base.root)
	}
	wanted := c.uninstalled(cmd, absent, gone)
	// A missing part is the environment's fault if the unchanged copy lacks it
	// too or if a manifest asks for it. Any other one comes from the change.
	var excuses, novel []string
	for name := range absent {
		if gone[name] || slices.Contains(wanted, name) {
			excuses = append(excuses, name)
		} else {
			novel = append(novel, name)
		}
	}
	excused, broken := mentions(excuses), mentions(novel)
	var before, fresh []string
	lacking := false
	for _, name := range names {
		switch text := name + details[name]; {
		case excused(text):
			// It could not run, so it says nothing.
			lacking = true
		case known[name] && !broken(text):
			before = append(before, name)
		default:
			fresh = append(fresh, name)
		}
	}
	switch {
	case len(fresh) > 0:
		return failed(fresh, before)
	case len(wanted) > 0 && (lacking || len(names) == 0 && len(novel) == 0):
		return checkVerdict{state: "env_error", before: before, note: "Projenin istediği paket kurulu değil: " + listNames(wanted) + ". Paketi kurup testleri kendiniz çalıştırın. Testler doğrulanmadı."}
	case !alsoFails:
		return failed(names, nil)
	case len(names) == 0 && (len(novel) > 0 || len(known) > 0 || len(gone) > len(absent)):
		// It stops earlier than the unchanged copy does, or for a new reason.
		return failed(nil, nil)
	case lacking || len(names) == 0 && len(absent) > 0:
		return checkVerdict{state: "env_error", note: absentNote(absent), before: before}
	case len(names) == 0:
		return checkVerdict{state: "failed_before", note: "Test komutu değiştirilmemiş kopyada da başarısız. Hangi testlerin başarısız olduğu çıktıdan okunamadı, bu yüzden yeni bir hata gizli kalmış olabilir. Testleri kendiniz çalıştırın." + log.reason(c.dir, c.project)}
	}
	note := "Değişiklikten önce de başarısızdı: " + listNames(before) + ". "
	if log.count < base.log.count || log.count == 0 && !onlyChecks(cmd.Argv) && !c.onlyCheckScript(cmd) {
		return checkVerdict{state: "failed_before", before: before, note: note + "Testlerin tamamı çalışmadı, yeni bir hata gizli kalmış olabilir. Testleri kendiniz çalıştırın."}
	}
	return checkVerdict{state: "failed_before", before: before, note: note + "Yeni bir başarısızlık yok."}
}

// mentions finds a name as a whole word, so "ws" is not found in "news".
func mentions(names []string) func(string) bool {
	var patterns []*regexp.Regexp
	for _, name := range names {
		patterns = append(patterns, regexp.MustCompile(`(?:^|[^\w@/-])`+regexp.QuoteMeta(name)+`(?:[^\w/-]|$)`))
	}
	return func(text string) bool {
		return slices.ContainsFunc(patterns, func(r *regexp.Regexp) bool { return r.MatchString(text) })
	}
}

// The repair call sees the new failures only. Old ones are not its task.
func (c *checker) failure(why error, log *checkLog, fresh []string, details map[string]string, before int) error {
	drop := dropFolder(c.dir)
	var b strings.Builder
	const room = 2600
	if len(fresh) > 0 && before > 0 {
		fmt.Fprintf(&b, "\nDeğişiklikten önce de başarısız olan %d test kapsam dışı, onlara dokunma. Yeni başarısız olanlar:", before)
	}
	for _, name := range fresh {
		text := name
		if hasSecret(name) {
			// The filter of the repair prompt drops a line with a long path. The
			// details still hold the folder.
			text = name[strings.LastIndex(name, "/")+1:]
		}
		if d := strings.TrimSpace(details[name]); d != "" && !strings.HasPrefix(d, name) {
			text += "\n" + d
		}
		if b.Len()+len(text) > room {
			break
		}
		b.WriteString("\n" + text)
	}
	if before == 0 && b.Len() < room/2 {
		b.WriteString("\n" + drop(string(log.tail)))
	}
	return fmt.Errorf("%w%s", why, b.String())
}

// unchanged runs a failed command once on a worktree of the start commit.
// nil means that there is no start commit or no time.
func (c *checker) unchanged(cmd checkCmd) *baseRun {
	if c.app == nil || c.base == "" || c.seen == nil {
		return nil
	}
	rel, err := filepath.Rel(c.dir, cmd.Dir)
	if err != nil || !filepath.IsLocal(rel) {
		return nil
	}
	root := filepath.Join(filepath.Dir(c.dir), "baseline")
	key := rel + "\x00" + strings.Join(cmd.Argv, "\x00")
	if old := c.seen[key]; old != nil {
		return old
	}
	if left, ok := workLeft(); ok && left < 6*time.Minute {
		return nil
	}
	if _, err = os.Lstat(filepath.Join(root, ".git")); err != nil {
		// Git may have left some files when it removed the last one.
		if dropModuleLinks(root) != nil || removeTree(root) != nil {
			return nil
		}
		if _, err = c.app.worktree(filepath.Dir(root), "baseline", c.base); err != nil {
			return nil
		}
	}
	defer func() {
		// Some Git versions delete through a link that is still in there.
		if dropModuleLinks(root) == nil && unredirected(root) {
			_, _ = gitText(c.app.project, "worktree", "remove", "--force", root)
		}
	}()
	run := &baseRun{root: root, log: &checkLog{}, dotnet: &dotnetLog{}}
	cmd.Dir = filepath.Join(root, rel)
	if cmd.Files > 0 {
		// The old files next to a new one may hold an old failure.
		first := len(cmd.Argv) - cmd.Files
		old := slices.DeleteFunc(slices.Clone(cmd.Argv[first:]), func(p string) bool {
			_, e := os.Stat(filepath.Join(cmd.Dir, p))
			return e != nil
		})
		if len(old) > 0 {
			cmd.Argv = append(slices.Clone(cmd.Argv[:first]), old...)
		}
	}
	if _, err = os.Stat(cmd.Dir); err != nil || addedInput(cmd.Argv, filepath.Join(c.dir, rel), cmd.Dir) {
		// The folder or test file is new. Nothing in it can be an old failure.
		c.seen[key] = run
		return run
	}
	if name := scriptName(cmd.Argv); name != "" {
		// Without the script the command fails for a reason of its own.
		if old, _ := readScripts(os.ReadFile(filepath.Join(cmd.Dir, "package.json"))); old.scripts[name] == "" {
			c.seen[key] = run
			return run
		}
	}
	log, build, err := c.execute(cmd, root)
	if errors.Is(err, errCheckSetup) || lifetime.Err() != nil {
		return nil
	}
	run.log, run.err = log, err
	if build != nil {
		log.count = max(log.count, build.tests())
	}
	if build != nil && err != nil {
		// If it builds unchanged, the errors come from the change.
		run.dotnet = build
		build.timedOut = errors.Is(err, errCheckTimeout)
	}
	c.seen[key] = run
	return run
}

func (c *checker) dotnetBase(cmd checkCmd) func() (*dotnetLog, string) {
	if c.app == nil || c.base == "" {
		return nil
	}
	return func() (*dotnetLog, string) {
		if run := c.unchanged(cmd); run != nil {
			return run.dotnet, run.root
		}
		return nil, ""
	}
}

func addedInput(argv []string, now, before string) bool {
	for _, arg := range argv[1:] {
		file, _, _ := strings.Cut(arg, "::")
		// A bare word is the "test" of "npm test", not a new folder "test".
		if strings.HasPrefix(file, "-") || !strings.ContainsAny(file, "./") || !localTestPath(file) {
			continue
		}
		if _, err := os.Stat(filepath.Join(now, file)); err != nil {
			continue
		}
		if _, err := os.Stat(filepath.Join(before, file)); errors.Is(err, os.ErrNotExist) {
			return true
		}
	}
	return false
}

// execute starts one command in the copy at root, with the packages and tools
// of the user's project. The packages are taken away before it returns.
func (c *checker) execute(cmd checkCmd, root string) (log *checkLog, build *dotnetLog, err error) {
	log = &checkLog{page: oemPage}
	if strings.HasPrefix(cmd.Argv[0], "py") {
		log.page = ansiPage
	}
	argv := slices.Clone(cmd.Argv)
	rel, err := filepath.Rel(root, cmd.Dir)
	if err != nil || !filepath.IsLocal(rel) {
		return log, nil, errCheckSetup
	}
	if _, err = os.Stat(cmd.Dir); err != nil {
		return log, nil, err
	}
	if !unredirected(cmd.Dir) {
		return log, nil, fmt.Errorf("%w: test klasörü yönlendirilmiş", errCheckSetup)
	}
	folders, programs := c.folders, ""
	cmd.Timeout = c.timeLeft()
	log.limit = cmd.Timeout
	cmd.Env = []string{"NO_COLOR=1", "CARGO_TERM_COLOR=never"}
	if c.project != "" {
		if python := projectPython(c.project, rel); python != "" {
			folders = append([]string{filepath.Dir(python)}, folders...)
			cmd.Env = append(cmd.Env, "VIRTUAL_ENV="+filepath.Dir(filepath.Dir(python)))
			if paths := editablePaths(c.project, python, root); len(paths) > 0 {
				if old := os.Getenv("PYTHONPATH"); old != "" {
					paths = append(paths, old)
				}
				cmd.Env = append(cmd.Env, "PYTHONPATH="+strings.Join(paths, string(os.PathListSeparator)))
			}
			if strings.HasPrefix(argv[0], "py") {
				argv[0], c.deps = python, true
			}
		}
		if slices.Contains([]string{"node", "npm", "npx", "pnpm", "yarn", "bun"}, argv[0]) {
			modules, e := linkModules(c.project, root, cmd.Dir)
			defer func() {
				if e := modules.remove(); e != nil {
					err = errors.Join(fmt.Errorf("%w: geçici node_modules kaldırılamadı: %w", errCheckSetup, e), err)
				}
			}()
			// Without the packages the unchanged copy fails in the same way.
			c.unlinked = c.unlinked || e != nil || modules != nil && modules.cut
			if modules != nil && e == nil && !modules.empty {
				// pnpm and yarn only look for programs in the package itself.
				c.deps, programs = true, filepath.Join(modules.dir, ".bin")+string(os.PathListSeparator)
			}
		}
	}
	cmd.Env = append(cmd.Env, "PATH="+programs+strings.Join(folders, string(os.PathListSeparator)))
	if cmd.Argv, err = resolveCommand(argv, cmd.Dir, filepath.Dir(root), folders); err != nil {
		return log, nil, err
	}
	var out io.Writer = log
	if argv[0] == "dotnet" {
		build = &dotnetLog{}
		out = io.MultiWriter(build, log)
	}
	err = runCheckList([]checkCmd{cmd}, out)
	log.flush()
	if build != nil {
		build.flush()
	}
	return log, build, err
}

// readablePytest keeps the totals and the names of failures. A second -q, for
// example from addopts, hides the totals and "-r N" hides the names.
func readablePytest(args []string) []string {
	args = slices.Clone(args)
	has := func(letter string) bool {
		return slices.ContainsFunc(args[2:], func(s string) bool {
			return strings.HasPrefix(s, "-") && !strings.HasPrefix(s, "--") && strings.Contains(s, letter)
		})
	}
	if !has("v") {
		args = append(args, "--verbosity=0")
	}
	if !has("r") {
		args = append(args, "-rfE")
	}
	// One file that cannot be read must not hide the results of the others.
	return append(args, "--continue-on-collection-errors")
}

// resolveCommand finds the program and asks it for output that can be read.
func resolveCommand(argv []string, dir, stop string, folders []string) ([]string, error) {
	args := argv[1:]
	if len(args) > 1 && args[0] == "-m" && args[1] == "pytest" {
		args = readablePytest(args) // Python may be the full path of a .venv
	}
	switch argv[0] {
	case "go":
		if args[0] == "test" {
			// The only form that names every test with its package.
			args = append([]string{"test", "-json"}, args[1:]...)
		} else if args[0] == "build" {
			// Compile only. Never leave a program in the working copy.
			args = append([]string{"build", "-o", "NUL"}, args[1:]...)
		}
	case "node":
		if args[0] == "--test" && !slices.ContainsFunc(args, func(s string) bool { return strings.HasPrefix(s, "--test-reporter") }) {
			args = append([]string{"--test", "--test-reporter=tap"}, args[1:]...)
		}
	case "npx":
		script, err := packageProgram(args[0], dir, stop)
		if err != nil {
			return nil, err
		}
		node, err := findTool("node", folders)
		return append([]string{node, script}, args[1:]...), err
	case "npm":
		path, err := findTool("npm", folders)
		if err != nil {
			return nil, err
		}
		cli := filepath.Join(filepath.Dir(path), "node_modules", "npm", "bin", "npm-cli.js")
		if _, e := os.Stat(cli); e == nil {
			node, e := findTool("node", folders)
			return append([]string{node, cli}, args...), e
		}
		return append([]string{path}, args...), nil
	}
	path, err := findTool(argv[0], folders)
	if ext := strings.ToLower(filepath.Ext(path)); ext == ".cmd" || ext == ".bat" {
		// The command interpreter starts such a file and would run what
		// follows an "&", even one in the name of a test file.
		for _, arg := range args {
			if !plainArg.MatchString(arg) {
				return nil, fmt.Errorf("%w: %s, bölüm: %s. Asıl programın klasörünü bir kişi şöyle ekleyebilir: %s. Testler doğrulanmadı", errPlainOnly, filepath.Base(path), listNames([]string{arg}), toolFolderHelp)
			}
		}
	}
	return append([]string{path}, args...), err
}

// Leave time to finish the job after a slow check.
func (c *checker) timeLeft() time.Duration {
	limit := c.limit
	if limit == 0 {
		limit = checkTimeout
	}
	if left, ok := workLeft(); ok {
		limit = min(limit, max(left-5*time.Minute, 30*time.Second))
	}
	return limit
}

func (c *checker) timeoutNote(log *checkLog) string {
	note := fmt.Sprintf("Test %s içinde bitmedi ve durduruldu.", log.limit.Round(time.Second))
	if names, _ := log.failures(c.dir); len(names) > 0 {
		note += " O ana kadar başarısız olanlar: " + listNames(names) + "."
	}
	return note + " Daha dar bir test_command seçin veya test_timeout_seconds değerini artırın (en çok 1800). Testler doğrulanmadı."
}

func (c *checker) toolNote(cmd checkCmd, tool string) string {
	if cmd.Argv[0] == "npx" && tool != "node" {
		return tool + " projenin node_modules klasöründe yok. Projede paketleri kurup testleri yeniden çalıştırın. Testler doğrulanmadı."
	}
	return tool + " bulunamadı. Kuruluysa bir kişi klasörünü şöyle ekleyebilir: " + toolFolderHelp + ". Testler doğrulanmadı."
}

func absentNote(absent map[string]bool) string {
	var names []string
	for name := range absent {
		names = append(names, name)
	}
	slices.Sort(names)
	return "Test aracı veya bağımlılık eksik: " + listNames(names) + ". Projede paketleri kurup testleri yeniden çalıştırın. Testler doğrulanmadı."
}

var ownName = regexp.MustCompile(`"?\bname"?\s*[:=]\s*["'][^"']*["']`)

// uninstalled lists missing packages that a manifest asks for. A repair call
// cannot install them. The project's own package is not one of them.
func (c *checker) uninstalled(cmd checkCmd, absent, gone map[string]bool) []string {
	var manifests string
	for _, dir := range c.foldersUp(cmd.Dir) {
		for _, name := range []string{"package.json", "requirements.txt", "requirements-dev.txt", "pyproject.toml", "go.mod", "Cargo.toml"} {
			if raw, err := os.ReadFile(filepath.Join(dir, name)); err == nil && len(raw) < 1<<20 {
				manifests += ownName.ReplaceAllString(string(raw), "") + "\n"
			}
		}
	}
	var out []string
	var own func(string) bool
	for name := range absent {
		if gone[name] || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "-") || filepath.IsAbs(name) {
			continue
		}
		parts := strings.SplitN(name, "/", 3)
		pkg := parts[0]
		if strings.HasPrefix(name, "@") && len(parts) > 1 {
			pkg += "/" + parts[1]
		}
		if regexp.MustCompile(`(?im)(?:^|["'\s])` + regexp.QuoteMeta(pkg) + `(?:$|["'\s=<>~!@;\[])`).MatchString(manifests) {
			if own == nil {
				own = c.ownPackages(cmd.Dir)
			}
			if !own(pkg) {
				out = append(out, name)
			}
		}
	}
	slices.Sort(out)
	return out
}

// ownPackages tells which packages were part of the project at the start. A
// manifest names those too, but nobody can install them.
func (c *checker) ownPackages(dir string) func(string) bool {
	names := map[string]bool{}
	none := func(string) bool { return false }
	if c.base == "" {
		return none
	}
	raw, err := gitOutput(c.dir, "", nil, 16<<20, "ls-tree", "-r", "-z", "--name-only", c.base)
	if err != nil {
		return none
	}
	var roots []string
	for _, d := range c.foldersUp(dir) {
		if rel, e := filepath.Rel(c.dir, d); e == nil && filepath.IsLocal(rel) {
			root := strings.TrimPrefix(filepath.ToSlash(rel)+"/", "./")
			roots = append(roots, root+"src/", root)
		}
	}
	manifests := 0
	for name := range strings.SplitSeq(string(raw), "\x00") {
		switch {
		case path.Base(name) == "package.json" && manifests < 200:
			manifests++
			text, e := c.atStart(filepath.Join(c.dir, filepath.FromSlash(name)))
			var pkg struct{ Name string }
			if e == nil && json.Unmarshal(bytes.TrimPrefix(text, []byte("\xef\xbb\xbf")), &pkg) == nil {
				names[pkg.Name] = true
			}
		case path.Ext(name) == ".py":
			for _, root := range roots {
				if rest, ok := strings.CutPrefix(name, root); ok {
					first, _, _ := strings.Cut(rest, "/")
					names[strings.TrimSuffix(first, ".py")] = true
				}
			}
		}
	}
	return func(name string) bool { return names[name] }
}

// foldersUp lists dir and its parents up to the root of the copy.
func (c *checker) foldersUp(dir string) []string {
	out := []string{dir}
	for !sameLocalPath(dir, c.dir) && filepath.Dir(dir) != dir {
		dir = filepath.Dir(dir)
		out = append(out, dir)
	}
	return out
}

// Files that tell a script runner which shell or program to start.
var runnerSettings = map[string][]string{"npm": {".npmrc"}, "pnpm": {".npmrc", ".pnpmfile.cjs", "pnpm-workspace.yaml"}, "yarn": {".yarnrc", ".yarnrc.yml"}, "bun": {"bunfig.toml"}}

// A script with one of these starts scripts of other packages.
var otherPackages = regexp.MustCompile(`(?i)(?:^|[\s&|;"'(])(?:cd|pushd|turbo|nx|lerna|rush)\s|\s(?:-w|-ws|-r|-C|-F)\b|--(?:prefix|filter|recursive|cwd|dir)\b|workspace`)

var runnerPrefix = regexp.MustCompile(`^(?:npm|pnpm|yarn|bun|node):`)

type scriptFile struct {
	scripts map[string]string
	manager string // "packageManager" may name another program to download
}

// readScripts reads package.json as the runners do: names are exact, and only
// texts count. A file that cannot be read is an error, never an empty list.
func readScripts(raw []byte, err error) (f scriptFile, _ error) {
	var pkg, all map[string]json.RawMessage
	if err == nil {
		err = json.Unmarshal(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf")), &pkg)
	}
	if err != nil {
		return f, err
	}
	_ = json.Unmarshal(pkg["scripts"], &all)
	f.scripts, f.manager = map[string]string{}, string(pkg["packageManager"])
	for name, value := range all {
		var text string
		if json.Unmarshal(value, &text) == nil && text != "" {
			f.scripts[name] = text
		}
	}
	return f, nil
}

type badPackage struct{ file string }

func (badPackage) Error() string { return "package.json okunamadı" }

func skipScript(what, why string) (state, note string) {
	return "skipped", listNames([]string{what}) + " " + why + ", bu yüzden test çalıştırılmadı. Değişikliği inceleyip testleri kendiniz çalıştırın."
}

// atStart reads a file of the start commit. Git compares names with their
// exact spelling, Windows does not.
func (c *checker) atStart(file string) ([]byte, error) {
	rel, err := filepath.Rel(canonical(c.dir), canonical(file))
	if err != nil {
		return nil, err
	}
	return gitOutput(c.dir, "", nil, 1<<20, "show", c.base+":"+filepath.ToSlash(rel))
}

// scriptProblem protects against a worker that picks its own command. A
// package.json script runs only if its text is the one of the start commit, or
// if the new text is itself an accepted test command.
func (c *checker) scriptProblem(cmd checkCmd) (state, note string) {
	name := scriptName(cmd.Argv)
	if name == "" {
		return "", ""
	}
	file := filepath.Join(cmd.Dir, "package.json")
	now, err := readScripts(os.ReadFile(file))
	var old scriptFile
	if c.base != "" {
		var e error
		if old, e = readScripts(c.atStart(file)); err != nil && e == nil {
			return "failed", "package.json bu işte bozuldu, geçerli JSON değil" // a repair can help
		}
	}
	if err != nil {
		return skipScript("package.json", "okunamadı")
	}
	if now.scripts[name] == "" {
		return "not_found", "package.json içinde " + listNames([]string{name}) + " betiği yok. Var olan bir betiği test_command ile seçin."
	}
	if c.base == "" {
		return "", ""
	}
	lines := func(b []byte) []byte { return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")) }
	for _, dir := range c.foldersUp(cmd.Dir) {
		for _, setting := range runnerSettings[cmd.Argv[0]] {
			raw, err := os.ReadFile(filepath.Join(dir, setting))
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if before, e := c.atStart(filepath.Join(dir, setting)); err != nil || e != nil || !bytes.Equal(lines(raw), lines(before)) {
				return skipScript(setting, "bu işte değişti ve betiği çalıştıran programı seçebilir")
			}
		}
	}
	if now.manager != old.manager && cmd.Argv[0] != "npm" {
		return skipScript("packageManager", "alanı package.json içinde bu işte değişti")
	}
	// npm also runs the pre and post script, and a script may name others.
	queue, seen, nested := []string{name}, map[string]bool{}, false
	for len(queue) > 0 {
		s := queue[0]
		queue = queue[1:]
		text := now.scripts[s]
		if seen[s] || text == "" {
			continue
		}
		seen[s] = true
		nested = nested || otherPackages.MatchString(text)
		if publishScript.MatchString(text) {
			return skipScript(s, "betiği yayın yapabilir")
		}
		if text != old.scripts[s] && !listedScript(text) {
			return skipScript(s, "betiği package.json içinde bu işte değişti")
		}
		queue = append(queue, "pre"+s, "post"+s)
		for word := range strings.FieldsFuncSeq(text, func(r rune) bool { return strings.ContainsRune(" \t\"'&|;()", r) }) {
			// "concurrently npm:lint" names the script "lint".
			group, wild := strings.CutSuffix(runnerPrefix.ReplaceAllString(word, ""), "*")
			for other := range now.scripts {
				if other == word || other == group || wild && strings.HasPrefix(other, group) {
					queue = append(queue, other)
				}
			}
		}
	}
	if nested {
		return c.changedPackage(cmd.Dir)
	}
	return "", ""
}

// changedPackage looks for a changed script in the other packages of the
// project, for a script that starts theirs.
func (c *checker) changedPackage(own string) (state, note string) {
	changed, err := gitOutput(c.dir, "", nil, 1<<20, "diff", "--name-only", "-z", "--no-renames", c.base, "--", "*package.json")
	if err != nil {
		return skipScript("package.json", "dosyaları karşılaştırılamadı")
	}
	for name := range strings.SplitSeq(string(changed), "\x00") {
		file := filepath.Join(c.dir, filepath.FromSlash(name))
		if path.Base(name) != "package.json" || sameLocalPath(filepath.Dir(file), own) {
			continue
		}
		now, err := readScripts(os.ReadFile(file))
		if errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return skipScript(name, "okunamadı")
		}
		old, _ := readScripts(c.atStart(file))
		for s, text := range now.scripts {
			if text != old.scripts[s] && !listedScript(text) {
				return skipScript(s, "betiği "+listNames([]string{name})+" içinde bu işte değişti")
			}
		}
	}
	return "", ""
}

// The command interpreter runs a script, so quotes and signs are refused here
// even where the option itself would allow them.
func listedScript(text string) bool {
	for part := range strings.SplitSeq(text, "&&") {
		v := strings.Fields(part)
		if len(v) == 0 || plainArgs(v) != nil {
			return false
		}
		if slices.Contains([]string{"vitest", "jest", "mocha", "tsc", "eslint"}, v[0]) {
			v = append([]string{"npx"}, v...)
		}
		if _, err := testStep(v); err != nil {
			return false
		}
	}
	return true
}

// "npm test" may only lint or compile. That is no test run.
func (c *checker) onlyCheckScript(cmd checkCmd) bool {
	name := scriptName(cmd.Argv)
	if name == "" {
		return false
	}
	pkg, _ := readScripts(os.ReadFile(filepath.Join(cmd.Dir, "package.json")))
	for part := range strings.SplitSeq(pkg.scripts[name], "&&") {
		v := strings.Fields(part)
		if len(v) > 1 && v[0] == "npx" {
			v = v[1:]
		}
		if len(v) == 0 || !slices.Contains([]string{"tsc", "vue-tsc", "eslint", "prettier", "biome", "stylelint"}, v[0]) {
			return false
		}
	}
	return true
}

// Test names reach the caller and the notes. Keep them short and drop any
// that could hold a private value.
func publicTests(names []string, most int) (shown []string, hidden int) {
	for _, name := range names {
		text := short(name, 160)
		private := credentialRule(text) != "" || emailRE.MatchString(text)
		for part := range strings.FieldsFuncSeq(text, func(r rune) bool { return strings.ContainsRune("/\\.:_- >()[]", r) }) {
			private = private || len(part) >= 32 && strings.ContainsAny(part, "0123456789")
		}
		if private || len(shown) >= most {
			hidden++
			continue
		}
		shown = append(shown, text)
	}
	return shown, hidden
}

func listNames(names []string) string {
	shown, hidden := publicTests(names, 8)
	text := strings.Join(shown, ", ")
	if hidden > 0 {
		text = strings.TrimPrefix(text+fmt.Sprintf(" ve %d tane daha", hidden), " ve ")
	}
	return text
}

func (a *App) delegatedChecks(profile string) func(string) error {
	seen := map[string]*baseRun{}
	return func(dir string) error {
		d := a.flow.delegation
		c := &checker{app: a, dir: dir, project: a.boardProject(), base: d.Head, profile: profile, explicit: d.TestCommand, limit: time.Duration(d.TestTimeout) * time.Second, seen: seen}
		var approved []string
		if b, err := a.view(); err == nil {
			approved = b.ToolFolders
			// With nothing left out, a compile error is the code's own.
			if t := b.find(a.flow.id); t != nil && t.Delegate != nil {
				c.leftOut = d.PatchOnly && (t.Delegate.Skipped > 0 || len(d.Paths) > 0)
			}
		}
		c.folders = searchPath(approved)
		if d.PatchOnly {
			if err := ignoreBuildOutput(dir); err != nil {
				return errors.Join(errCheckSetup, err)
			}
		}
		before, err := untrackedFiles(dir)
		if err != nil {
			return errors.Join(errCheckSetup, err)
		}
		if !d.PatchOnly && len(before) <= 1000 {
			known := slices.Sorted(maps.Keys(before))
			if err = a.update(a.flow.id, "", func(t *taskItem) { t.Delegate.Checking, t.Delegate.CheckFiles = true, known }); err != nil {
				return errors.Join(errCheckSetup, err)
			}
		}
		outcome, err := c.verify()
		if e := c.dropOutput(before, outcome.commands); e != nil {
			return errors.Join(errCheckSetup, e)
		}
		a.flow.checkState = outcome.state
		e := a.update(a.flow.id, "", func(t *taskItem) {
			d := t.Delegate
			d.Checking, d.CheckFiles = false, nil
			d.TestState = outcome.state
			d.Checks = outcome.commands
			d.TestCount = outcome.count
			d.TestNote = outcome.note
			d.FailedBefore, d.FailedBeforeMore = publicTests(outcome.before, 20)
			d.NewFailures, _ = publicTests(outcome.fresh, 20)
			d.Deps = outcome.deps
		})
		if e != nil {
			return errors.Join(errCheckSetup, e)
		}
		return err
	}
}

// Worker files are staged before the check, so a file that appeared during it
// is build output or a cache. It must not end up in the patch.
func (c *checker) dropOutput(before map[string]bool, commands []string) error {
	if len(commands) == 0 {
		return nil
	}
	// .NET reuses its output in the next round, so only hide it there. A
	// stopped job has no next round.
	if lifetime.Err() == nil && c.app.flow.delegation.PatchOnly && slices.ContainsFunc(commands, func(s string) bool { return strings.Contains(s, "dotnet ") }) {
		return ignoreNewFiles(c.dir, before)
	}
	return removeOutput(c.dir, before)
}

func removeOutput(dir string, before map[string]bool) error {
	after, err := untrackedFiles(dir)
	if err != nil {
		return err
	}
	for name := range after {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if before[name] || !filepath.IsLocal(filepath.FromSlash(name)) || !unredirected(filepath.Dir(path)) {
			continue
		}
		if info, e := os.Lstat(path); e == nil && info.Mode().IsRegular() {
			_ = os.Remove(path)
		}
	}
	return nil
}
