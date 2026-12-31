package main

import (
	"slices"
	"strings"
	"testing"
)

func readLog(text string) *checkLog {
	l := &checkLog{}
	// Output arrives in pieces that do not end with a line.
	for len(text) > 0 {
		n := min(len(text), 7)
		_, _ = l.Write([]byte(text[:n]))
		text = text[n:]
	}
	l.flush()
	return l
}

const tapLog = `TAP version 13
# Subtest: top fails
not ok 1 - top fails
  ---
  duration_ms: 3.1768
  location: 'C:\\t\\work\\a.test.js:2:1'
  error: '1 == 2'
  ...
# Subtest: group
    # Subtest: inner
    not ok 1 - inner
      ---
      location: 'C:\\t\\work\\a.test.js:3:23'
      error: "'a' == 'b'"
      ...
not ok 2 - group
  ---
  location: 'C:\\t\\work\\a.test.js:3:1'
  ...
not ok 3 - later # TODO
# Error: Cannot find module 'jsdom'
# Require stack:
# - C:\\t\\work\\b.test.js
#     at Module._load (node:internal)
# Subtest: b.test.js
not ok 2 - b.test.js
  ---
  location: 'C:\\t\\work\\b.test.js:1:1'
  ...
1..4
# tests 5
# pass 1
`

const specLog = "\u2716 top fails (1.5ms)\n\u25b6 group\n  \u2716 inner (0.5ms)\n\u2716 group (1.1ms)\nError: Cannot find module 'jsdom'\nRequire stack:\n- C:\\t\\work\\b.test.js\n    at Module\n\u2139 tests 5\n\u2139 pass 1\n\n\u2716 failing tests:\n\ntest at a.test.js:2:1\n\u2716 top fails (1.5ms)\n  AssertionError: 1 == 2\n\ntest at a.test.js:3:23\n\u2716 inner (0.5ms)\n  AssertionError: 'a' == 'b'\n\ntest at b.test.js:1:1\n\u2716 b.test.js (106.7ms)\n  'test failed'\n"

const goLog = `{"ImportPath":"ex.com/g/q [ex.com/g/q.test]","Action":"build-output","Output":"# ex.com/g/q [ex.com/g/q.test]\n"}
{"ImportPath":"ex.com/g/q [ex.com/g/q.test]","Action":"build-output","Output":"q\\q.go:2:23: undefined: y\n"}
{"ImportPath":"ex.com/g/q [ex.com/g/q.test]","Action":"build-fail"}
{"Action":"fail","Package":"ex.com/g/q","Elapsed":0,"FailedBuild":"ex.com/g/q [ex.com/g/q.test]"}
{"Action":"output","Package":"ex.com/g/p","Test":"TestA/sub","Output":"    p_test.go:3: bad sub\n"}
{"Action":"fail","Package":"ex.com/g/p","Test":"TestA/sub","Elapsed":0}
{"Action":"fail","Package":"ex.com/g/p","Test":"TestA","Elapsed":0}
{"Action":"output","Package":"ex.com/g/p","Test":"TestB","Output":"=== RUN   TestB\n"}
{"Action":"pass","Package":"ex.com/g/p","Test":"TestB","Elapsed":0}
{"Action":"skip","Package":"ex.com/g/p","Test":"TestS","Elapsed":0}
{"Action":"output","Package":"ex.com/g/p","Output":"FAIL\tex.com/g/p\t1.376s\n"}
{"Action":"fail","Package":"ex.com/g/p","Elapsed":1.377}
`

func TestCheckLogNamesFailuresOfEveryRunner(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		want       []string
		count      int
		detail     string // expected inside the details of the first name
	}{
		{"unittest", "F.E\n======================================================================\nERROR: test_x (tests.test_a.C.test_x)\n----------------------------------------------------------------------\nTraceback (most recent call last):\n  File \"C:\\t\\work\\tests\\test_a.py\", line 4\nValueError: bad\n\n======================================================================\nFAIL: test_y (tests.test_a.C.test_y) (i=1)\n----------------------------------------------------------------------\nAssertionError\n\n----------------------------------------------------------------------\nRan 3 tests in 0.001s\n\nFAILED (failures=1, errors=1)\n",
			[]string{"test_x (tests.test_a.C.test_x)", "test_y (tests.test_a.C.test_y) (i=1)"}, 3, `File ".\tests\test_a.py"`},
		{"pytest", "F.E [100%]\n=================================== FAILURES ===================================\n_________________________________ TestC.test_b _________________________________\n\n    def test_b(self):\n>       assert 1 == 2\nE       assert 1 == 2\n\ntests\\test_a.py:4: AssertionError\n=========================== short test summary info ============================\nFAILED tests/test_a.py::TestC::test_b - assert 1 == 2\nFAILED tests/test_a.py::test_p[a b]\nERROR tests/test_c.py - ModuleNotFoundError: No module named 'numpy'\n2 failed, 5 passed, 1 error in 0.12s\n",
			[]string{"tests/test_a.py::TestC::test_b", "tests/test_a.py::test_p[a b]", "tests/test_c.py"}, 7, "assert 1 == 2"},
		{"tap", tapLog, []string{"a.test.js > top fails", "a.test.js > inner", "a.test.js > group", "b.test.js"}, 5, "1 == 2"},
		{"node spec", specLog, []string{"a.test.js > top fails", "a.test.js > inner", "b.test.js"}, 5, "1 == 2"},
		{"go", goLog, []string{"q/q.go: undefined: y", "ex.com/g/q", "ex.com/g/p.TestA/sub", "ex.com/g/p.TestA"}, 2, `q\q.go:2:23`},
		{"cargo", "running 2 tests\ntest a::ok ... ok\ntest a::bad ... FAILED\n\nfailures:\n\n---- a::bad stdout ----\nthread 'a::bad' panicked at src/lib.rs:9:5:\nassertion failed\n\nfailures:\n    a::bad\n\ntest result: FAILED. 1 passed; 1 failed; 0 ignored; 0 measured; 0 filtered out; finished in 0.00s\n\nerror: test failed, to rerun pass `--lib`\n",
			[]string{"a::bad"}, 2, "assertion failed"},
		{"rustc", "error[E0425]: cannot find value `x` in this scope\n --> src\\lib.rs:3:5\n  |\n3 |     x\n\nerror: could not compile `p` (lib) due to 1 previous error\n",
			[]string{"src/lib.rs > E0425 cannot find value `x` in this scope"}, 0, "lib.rs:3:5"},
		{"tsc", "src/a.ts(3,5): error TS2304: Cannot find name 'x'.\nsrc/b.ts:4:1 - error TS1005: ';' expected.\n",
			[]string{"src/a.ts: TS2304 Cannot find name 'x'.", "src/b.ts: TS1005 ';' expected."}, 0, "(3,5)"},
		{"vitest", " RUN  v3.0.0 C:/t/work\n\n \u276f src/a.test.ts (2 tests | 1 failed) 5ms\n\n FAIL  src/a.test.ts > sum > adds\nAssertionError: expected 3 to be 4\n\n Test Files  1 failed (1)\n      Tests  1 failed | 1 passed (2)\n",
			[]string{"src/a.test.ts > sum > adds"}, 2, "expected 3 to be 4"},
		{"jest", "FAIL src/a.test.js (5.1 s)\n  \u25cf sum \u203a adds\n\n    expect(received).toBe(expected)\n\nTest Suites: 1 failed, 1 total\nTests:       1 failed, 5 passed, 6 total\n",
			[]string{"src/a.test.js > sum \u203a adds"}, 6, "expect(received)"},
		{"eslint", "\nC:\\t\\work\\src\\a.js\n  3:5  error    'x' is not defined  no-undef\n  4:1  warning  Unexpected console  no-console\n\n\u2716 2 problems (1 error, 1 warning)\n",
			[]string{"src/a.js: 'x' is not defined no-undef"}, 0, "3:5"},
		{"mocha", "  sum\n    \u2713 ok\n    1) adds\n\n  1 passing (5ms)\n  1 failing\n", []string{"adds"}, 2, ""},
		{"dotnet", "  Failed Shop.CartTests.Total [12 ms]\n  Error Message:\n   Expected 3\nK.cs(1,1): error CS0103: The name 'q' does not exist [C:\\t\\work\\a.csproj]\n",
			[]string{"Shop.CartTests.Total", "K.cs: CS0103 The name 'q' does not exist [a.csproj]"}, 0, "Expected 3"},
		{"colours", "\x1b[31mFAILED\x1b[0m tests/test_a.py::test_b - x\n", []string{"tests/test_a.py::test_b"}, 0, ""},
	} {
		l := readLog(tc.text)
		names, details := l.failures(`C:\t\work`)
		if !slices.Equal(names, tc.want) || l.count != tc.count {
			t.Errorf("%s: %q count %d", tc.name, names, l.count)
			continue
		}
		if !strings.Contains(details[names[0]], tc.detail) {
			t.Errorf("%s: detail %q", tc.name, details[names[0]])
		}
	}
	// Both Node reporters tie the missing package to the file that needs it.
	for _, text := range []string{tapLog, specLog} {
		_, details := readLog(text).failures(`C:\t\work`)
		if !strings.Contains(details["b.test.js"], "jsdom") || strings.Contains(details["a.test.js > top fails"], "jsdom") {
			t.Error(details)
		}
	}
}

func TestCheckLogKnowsMissingPartsAndEmptyRuns(t *testing.T) {
	for text, want := range map[string]string{
		"Error: Cannot find package 'jsdom' imported from C:\\t\\work\\a.mjs":                             "jsdom",
		"Error: Cannot find module 'C:\\t\\work\\node_modules\\jest\\bin\\jest.js'":                       `.\node_modules\jest\bin\jest.js`,
		"'vitest' is not recognized as an internal or external command,":                                  "vitest",
		"'vitest' i\x87 ya da d\x8d\x9f komut, \x87al\x8d\x9ft\x8dr\x8dlabilir":                           "vitest",
		"'vitest' iç ya da dış komut, çalıştırılabilir program":                                           "vitest",
		"ModuleNotFoundError: No module named 'numpy.core'":                                               "numpy.core",
		"C:\\Python\\python.exe: No module named pytest":                                                  "pytest",
		"a.go:3:8: no required module provides package ex.com/x; to add it:":                              "ex.com/x",
		"src/a.ts(1,8): error TS2307: Cannot find module 'react' or its corresponding type declarations.": "react",
		"Python was not found; run without arguments to install from the Microsoft Store":                 "Python",
		"error: linker `link.exe` not found":                                                              "link.exe",
	} {
		if got := readLog(text).absent(`C:\t\work`); len(got) != 1 || !got[want] {
			t.Errorf("%q: %v", text, got)
		}
	}
	for _, text := range []string{"# tests 0\n", "Ran 0 tests in 0.000s\n\nOK\n", "no tests ran in 0.01s\n", "No test files found, exiting with code 1\n", "No tests found, exiting with code 1\n", "test result: ok. 0 passed; 0 failed; 0 ignored;\n", "\"Error: no test specified\" \n"} {
		if l := readLog(text); !l.empty || l.count != 0 || len(l.order) != 0 {
			t.Errorf("%q: %v %d %v", text, l.empty, l.count, l.order)
		}
	}
}

func TestPublicTestNamesHidePrivateValues(t *testing.T) {
	long := "tests/test_a.py::test_reads_a_very_long_identifier_with_utf8_and_token_2"
	shown, hidden := publicTests([]string{long, "mail kisi@example.com", "key AIza" + strings.Repeat("abc000", 5), "x"}, 20)
	if !slices.Equal(shown, []string{long, "x"}) || hidden != 2 {
		t.Fatal(shown, hidden)
	}
	if got := listNames([]string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"}); got != "a, b, c, d, e, f, g, h ve 2 tane daha" {
		t.Fatal(got)
	}
}
