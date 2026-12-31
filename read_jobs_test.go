package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func numbered(prefix string, n int, special map[int]string) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		if s := special[i]; s != "" {
			b.WriteString(s + "\n")
		} else {
			fmt.Fprintf(&b, "%s %d %s\n", prefix, i, strings.Repeat("x", 100))
		}
	}
	return b.String()
}

var stagedRow = regexp.MustCompile(`(?m)^([0-9]+)\|(.*)$`)
var stagedHead = regexp.MustCompile(`(?m)^===== (.+), lines ([0-9]+)-([0-9]+) of ([0-9]+)`)

// cite finds the lines that hold a word and answers like a careful model.
func cite(c fakeCall, word string) (rows []object) {
	for _, doc := range c.Docs {
		name := ""
		for line := range strings.SplitSeq(doc, "\n") {
			if m := stagedHead.FindStringSubmatch(line); m != nil {
				name = m[1]
			} else if m := stagedRow.FindStringSubmatch(line); m != nil && strings.Contains(m[2], word) {
				n, _ := strconv.Atoi(m[1])
				rows = append(rows, object{"file": name, "line_start": n, "line_end": n, "quote": m[2]})
			}
		}
	}
	return rows
}

func replyJSON(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

// shortLines keeps a file below the byte limit of one view.
func shortLines(text string) string { return strings.ReplaceAll(text, strings.Repeat("x", 100), "x") }

func isMerge(c fakeCall) bool { return strings.HasPrefix(c.Prompt, "Merge notes.") }
func isPlan(c fakeCall) bool  { return strings.HasPrefix(c.Prompt, "Search inventory.") }

// A diary of 370 KB keeps its newest decision at the end. The old search read
// one window and answered with the outdated line.
func TestReadAllReachesTheLastLineInOneCall(t *testing.T) {
	diary := numbered("gunluk", 3000, map[int]string{201: "Karar: eski yol", 2902: "Karar: yeni yol"})
	a := readFixture(t, map[string]string{"notlar/gunluk.md": diary, "notlar/ek.md": "kisa not\n"})
	f := useFakeReader(t, a, func(_ int, c fakeCall) fakeAnswer {
		rows := cite(c, "Karar:")
		return fakeAnswer{text: replyJSON(object{"answer": fmt.Sprintf("%d karar", len(rows)), "evidence": rows, "found": true})}
	})
	r := runReading(t, a, toolArgs{Mode: "explore", Task: "Son karar nedir?", readArgs: readArgs{ReadAll: true}})
	if r.err != nil || r.object["success"] != true || r.answer() != "2 karar" || r.object["answer_status"] != "found" {
		t.Fatal(r.err, r.object)
	}
	if len(f.calls) != 1 || r.number("windows_total") != 4 || r.number("windows_read") != 4 || r.object["partially_read"] != nil {
		t.Fatal(len(f.calls), r.object)
	}
	if got := r.names("files_read"); got != "notlar/ek.md, notlar/gunluk.md" {
		t.Fatal(got)
	}
	last := r.report.Evidence[len(r.report.Evidence)-1]
	if last.Start != 2902 || last.File != "notlar/gunluk.md" || last.Quote != "Karar: yeni yol" {
		t.Fatal(last)
	}
}

func bigFixture(t *testing.T) *App {
	return readFixture(t, map[string]string{"log/derleme.log": numbered("adim", 26000, map[int]string{40: "HATA ilk", 13000: "HATA orta", 25990: "HATA son"})})
}

func TestReadAllMergesRoundsAndReportsUnreadLines(t *testing.T) {
	a := bigFixture(t)
	var notes string
	model := func(_ int, c fakeCall) fakeAnswer {
		if isMerge(c) {
			notes = strings.Join(c.Docs, "")
			return fakeAnswer{text: `{"answer":"birleşik özet","evidence":[2,1,99],"found":true}`}
		}
		rows := cite(c, "HATA")
		return fakeAnswer{text: replyJSON(object{"answer": fmt.Sprintf("bu bölümde %d hata", len(rows)), "evidence": rows, "found": len(rows) > 0})}
	}
	f := useFakeReader(t, a, model)
	all := readArgs{ReadAll: true}
	r := runReading(t, a, toolArgs{Mode: "explore", Task: "Hataları özetle", MaxCalls: 8, readArgs: all})
	if r.err != nil || len(f.calls) != 4 || !isMerge(f.calls[3]) || r.answer() != "birleşik özet" || r.object["answer_status"] != "found" {
		t.Fatal(r.err, len(f.calls), r.object)
	}
	if e := r.report.Evidence; len(e) != 2 || e[0].Start != 13000 || e[1].Start != 40 {
		t.Fatal(e)
	}
	if !strings.Contains(notes, "bu bölümde 1 hata") || !strings.Contains(notes, "log/derleme.log lines 1-") || !strings.Contains(notes, "[3] log/derleme.log:25990-25990 HATA son") {
		t.Fatal(notes)
	}
	if roles, _ := r.object["calls_by_role"].(map[string]any); roles["explore_merge"] != 1.0 || roles["explore_plan"] != nil || roles["explore"] != 3.0 {
		t.Fatal(roles)
	}

	// Three calls read two of three groups and keep the last one for merging.
	r = runReading(t, a, toolArgs{Mode: "explore", Task: "Hataları özetle", MaxCalls: 3, readArgs: all})
	if r.err != nil || r.number("model_calls") != 3 || r.object["answer_status"] != "partial" || r.number("windows_read") != 16 || r.number("windows_total") <= 16 {
		t.Fatal(r.err, r.object)
	}
	if got := r.names("partially_read"); !strings.HasPrefix(got, "log/derleme.log [[") || !strings.HasSuffix(got, " 26000]]") || r.names("files_read") != "" {
		t.Fatal(got, r.object["files_read"])
	}

	// With two calls both go to reading. The answers follow one another.
	r = runReading(t, a, toolArgs{Mode: "explore", Task: "Hataları özetle", MaxCalls: 2, readArgs: all})
	if r.answer() != "bu bölümde 1 hata\n\nbu bölümde 1 hata" || r.object["round_error"] != nil || r.number("windows_read") != 16 {
		t.Fatal(r.object)
	}
}

func TestReadAllKeepsAnswersWhenRoundsFail(t *testing.T) {
	a := bigFixture(t)
	model := func(call int, c fakeCall) fakeAnswer {
		if isMerge(c) || call == 2 {
			return fakeAnswer{fail: true}
		}
		rows := cite(c, "HATA")
		return fakeAnswer{text: replyJSON(object{"answer": fmt.Sprintf("tur %d", call), "evidence": rows, "found": true})}
	}
	f := useFakeReader(t, a, model)
	r := runReading(t, a, toolArgs{Mode: "explore", Task: "Hataları özetle", MaxCalls: 12, readArgs: readArgs{ReadAll: true}})
	if r.err != nil || r.object["success"] != true || r.object["answer_status"] != "partial" || r.object["round_error"] == nil {
		t.Fatal(r.err, r.object)
	}
	// The lost group is read again at the end, so nothing stays unread.
	if r.answer() != "tur 1\n\ntur 3\n\ntur 4" || len(f.calls) != 5 || r.object["partially_read"] != nil || r.number("windows_read") != r.number("windows_total") {
		t.Fatal(r.answer(), len(f.calls), r.object)
	}
	if len(r.report.Evidence) != 3 {
		t.Fatal(r.report.Evidence)
	}
}

func TestReadAllAsksAgainForLinesTheReaderDidNotShow(t *testing.T) {
	a := readFixture(t, map[string]string{"a.md": shortLines(numbered("satir", 900, map[int]string{880: "SON KAYIT"}))})
	lazy := func(int, string) []any { return []any{object{}} }
	f := useFakeReader(t, a, func(_ int, c fakeCall) fakeAnswer {
		if isMerge(c) {
			return fakeAnswer{text: `{"answer":"tamam","evidence":[1],"found":true}`}
		}
		rows := cite(c, "SON KAYIT")
		return fakeAnswer{text: replyJSON(object{"answer": "x", "evidence": rows, "found": len(rows) > 0}), views: lazy}
	})
	r := runReading(t, a, toolArgs{Mode: "explore", Task: "Son kayıt?", readArgs: readArgs{ReadAll: true}})
	if len(f.calls) != 3 || r.object["partially_read"] != nil || r.number("windows_read") != 1 || r.names("files_read") != "a.md" {
		t.Fatal(len(f.calls), r.object)
	}
	// The second call holds only the lines that were missing.
	if m := stagedHead.FindStringSubmatch(f.calls[1].Docs[0]); m == nil || m[2] != "800" || m[3] != "900" {
		t.Fatal(m)
	}
}

func TestReadAllPacksSmallFilesAndProvesAbsence(t *testing.T) {
	files := map[string]string{}
	for i := range 60 {
		files[fmt.Sprintf("k/d%02d.go", i)] = fmt.Sprintf("package k\n\nfunc F%d() {}\n", i)
	}
	a := readFixture(t, files)
	f := useFakeReader(t, a, func(_ int, c fakeCall) fakeAnswer {
		return fakeAnswer{text: `{"answer":"Aranan bölüm yok.","evidence":[],"found":false}`}
	})
	args := toolArgs{Mode: "explore", Task: "Vergi hesabı var mı?", Paths: []string{"k"}, readArgs: readArgs{ReadAll: true}}
	r := runReading(t, a, args)
	if len(f.calls) != 1 || len(f.calls[0].Docs) != 1 || r.object["answer_status"] != "not_found_in_scope" || r.number("files_read_count") != 60 || r.answer() != "Aranan bölüm yok." {
		t.Fatal(len(f.calls), r.object)
	}
	// One skipped file is enough to make the statement about the scope wrong.
	mustApply(t, os.WriteFile(filepath.Join(a.project, "k", "gizli.txt"), []byte("ilk\ndb_password=kedicik99\n"), 0600))
	r = runReading(t, a, args)
	if r.object["answer_status"] != "partial" || r.object["answer_verified"] != false {
		t.Fatal(r.object)
	}
	raw := replyJSON(r.object["refused_files"])
	if !strings.Contains(raw, `"file":"k/gizli.txt"`) || !strings.Contains(raw, `"lines":[2]`) || strings.Contains(replyJSON(r.object), "kedicik99") {
		t.Fatal(raw)
	}
}

func TestReadAllArguments(t *testing.T) {
	a := readFixture(t, map[string]string{"a.md": "bir\n"})
	useFakeReader(t, a, func(int, fakeCall) fakeAnswer {
		return fakeAnswer{text: `{"answer":"bir","evidence":[{"file":"a.md","line_start":1,"line_end":1,"quote":"bir"}],"found":true}`}
	})
	all := readArgs{ReadAll: true}
	none := func(string) error { return nil }
	if _, e := a.acceptDelegation(toolArgs{Mode: "consult", Task: "x", RequestID: "oku.0001", readArgs: all}, none); e == nil || !strings.Contains(e.Error(), "neon_explore") {
		t.Fatal(e)
	}
	r := runReading(t, a, toolArgs{Mode: "explore", Task: "x", RequestID: "oku.0002", readArgs: all})
	if _, e := a.acceptDelegation(toolArgs{Mode: "explore", Task: "x", RequestID: "oku.0002", AllowUpload: true}, none); e == nil {
		t.Fatal("read_all is not part of the request fingerprint")
	}
	if _, e := a.acceptDelegation(toolArgs{ID: r.id, Task: "y", RequestID: "oku.0003", AllowUpload: true, readArgs: all}, none); e == nil || !strings.Contains(e.Error(), "devam sorusu") {
		t.Fatal(e)
	}
	next := runReading(t, a, toolArgs{ID: r.id, Task: "y", RequestID: "oku.0004"})
	if next.err != nil || next.object["read_all"] != true || next.number("windows_read") != 1 || next.object["answer_status"] != "found" {
		t.Fatal(next.err, next.object)
	}
}

// A follow-up sees only what the first job has read and keeps saying so.
func TestFollowUpOfUnfinishedReadStaysPartial(t *testing.T) {
	a := readFixture(t, map[string]string{"a.md": numbered("a", 12000, nil), "b.md": numbered("b", 300, nil)})
	f := useFakeReader(t, a, func(_ int, c fakeCall) fakeAnswer {
		return fakeAnswer{text: `{"answer":"yok","evidence":[],"found":false}`}
	})
	first := runReading(t, a, toolArgs{Mode: "explore", Task: "x", MaxCalls: 1, readArgs: readArgs{ReadAll: true}})
	if first.err != nil || first.object["answer_status"] != "partial" || first.names("partially_read") == "" {
		t.Fatal(first.err, first.object)
	}
	source := func(id string) string { b, _ := a.view(); return b.find(id).Delegate.Source }
	second := runReading(t, a, toolArgs{ID: first.id, Task: "y"})
	if second.err != nil || second.object["answer_status"] != "partial" || second.names("partially_read") != first.names("partially_read") {
		t.Fatal(second.err, second.names("partially_read"), first.names("partially_read"))
	}
	if source(first.id) != source(second.id) || len(f.calls) != 2 {
		t.Fatal("follow-up changed its sources", len(f.calls))
	}
	mustApply(t, os.WriteFile(filepath.Join(a.project, "a.md"), []byte("baska\n"), 0600))
	stale := runReading(t, a, toolArgs{ID: first.id, Task: "z"})
	if stale.err == nil || !strings.Contains(stale.err.Error(), "değişti") || stale.number("model_calls") != 0 {
		t.Fatal(stale.err, stale.object)
	}
}

// Jobs of 6.3.5 counted the empty text after the last line break as a line.
func TestFollowUpLoadsRowsOfEarlierVersions(t *testing.T) {
	a := readFixture(t, map[string]string{"a.md": "bir\niki\n"})
	useFakeReader(t, a, func(_ int, c fakeCall) fakeAnswer {
		return fakeAnswer{text: replyJSON(object{"answer": "iki", "evidence": cite(c, "iki"), "found": true})}
	})
	first := runReading(t, a, toolArgs{Mode: "explore", Task: "x"})
	old := fmt.Sprintf(`[{"Name":"a.md","Digest":%q,"First":1,"Last":3,"Truncated":false}]`, documentDigest([]byte("bir\niki\n")))
	mustApply(t, a.update(first.id, "", func(job *taskItem) { job.Delegate.Source, job.Delegate.Coverage = old, nil }))
	next := runReading(t, a, toolArgs{ID: first.id, Task: "y"})
	if next.err != nil || next.names("files_read") != "a.md" || next.object["answer_status"] != "found" {
		t.Fatal(next.err, next.object)
	}
}

// Round one reads the window of the first match. The missing decision stands
// in another part of the same file.
func TestSearchReturnsToAnOpenedFile(t *testing.T) {
	a := readFixture(t, map[string]string{"gunluk.md": numbered("gunluk", 6000, map[int]string{200: "karar karar ilk", 5800: "sonuc bolumu son"}), "b.md": "baska\n"})
	f := useFakeReader(t, a, func(_ int, c fakeCall) fakeAnswer {
		if isPlan(c) {
			return fakeAnswer{text: `{"files":[1,900],"terms":["karar"]}`}
		}
		rows := cite(c, "sonuc bolumu")
		return fakeAnswer{text: replyJSON(object{"answer": "yanıt", "evidence": rows, "need_more": len(rows) == 0, "next_terms": []string{"sonuc", "bolumu"}})}
	})
	r := runReading(t, a, toolArgs{Mode: "explore", Task: "karar nerede?"})
	if r.err != nil || len(f.calls) != 3 || r.object["answer_status"] != "found" || r.report.Evidence[0].Start != 5800 {
		t.Fatal(r.err, len(f.calls), r.object)
	}
	if !strings.Contains(r.names("partially_read"), "gunluk.md") || strings.Contains(r.names("files_read"), "gunluk.md") {
		t.Fatal(r.object)
	}
}

func TestSecondRoundFailureKeepsTheFirstAnswer(t *testing.T) {
	files := map[string]string{}
	for i := range 12 {
		files[fmt.Sprintf("m/f%02d.go", i)] = fmt.Sprintf("package m\n\nfunc Fiyat%d() int { return %d }\n", i, i)
	}
	a := readFixture(t, files)
	for _, last := range []fakeAnswer{{fail: true}, {text: "bozuk { yanıt"}} {
		f := useFakeReader(t, a, func(_ int, c fakeCall) fakeAnswer {
			if isPlan(c) {
				return fakeAnswer{text: `{"files":[],"terms":["fiyat"]}`}
			}
			if rows := cite(c, "Fiyat0()"); rows != nil {
				return fakeAnswer{text: replyJSON(object{"answer": "ilk parça", "evidence": rows, "need_more": true, "next_terms": []string{"fiyat"}})}
			}
			return last
		})
		r := runReading(t, a, toolArgs{Mode: "explore", Task: "Fiyat nerede?"})
		if r.err != nil || r.object["success"] != true || r.object["answer_status"] != "partial" || r.object["round_error"] == nil || r.answer() != "ilk parça" || len(r.report.Evidence) != 1 {
			t.Fatal(r.err, len(f.calls), r.object)
		}
	}
}

// The planner only gives hints. A broken plan must not lose the question.
func TestSearchWorksWithoutAUsablePlan(t *testing.T) {
	a := readFixture(t, map[string]string{"a.go": "package a\n\nfunc Kargo() {}\n", "b.go": "package a\n"})
	for _, plan := range []string{"not json", `{"files":[7,0,-1],"terms":[]}`} {
		useFakeReader(t, a, func(_ int, c fakeCall) fakeAnswer {
			if isPlan(c) {
				return fakeAnswer{text: plan}
			}
			return fakeAnswer{text: replyJSON(object{"answer": "a.go", "evidence": cite(c, "Kargo")})}
		})
		if r := runReading(t, a, toolArgs{Mode: "explore", Task: "Kargo nerede?"}); r.err != nil || r.object["answer_status"] != "found" {
			t.Fatal(r.err, r.object)
		}
	}
}

func TestPartialViewIsNeverAbsence(t *testing.T) {
	a := readFixture(t, map[string]string{"derleme.log": shortLines(numbered("adim", 1000, map[int]string{970: "HATA burada"}))})
	view := []any{object{}}
	useFakeReader(t, a, func(_ int, c fakeCall) fakeAnswer {
		return fakeAnswer{text: `{"answer":"hata yok","evidence":[],"found":false}`, views: func(int, string) []any { return view }}
	})
	r := runReading(t, a, toolArgs{Mode: "explore", Task: "hata var mı?", MaxCalls: 1})
	if r.object["answer_status"] != "partial" || r.names("partially_read") != "derleme.log [[800 1000]]" || r.names("files_read") != "" {
		t.Fatal(r.object)
	}
	view = []any{object{"StartLine": 1, "EndLine": 800}, object{"StartLine": "801", "EndLine": 1001.0}}
	r = runReading(t, a, toolArgs{Mode: "explore", Task: "hata var mı?", MaxCalls: 1})
	if r.object["answer_status"] != "not_found_in_scope" || r.names("files_read") != "derleme.log" || r.object["partially_read"] != nil {
		t.Fatal(r.object)
	}
}

func TestConsultReportsWhatWasRead(t *testing.T) {
	long := numbered("satir", 2000, nil)
	a := readFixture(t, map[string]string{"kisa.md": "bir\niki\n", "orta.log": numbered("adim", 1000, nil), "uzun.md": long})
	useFakeReader(t, a, func(_ int, c fakeCall) fakeAnswer {
		return fakeAnswer{text: "document-01 kısa, document-02 uzun", views: func(doc int, text string) []any {
			switch doc {
			case 1:
				return []any{object{}}
			case 2:
				return []any{object{"StartLine": 1, "EndLine": 20}}
			}
			return wholeFile(doc, text)
		}}
	})
	r := runReading(t, a, toolArgs{Mode: "consult", Task: "Özetle", Files: []string{"kisa.md", "orta.log", "uzun.md"}})
	if r.err != nil || r.object["success"] != true || r.names("files_read") != "kisa.md" || r.names("truncated_files") != "uzun.md" {
		t.Fatal(r.err, r.object)
	}
	want := lineCount([]byte(long[:maxConsultText]))
	if got := r.names("partially_read"); got != fmt.Sprintf("orta.log [[21 1000]], uzun.md [[%d 2000]]", want) {
		t.Fatal(got)
	}
}

func TestConsultPagesWithoutQuotes(t *testing.T) {
	a := readFixture(t, nil)
	mustApply(t, os.WriteFile(filepath.Join(a.project, "sozlesme.docx"), testDocx(t, "İlk madde", "İkinci sayfa maddesi"), 0600))
	reply := `{"answer":"Sözleşmede böyle bir madde yok.","evidence":[]}`
	f := useFakeReader(t, a, func(int, fakeCall) fakeAnswer { return fakeAnswer{text: reply} })
	args := toolArgs{Mode: "consult", Task: "Cayma maddesi var mı?", Files: []string{"sozlesme.docx"}}
	r := runReading(t, a, args)
	if r.err != nil || r.object["success"] != true || r.object["report"] != "Sözleşmede böyle bir madde yok." || r.object["answer_verified"] != false || r.object["evidence"] != nil || len(f.calls) != 1 {
		t.Fatal(r.err, r.object)
	}
	if strings.Contains(f.calls[0].Docs[0], "sozlesme") {
		t.Fatal("consult showed a local name")
	}
	line := cite(f.calls[0], "kinci sayfa")[0]["line_start"]
	reply = fmt.Sprintf(`{"answer":"var","evidence":[{"file":"document-01","line_start":%v,"line_end":%v,"quote":"%v|İkinci sayfa"}]}`, line, line, line)
	r = runReading(t, a, args)
	got := replyJSON(r.object["evidence"])
	if !strings.Contains(got, `"page":2`) || !strings.Contains(got, `"quote":"İkinci sayfa maddesi"`) || r.object["answer_verified"] != nil {
		t.Fatal(got, r.object)
	}
}

func TestBrokenJSONGetsOneRetryAndIsNotLost(t *testing.T) {
	a := readFixture(t, map[string]string{"a.md": "bir\n"})
	good := `{"answer":"bir","evidence":[{"file":"a.md","line_start":1,"line_end":1,"quote":"bir"}]}`
	f := useFakeReader(t, a, func(call int, c fakeCall) fakeAnswer {
		if strings.Contains(c.Prompt, "failed validation") {
			return fakeAnswer{text: good}
		}
		return fakeAnswer{text: "yanıt: bir"}
	})
	r := runReading(t, a, toolArgs{Mode: "explore", Task: "x"})
	if r.err != nil || len(f.calls) != 2 || r.answer() != "bir" {
		t.Fatal(r.err, r.object)
	}
	r = runReading(t, a, toolArgs{Mode: "explore", Task: "x", MaxCalls: 1})
	if !errors.Is(r.err, errAnswer) || r.object["success"] != false || r.answer() != "yanıt: bir" || !strings.Contains(fmt.Sprint(r.object["error"]), "bütçesi") {
		t.Fatal(r.err, r.object)
	}
}

// Plain text from one of several rounds is still a note for the merge. A list
// that breaks its schema is lost, so its lines may not count as read.
func TestMalformedRoundsAreNotCountedAsRead(t *testing.T) {
	a := bigFixture(t)
	text := "düz metin not"
	f := useFakeReader(t, a, func(_ int, c fakeCall) fakeAnswer {
		if isMerge(c) {
			if !strings.Contains(c.Docs[0], text) {
				t.Error("plain text note is missing")
			}
			return fakeAnswer{text: `{"answer":"özet","evidence":[1],"found":true}`}
		}
		if rows := cite(c, "HATA orta"); rows != nil {
			return fakeAnswer{text: text}
		}
		if strings.Contains(c.Prompt, `"array"`) {
			return fakeAnswer{text: replyJSON(object{"answer": []int{len(cite(c, "adim"))}, "evidence": cite(c, "HATA")})}
		}
		return fakeAnswer{text: replyJSON(object{"answer": "tur", "evidence": cite(c, "HATA"), "found": true})}
	})
	args := toolArgs{Mode: "explore", Task: "Hataları özetle", MaxCalls: 10, readArgs: readArgs{ReadAll: true}}
	r := runReading(t, a, args)
	if r.err != nil || r.answer() != "özet" || len(f.calls) != 5 || r.object["round_error"] == nil || r.number("windows_read") != r.number("windows_total") {
		t.Fatal(r.err, len(f.calls), r.object)
	}
	args.OutputSchema = json.RawMessage(`{"type":"array","items":{"type":"integer"}}`)
	r = runReading(t, a, args)
	if r.err != nil || r.object["answer_status"] != "partial" || r.number("windows_read") != r.number("windows_total")-8 || r.names("partially_read") == "" || r.names("files_read") != "" {
		t.Fatal(r.err, r.object)
	}
}

func TestSchemaMismatchReturnsTheLastAnswer(t *testing.T) {
	a := readFixture(t, map[string]string{"a.md": "bir\n"})
	f := useFakeReader(t, a, func(int, fakeCall) fakeAnswer { return fakeAnswer{text: `{"adet":"üç"}`} })
	schema := json.RawMessage(`{"type":"object","properties":{"adet":{"type":["integer","null"]}},"required":["adet"]}`)
	args := toolArgs{Mode: "consult", Task: "Kaç?", Files: []string{"a.md"}, OutputSchema: schema}
	r := runReading(t, a, args)
	if !errors.Is(r.err, errSchema) || r.object["success"] != false || r.object["schema_valid"] != false || reportText(r.object) != `{"adet":"üç"}` || len(f.calls) != 2 {
		t.Fatal(r.err, r.object)
	}
	if e := fmt.Sprint(r.object["error"]); !strings.Contains(e, "$.adet: integer") || strings.Contains(e, "üç") || !strings.Contains(f.calls[1].Prompt, "$.adet: integer") {
		t.Fatal(e)
	}
	useFakeReader(t, a, func(int, fakeCall) fakeAnswer { return fakeAnswer{text: `{"adet":null}`} })
	if r = runReading(t, a, args); r.err != nil || r.object["schema_valid"] != true {
		t.Fatal(r.err, r.object)
	}
	// The same rules hold without documents.
	agent := func(*App, string, string) (string, error) { return "```json\n{\"adet\":3}\n```", nil }
	args.Files = nil
	if r = runReading(t, a, args, agent); r.err != nil || reportText(r.object) != `{"adet":3}` {
		t.Fatal(r.err, r.object)
	}
}

func TestListSchemaIsCollectedOverRounds(t *testing.T) {
	files := map[string]string{}
	for i := range 20 {
		files[fmt.Sprintf("api/r%02d.go", i)] = fmt.Sprintf("package api\n\nfunc Route%d() {}\nfunc RouteShared() {}\n", i)
	}
	a := readFixture(t, files)
	route := regexp.MustCompile(`func (Route\w+)`)
	f := useFakeReader(t, a, func(_ int, c fakeCall) fakeAnswer {
		if isPlan(c) {
			return fakeAnswer{text: `{"files":[],"terms":["route"]}`}
		}
		names := []string{}
		for _, m := range route.FindAllStringSubmatch(strings.Join(c.Docs, "\n"), -1) {
			names = append(names, m[1])
		}
		return fakeAnswer{text: replyJSON(object{"answer": object{"routes": names, "note": "n"}, "evidence": cite(c, "func Route")[:1]})}
	})
	schema := json.RawMessage(`{"type":"object","title":"liste","properties":{"routes":{"type":"array","items":{"type":"string"},"minItems":15,"maxItems":30},"note":{"type":"string"}},"required":["routes"]}`)
	args := toolArgs{Mode: "explore", Task: "Bütün route adları", OutputSchema: schema}
	r := runReading(t, a, args)
	var got struct {
		Routes []string
		Note   string
	}
	mustApply(t, json.Unmarshal(r.report.Answer, &got))
	if r.err != nil || len(got.Routes) != 21 || got.Note != "n" || len(f.calls) != 4 || r.object["answer_status"] != "found" || r.object["schema_valid"] != true {
		t.Fatal(r.err, len(got.Routes), len(f.calls), r.object)
	}
	args.OutputSchema = json.RawMessage(strings.Replace(string(schema), `"maxItems":30`, `"maxItems":16`, 1))
	if r = runReading(t, a, args); r.number("items_omitted") != 5 || r.object["schema_valid"] != true {
		t.Fatal(r.err, r.object)
	}
	args.readArgs.ReadAll = true
	if r = runReading(t, a, args); r.err != nil || r.number("model_calls") != 1 || r.number("windows_read") != 20 {
		t.Fatal(r.err, r.object)
	}
	args.OutputSchema = json.RawMessage(strings.Replace(string(schema), `"minItems":15`, `"minItems":25`, 1))
	if r = runReading(t, a, args); !errors.Is(r.err, errSchema) || r.object["schema_valid"] != false || len(r.report.Answer) == 0 {
		t.Fatal(r.err, r.object)
	}
}

func TestObjectSchemaOverManyRoundsUsesTheMergeCall(t *testing.T) {
	a := bigFixture(t)
	f := useFakeReader(t, a, func(_ int, c fakeCall) fakeAnswer {
		if isMerge(c) {
			return fakeAnswer{text: `{"answer":{"hata":3},"evidence":[],"found":true}`}
		}
		if strings.Contains(c.Prompt, `"hata"`) {
			return fakeAnswer{text: replyJSON(object{"answer": object{"hata": 1}, "evidence": cite(c, "HATA")})}
		}
		return fakeAnswer{text: replyJSON(object{"answer": "not", "evidence": cite(c, "HATA"), "found": true})}
	})
	args := toolArgs{Mode: "explore", Task: "Kaç hata var?", MaxCalls: 8, readArgs: readArgs{ReadAll: true}, OutputSchema: json.RawMessage(`{"type":"object","properties":{"hata":{"type":"integer"}},"required":["hata"]}`)}
	r := runReading(t, a, args)
	if r.err != nil || string(r.report.Answer) != `{"hata":3}` || len(f.calls) != 4 || len(r.report.Evidence) != 3 {
		t.Fatal(r.err, len(f.calls), r.object)
	}
	// Two calls cannot read twice and merge. The first group answers alone.
	args.MaxCalls = 2
	r = runReading(t, a, args)
	if r.err != nil || string(r.report.Answer) != `{"hata":1}` || r.object["answer_status"] != "partial" || r.number("model_calls") != 1 {
		t.Fatal(r.err, r.object)
	}
}

func TestSecretLinesAreTakenOutOfAnswers(t *testing.T) {
	a := readFixture(t, map[string]string{"a.md": "bir\niki\n"})
	text := "İlk bulgu\nAyar db_password=kedicik99 idi\nDeğer kedicik99 olarak kaldı\nSon bulgu"
	useFakeReader(t, a, func(_ int, c fakeCall) fakeAnswer {
		if strings.Contains(c.Prompt, "Use original line numbers") {
			return fakeAnswer{text: replyJSON(object{"answer": text, "evidence": cite(c, "iki"), "found": true})}
		}
		return fakeAnswer{text: text}
	})
	clean := "İlk bulgu\n" + withheldLine + "\n" + withheldLine + "\nSon bulgu"
	r := runReading(t, a, toolArgs{Mode: "consult", Task: "Özetle", Files: []string{"a.md"}})
	if r.err != nil || r.object["report"] != clean || r.number("withheld_lines") != 2 {
		t.Fatal(r.err, r.object)
	}
	r = runReading(t, a, toolArgs{Mode: "explore", Task: "Özetle"})
	if r.err != nil || r.answer() != clean || r.number("withheld_lines") != 2 || r.object["answer_status"] != "found" || strings.Contains(replyJSON(r.object), "kedicik99") {
		t.Fatal(r.err, r.object)
	}
	text = "Anahtar\n-----BEGIN PRIVATE KEY-----\nabc\n"
	for _, mode := range []toolArgs{{Mode: "consult", Files: []string{"a.md"}}, {Mode: "explore"}} {
		mode.Task = "Özetle"
		if r = runReading(t, a, mode); r.err == nil || r.object["report"] != nil || r.object["success"] != false {
			t.Fatal(r.err, r.object)
		}
	}
}

func TestDroppedQuotesAreCounted(t *testing.T) {
	long := "const mesaj = '" + strings.Repeat("uzun metin ", 120) + "HEDEF BURADA" + strings.Repeat(" devam eden", 100) + "';"
	a := readFixture(t, map[string]string{"a.js": "// a\n" + long + "\n"})
	quote := "HEDEF BURADA devam eden"
	f := useFakeReader(t, a, func(int, fakeCall) fakeAnswer {
		return fakeAnswer{text: replyJSON(object{"answer": "2. satır", "evidence": []object{
			{"file": "a.js", "line_start": 2, "line_end": 2, "quote": quote},
			{"file": "a.js", "line_start": 1, "line_end": 1, "quote": "uydurma satır"},
		}})}
	})
	r := runReading(t, a, toolArgs{Mode: "explore", Task: "HEDEF nerede?"})
	if r.err != nil || len(f.calls) != 1 || r.object["answer_status"] != "found" || r.number("evidence_dropped") != 1 || len(r.report.Evidence) != 1 {
		t.Fatal(r.err, r.object)
	}
	ev := r.report.Evidence[0]
	if !ev.Verified || !ev.Clipped || !strings.Contains(ev.Quote, quote) || !strings.Contains(long, ev.Quote) || len([]rune(ev.Quote)) != maxQuoteLine {
		t.Fatal(ev)
	}
	quote = "HEDEF ORADA"
	r = runReading(t, a, toolArgs{Mode: "explore", Task: "HEDEF nerede?", MaxCalls: 1})
	if r.object["answer_status"] != "partial" || r.number("evidence_dropped") != 2 || plainAnswer(r.report.Unverified) != "2. satır" || !strings.Contains(r.answer(), "doğrulanmış kanıt bulunamadı") {
		t.Fatal(r.object)
	}
}

func TestCompactReplyCountsSkippedFiles(t *testing.T) {
	files := map[string]string{"a.go": "package a\n\nfunc Kargo() {}\n"}
	for i := range 30 {
		files[fmt.Sprintf("res/uzun_bir_dosya_adi_%02d.xyz", i)] = "x"
	}
	a := readFixture(t, files)
	useFakeReader(t, a, func(_ int, c fakeCall) fakeAnswer {
		return fakeAnswer{text: replyJSON(object{"answer": "a.go", "evidence": cite(c, "Kargo")})}
	})
	r := runReading(t, a, toolArgs{Mode: "explore", Task: "Kargo nerede?"})
	if r.object["skipped_files"] == nil {
		t.Fatal("full reply lost the list")
	}
	raw, e := a.waitDelegation(r.id, 0, true)
	mustApply(t, e)
	if !strings.Contains(raw, `"skipped_by_reason":{"unsupported":30}`) || strings.Contains(raw, ".xyz") {
		t.Fatal(raw)
	}
	b, e := a.view()
	mustApply(t, e)
	saved, e := b.find(r.id).Delegate.exportReport()
	mustApply(t, e)
	if strings.Count(string(saved), ".xyz") != 30 {
		t.Fatal(string(saved))
	}
}

func TestApprovedFolderFilesReachConsultAndExplore(t *testing.T) {
	a := readFixture(t, map[string]string{"proje.md": "proje dosyası\n"})
	outside := filepath.Join(t.TempDir(), "tool-results")
	mustApply(t, os.MkdirAll(outside, 0700))
	log := filepath.Join(outside, "derleme.log")
	utf16le := []byte{0xff, 0xfe}
	for _, r := range "adım bir\r\nHATA: bağlantı yok\r\n" {
		utf16le = append(utf16le, byte(r), byte(r>>8))
	}
	mustApply(t, os.WriteFile(log, utf16le, 0600))
	f := useFakeReader(t, a, func(_ int, c fakeCall) fakeAnswer {
		if strings.Contains(c.Prompt+strings.Join(c.Docs, ""), outside) || strings.Contains(c.Prompt+strings.Join(c.Docs, ""), filepath.ToSlash(outside)) {
			t.Error("an absolute path left Neon")
		}
		if strings.Contains(c.Prompt, "Use original line numbers") {
			return fakeAnswer{text: replyJSON(object{"answer": "bağlantı", "evidence": cite(c, "HATA"), "found": true})}
		}
		return fakeAnswer{text: "document-01 bağlantı hatası gösteriyor"}
	})
	none := func(string) error { return nil }
	for _, args := range []toolArgs{{Mode: "consult", Files: []string{log}}, {Mode: "explore", Paths: []string{log}}} {
		args.Task, args.RequestID, args.AllowUpload = "Hata ne?", "dis."+args.Mode, true
		if _, e := a.acceptDelegation(args, none); e == nil {
			t.Fatal("file outside the approved folders accepted")
		}
	}
	mustApply(t, a.alter(func(b *board) error { b.InputFolders = []string{outside}; return nil }))
	r := runReading(t, a, toolArgs{Mode: "consult", Task: "Hata ne?", Files: []string{log, "proje.md"}})
	if r.err != nil || r.names("files_read") != "tool-results/derleme.log, proje.md" || !strings.Contains(f.calls[0].Docs[0], "HATA: bağlantı yok") {
		t.Fatal(r.err, r.object)
	}
	r = runReading(t, a, toolArgs{Mode: "explore", Task: "Hata ne?", Paths: []string{log}})
	if r.err != nil || r.object["answer_status"] != "found" || r.report.Evidence[0].File != "tool-results/derleme.log" || r.number("files_total") != 1 || strings.Contains(replyJSON(r.object["report"]), "InputFolders") {
		t.Fatal(r.err, r.object)
	}
	// Both kinds of paths together, and a project file by its absolute path.
	r2 := runReading(t, a, toolArgs{Mode: "explore", Task: "Hata ne?", Paths: []string{log, filepath.Join(a.project, "proje.md")}, readArgs: readArgs{ReadAll: true}})
	if r2.err != nil || r2.names("files_read") != "tool-results/derleme.log, proje.md" {
		t.Fatal(r2.err, r2.object)
	}
	// Taking the approval back also stops follow-ups.
	mustApply(t, a.alter(func(b *board) error { b.InputFolders = nil; return nil }))
	calls := len(f.calls)
	if r = runReading(t, a, toolArgs{ID: r.id, Task: "Başka?"}); r.err == nil || !strings.Contains(r.err.Error(), "onaylı klasörlerin dışında") || len(f.calls) != calls {
		t.Fatal(r.err, r.object)
	}
}

// The stored list of a stopped job says what was read, not what there is.
func TestResumedReadAllReadsTheRest(t *testing.T) {
	files := map[string]string{}
	for i := range 3 {
		files[fmt.Sprintf("log/gun%d.log", i)] = numbered("adim", 26000, map[int]string{40: "HATA ilk", 25990: "HATA son"})
	}
	a := readFixture(t, files)
	broken := true
	f := useFakeReader(t, a, func(n int, c fakeCall) fakeAnswer {
		if broken && n >= 2 {
			return fakeAnswer{fail: true}
		}
		if isMerge(c) {
			return fakeAnswer{text: `{"answer":{"ozet":"birlesik"},"evidence":[1],"found":true}`}
		}
		return fakeAnswer{text: replyJSON(object{"answer": "bolum", "evidence": cite(c, "HATA"), "found": true})}
	})
	schema := json.RawMessage(`{"type":"object","properties":{"ozet":{"type":"string"}},"required":["ozet"]}`)
	r := runReading(t, a, toolArgs{Mode: "explore", Task: "Hataları özetle", MaxCalls: 40, OutputSchema: schema, readArgs: readArgs{ReadAll: true}})
	total := r.object["windows_total"]
	if r.err == nil || r.object["can_resume"] != true || r.object["windows_read"] == total {
		t.Fatal(r.err, r.object)
	}
	broken = false
	before := len(f.calls)
	mustApply(t, a.resumeDelegation(r.id, "resume.read.1", 0, func(string) error { return nil }))
	worker := *a
	mustApply(t, worker.assist(ptr(mustView(t, a)).find(r.id), nil))
	job := jobStatus(t, a, r.id)
	if job["windows_total"] != total || job["windows_read"] != total || len(f.calls)-before < 3 {
		t.Fatal(total, job["windows_total"], job["windows_read"], len(f.calls)-before)
	}
}

func TestEmptyFileIsNotUnread(t *testing.T) {
	a := readFixture(t, map[string]string{"a.md": "satir bir\nsatir iki\n", "pkg/__init__.py": "", "b.md": "x\n"})
	useFakeReader(t, a, func(int, fakeCall) fakeAnswer {
		return fakeAnswer{text: `{"answer":"yok","evidence":[],"found":false}`}
	})
	r := runReading(t, a, toolArgs{Mode: "explore", Task: "Kim?", readArgs: readArgs{ReadAll: true}})
	if r.err != nil || r.object["answer_status"] != "not_found_in_scope" || strings.Contains(fmt.Sprint(r.object), "__init__") {
		t.Fatal(r.err, r.object)
	}
}

func TestAnswerMayQuoteALineOfATokenizer(t *testing.T) {
	for _, line := range []string{"token = parser.next_token()", "    token = self.next_token()", "token = next(it)", "token: str", "anahtar: str"} {
		for _, doc := range []string{jsonLine(object{"answer": "Kod", "evidence": []object{{"quote": line}, {"quote": "ok"}}}), jsonLine([]string{line, "b"}), jsonLine(object{"report": jsonLine(object{"quote": line})})} {
			if out, n, err := withholdLines(doc); err != nil || n != 0 || out != doc {
				t.Error(line, doc, n, err)
			}
		}
	}
	for _, line := range []string{"token = abc123def", "token = 'abc123def'", "token: abc123def", "password = self.next_token()", `token = f("abc123def")`} {
		if credentialRule(jsonLine(object{"quote": line, "b": 1})) == "" {
			t.Error("passed", line)
		}
	}
}

func TestQuotedPageHidesAddresses(t *testing.T) {
	a := readFixture(t, map[string]string{"a.md": "satir\n"})
	mustApply(t, os.WriteFile(filepath.Join(a.project, "sozlesme.docx"), testDocx(t, "İletişim sorumlusu Ayşe Yılmaz, ayse.yilmaz@firma.example adresinden ulaşılır", "ikinci"), 0600))
	useFakeReader(t, a, func(int, fakeCall) fakeAnswer {
		return fakeAnswer{text: `{"answer":"Ayşe Yılmaz","evidence":[{"file":"document-01","line_start":1,"line_end":1,"quote":"İletişim sorumlusu Ayşe Yılmaz"}]}`}
	})
	r := runReading(t, a, toolArgs{Mode: "consult", Files: []string{"sozlesme.docx"}, Task: "Kim?"})
	raw, _ := json.Marshal(r.object)
	if r.err != nil || strings.Contains(string(raw), "ayse.yilmaz@") || !strings.Contains(string(raw), "[email]") {
		t.Fatal(r.err, string(raw))
	}
}

func TestApprovedHiddenFolderWorksForDocuments(t *testing.T) {
	a := readFixture(t, map[string]string{"a.md": "satir\n", ".playwright-mcp/console.log": "hata: bulunamadi\n", ".playwright-mcp/.env": "x\n", ".gizli/not.md": "x\n"})
	name := filepath.Join(a.project, ".playwright-mcp", "console.log")
	if _, err := loadConsultFiles(a.inputRoots(), []string{name}, nil, ""); err == nil {
		t.Fatal("read without approval")
	}
	mustApply(t, a.alter(func(b *board) error {
		b.InputFolders = []string{canonical(filepath.Dir(name))}
		return nil
	}))
	for _, s := range []string{name, ".playwright-mcp/console.log"} {
		if _, err := loadConsultFiles(a.inputRoots(), []string{s}, nil, ""); err != nil {
			t.Error(s, err)
		}
	}
	if _, files, err := splitScope(a.inputRoots(), []string{name}); err != nil || len(files) != 1 {
		t.Error(files, err)
	}
	// A normal folder that is approved as well stays a part of the project.
	open := filepath.Join(a.project, "kaynak")
	mustApply(t, os.MkdirAll(open, 0700))
	roots := append(a.inputRoots(), canonical(open))
	if patterns, files, err := splitScope(roots, []string{open}); err != nil || len(files) != 0 || fmt.Sprint(patterns) != "[kaynak]" {
		t.Error(patterns, files, err)
	}
	// The search leaves out build folders, so an approved one works by file.
	put(t, a.project, "build/kayit/not.md", "metin\n")
	built := canonical(filepath.Join(a.project, "build", "kayit"))
	if inv, err := indexSources(append(a.inputRoots(), built), []string{filepath.Join(built, "not.md")}); err != nil || len(inv.Files) != 1 {
		t.Error(inv, err)
	}
	for _, s := range []string{".gizli/not.md", ".playwright-mcp/.env", filepath.Join(a.project, ".gizli", "not.md")} {
		if _, err := loadConsultFiles(a.inputRoots(), []string{s}, nil, ""); err == nil {
			t.Error("read", s)
		}
	}
}

func TestMediaErrorHasNoLocalPath(t *testing.T) {
	needTool(t, "ffprobe")
	needTool(t, "python")
	a := readFixture(t, map[string]string{"kayit/toplanti.mp4": "bozuk dosya"})
	useFakeReader(t, a, func(int, fakeCall) fakeAnswer { return fakeAnswer{text: "x"} })
	r := runReading(t, a, toolArgs{Mode: "media", Kind: "video", Source: "kayit/toplanti.mp4", Task: "ne var?"})
	text := fmt.Sprint(r.object["error"])
	if r.err == nil || strings.Contains(text, filepath.Base(a.project)) || strings.Contains(text, `:\`) || !strings.Contains(text, "toplanti.mp4") {
		t.Fatal(text)
	}
}
