package main

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodingSampleAcceptsOnlyExactProgressInOrder(t *testing.T) {
	dir := t.TempDir()
	sample := newCodingSample([3]string{"abc123", "def456", "aaa123"})
	if !strings.Contains(sample.prompt, "Startabc123") || !strings.Contains(sample.prompt, "Finishaaa123") {
		t.Fatal("missing synthetic names")
	}
	step1 := "func Startabc123(x int) int {return x+17}"
	step2 := "func Twicedef456(x int) int {return Startabc123(x)*2}"
	step3 := "func Finishaaa123(x int) int {return Twicedef456(x)-5}"
	for _, bad := range []string{step2, step1 + "\nfunc init(){}", step1 + "\n" + step1, "//go:generate bad\n" + step1, step1 + strings.Repeat(" ", 8192), ""} {
		if sample.accept(dir, 1, bad) == nil {
			t.Fatal("accepted unexpected code")
		}
	}
	if entries, e := os.ReadDir(dir); e != nil || len(entries) != 0 {
		t.Fatal("unverified code reached the demo")
	}
	mustApply(t, sample.accept(dir, 1, "```go\n"+step1+"\n```"))
	if sample.accept(dir, 1, step1) == nil || sample.accept(dir, 3, step3) == nil || sample.accept(dir, 2, step1) == nil {
		t.Fatal("accepted skipped or repeated step")
	}
	mustApply(t, sample.accept(dir, 2, step2))
	mustApply(t, sample.accept(dir, 3, step3))
	raw, e := os.ReadFile(filepath.Join(dir, "example.go"))
	mustApply(t, e)
	if strings.Count(string(raw), "func ") != 3 {
		t.Fatal("not a complete Go sample")
	}
}

func TestCodingSampleDoesNotOverwriteAnotherWriter(t *testing.T) {
	dir := t.TempDir()
	sample := newCodingSample([3]string{"a", "b", "c"})
	mustApply(t, sample.accept(dir, 1, "func Starta(x int) int {return x+17}"))
	path := filepath.Join(dir, "example.go")
	mustApply(t, os.WriteFile(path, []byte("external"), 0600))
	if sample.accept(dir, 2, "func Twiceb(x int) int {return Starta(x)*2}") == nil {
		t.Fatal("overwrote a changed file")
	}
	raw, e := os.ReadFile(path)
	if e != nil || string(raw) != "external" {
		t.Fatal("external edit lost")
	}
}

// Only canonical declarations from the fixed template enter the temporary
// project. Model output is compared as formatted Go and never executed.
type codingSample struct {
	prompt   string
	steps    [3]string
	verified []byte
	count    int
}

func newCodingSample(suffix [3]string) *codingSample {
	first, second, last := "Start"+suffix[0], "Twice"+suffix[1], "Finish"+suffix[2]
	return &codingSample{
		prompt: fmt.Sprintf("This is a three-turn coding exercise in a disposable example. Never use tools, files, network or commands. I will combine your three answers in a Go package. Each reply must contain exactly one plain Go function declaration on one line with one return statement, no package line, no comments, no Markdown. All functions take x int and return int. On this turn write only %s returning x + 17. On the first Turkish continuation message about a quota interruption, write only %s returning %s(x) * 2. On the second continuation write only %s returning %s(x) - 5. Keep all future functions for their own turns. Never repeat a completed function.", first, second, first, last, second),
		steps: [3]string{
			fmt.Sprintf("func %s(x int) int { return x + 17 }", first),
			fmt.Sprintf("func %s(x int) int { return %s(x) * 2 }", second, first),
			fmt.Sprintf("func %s(x int) int { return %s(x) - 5 }", last, second),
		},
	}
}

// gofmt retains the author's choice of a one-line or multiline body.
// Parse exactly one declaration and print it without source coordinates.
// Reject comments (including directives) and all extra declarations first.
func sampleDeclaration(source string) ([]byte, error) {
	file, err := parser.ParseFile(token.NewFileSet(), "reply.go", "package demo\n"+source+"\n", parser.ParseComments|parser.SkipObjectResolution)
	if err != nil || len(file.Comments) != 0 || len(file.Decls) != 1 {
		return nil, errors.New("expected a single uncommented declaration")
	}
	fn, ok := file.Decls[0].(*ast.FuncDecl)
	if !ok || fn.Body == nil || len(fn.Body.List) != 1 {
		return nil, errors.New("expected a function with one statement")
	}
	var out bytes.Buffer
	if err := format.Node(&out, token.NewFileSet(), fn); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func (s *codingSample) accept(dir string, n int, raw string) error {
	if n != s.count+1 || n < 1 || n > len(s.steps) || len(raw) > 4096 {
		return errors.New("unexpected sample step")
	}
	answer := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	for _, prefix := range []string{"```go\n", "```\n"} {
		if strings.HasPrefix(answer, prefix) && strings.HasSuffix(answer, "\n```") {
			answer = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(answer, prefix), "\n```"))
			break
		}
	}
	code := func(line string) ([]byte, error) { return format.Source([]byte("package demo\n\n" + line + "\n")) }
	candidate, e := sampleDeclaration(answer)
	expected, err := sampleDeclaration(s.steps[n-1])
	if e != nil || err != nil || !bytes.Equal(candidate, expected) {
		return errors.New("unexpected function body or identifier")
	}
	joined, err := code(strings.Join(s.steps[:n], "\n\n"))
	if err != nil {
		return err
	}
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, "example.go", joined, parser.SkipObjectResolution)
	if err != nil {
		return err
	}
	if _, err = (&types.Config{}).Check("demo", files, []*ast.File{file}, nil); err != nil {
		return errors.New("sample type check failed")
	}
	path := filepath.Join(dir, "example.go")
	if n == 1 {
		f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		_, e = f.Write(joined)
		if e = errors.Join(e, f.Close()); e != nil {
			return e
		}
	} else {
		got, e := os.ReadFile(path)
		if e != nil || !bytes.Equal(got, s.verified) {
			return errors.New("sample data changed")
		}
		if e = writeTempAndRename(path, joined, false); e != nil {
			return e
		}
	}
	s.verified, s.count = joined, n
	return nil
}

func TestCodingSampleAcceptsEquivalentMultilineFormattingOnly(t *testing.T) {
	dir := t.TempDir()
	s := newCodingSample([3]string{"BA321", "A9CDD", "ABCC2"})
	for _, invalid := range []string{
		"func StartBA321(x int) int {\nreturn x+18\n}",
		"func StartBA321(x int) int {\nreturn x+17\n}\n// trailing comment",
		"func StartBA321(x int) int {\n// directive\nreturn x+17\n}",
		"func StartBA321(x int) int {\nreturn x+17\n}\nvar extra=1",
		"func StartBA321(x int) int {return x+17;return x+17}",
		"func StartBA321(x int) int {return x+17}\nExplanatory text",
		"func StartBA321(x int) int {return x+17} /* directive */",
	} {
		if s.accept(dir, 1, invalid) == nil {
			t.Fatalf("unexpected sample: %s", invalid)
		}
	}
	mustApply(t, s.accept(dir, 1, "func StartBA321(x int) int {\r\n return x + 17\r\n}\r\n"))
	mustApply(t, s.accept(dir, 2, "```go\nfunc TwiceA9CDD(x int) int {\n\treturn StartBA321(x)*2\n}\n```"))
	mustApply(t, s.accept(dir, 3, "func FinishABCC2(\n x int,\n) int {\nreturn TwiceA9CDD(x)-5\n}"))
	if s.count != 3 {
		t.Fatal("sample incomplete")
	}
}
