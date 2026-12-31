package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTestCommandAcceptsRunnersAndNarrowRuns(t *testing.T) {
	for in, want := range map[string]string{
		"go test ./...":              "go test ./...",
		"mvn test":                   "mvn test",
		"gradle test":                "gradle test",
		"dart test test/a_test.dart": "dart test test/a_test.dart",
		`go test -run "TestA|TestB" -count=1 ./pkg/...`:          "go test -run=TestA|TestB -count=1 ./pkg/...",
		`go test -race -run '^TestX$' .`:                         "go test -race -run=^TestX$ .",
		"go vet ./... && go build ./... && go test ./a":          ". go vet ./... ; go build ./... ; go test ./a",
		"cd panel && npm test":                                   "panel npm test",
		`cd "alt klasör/iç" && python -m unittest`:               `alt klasör\iç python -m unittest`,
		"pytest tests/test_a.py::test_b":                         "python -m pytest tests/test_a.py::test_b",
		"python -m pytest -xvs -k 'a and not b' --tb=short":      "python -m pytest -xvs -k a and not b --tb short",
		"python -m pytest tests/test_a.py::TestX::test_b[1-a.b]": "python -m pytest tests/test_a.py::TestX::test_b[1-a.b]",
		"python -m unittest tests.test_a.C.test_b":               "python -m unittest tests.test_a.C.test_b",
		"python -m unittest discover -s tests -p 'test_*.py'":    "python -m unittest discover -s tests -p test_*.py",
		"python tests/run_all.py":                                "python tests/run_all.py",
		"python manage.py test shop.tests --failfast":            "python manage.py test shop.tests --failfast",
		"node --test tests/a.test.js":                            "node --test tests/a.test.js",
		"npm run test:unit":                                      "npm run test:unit",
		"npm run typecheck":                                      "npm run typecheck",
		"npm test -- src/a.test.ts":                              "npm test -- src/a.test.ts",
		"pnpm lint":                                              "pnpm run lint",
		"yarn test":                                              "yarn test",
		"bun test src/a.test.ts -t ad":                           "bun test src/a.test.ts -t=ad",
		`npx vitest run src/a.test.ts -t "iki kelime"`:           "npx vitest run src/a.test.ts -t=iki kelime",
		"npx vitest": "npx vitest run",
		"npx --no-install jest --runInBand a.test.js":           "npx jest --runInBand a.test.js",
		"npx tsc -p tsconfig-base.json":                         "npx tsc -p tsconfig-base.json --noEmit",
		"npx tsc --noEmit":                                      "npx tsc --noEmit",
		"npx tsc -b":                                            "npx tsc -b",
		"cargo test -p core ad -- --nocapture --test-threads=1": "cargo test -p core ad -- --nocapture --test-threads 1",
		"cargo clippy --all-targets":                            "cargo clippy --all-targets",
		"dotnet test src/A.csproj --nologo":                     "dotnet test src/A.csproj --nologo",
		`dotnet test --filter "FullyQualifiedName~A&(B|C)"`:     "dotnet test --filter FullyQualifiedName~A&(B|C)",
		"flutter test test/a_test.dart":                         "flutter test test/a_test.dart",
	} {
		steps, err := explicitTest(in)
		if err != nil {
			t.Error(in, err)
			continue
		}
		var parts []string
		for _, s := range steps {
			parts = append(parts, strings.Join(s.Argv, " "))
		}
		got := strings.Join(parts, " ; ")
		if steps[0].Dir != "." || strings.HasPrefix(want, ". ") {
			got = steps[0].Dir + " " + got
		}
		if got != want {
			t.Errorf("%q\n got %q\nwant %q", in, got, want)
		}
	}
	if steps, err := explicitTest(" none "); err != nil || len(steps) != 0 {
		t.Fatal(steps, err)
	}
}

// Every refusal names the part that caused it.
func TestTestCommandRefusesShellsPathsAndForeignOptions(t *testing.T) {
	for in, part := range map[string]string{
		"":                                       "bayt",
		"cmd.exe /c whoami":                      "cmd.exe",
		"mvn test deploy":                        "mvn test deploy",
		"gradle test :app:publish":               "gradle test",
		"gradle test publish":                    "gradle test publish",
		"powershell -c x":                        "powershell",
		"bash -c 'go test'":                      "bash",
		"go test ./... && echo 1":                "echo 1",
		"go test ./... ; whoami":                 ";",
		"go test ./... | tee x":                  "|",
		"go test ./... & whoami":                 "&",
		"go test ./... &&":                       "Boş adım",
		"go run ./x":                             "go run",
		"go test -exec=calc ./...":               "-exec=calc",
		"go test -toolexec calc ./...":           "-toolexec",
		"go test -o x.exe ./...":                 "-o",
		"go vet -vettool=x ./...":                "-vettool",
		"go test C:/x":                           "C:/x",
		"go test /x":                             "/x",
		"go test ../x":                           "../x",
		"go test a/../../x":                      "a/../../x",
		"python -m unittest '.. '":               "..",
		"python -m pytest 'tests/.. '":           "tests/..",
		"python -m pytest .git/x.py":             ".git",
		"python -c print(1)":                     "python -c",
		"python -m http.server":                  "http.server",
		"python setup.py":                        "setup.py",
		"python -m pytest -p evil":               "-p",
		"python -m pytest -xpv":                  "-xpv",
		"python -m pytest --rootdir=x":           "--rootdir",
		"python -m pytest -c x.ini":              "-c",
		"python -m pytest -k -p":                 "-k",
		"python -m pytest ../a.py::test_b":       "../a.py",
		"python -m pytest a.py::b|c":             "a.py::b|c",
		"node -e 1":                              "node -e",
		"node --require ./x.js --test":           "--require",
		"node --test --import=./x.js":            "--import",
		"node src/app.js":                        "src/app.js",
		"npm run deploy":                         "npm run deploy",
		"npm run build:deploy":                   "build:deploy",
		"npm run test:watch":                     "test:watch",
		"npm run test-and-publish":               "publish",
		"npm install":                            "npm install",
		"npm test -- --config=x":                 "--config=x",
		"npm test -- 'a b.js'":                   "a b.js",
		"npm test -- a%PATH%":                    "a%PATH%",
		"npx cowsay":                             "cowsay",
		"npx vitest run --config x.ts":           "--config",
		"npx jest --globalSetup=./x.js":          "--globalSetup",
		"npx tsc @args.txt":                      "@args.txt",
		"dotnet run":                             "dotnet run",
		"dotnet test @args.rsp":                  "@args.rsp",
		"dotnet test --filter @args.rsp":         "@args.rsp",
		"dotnet test --filter --logger:trx":      "--logger:trx",
		"dotnet test --logger trx":               "--logger",
		"dotnet test -p:X=1":                     "-p:X=1",
		"cargo test --config x":                  "--config",
		"cargo test -- --logfile x":              "--logfile",
		"cd ../x && npm test":                    "../x",
		"npm test && cd x":                       "cd x",
		"cd a && cd b && npm test":               "cd b",
		"cd a":                                   "adım",
		"go test 'a":                             "tırnak",
		"make test":                              "make test",
		"composer test":                          "composer test",
		"go vet&&go vet&&go vet&&go vet&&go vet": "4 adım",
		strings.Repeat("go test ", 80):           "512",
	} {
		_, err := explicitTest(in)
		if err == nil {
			t.Errorf("accepted %q", in)
		} else if head, _, _ := strings.Cut(err.Error(), ". Örnekler"); !strings.Contains(head, part) {
			t.Errorf("%q does not name %q: %s", in, part, head)
		}
	}
}

func TestChangedPackageScriptIsNotRun(t *testing.T) {
	before := `{"scripts":{"test":"node run.js","lint":"npm run rules","rules":"node rules.js","old":"node old.js"}}`
	a := mapFixture(t, map[string]string{"package.json": before, "web/package.json": `{"scripts":{"test":"node a.js"}}`})
	_, err := gitText(a.project, "commit", "-qm", "scripts")
	mustApply(t, err)
	head, err := gitText(a.project, "rev-parse", "HEAD")
	mustApply(t, err)
	c := &checker{dir: a.project, base: head}
	for text, want := range map[string]string{
		before: "",
		// The task may add and change other scripts.
		`{"scripts":{"test":"node run.js","old":"calc.exe","new":"calc.exe"}}`: "",
		`{"scripts":{"test":"calc.exe"}}`:                                      "test",
		`{"scripts":{"test":"node run.js","pretest":"calc.exe"}}`:              "pretest",
		`{"scripts":{"test":"node run.js","posttest":"npm run old"}}`:          "posttest",
		// A new text that is itself an accepted command is safe.
		`{"scripts":{"test":"vitest run"}}`:                           "",
		`{"scripts":{"test":"tsc --noEmit && node --test"}}`:          "",
		`{"scripts":{"test":"vitest run --config evil.js"}}`:          "test",
		`{"scripts":{"test":"vitest run -t 'a|calc.exe'"}}`:           "test",
		`{"scripts":{"test":"node run.js","posttest":"npm publish"}}`: "yayın",
	} {
		mustApply(t, os.WriteFile(filepath.Join(a.project, "package.json"), []byte(text), 0600))
		_, got := c.scriptProblem(checkCmd{Dir: a.project, Argv: []string{"npm", "test"}})
		if (got == "") != (want == "") || !strings.Contains(got, want) {
			t.Errorf("%s: %q", text, got)
		}
	}
	mustApply(t, os.WriteFile(filepath.Join(a.project, "package.json"), []byte(`{"scripts":{"lint":"npm run rules","rules":"calc.exe"}}`), 0600))
	if _, got := c.scriptProblem(checkCmd{Dir: a.project, Argv: []string{"npm", "run", "lint"}}); !strings.Contains(got, "rules") {
		t.Error("script behind a script was not checked", got)
	}
	if _, got := c.scriptProblem(checkCmd{Dir: filepath.Join(a.project, "web"), Argv: []string{"npm", "test"}}); got != "" {
		t.Error("subfolder script compared with the wrong file", got)
	}
}
