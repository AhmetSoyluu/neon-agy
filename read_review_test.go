package main

import (
	"context"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A project file and a file of an approved folder can have the same label.
func TestConsultKeepsFilesWithTheSameLabelApart(t *testing.T) {
	a := readFixture(t, map[string]string{"kayit/a.log": "projedeki kayıt\n"})
	outside := filepath.Join(t.TempDir(), "kayit")
	mustApply(t, os.MkdirAll(outside, 0700))
	log := filepath.Join(outside, "a.log")
	mustApply(t, os.WriteFile(log, []byte("dışarıdaki kayıt\n"), 0600))
	mustApply(t, a.alter(func(b *board) error { b.InputFolders = []string{outside}; return nil }))
	for _, files := range [][]string{{log, "kayit/a.log"}, {"kayit/a.log", log}} {
		var docs []string
		useFakeReader(t, a, func(_ int, c fakeCall) fakeAnswer { docs = c.Docs; return fakeAnswer{text: "tamam"} })
		r := runReading(t, a, toolArgs{Mode: "consult", Task: "Özetle", Files: files})
		if r.err != nil || len(docs) != 2 || docs[0] == docs[1] {
			t.Error(files, r.err, docs)
		}
	}
}

func TestExploreRefusesPagedDocumentsWithTheirPages(t *testing.T) {
	a := readFixture(t, map[string]string{"a.md": "bir\n"})
	mustApply(t, os.WriteFile(filepath.Join(a.project, "b.docx"), testDocx(t, "ilk", "db_password=kedicik99"), 0600))
	inv, e := indexSources([]string{a.project}, nil)
	mustApply(t, e)
	if len(inv.Skips["secret"]) != 1 || len(inv.Refused) != 1 || inv.Refused[0].File != "b.docx" || !slices.Equal(inv.Refused[0].Pages, []int{2}) {
		t.Error(inv.Skips, inv.Refused)
	}
}

func TestReadAllReplyStaysShort(t *testing.T) {
	files := map[string]string{}
	for i := range 300 {
		files[fmt.Sprintf("kaynak/bilesenler/ekran_%04d/gorunum.go", i)] = "package a\n"
	}
	a := readFixture(t, files)
	useFakeReader(t, a, func(_ int, c fakeCall) fakeAnswer {
		return fakeAnswer{text: `{"answer":"yok","evidence":[],"found":false}`}
	})
	r := runReading(t, a, toolArgs{Mode: "explore", Task: "x", readArgs: readArgs{ReadAll: true}})
	raw, e := a.waitDelegation(r.id, 0, true)
	mustApply(t, e)
	if list, _ := r.object["files_read"].([]any); len(raw) > 8000 || len(list) != maxListedFiles || r.number("files_read_count") != 300 {
		t.Error(len(raw), len(list), r.object["files_read_count"])
	}
	b, e := a.view()
	mustApply(t, e)
	saved, e := b.find(r.id).Delegate.exportReport()
	if mustApply(t, e); strings.Count(string(saved), "gorunum.go") != 300 {
		t.Error("the saved report lost names")
	}
}

func TestEmptyErrorFieldIsNotAFailedRead(t *testing.T) {
	for _, extra := range []string{`"Error":""`, `"Error":null`, `"Parameters":{"IncludeLineNumbers":true}`} {
		v := parseView([]byte(`{` + extra + `}`))
		if v.Unknown {
			t.Error(extra)
		}
	}
}

func TestWithheldValuesWithPadding(t *testing.T) {
	for _, in := range []string{
		"token=YWJjMTIzNDU2Nzg==\nDeğer YWJjMTIzNDU2Nzg idi\nson satır",
		"password=abc123de=xyz789\nDeğer abc123de=xyz789 idi\nson satır",
		"password=abc123de=xyz789\nDeğer abc123de idi\nson satır",
		"https://ali:gizem1234@sunucu/x\nDeğer gizem1234 idi\nson satır",
		"Bearer abcdefgh12345678==\nDeğer abcdefgh12345678 idi\nson satır",
		`{"a":"Ayar: \"parola\": \"kedicik99\"\nDeğer kedicik99 idi\nson satır"}`,
	} {
		got, n, e := withholdLines(in)
		if e != nil || n != 2 {
			t.Errorf("%q -> %q %d %v", in, got, n, e)
		}
	}
}

func TestEscapedLettersReachTheFilter(t *testing.T) {
	got, _, e := withholdLines(`{"answer":{"x":"\u015fifre: kedicik99"}}`)
	if e == nil {
		t.Error("kept", got)
	}
}

func TestOptionalFieldsOfListRounds(t *testing.T) {
	r, e := parseSchema(`{"type":"object","properties":{"rows":{"type":"array"},"count":{"type":"integer"},"unit":{"type":"string"}},"required":["rows"]}`)
	mustApply(t, e)
	var l listAnswer
	l.add(r, []byte(`{"rows":[1,2],"count":2,"unit":"m"}`))
	l.add(r, []byte(`{"rows":[3],"count":1,"unit":"m"}`))
	if got := string(l.value(r)); got != `{"rows":[1,2,3],"unit":"m"}` {
		t.Error(got)
	}
}

func TestNetworkPathsAreRefusedAtOnce(t *testing.T) {
	root := t.TempDir()
	start := time.Now()
	for _, p := range []string{`\\192.0.2.1\pay\a.log`, `//192.0.2.1/pay/a.log`, `\\.\COM1`, `\\?\C:\Windows\win.ini`} {
		if _, _, e := splitScope([]string{root}, []string{p}); e == nil {
			t.Error(p)
		}
		if _, e := loadConsultFiles([]string{root}, []string{p}, nil, ""); e == nil {
			t.Error(p)
		}
	}
	if d := time.Since(start); d > time.Second {
		t.Error("network was asked", d)
	}
	// A project on a share can still be named by its full path.
	if foreignVolume(`\\sunucu\pay\proje`, `//SUNUCU/pay/proje/a.log`) || !foreignVolume(`\\sunucu\pay\proje`, `\\sunucu\baska\a.log`) || foreignVolume(`C:\proje`, `D:\kayit\a.log`) {
		t.Error("wrong volume check")
	}
}

// A normal search sends one window of a line that is longer than a window.
func TestSearchQuotesAPartOfAVeryLongLine(t *testing.T) {
	long := strings.Repeat("a1;", 60000) + "function hedefIslev(){return 1}" + strings.Repeat("b2;", 60000)
	a := readFixture(t, map[string]string{"min.js": long + "\n"})
	useFakeReader(t, a, func(_ int, c fakeCall) fakeAnswer {
		if !strings.Contains(strings.Join(c.Docs, ""), "hedefIslev") {
			return fakeAnswer{text: `{"answer":"yok","evidence":[],"need_more":true}`}
		}
		return fakeAnswer{text: replyJSON(object{"answer": "min.js", "evidence": []object{{"file": "min.js", "line_start": 1, "line_end": 1, "quote": "function hedefIslev(){return 1}"}}})}
	})
	r := runReading(t, a, toolArgs{Mode: "explore", Task: "hedefIslev nerede?"})
	if r.err != nil || len(r.report.Evidence) != 1 || !strings.Contains(r.report.Evidence[0].Quote, "hedefIslev") {
		t.Error(r.err, r.object)
	}
}

// The time limit of a job must not throw away the rounds that are finished.
func TestReadAllKeepsRoundsWhenTheTimeEnds(t *testing.T) {
	a := bigFixture(t)
	before := lifetime
	limited, stop := context.WithCancel(before)
	t.Cleanup(func() { stop(); lifetime = before })
	f := useFakeReader(t, a, func(call int, c fakeCall) fakeAnswer {
		if call == 2 {
			stop()
		}
		return fakeAnswer{text: replyJSON(object{"answer": fmt.Sprintf("tur %d", call), "evidence": cite(c, "HATA"), "found": true})}
	})
	lifetime = limited
	r := runReading(t, a, toolArgs{Mode: "explore", Task: "Hataları özetle", readArgs: readArgs{ReadAll: true}})
	if r.err != nil || len(f.calls) != 2 || r.answer() != "tur 1" || r.object["answer_status"] != "partial" || r.object["round_error"] == nil || r.number("windows_read") != 8 {
		t.Error(r.err, r.object)
	}
}

func TestReadAllCountsPagesInLaterWindows(t *testing.T) {
	a := readFixture(t, nil)
	page := strings.Repeat("uzun metin ", 9000)
	mustApply(t, os.WriteFile(filepath.Join(a.project, "kitap.docx"), testDocx(t, "bir "+page, "iki "+page, "üç HEDEF CÜMLE"), 0600))
	useFakeReader(t, a, func(_ int, c fakeCall) fakeAnswer {
		rows := cite(c, "HEDEF CÜMLE")
		for _, r := range rows {
			r["quote"] = "üç HEDEF CÜMLE"
		}
		if len(c.Docs) < 2 || !strings.Contains(c.Docs[len(c.Docs)-1], "page ") {
			t.Error("windows", len(c.Docs))
		}
		return fakeAnswer{text: replyJSON(object{"answer": "3. sayfa", "evidence": rows, "found": true})}
	})
	r := runReading(t, a, toolArgs{Mode: "explore", Task: "HEDEF?", readArgs: readArgs{ReadAll: true}})
	if r.err != nil || len(r.report.Evidence) != 1 || r.report.Evidence[0].Page != 3 || r.object["answer_status"] != "found" {
		t.Error(r.err, r.object)
	}
}

// Whatever a model quotes, the returned text stands in the cited lines.
func TestQuoteMatchesAreLocalText(t *testing.T) {
	rnd := rand.New(rand.NewSource(7))
	words := []string{"a", "ş", "fiyat", "x=1", " ", "  ", "\t", "|", "9", "{", "}", "uzunbirkelime", strings.Repeat("k", 90), "日本"}
	for range 4000 {
		var lines []string
		for range 1 + rnd.Intn(6) {
			l := ""
			for range rnd.Intn(12) {
				l += words[rnd.Intn(len(words))]
			}
			lines = append(lines, l)
		}
		text := strings.Join(lines, "\n")
		i := rnd.Intn(len(text) + 1)
		j := i + rnd.Intn(len(text)-i+1)
		q, ok := matchQuote(lines, 5, text[i:j])
		if !ok {
			continue
		}
		if q.first < 5 || q.last < q.first || q.last >= 5+len(lines) {
			t.Fatalf("range %d-%d of %d", q.first, q.last, len(lines))
		}
		got := strings.Split(q.text, "\n")
		if len(got) != q.last-q.first+1 {
			t.Fatalf("%q has %d lines, range %d-%d", q.text, len(got), q.first, q.last)
		}
		for k, l := range got {
			if !strings.Contains(lines[q.first-5+k], l) {
				t.Fatalf("%q is not in %q", l, lines[q.first-5+k])
			}
		}
		if want, _ := squeeze(numberedLine.ReplaceAllString(text[i:j], "")); !q.clipped {
			if have, _ := squeeze(q.text); !strings.Contains(have, want) {
				t.Fatalf("%q lost %q", have, want)
			}
		}
	}
}

func TestChangedDocumentIsNamed(t *testing.T) {
	a := readFixture(t, map[string]string{"a.md": "bir\n"})
	mustApply(t, os.WriteFile(filepath.Join(a.project, "b.docx"), testDocx(t, "ilk"), 0600))
	useFakeReader(t, a, func(_ int, c fakeCall) fakeAnswer {
		if strings.Contains(c.Prompt, "Use original line numbers") {
			return fakeAnswer{text: `{"answer":"yok","evidence":[]}`}
		}
		return fakeAnswer{text: "tamam"}
	})
	for name, later := range map[string][]byte{"a.md": []byte("iki\n"), "b.docx": testDocx(t, "son")} {
		first := runReading(t, a, toolArgs{Mode: "consult", Task: "Özetle", Files: []string{name}})
		mustApply(t, first.err)
		mustApply(t, os.WriteFile(filepath.Join(a.project, name), later, 0600))
		r := runReading(t, a, toolArgs{ID: first.id, Task: "Başka?"})
		if r.err == nil || !strings.Contains(r.err.Error(), "belge 1 istekten sonra değişti") || !strings.Contains(r.err.Error(), name) || r.number("model_calls") != 0 {
			t.Error(name, r.err)
		}
	}
}

// When Neon cannot tell what the reader showed, the same windows must not be
// sent again until the budget is gone.
func TestSearchMovesOnWhenNoLineIsProven(t *testing.T) {
	files := map[string]string{}
	for i := range 20 {
		files[fmt.Sprintf("api/r%02d.go", i)] = fmt.Sprintf("package api\n\nfunc Route%d() {}\n", i)
	}
	a := readFixture(t, files)
	unknown := func(int, string) []any { return []any{object{"Limit": 5}} }
	seen := map[string]int{}
	useFakeReader(t, a, func(_ int, c fakeCall) fakeAnswer {
		if isPlan(c) {
			return fakeAnswer{text: `{"files":[],"terms":["route"]}`}
		}
		for _, m := range stagedHead.FindAllStringSubmatch(strings.Join(c.Docs, "\n"), -1) {
			seen[m[1]]++
		}
		return fakeAnswer{text: replyJSON(object{"answer": []string{fmt.Sprint(len(seen))}, "evidence": []object{}, "need_more": true}), views: unknown}
	})
	args := toolArgs{Mode: "explore", Task: "Bütün route adları", MaxCalls: 20, OutputSchema: []byte(`{"type":"array","items":{"type":"string"}}`)}
	r := runReading(t, a, args)
	if r.err != nil || len(seen) != 20 || r.number("model_calls") > 5 || r.object["answer_status"] != "partial" {
		t.Error(r.err, len(seen), r.number("model_calls"), r.object["answer_status"])
	}
}

// One call is not enough for two groups of windows. The error names what went
// wrong in that call, not only the empty budget.
func TestReadAllNamesTheCauseWhenTheBudgetIsGone(t *testing.T) {
	a := readFixture(t, map[string]string{"a.log": numbered("adim", 17200, nil)})
	for want, answer := range map[string]fakeAnswer{"answer_format": {text: "düz metin"}, "CLI": {fail: true}} {
		f := useFakeReader(t, a, func(int, fakeCall) fakeAnswer { return answer })
		r := runReading(t, a, toolArgs{Mode: "explore", Task: "x", MaxCalls: 1, readArgs: readArgs{ReadAll: true}})
		if r.err == nil || !strings.Contains(r.err.Error(), want) || r.answer() != answer.text || len(f.calls) != 1 {
			t.Error(want, r.err, r.answer(), len(f.calls))
		}
	}
}

// Whatever fails, the budget holds and an answer that was paid for comes back.
// Budgets 1 to 4 were tried once, 3 has the most different paths.
func TestReadAllBudgetAndFailures(t *testing.T) {
	const budget = 3
	a := readFixture(t, map[string]string{"a.log": numbered("adim", 17200, map[int]string{40: "HATA ilk"})})
	for _, schema := range []string{"", `{"type":"object","properties":{"n":{"type":"integer"}},"required":["n"]}`, `{"type":"array","items":{"type":"integer"}}`} {
		for broken := range 4 {
			good := 0
			f := useFakeReader(t, a, func(n int, c fakeCall) fakeAnswer {
				if n == broken {
					return fakeAnswer{fail: true}
				}
				good++
				var answer any = fmt.Sprint("tur", n)
				if strings.Contains(c.Prompt, `"integer"`) {
					if answer = []int{n}; strings.Contains(schema, "object") {
						answer = object{"n": n}
					}
				}
				if isMerge(c) {
					return fakeAnswer{text: replyJSON(object{"answer": answer, "evidence": []int{1}, "found": true})}
				}
				return fakeAnswer{text: replyJSON(object{"answer": answer, "evidence": cite(c, "HATA"), "found": true})}
			})
			r := runReading(t, a, toolArgs{Mode: "explore", Task: "x", MaxCalls: budget, OutputSchema: []byte(schema), readArgs: readArgs{ReadAll: true}})
			name := fmt.Sprintf("%.20s broken %d", schema, broken)
			if len(f.calls) > budget || r.number("model_calls") != len(f.calls) {
				t.Error(name, "calls", len(f.calls), r.number("model_calls"))
			}
			if (good > 0) != (r.answer() != "") {
				t.Error(name, "answer lost", r.answer(), r.err)
			}
			if complete := r.object["answer_status"] == "found"; complete != (r.number("windows_read") == r.number("windows_total") && (broken == 0 || broken > len(f.calls))) {
				t.Error(name, r.object["answer_status"], r.object["windows_read"], r.object["windows_total"])
			}
		}
	}
}
