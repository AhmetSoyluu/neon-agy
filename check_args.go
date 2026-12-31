package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// The supervisor may pin its own test command. There is no shell: a command
// is split into arguments, matched with a closed list of test runners and
// options, and started directly. Options that start another program, load a
// plugin or read arguments from a file are never listed.
const (
	maxTestSteps  = 4
	noTestCommand = "none"
)

const testCommandHelp = `Örnekler: go test -run "TestA|TestB" ./pkg/... , python -m unittest , python -m pytest tests/test_a.py::test_b , npm test , npm run typecheck , npx vitest run src/a.test.ts , node --test , cargo test ad , dotnet test src/X.Tests --filter Ad . Alt klasör için "cd panel && npm test", en çok 4 adım. Testleri siz çalıştıracaksanız "none" yazın`

func testCommandError(format string, part ...any) error {
	return fmt.Errorf("test_command kabul edilmedi. "+format+". "+testCommandHelp, part...)
}

var (
	testPattern = regexp.MustCompile("^[^\\x00-\\x1f\"'`]{1,300}$")
	testWord    = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.,:-]{0,119}$`)
	testNumber  = regexp.MustCompile(`^[0-9]{1,4}(?:ms|s|m)?$`)
	testPath    = regexp.MustCompile(`^[\pL\pN_.][\pL\pN _.@/+()\[\]-]{0,299}$`)
	testNode    = regexp.MustCompile(`^[\pL\pN_][^\x00-\x1f"'<>|&%^]{0,300}$`)
	plainArg    = regexp.MustCompile(`^[a-zA-Z0-9._/=:@,-]+$`)
)

// Scripts that check a project. The second pattern refuses a name such as
// build:deploy or test:watch, the third one a script that ends up publishing.
var (
	checkScript   = regexp.MustCompile(`^(?:test|tests|check|typecheck|type-check|types|tsc|lint|build|verify|unit|ci)(?:[:_.-][a-zA-Z0-9:_.-]{1,60})?$`)
	otherScript   = regexp.MustCompile(`(?i)(?:^|[^a-z])(?:deploy|publish|release|push|upload|install|start|serve|dev|watch)(?:$|[^a-z])`)
	publishScript = regexp.MustCompile(`(?i)(?:^|[^a-z])(?:deploy|publish)(?:$|[^a-z])`)
)

type optionKind int

const (
	optFlag optionKind = iota
	optPattern
	optWord
	optNumber
	optPath
	optNode // pytest node ID: a file, then ::Class::test[parameters]
)

func (k optionKind) accepts(v string) bool {
	switch k {
	case optPattern:
		return testPattern.MatchString(v)
	case optWord:
		return testWord.MatchString(v)
	case optNumber:
		return testNumber.MatchString(v)
	case optPath:
		return localTestPath(v)
	case optNode:
		file, node, found := strings.Cut(v, "::")
		return localTestPath(file) && (!found || testNode.MatchString(node))
	}
	return false
}

// Windows drops a dot or space at the end of a name, so ".. " would leave
// the project. Only "." and the Go wildcard "..." may end that way.
func localTestPath(p string) bool {
	p = filepath.ToSlash(p)
	if !testPath.MatchString(p) || !filepath.IsLocal(filepath.FromSlash(p)) {
		return false
	}
	for part := range strings.SplitSeq(strings.TrimSuffix(p, "/"), "/") {
		if part == "." || part == "..." {
			continue
		}
		if part == "" || strings.HasSuffix(part, ".") || strings.TrimSpace(part) != part || strings.EqualFold(part, ".git") {
			return false
		}
	}
	return true
}

type testOptions map[string]optionKind

func optionSet(flags string, values testOptions) testOptions {
	out := testOptions{}
	for name := range strings.FieldsSeq(flags) {
		out[name] = optFlag
	}
	for name, kind := range values {
		out[name] = kind
	}
	return out
}

var (
	goOptions       = optionSet("v short race failfast cover", testOptions{"run": optPattern, "skip": optPattern, "count": optNumber, "timeout": optNumber, "parallel": optNumber, "p": optNumber, "cpu": optNumber, "tags": optWord, "shuffle": optWord})
	goBuildOptions  = optionSet("race", testOptions{"tags": optWord})
	unittestOptions = optionSet("q v verbose quiet f failfast b buffer", testOptions{"k": optPattern, "s": optPath, "t": optPath, "p": optPattern})
	pytestOptions   = optionSet("q v verbose quiet s x exitfirst lf strict-markers", testOptions{"k": optPattern, "m": optPattern, "maxfail": optNumber, "tb": optWord, "n": optWord, "timeout": optNumber, "ignore": optPath, "import-mode": optWord})
	djangoOptions   = optionSet("failfast keepdb", testOptions{"parallel": optNumber, "v": optNumber, "k": optPattern, "tag": optWord})
	cargoOptions    = optionSet("lib bins tests examples doc release workspace all all-features no-default-features offline locked all-targets no-fail-fast q quiet", testOptions{"p": optWord, "package": optWord, "exclude": optWord, "test": optWord, "bin": optWord, "features": optWord, "manifest-path": optPath})
	cargoHarness    = optionSet("nocapture ignored include-ignored exact", testOptions{"test-threads": optNumber, "skip": optWord})
	dotnetOptions   = optionSet("nologo no-restore no-build", testOptions{"filter": optPattern, "c": optWord, "configuration": optWord, "f": optWord, "framework": optWord, "v": optWord, "verbosity": optWord})
	nodeOptions     = optionSet("test test-only", testOptions{"test-name-pattern": optPattern, "test-concurrency": optNumber, "test-timeout": optNumber})
	vitestOptions   = optionSet("passWithNoTests", testOptions{"t": optPattern, "testNamePattern": optPattern, "bail": optNumber, "project": optWord, "maxWorkers": optNumber})
	jestOptions     = optionSet("runInBand i ci bail", testOptions{"t": optPattern, "testNamePattern": optPattern, "maxWorkers": optNumber, "testTimeout": optNumber})
	mochaOptions    = optionSet("bail exit recursive", testOptions{"grep": optPattern, "timeout": optNumber})
	bunOptions      = optionSet("", testOptions{"t": optPattern, "test-name-pattern": optPattern, "bail": optNumber, "timeout": optNumber})
	tscOptions      = optionSet("noEmit b build skipLibCheck", testOptions{"p": optPath, "project": optPath})
	eslintOptions   = optionSet("quiet", testOptions{"max-warnings": optNumber})
)

// splitCommand understands plain quotes. Nothing is expanded.
func splitCommand(s string) ([]string, error) {
	var out []string
	var b strings.Builder
	var quote rune
	open := false
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				b.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote, open = r, true
		case r == ' ' || r == '\t':
			if open {
				out = append(out, b.String())
				b.Reset()
				open = false
			}
		default:
			b.WriteRune(r)
			open = true
		}
	}
	if quote != 0 {
		return nil, testCommandError("Kapanmayan tırnak var")
	}
	if open {
		out = append(out, b.String())
	}
	return out, nil
}

// "&&" inside quotes belongs to a pattern.
func splitSteps(s string) []string {
	var parts []string
	var quote byte
	from := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '&' && i+1 < len(s) && s[i+1] == '&':
			parts = append(parts, s[from:i])
			i++
			from = i + 1
		}
	}
	return append(parts, s[from:])
}

type valueStyle int

const (
	joinedValue   valueStyle = iota // --name=value
	separateValue                   // --name value
)

// readOptions keeps listed options and accepted plain arguments. A separate
// value never starts with a dash or an at sign, so the runner cannot take it
// for another option or for a file with more arguments.
func readOptions(args []string, known testOptions, positional optionKind, style valueStyle) ([]string, error) {
	var out []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "-") {
			if !positional.accepts(arg) {
				return nil, testCommandError("Sorunlu bölüm: %s", short(arg, 60))
			}
			out = append(out, arg)
			continue
		}
		name, value, joined := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		dash := arg[:len(arg)-len(strings.TrimLeft(arg, "-"))]
		kind, ok := known[name]
		if !ok && dash == "-" && !joined && style == separateValue && groupedFlags(name, known) {
			out = append(out, arg)
			continue
		}
		if !ok || len(dash) > 2 {
			return nil, testCommandError("Desteklenmeyen seçenek: %s", short(arg, 60))
		}
		if kind == optFlag {
			if joined {
				return nil, testCommandError("%s değer almaz", dash+name)
			}
			out = append(out, arg)
			continue
		}
		if !joined {
			if i++; i >= len(args) {
				return nil, testCommandError("%s bir değer istiyor", dash+name)
			}
			value = args[i]
		}
		if !kind.accepts(value) || style == separateValue && strings.ContainsAny(value[:1], "-@") {
			return nil, testCommandError("%s değeri kabul edilmedi: %s", dash+name, short(value, 60))
		}
		if style == separateValue {
			out = append(out, dash+name, value)
		} else {
			out = append(out, dash+name+"="+value)
		}
	}
	return out, nil
}

// -xvs stands for -x -v -s.
func groupedFlags(name string, known testOptions) bool {
	for _, r := range name {
		if kind, ok := known[string(r)]; !ok || kind != optFlag {
			return false
		}
	}
	return name != ""
}

// A script runner passes its arguments through the Windows command
// interpreter. Nothing that it could expand or split may reach it.
func plainArgs(args []string) error {
	for _, a := range args {
		if !plainArg.MatchString(a) {
			return testCommandError("Bu araçta boşluk ve özel işaret kullanılamaz: %s", short(a, 60))
		}
	}
	return nil
}

func testStep(v []string) ([]string, error) {
	if len(v) == 0 {
		return nil, testCommandError("Boş adım var")
	}
	with := func(prefix, args []string, known testOptions, positional optionKind, style valueStyle) ([]string, error) {
		rest, err := readOptions(args, known, positional, style)
		if err != nil {
			return nil, err
		}
		return append(slices.Clone(prefix), rest...), nil
	}
	if v[0] == "pytest" {
		v = append([]string{"python", "-m"}, v...)
	}
	sub := ""
	if len(v) > 1 {
		sub = v[1]
	}
	switch v[0] {
	case "go":
		switch sub {
		case "test":
			return with(v[:2], v[2:], goOptions, optPath, joinedValue)
		case "vet", "build":
			return with(v[:2], v[2:], goBuildOptions, optPath, joinedValue)
		}
	case "python", "python3", "py":
		switch {
		case sub == "-m" && len(v) > 2 && v[2] == "unittest":
			return with(v[:3], v[3:], unittestOptions, optPath, separateValue)
		case sub == "-m" && len(v) > 2 && v[2] == "pytest":
			return with(v[:3], v[3:], pytestOptions, optNode, separateValue)
		case sub == "manage.py" && len(v) > 2 && v[2] == "test":
			return with(v[:3], v[3:], djangoOptions, optPath, separateValue)
		case len(v) == 2 && testScriptFile(sub, ".py"):
			return v, nil
		}
	case "node":
		if len(v) == 2 && testScriptFile(sub, ".js", ".mjs", ".cjs") {
			return v, nil
		}
		if sub == "--test" {
			return with(v[:2], v[2:], nodeOptions, optPath, joinedValue)
		}
	case "cargo":
		if sub == "test" || sub == "check" || sub == "clippy" || sub == "build" {
			own, harness := v[2:], []string(nil)
			if i := slices.Index(own, "--"); i >= 0 && sub == "test" {
				own, harness = own[:i], own[i+1:]
			}
			out, err := with(v[:2], own, cargoOptions, optWord, separateValue)
			if err != nil || harness == nil {
				return out, err
			}
			return with(append(out, "--"), harness, cargoHarness, optWord, separateValue)
		}
	case "dotnet":
		if sub == "test" || sub == "build" {
			return with(v[:2], v[2:], dotnetOptions, optPath, separateValue)
		}
	case "bun":
		if sub == "test" {
			return with(v[:2], v[2:], bunOptions, optPath, joinedValue)
		}
		return packageScript(v)
	case "npm", "pnpm", "yarn":
		return packageScript(v)
	case "npx":
		rest := v[1:]
		if len(rest) > 0 && rest[0] == "--no-install" {
			rest = rest[1:]
		}
		if len(rest) == 0 {
			break
		}
		head := []string{"npx", rest[0]}
		switch rest[0] {
		case "vitest":
			// Without "run" it could stay open and watch files.
			if len(rest) > 1 && rest[1] == "run" {
				rest = rest[1:]
			}
			return with(append(head, "run"), rest[1:], vitestOptions, optPath, joinedValue)
		case "jest":
			return with(head, rest[1:], jestOptions, optPath, joinedValue)
		case "mocha":
			return with(head, rest[1:], mochaOptions, optPath, joinedValue)
		case "eslint":
			return with(head, rest[1:], eslintOptions, optPath, joinedValue)
		case "tsc":
			out, err := with(head, rest[1:], tscOptions, optPath, separateValue)
			if err == nil && !slices.ContainsFunc(out, func(s string) bool {
				return s == "-b" || s == "--build" || s == "-build" || strings.HasSuffix(s, "-noEmit")
			}) {
				out = append(out, "--noEmit")
			}
			return out, err
		}
		return nil, testCommandError("npx ile yalnız vitest, jest, mocha, tsc ve eslint çalıştırılabilir, istenen: %s", short(rest[0], 60))
	case "deno", "flutter", "dart", "swift":
		if sub == "test" {
			return with(v[:2], v[2:], nil, optPath, joinedValue)
		}
	case "mvn", "gradle":
		// Every further word is one more task, for example deploy or publish.
		if sub == "test" && len(v) == 2 {
			return v, nil
		}
	}
	return nil, testCommandError("Desteklenmeyen komut: %s", short(strings.Join(v, " "), 60))
}

func packageScript(v []string) ([]string, error) {
	rest := v[1:]
	run := len(rest) > 0 && rest[0] == "run"
	if run {
		rest = rest[1:]
	}
	if !run && len(rest) > 0 && rest[0] != "test" && (v[0] == "yarn" || v[0] == "pnpm") {
		// Both also have commands of their own, so always name the script.
		run, v = true, append([]string{v[0], "run"}, rest...)
	}
	if len(rest) == 0 || !checkScript.MatchString(rest[0]) || otherScript.MatchString(rest[0]) || !run && rest[0] != "test" {
		return nil, testCommandError("Desteklenmeyen betik: %s. Yalnız test, typecheck, lint, check ve build türü betikler çalışır", short(strings.Join(v, " "), 60))
	}
	if err := plainArgs(rest); err != nil {
		return nil, err
	}
	files := rest[1:]
	if len(files) > 0 && files[0] == "--" {
		files = files[1:]
	}
	for _, p := range files {
		if !localTestPath(p) {
			return nil, testCommandError("Betiğe yalnız test dosyası yolu eklenebilir: %s", short(p, 60))
		}
	}
	return v, nil
}

func testScriptFile(p string, extensions ...string) bool {
	base := strings.ToLower(filepath.Base(p))
	return localTestPath(p) && slices.Contains(extensions, filepath.Ext(base)) &&
		(mapIsTest(filepath.ToSlash(p)) || strings.HasPrefix(base, "test") || strings.HasPrefix(base, "check") || strings.HasPrefix(base, "verify"))
}

type testStepCmd struct {
	Dir  string // relative to the project root
	Argv []string
}

// explicitTest reads up to four steps. "cd folder" is only accepted first
// and selects the folder of all steps. No steps means that no test may run.
func explicitTest(command string) ([]testStepCmd, error) {
	command = strings.TrimSpace(command)
	if command == noTestCommand {
		return nil, nil
	}
	if command == "" || len(command) > 512 || strings.ContainsAny(command, "\r\n\x00") {
		return nil, testCommandError("1–512 bayt, tek satır olmalı")
	}
	var steps []testStepCmd
	dir := "."
	parts := splitSteps(command)
	for i, part := range parts {
		v, err := splitCommand(part)
		if err != nil {
			return nil, err
		}
		if len(v) > 0 && v[0] == "cd" {
			if i != 0 || len(v) != 2 || !localTestPath(v[1]) {
				return nil, testCommandError("cd yalnız en başta ve proje içindeki tek bir klasör için kullanılabilir: %s", short(part, 60))
			}
			dir = filepath.Clean(filepath.FromSlash(v[1]))
			continue
		}
		argv, err := testStep(v)
		if err != nil {
			return nil, err
		}
		steps = append(steps, testStepCmd{dir, argv})
	}
	if len(steps) == 0 || len(steps) > maxTestSteps {
		return nil, testCommandError("1–%d adım gerekli", maxTestSteps)
	}
	return steps, nil
}

// A build, lint or type check proves less than a test run.
func onlyChecks(argv []string) bool {
	if len(argv) < 2 {
		return false
	}
	switch argv[0] {
	case "go":
		return argv[1] != "test"
	case "cargo":
		return argv[1] != "test"
	case "dotnet":
		return argv[1] == "build"
	case "npx":
		return argv[1] == "tsc" || argv[1] == "eslint"
	case "npm", "pnpm", "yarn", "bun":
		name := scriptName(argv)
		return name != "" && !strings.HasPrefix(name, "test") && !strings.HasPrefix(name, "unit")
	}
	return false
}

// These runners always say how many tests ran. No number means no test.
func alwaysCounts(argv []string) bool {
	if len(argv) < 2 {
		return false
	}
	switch argv[0] {
	case "go", "cargo", "dotnet", "bun":
		return argv[1] == "test"
	case "node":
		return argv[1] == "--test"
	case "python", "python3", "py":
		return argv[1] == "-m"
	case "npx":
		return argv[1] == "vitest" || argv[1] == "jest" || argv[1] == "mocha"
	}
	return false
}

// scriptName names the package.json script that a command runs.
func scriptName(argv []string) string {
	if len(argv) < 2 {
		return ""
	}
	switch argv[0] {
	case "npm", "pnpm", "yarn", "bun":
		if argv[1] == "run" && len(argv) > 2 {
			return argv[2]
		}
		if argv[0] != "bun" && argv[1] == "test" {
			return "test"
		}
	}
	return ""
}

var (
	errCheckSetup = errors.New("test ortamı hazırlanamadı")
	errPlainOnly  = errors.New("Bu araç bir komut dosyası, boşluk ve özel işaret içeren değer ona verilemez")
)
