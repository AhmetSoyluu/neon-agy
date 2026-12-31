package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestReaderViews(t *testing.T) {
	const n = 2000
	limit := readerLineLimit
	even := func(lines, size int) []int {
		return lineEnds([]byte(strings.Repeat(strings.Repeat("x", size-1)+"\n", lines)))
	}
	for _, tc := range []struct {
		name  string
		lines int
		calls []string
		want  []span
	}{
		{"no range, short file", limit, []string{`{"AbsolutePath":"a"}`}, []span{{1, limit}}},
		{"no range, long file", n, []string{`{"AbsolutePath":"a"}`}, []span{{1, limit}}},
		{"empty arguments", n, []string{`{"StartLine":null,"EndLine":""}`}, []span{{1, limit}}},
		{"short range", n, []string{`{"StartLine":1,"EndLine":20}`}, []span{{1, 20}}},
		{"range above the limit", n, []string{`{"StartLine":1,"EndLine":2000}`}, []span{{1, limit}}},
		{"start only", n, []string{`{"StartLine":1500}`}, []span{{1500, n}}},
		{"numbers as text and other spelling", n, []string{`{"start_line":"5","end_line":"9"}`}, []span{{5, 9}}},
		{"joined ranges", n, []string{`{"StartLine":21,"EndLine":40}`, `{"EndLine":20}`}, []span{{1, 40}}},
		{"behind the end", n, []string{`{"StartLine":2001}`}, nil},
		{"unknown range", n, []string{`{"LineRange":"1-9"}`, `{"StartLine":-5}`, `{"StartLine":1.5}`, `{"Limit":10}`}, nil},
		{"other arguments", 3, []string{`{"IsSkillFile":true,"toolSummary":"log","VideoOptions":{"StartTime":1}}`}, []span{{1, 3}}},
		{"byte offset without the first part", n, []string{`{"StartLine":1,"EndLine":9,"ByteOffset":500}`}, nil},
	} {
		var views []fileView
		for _, c := range tc.calls {
			views = append(views, parseView([]byte(`{"Parameters":`+c+`}`)))
		}
		if got := viewedLines(views, even(tc.lines, 50)); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
	// The reader names the offset at which it stopped.
	stopped := `,"Output":"text truncated at the 100-byte limit. To read the rest of this line range, call this tool again with the same StartLine and EndLine and ByteOffset=%d"}`
	view := func(offset, next int) fileView {
		info := fmt.Sprintf(`{"Parameters":{"StartLine":1,"EndLine":9,"ByteOffset":%d}`, offset)
		if next == 0 {
			return parseView([]byte(info + "}"))
		}
		return parseView([]byte(info + fmt.Sprintf(stopped, next)))
	}
	failed := parseView([]byte(`{"Parameters":{"StartLine":1,"EndLine":9},"Error":"missing"}`))
	for name, tc := range map[string]struct {
		views []fileView
		whole bool
	}{
		"cut":                   {[]fileView{view(0, 100)}, false},
		"continued":             {[]fileView{view(0, 100), view(100, 0)}, true},
		"continued twice":       {[]fileView{view(0, 100), view(100, 200), view(200, 0)}, true},
		"bytes skipped":         {[]fileView{view(0, 100), view(900, 0)}, false},
		"bytes skipped later":   {[]fileView{view(0, 100), view(900, 1000), view(1000, 0)}, false},
		"failed":                {[]fileView{failed}, false},
		"offset after failure":  {[]fileView{failed, view(100, 0)}, false},
		"read again from start": {[]fileView{failed, view(100, 0), view(0, 0)}, true},
	} {
		if got := viewedLines(tc.views, even(n, 120)); reflect.DeepEqual(got, []span{{1, 9}}) != tc.whole {
			t.Error(name, got)
		}
	}
}

// The reader stops at a number of bytes without saying so. These are the calls
// that Gemini made for a file of 400 lines with 281 bytes each.
func TestReaderStopsAtItsByteLimit(t *testing.T) {
	text := []byte(strings.Repeat(strings.Repeat("x", 280)+"\n", 400))
	ends := lineEnds(text)
	if len(ends) != 400 || ends[399] != len(text) {
		t.Fatal(len(ends), ends[len(ends)-1])
	}
	one := viewedLines([]fileView{{Start: 1, End: 400}}, ends)
	if want := []span{{1, readerByteLimit / 281}}; !reflect.DeepEqual(one, want) {
		t.Fatal(one, want)
	}
	if all := viewedLines([]fileView{{Start: 1}, {Start: 164}, {Start: 327}}, ends); !reflect.DeepEqual(all, []span{{1, 400}}) {
		t.Fatal(all)
	}
	// One line can be longer than a view. Its rest comes with a byte offset.
	long := lineEnds([]byte("a\n" + strings.Repeat("y", 100<<10) + "\nz"))
	for _, tc := range []struct {
		views []fileView
		want  []span
	}{
		{[]fileView{{}}, []span{{1, 1}}},
		{[]fileView{{}, {Start: 3}}, []span{{1, 1}, {3, 3}}},
		{[]fileView{{}, {Offset: 45 << 10}, {Offset: 90 << 10}}, []span{{1, 3}}},
		{[]fileView{{}, {Start: 2, End: 2}, {Start: 2, End: 2, Offset: 45 << 10}, {Start: 2, End: 2, Offset: 90 << 10}, {Start: 3}}, []span{{1, 3}}},
		{[]fileView{{}, {Start: 2, Offset: 90 << 10}}, []span{{1, 1}, {3, 3}}},
	} {
		if got := viewedLines(tc.views, long); !reflect.DeepEqual(got, tc.want) {
			t.Error(tc.views, got)
		}
	}
	for text, lines := range map[string]int{"": 1, "a": 1, "a\n": 1, "a\n\n": 2, "\n": 1, "a\nb": 2} {
		if len(lineEnds([]byte(text))) != lines || lineCount([]byte(text)) != lines {
			t.Errorf("%q", text)
		}
	}
}

func TestSpans(t *testing.T) {
	have := []span{{5, 9}, {1, 2}, {3, 3}, {20, 10}}
	if got := mergeSpans(have); !reflect.DeepEqual(got, []span{{1, 3}, {5, 9}}) {
		t.Error(got)
	}
	if got := missingSpans(1, 12, have); !reflect.DeepEqual(got, []span{{4, 4}, {10, 12}}) {
		t.Error(got)
	}
	if missingSpans(5, 9, have) != nil || !coversSpan(have, span{1, 3}) || coversSpan(have, span{3, 5}) {
		t.Error("coverage")
	}
}

// One line of a minified file can be longer than a window.
func TestLongLinesStayReadable(t *testing.T) {
	long := strings.Repeat("ş", maxConsultText) + " SON KAYIT"
	src := splitSource([]byte("bir\r\n" + long + "\nüç\n"))
	cited := func(first, last int, sent span) string {
		lines, _ := src.cited(first, last, sent)
		return strings.Join(lines, "\n")
	}
	all := span{1, len(src.text)}
	if src.lines() != 3 || cited(2, 2, all) != long || cited(3, 3, all) != "üç" || cited(1, 4, all) != "" || cited(1, 2, span{2, 2}) != "" {
		t.Fatal("pieces changed the text", src.lines())
	}
	last := 0
	for _, w := range src.windows(span{1, len(src.text)}) {
		if w[0] != last+1 || src.size(w) > maxConsultText+1 {
			t.Fatal("window", w, src.size(w))
		}
		last = w[1]
	}
	if last != len(src.text) {
		t.Fatal("text after the last window")
	}
	a := readFixture(t, map[string]string{"min.js": string("bir\n" + long + "\n")})
	useFakeReader(t, a, func(_ int, c fakeCall) fakeAnswer {
		return fakeAnswer{text: replyJSON(object{"answer": "son", "evidence": []object{{"file": "min.js", "line_start": 2, "line_end": 2, "quote": "SON KAYIT"}}, "found": true})}
	})
	r := runReading(t, a, toolArgs{Mode: "explore", Task: "SON?", readArgs: readArgs{ReadAll: true}})
	if r.err != nil || r.object["answer_status"] != "found" || r.names("files_read") != "min.js" || !strings.HasSuffix(r.report.Evidence[0].Quote, "ş SON KAYIT") {
		t.Fatal(r.err, r.object)
	}
}

func TestQuotesBecomeLocalText(t *testing.T) {
	lines := []string{"func Fiyat(ada bool)  int {", "\treturn port = 8080 // açıklama", "}"}
	for _, tc := range []struct {
		quote       string
		first, last int
		text        string
	}{
		{"func Fiyat(ada bool) int {", 10, 10, lines[0]},
		{"10|func Fiyat(ada bool)  int {", 10, 10, lines[0]},
		{"11| return port = 8080", 11, 11, lines[1]},
		{"Fiyat(ada bool) int {\n return port", 10, 11, lines[0] + "\n" + lines[1]},
		{"10|func Fiyat(ada bool)  int {\n11|\treturn port = 8080 // açıklama\n12|}", 10, 12, strings.Join(lines, "\n")},
		{"return port = 80", 0, 0, ""},
		{"port", 0, 0, ""},
		{"99|return port = 8080", 0, 0, ""},
		{"func Fiyat(kara bool) int {", 0, 0, ""},
		{"", 0, 0, ""},
	} {
		got, ok := matchQuote(lines, 10, tc.quote)
		if ok != (tc.text != "") || got.first != tc.first || got.last != tc.last || got.text != tc.text || got.clipped {
			t.Errorf("%q: %+v", tc.quote, got)
		}
	}
	if q, ok := matchQuote([]string{"a|b"}, 1, "a|b"); !ok || q.text != "a|b" {
		t.Error("a bar inside the source was taken for a number prefix")
	}
	if q, ok := matchQuote([]string{"5|veri değeri"}, 5, "5|veri değeri"); !ok || q.text != "5|veri değeri" {
		t.Error("source with a number and a bar", q)
	}
	wide := strings.Repeat("kelime ", 1000)
	q, ok := matchQuote([]string{wide + "HEDEF " + wide}, 1, wide+"HEDEF")
	if !ok || !q.clipped || len([]rune(q.text)) != maxQuoteLine || !strings.Contains(wide, q.text) {
		t.Error("long quote", len(q.text))
	}
	many := slices.Repeat([]string{strings.Repeat("satır ", 40)}, 100)
	if q, ok = matchQuote(many, 1, strings.Join(many, "\n")); !ok || !q.clipped || len(q.text) > maxQuoteText || q.last != strings.Count(q.text, "\n")+1 {
		t.Error("many lines", len(q.text), q.last)
	}
}

// Windows of one file share its name. A citation belongs to the window that
// holds the lines, and lines that were not sent cannot be cited.
func TestEvidenceWithSeveralWindowsOfOneFile(t *testing.T) {
	root := t.TempDir()
	text := numbered("satir", 60, nil)
	mustApply(t, os.WriteFile(filepath.Join(root, "a.md"), []byte(text), 0600))
	lines := strings.Split(text, "\n")
	digest := documentDigest([]byte(text))
	rows := []excerpt{{Name: "a.md", Digest: digest, First: 1, Last: 10, doc: 1}, {Name: "a.md", Digest: digest, First: 41, Last: 50, doc: 2}, {Name: "a.md", Digest: digest, First: 51, Last: 55, doc: 2}}
	ev := []evidence{
		{File: "a.md", Start: 45, End: 45, Quote: lines[44]},
		{File: "document-02", Start: 50, End: 51, Quote: lines[49] + "\n" + lines[50]},
		{File: "document-01.txt", Start: 3, End: 3, Quote: lines[2]},
		{File: "a.md", Start: 30, End: 30, Quote: lines[29]},
		{File: "baska.md", Start: 1, End: 1, Quote: lines[0]},
	}
	mustApply(t, verifyEvidence([]string{root}, rows, ev))
	for i, want := range []bool{true, true, true, false, false} {
		if ev[i].Verified != want || want && ev[i].File != "a.md" {
			t.Error(i, ev[i])
		}
	}
}

func TestDocumentTypesAreShared(t *testing.T) {
	names := []string{"a.jsonl", "a.ini", "a.patch", "a.diff", "a.ipynb", "a.ps1", "a.sh", "a.vue", "a.scss", "a.csproj", "a.props", "a.targets", "a.bat", "a.LOG", "a.mdx", "go.mod", "go.sum", "Makefile", "Dockerfile"}
	root := t.TempDir()
	for _, name := range names {
		mustApply(t, os.WriteFile(filepath.Join(root, name), []byte("satır\n"), 0600))
	}
	for _, name := range []string{"a.png", "a.xyz", "LICENSE", "a.bin"} {
		mustApply(t, os.WriteFile(filepath.Join(root, name), []byte("satır\n"), 0600))
		if _, e := loadConsultFiles([]string{root}, []string{name}, nil, ""); e == nil {
			t.Error("accepted", name)
		}
	}
	inv, e := indexSources([]string{root}, nil)
	mustApply(t, e)
	if len(inv.Files) != len(names) || len(inv.Skips["unsupported"]) != 4 {
		t.Error(len(inv.Files), inv.Skips)
	}
	for _, name := range names {
		if _, e := loadConsultFiles([]string{root}, []string{name}, nil, ""); e != nil {
			t.Error(name, e)
		}
	}
}

func TestUTF16IsDecodedBeforeTheFilter(t *testing.T) {
	encode := func(s string, little bool) []byte {
		out := []byte{0xfe, 0xff}
		if little {
			out = []byte{0xff, 0xfe}
		}
		for _, r := range s {
			if little {
				out = append(out, byte(r), byte(r>>8))
			} else {
				out = append(out, byte(r>>8), byte(r))
			}
		}
		return out
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "build.log")
	for _, little := range []bool{true, false} {
		mustApply(t, os.WriteFile(p, encode("başarısız ığüş\n", little), 0600))
		if got, e := readDocument(p); e != nil || string(got) != "başarısız ığüş\n" {
			t.Error(e, string(got))
		}
		mustApply(t, os.WriteFile(p, encode("ilk satır\napi_key=abc000\n", little), 0600))
		if _, e := loadConsultFiles([]string{dir}, []string{"build.log"}, nil, ""); e == nil || !strings.Contains(e.Error(), "satır 2") {
			t.Error("secret in UTF-16", e)
		}
	}
	for _, bad := range [][]byte{{0xff, 0xfe, 'a'}, encode("a\x00b", true), {'a', 0, 'b', 0}} {
		mustApply(t, os.WriteFile(p, bad, 0600))
		if _, e := readDocument(p); e == nil {
			t.Error("accepted", bad)
		}
	}
}

func TestRefusedDocumentNamesTheLines(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) {
		mustApply(t, os.WriteFile(filepath.Join(dir, name), []byte(text), 0600))
	}
	write("temiz.log", "bir\n")
	write("istek.log", strings.Repeat("GET /v1/items\n", 3000)+"GET https://example.org/v1/items?key=abc123\n"+"son\nGET https://example.org/x?key=abc123\n")
	_, e := loadConsultFiles([]string{dir}, []string{"temiz.log", "istek.log"}, nil, "")
	if e == nil || strings.Contains(e.Error(), "abc123") || !strings.Contains(e.Error(), "belge 2") || !strings.Contains(e.Error(), "[credential_assignment], satır 3001, 3003") {
		t.Fatal(e)
	}
	// The name and the value stand on different lines.
	write("iki.xml", "<a>\n<parola>\nkedicik99\n</parola>\n</a>\n")
	if _, e = loadConsultFiles([]string{dir}, []string{"iki.xml"}, nil, ""); e == nil || !strings.Contains(e.Error(), "satır ") || strings.Contains(e.Error(), "kedicik99") {
		t.Fatal(e)
	}
	mustApply(t, os.WriteFile(filepath.Join(dir, "b.docx"), testDocx(t, "ilk", "api_key=abc000"), 0600))
	if _, e = loadConsultFiles([]string{dir}, []string{"b.docx"}, nil, ""); e == nil || !strings.Contains(e.Error(), "sayfa 2") || strings.Contains(e.Error(), "abc000") {
		t.Fatal(e)
	}
}

func TestWithholdLines(t *testing.T) {
	for _, tc := range []struct {
		in, out string
		n       int
	}{
		{"temiz metin", "temiz metin", 0},
		{"bir\napi_key=abc000\niki", "bir\n" + withheldLine + "\niki", 1},
		{"abc000x9 önce\napi_key=abc000x9\nsonra", withheldLine + "\n" + withheldLine + "\nsonra", 2},
		{`{"a":"bir\napi_key=abc000","n":12345678901234567890,"b":[true,null,"<x> & y"]}`, `{"a":"bir\n` + withheldLine + `","b":[true,null,"<x> & y"],"n":12345678901234567890}`, 1},
	} {
		got, n, e := withholdLines(tc.in)
		if e != nil || got != tc.out || n != tc.n {
			t.Errorf("%q: %q %d %v", tc.in, got, n, e)
		}
	}
	key := "-----BEGIN RSA PRIVATE KEY-----"
	for _, bad := range []string{
		"api_key=abc000",
		`{"answer":"api_key=abc000"}`,
		"metin\n" + key + "\nabc\n",
		"metin\napi_key=abc000\n" + key,
		`{"answer":"metin\n` + key + `"}`,
		"metin\n<parola>kedicik99</parola>\nson",
		`{"api_key":"abc000","metin":"bir"}`,
		"metin\napi_key=\nabc000",
	} {
		got, n, e := withholdLines(bad)
		if e == nil && credentialRule(bad) != "" {
			t.Errorf("kept %q as %q", bad, got)
		}
		if got != "" && e != nil || e != nil && (n != 0 || strings.Contains(e.Error(), "abc000") || strings.Contains(e.Error(), "kedicik99")) {
			t.Errorf("%q: %q %d %v", bad, got, n, e)
		}
	}
}

func TestResearchLosesOnlyTheClaimWithASecret(t *testing.T) {
	page := "Example data for offline testing. api_key=abc000 is only a sample."
	w := webProof{searched: true, pages: map[string]string{"https://example.org/a": page}}
	w.answer = `{"claims":[{"claim":"Test","url":"https://example.org/a","date":null,"evidence":"Example data for offline testing."},{"claim":"Anahtar","url":"https://example.org/a","date":null,"evidence":"api_key=abc000 is only a sample."}]}`
	got, e := w.verify()
	if e != nil || !strings.Contains(got, `"reason":"secret_filter"`) || strings.Contains(got, "abc000") || strings.Count(got, `"claim":`) != 1 {
		t.Fatal(got, e)
	}
}

func TestSchemaRefusalsNameTheReason(t *testing.T) {
	deep := `{"type":"string"}`
	for range 6 {
		deep = `{"type":"array","items":` + deep + `}`
	}
	var many []string
	for i := range 33 {
		many = append(many, fmt.Sprintf(`"p%d":{"type":"string"}`, i))
	}
	for _, tc := range [][2]string{
		{`{"type":"object","properties":{"a":{"type":"string","pattern":"x"}}}`, "$.properties.a.pattern: desteklenmeyen anahtar"},
		{`{"$ref":"file:x"}`, "$: type gerekli"},
		{`{"type":["string","integer"]}`, `$.type: tek bir tür veya [tür, "null"] olmalı`},
		{`{"type":["null","null"]}`, "$.type: tek bir tür"},
		{`{"type":"date"}`, "$.type: bilinmeyen tür"},
		{deep, "en çok 5 iç düzey"},
		{`{"type":"object","properties":{` + strings.Join(many, ",") + `}}`, "$.properties: 33 alan var, sınır 32"},
		{`{"type":"string","description":"` + strings.Repeat("x", 4096) + `"}`, "bayt, sınır 4096 bayt"},
		{`{"type":`, "geçerli JSON değil"},
		{`{"type":"string","description":"api_key=abc000"}`, "[credential_assignment]"},
		{`{"type":"object","required":["a"]}`, "$.required.a: properties içinde yok"},
		{`{"type":"string","items":{"type":"string"}}`, "$.items: yalnız array içindir"},
		{`{"type":"string","minimum":1}`, "yalnız sayılar içindir"},
		{`{"type":"integer","minimum":3,"maximum":1}`, "minimum değeri maximum değerinden büyük"},
		{`{"type":"array","minItems":-1}`, "minItems ve maxItems sınırları geçersiz"},
		{`{"type":"string","minItems":1}`, "yalnız array içindir"},
		{`{"type":"string","enum":[]}`, "$.enum: geçersiz değer"},
		{`{"type":"object","additionalProperties":{"type":"string"}}`, "yalnız true veya false"},
		{`{"type":"array","items":[{"type":"string"}]}`, "$.items: nesne olmalı"},
		{`[]`, "$: nesne olmalı"},
	} {
		_, e := parseSchema(tc[0])
		if e == nil || !strings.Contains(e.Error(), tc[1]) || strings.Contains(e.Error(), "abc000") {
			t.Errorf("%.80s: %v", tc[0], e)
		}
	}
}

func TestSchemaAcceptsNullableTypesAndNotes(t *testing.T) {
	r, e := parseSchema(`{"$schema":"https://json-schema.org/draft/2020-12/schema","title":"Kayıt","description":"d","type":"object","properties":{"ad":{"type":"string","minLength":1},"tarih":{"type":["string","null"],"format":"date"},"tur":{"type":["null","string"],"enum":["a",null]}},"required":["ad","tarih"],"additionalProperties":false}`)
	mustApply(t, e)
	for text, want := range map[string]string{
		`{"ad":"x","tarih":null}`:                 "",
		`{"ad":"x","tarih":"2026-01-01"}`:         "",
		`{"ad":"x","tarih":null,"tur":null}`:      "",
		`{"ad":"x","tarih":null,"tur":"b"}`:       "$.tur: enum dışında değer",
		`{"ad":null,"tarih":null}`:                "$.ad: string bekleniyordu",
		`{"ad":"","tarih":null}`:                  "$.ad: metin uzunluğu 0, sınırların dışında",
		`{"ad":"x"}`:                              "$.tarih: zorunlu alan eksik",
		`{"ad":"x","tarih":null,"gizliAlan":"y"}`: "$: şemada olmayan alan var",
		`{"ad":`: "$: geçerli JSON değil",
	} {
		if got := r.check([]byte(text)); got != want {
			t.Errorf("%s: %q", text, got)
		}
	}
	list, e := parseSchema(`{"type":"array","items":{"type":"object","properties":{"n":{"type":"integer","maximum":5}}}}`)
	mustApply(t, e)
	if got := list.check([]byte(`[{"n":1},{"n":7}]`)); got != "$[1].n: sayı sınırların dışında" {
		t.Error(got)
	}
}

func TestWhichSchemasAreCollected(t *testing.T) {
	for text, want := range map[string]bool{
		`{"type":"array"}`: true,
		`{"type":"object","properties":{"a":{"type":"array"}}}`:                                           true,
		`{"type":"object","properties":{"a":{"type":"array"},"b":{"type":"string"}},"required":["a"]}`:    true,
		`{"type":"object","properties":{"a":{"type":"array"},"b":{"type":"string"}},"required":["b"]}`:    false,
		`{"type":"object","properties":{"a":{"type":"array"},"b":{"type":"array"}},"required":["a","b"]}`: false,
		`{"type":"object","properties":{"a":{"type":"array"},"b":{"type":"array"}}}`:                      false,
		`{"type":"string"}`: false,
	} {
		r, e := parseSchema(text)
		mustApply(t, e)
		if r.collects() != want {
			t.Error(text)
		}
	}
	if (*outputRule)(nil).collects() {
		t.Error("no schema")
	}
	r, e := parseSchema(`{"type":"array","maxItems":2}`)
	mustApply(t, e)
	var l listAnswer
	l.add(r, []byte(`[{"b":1,"a":12345678901234567890},{"a":12345678901234567890,"b":1}]`))
	l.add(r, []byte(`["x","y",{"b":1,"a":12345678901234567890}]`))
	if got := string(l.value(r)); got != `[{"a":12345678901234567890,"b":1},"x"]` || l.omitted != 1 {
		t.Error(got, l.omitted)
	}
}

// The planner used to see only the first 32 names of a file.
func TestPlannerSeesLateDeclarations(t *testing.T) {
	var b strings.Builder
	for i := range 150 {
		fmt.Fprintf(&b, "func Menu%03d() {}\n", i)
	}
	b.WriteString("func AranilanIslev() {}\n")
	inv := &searchInventory{Files: []sourceCandidate{{Name: "menu.go", Symbols: symbols("menu.go", []byte(b.String()))}}, exploreCoverage: &exploreCoverage{}}
	if docs, n := inv.catalogue(maxSymbols); n != 1 || !strings.Contains(docs[0], "AranilanIslev") {
		t.Fatal(n, len(inv.Files[0].Symbols))
	}
	// A project with very many names falls back to fewer names per file.
	names := make([]string, maxSymbols)
	for i := range names {
		names[i] = fmt.Sprintf("Uzunca_Bir_Islev_Adi_%04d", i)
	}
	inv.Files = nil
	for i := range 200 {
		inv.Files = append(inv.Files, sourceCandidate{Name: fmt.Sprintf("d%03d.go", i), Symbols: names})
	}
	if _, n := inv.catalogue(maxSymbols); n >= 200 {
		t.Fatal("fixture is too small")
	}
	docs, n := inv.catalogue(128)
	if n != 200 || len(docs) > maxConsultFiles || !strings.Contains(docs[0], "_0127") || strings.Contains(docs[0], "_0128") {
		t.Fatal(n, len(docs))
	}
	a := readFixture(t, map[string]string{"menu.go": b.String(), "baska.go": "package a\n"})
	useFakeReader(t, a, func(_ int, c fakeCall) fakeAnswer {
		if isPlan(c) {
			if !strings.Contains(c.Docs[0], "AranilanIslev") {
				t.Error("late name missing in the catalogue")
			}
			return fakeAnswer{text: `{"files":[2],"terms":[]}`}
		}
		return fakeAnswer{text: replyJSON(object{"answer": "menu.go", "evidence": cite(c, "AranilanIslev")})}
	})
	if r := runReading(t, a, toolArgs{Mode: "explore", Task: "aranılan nerede?"}); r.err != nil || r.object["index_truncated"] != nil || r.object["answer_status"] != "found" {
		t.Fatal(r.err, r.object)
	}
}

func TestPickUsesFreePlacesAndUnreadWindows(t *testing.T) {
	special := map[int]string{}
	for _, n := range []int{500, 6000, 11000} {
		special[n] = "kargo bedeli hesabi"
	}
	inv := &searchInventory{exploreCoverage: &exploreCoverage{}, Files: []sourceCandidate{{Name: "uzun.md", Text: []byte(numbered("satir", 12000, special))}, {Name: "b.md", Text: []byte("bos\n")}}}
	rows := inv.pick("kargo bedeli", searchPlan{}, nil)
	if len(rows) != 3 || rows[0].First != 465 || rows[1].First != 5965 || rows[2].First != 10965 {
		t.Fatal(rows)
	}
	seen := map[string][]span{}
	for _, r := range rows[:2] {
		seen["uzun.md"] = append(seen["uzun.md"], span{r.First, r.Last})
	}
	if rows = inv.pick("kargo bedeli", searchPlan{}, seen); len(rows) != 1 || rows[0].First != 10965 {
		t.Fatal(rows)
	}
	seen["uzun.md"] = []span{{1, 12000}}
	if rows = inv.pick("kargo bedeli", searchPlan{matching: true}, seen); len(rows) != 0 {
		t.Fatal("fully read file came back", rows)
	}
}

func TestExplorePathsFromOutside(t *testing.T) {
	root, other := t.TempDir(), filepath.Join(t.TempDir(), "kayit")
	mustApply(t, os.MkdirAll(filepath.Join(other, "alt"), 0700))
	mustApply(t, os.MkdirAll(filepath.Join(root, "kayit"), 0700))
	for _, p := range []string{filepath.Join(root, "kayit", "a.log"), filepath.Join(other, "a.log"), filepath.Join(other, "alt", "secret.md"), filepath.Join(other, ".gizli.log")} {
		mustApply(t, os.WriteFile(p, []byte("satır\n"), 0600))
	}
	roots := []string{root, other}
	inv, e := indexSources(roots, []string{filepath.Join(other, "a.log"), filepath.Join(root, "kayit")})
	mustApply(t, e)
	if len(inv.Files) != 2 || inv.Files[0].Path == "" || inv.Files[1].Path != "" || inv.Files[0].Name == inv.Files[1].Name || inv.Files[1].Name != "kayit/a.log" {
		t.Fatal(inv.Files)
	}
	for _, bad := range []string{filepath.Join(other, "alt", "secret.md"), filepath.Join(other, ".gizli.log"), other, filepath.Join(filepath.Dir(other), "yok.log"), filepath.Join(root, "..", "x.log")} {
		if _, _, e := splitScope(roots, []string{bad}); e == nil || !strings.Contains(e.Error(), "paths 1") || strings.Contains(e.Error(), root) {
			t.Error(bad, e)
		}
	}
	// The name of the approved folder itself is the choice of a person.
	keys := filepath.Join(t.TempDir(), "token-kayit")
	mustApply(t, os.MkdirAll(keys, 0700))
	mustApply(t, os.WriteFile(filepath.Join(keys, "a.log"), []byte("satır\n"), 0600))
	if inv, e = indexSources([]string{root, keys}, []string{filepath.Join(keys, "a.log")}); e != nil || len(inv.Files) != 1 {
		t.Error(e, inv.Skips)
	}
	if _, _, e := splitScope(roots[:1], []string{filepath.Join(other, "a.log")}); e == nil {
		t.Error("folder without approval")
	}
}

func TestReadToolSpecs(t *testing.T) {
	specs := map[string]object{}
	for _, tool := range mcpTools() {
		specs[tool["name"].(string)] = tool["inputSchema"].(object)["properties"].(object)
	}
	for name, props := range specs {
		if _, has := props["read_all"]; has != (name == "neon_explore") {
			t.Error("read_all", name)
		}
	}
	text := func(tool, prop string) string { return replyJSON(specs[tool][prop]) }
	if !strings.Contains(text("neon_explore", "paths"), "approved input folders") || strings.Contains(text("neon_delegate", "allowed_paths"), "approved") {
		t.Error("paths")
	}
	if !strings.Contains(text("neon_consult", "files"), "read_all") || !strings.Contains(text("neon_consult", "output_schema"), "null") || !strings.Contains(text("neon_explore", "output_schema"), "several rounds") {
		t.Error("descriptions")
	}
}

// Records of 6.3.5 have none of the new fields.
func TestStoredReadingJobsOfEarlierVersionsLoad(t *testing.T) {
	var d delegation
	mustApply(t, json.Unmarshal([]byte(`{"Mode":"explore","Source":"[{\"Name\":\"a.md\",\"Digest\":\"x\",\"First\":1,\"Last\":2,\"Truncated\":false}]","FilesRead":["a.md"],"Coverage":{"Total":1,"Eligible":1,"Rounds":1,"Status":"found","Skips":{}},"Report":"{\"answer\":\"x\",\"evidence\":[]}"}`), &d))
	out := object{}
	d.readFields(out, &taskItem{})
	if len(out) != 0 || d.Coverage.Refused != nil {
		t.Fatal(out)
	}
	if _, e := d.exportReport(); e != nil {
		t.Fatal(e)
	}
	var rows []consultInput
	if json.Unmarshal([]byte(`[{"Name":"a.md","Digest":"x","Truncated":true}]`), &rows) != nil || rows[0].Path != "" {
		t.Fatal(rows)
	}
	if raw := replyJSON(rows); strings.Contains(raw, "Path") {
		t.Fatal("an empty path changes the stored text", raw)
	}
	if !errors.Is(fmt.Errorf("%w: x", errSchema), errSchema) {
		t.Fatal()
	}
}
