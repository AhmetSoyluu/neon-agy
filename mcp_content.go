package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
)

// Use value-bearing patterns for requests and model output. The more
// conservative hasSecret policy still governs saved memory and templates.
// Named alternatives let us report a rule without quoting any matched text.
var secretContent = regexp.MustCompile(
	`(?i)(?P<pem_block>-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----)` +
		`|(?P<provider_key>\b(?-i:sk-|gh[pousr]_|github_pat_|AIza|glpat-|xox[baprs]-)[a-z0-9_-]{16,})` +
		`|(?P<bearer>\bbearer[ \t]+[a-z0-9._~+/=-]{8,})` +
		`|(?P<url_credentials>[a-z][a-z0-9+.-]*://[^\s/:@?#]+:[^\s/@?#]+@)` +
		`|(?P<jwt>\beyJ[a-z0-9_-]{6,}\.[a-z0-9_-]{8,}\.[a-z0-9_-]{8,})` +
		`|(?P<connection_secret>[;"'][ \t]*(?:pwd=[^\s;"'$%{</]|(?:accountkey|sharedaccesskey)=[^\s;"'$%{<]))` +
		`|(?P<credential_assignment>(?:(?:^|[^\pL\pN])(?P<credential_name>api[ _-]?key|password|passwd|parola|ş[iİı]fre|anahtar|(?:client[ _-]?)?secret|(?:(?:access|auth|refresh|id)[ _-]?)?token|(?:private|access|secret)[ _-]?key)|[?&]key)["']?\s*[:=]\s*["']?[^\s"',;}\]]+)`)

// Embedded JSON (media findings, image evidence and checkpoint responses)
// may escape quotes, line breaks, arrows and query separators. Without the
// line breaks, "\nparola=" would look like one longer word and pass.
var contentEscapes = strings.NewReplacer(`\\`, `\`, `\n`, "\n", `\r`, "\r", `\t`, "\t", `\u003e`, ">", `\u003c`, "<", `\"`, `"`, `\u0026`, "&", `\u003d`, "=", `\u003a`, ":", `\/`, "/")

// "anahtar" (also a physical or map key) and "token" (also a lexer unit) are
// ordinary identifiers in source code. Skip only those two names, and only
// when the syntax proves that the value is an expression: a declaration, a
// spaced member assignment or a comparison whose right side is a digit-free
// identifier, an unquoted call or a function. Every other credential name,
// bare values, quoted values and URL parameters stay blocked.
const codeName = `[\pL_$][\pL_$.]*`
const codeCall = `\([^"'\x60\r\n()]*\)`
const codeArrow = `=>[ \t]*[^ \t\r\n"'\x60]`

var codeDeclared = regexp.MustCompile(`(?:^|[^\pL\pN_$.])(?:const|let|var)[ \t]+$`)
var codeMember = regexp.MustCompile(`[\pL\pN_$)\]]\.$`)
var codeCompared = regexp.MustCompile(`^[ \t]*={2,3}[ \t]*` + codeName + `[ \t]*[;)&|?]`)
var codeAssigned = regexp.MustCompile(`^[ \t]+=[ \t]+(?:` + codeName + `[ \t]*(?:;|\x60|` + codeArrow + `|` + codeCall + `)|` + codeCall + `[ \t]*` + codeArrow + `)`)
var codeShortDeclared = regexp.MustCompile(`^[ \t]*:=[ \t]*` + codeName + `[ \t]*` + codeCall)

// Dictionary entries for the everyday word: two sentences in a list, or a
// sentence followed by a method. A lone quoted text can be a passphrase.
const plainText = `(?:'\pL+(?: [\pL.,?!’-]+)+'|"\pL+(?:['’]\pL+)?(?: [\pL.,?!’'-]+)+")`

var plainKeyText = regexp.MustCompile(`^[ \t]*:[ \t]*(?:\[[ \t]*` + plainText + `,[ \t]*` + plainText + `|\{[ \t]*[\pL_]+[ \t]*:[ \t]*` + plainText + `,[ \t]*[\pL_]+\([\pL_, \t]*\)[ \t]*\{)`)

// Python and typed parameters: a known type name, or a whole line that only
// stores the result of a call. Inside JSON the line ends with its string. The
// type list is closed on purpose.
var codeTyped = regexp.MustCompile(`^[ \t]*:[ \t]*(?:str|int|float|bool|bytes|object|Any|string|number|boolean)(?:[ \t]*\|[ \t]*(?:None|null|undefined))?[ \t]*(?:[,)]|=[ \t]*(?:None|null)[ \t]*[,)]|"[ \t]*[,}\]]|\r?\n|$)`)
var codeResult = regexp.MustCompile(`^[ \t]+=[ \t]+` + codeName + `\((?:[\pL_][\pL_.]*(?:\([\pL_., \t]*\))?(?:,[ \t]*[\pL_][\pL_.]*)*)?\)[ \t]*(?:"[ \t]*[,}\]]|\r?\n|$)`)
var codeNextLine = regexp.MustCompile("^(?:[\\pL_$@})\\]]|```|\"[ \t]*[,}\\]])")
var codeWordOperator = regexp.MustCompile(`(?i)^(?:or|and|xor)\b`)
var codeLineStart = regexp.MustCompile(`(?:^|")[+-]?[ \t]*$`)

// A statement can go on in the next line: a method chain, "|| 'value'" or
// "= 'value'". Accept only a next line that clearly starts something new.
func statementEnds(text string, at int) bool {
	if at < len(text) && text[at-1] != '\n' {
		return false // cut by the search window
	}
	for line := range strings.SplitSeq(text[at:], "\n") {
		if line != "" && strings.ContainsRune("+- ", rune(line[0])) {
			line = line[1:] // diff marker
		}
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "//") || strings.HasPrefix(line, "#") || strings.HasPrefix(line, `\ No newline`) {
			continue
		}
		return codeNextLine.MatchString(line) && !codeWordOperator.MatchString(line)
	}
	return true
}

func codeAssignment(text string, start, end int) bool {
	name := strings.ToLower(text[start:end])
	if name != "anahtar" && name != "token" {
		return false
	}
	before := text[max(0, start-160):start]
	if n := strings.LastIndexAny(before, "\r\n"); n >= 0 {
		before = before[n+1:]
	}
	after := text[end:min(len(text), end+400)]
	if codeCompared.MatchString(after) || codeShortDeclared.MatchString(after) {
		return true
	}
	if m := codeTyped.FindStringIndex(after); m != nil && (strings.ContainsRune(",)}]", rune(after[m[1]-1])) || statementEnds(text, end+m[1])) {
		return true
	}
	if m := codeResult.FindStringIndex(after); m != nil && codeLineStart.MatchString(before) && (strings.ContainsRune(",}]", rune(after[m[1]-1])) || statementEnds(text, end+m[1])) {
		return true
	}
	if codeAssigned.MatchString(after) && (codeDeclared.MatchString(before) || name == "anahtar" && codeMember.MatchString(before)) {
		return true
	}
	return name == "anahtar" && plainKeyText.MatchString(after)
}

// <value>Parola:</value> is a label. Its element ends where a value would start.
var xmlLabelEnd = regexp.MustCompile(`(?i)^[ \t]*:\s*</(?:value|string)>`)

func credentialRule(text string) string {
	// A report can hold JSON that is itself inside a JSON response.
	for range 4 {
		plain := text
		if strings.Contains(text, `\`) {
			plain = contentEscapes.Replace(text)
		}
		if plain == text {
			break
		}
		text = plain
	}
	if xmlCredential(text) {
		return "xml_credential"
	}
	names := secretContent.SubexpNames()
	assigned := 2 * secretContent.SubexpIndex("credential_name")
	for from := 0; from < len(text); {
		hit := secretContent.FindStringSubmatchIndex(text[from:])
		if hit == nil {
			return ""
		}
		if hit[assigned] >= 0 && (codeAssignment(text, from+hit[assigned], from+hit[assigned+1]) || xmlLabelEnd.MatchString(text[from+hit[assigned+1]:])) {
			// Resume right after the name so its value is examined too.
			from += hit[assigned+1]
			continue
		}
		for i := 2; i < len(hit); i += 2 {
			if hit[i] >= 0 {
				return names[i/2]
			}
		}
		return ""
	}
	return ""
}

func checkMCPContent(label, text string) error {
	if rule := credentialRule(text); rule != "" {
		return fmt.Errorf("%s reddedildi: gizli değer algılandı [%s]", label, rule)
	}
	return nil
}

const maxMCPReport = 2 << 20

func checkMCPReport(report, summary string) error {
	if len(report) > maxMCPReport {
		return errors.New("rapor 2 MiB sınırını aşıyor [report_size]")
	}
	if err := checkMCPContent("rapor", report); err != nil {
		return err
	}
	return checkMCPContent("özet", summary)
}

// secretLines returns the line numbers that match the filter, at most ten.
func secretLines(text string) []int {
	lines := strings.Split(text, "\n")
	var hits []int
	for i, l := range lines {
		if credentialRule(l) != "" {
			if hits = append(hits, i+1); len(hits) == 10 {
				break
			}
		}
	}
	if hits != nil || len(text) > 2<<20 {
		return hits
	}
	// A name and its value can stand on different lines. Find the first line
	// that completes the match.
	i := sort.Search(len(lines), func(n int) bool { return credentialRule(strings.Join(lines[:n+1], "\n")) != "" })
	if i < len(lines) {
		return []int{i + 1}
	}
	return nil
}

const withheldLine = "[gizli satır çıkarıldı]"

var pemBlock = regexp.MustCompile(`(?i)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)

// withholder removes matching lines from the text of one model answer. A value
// from a removed line is also removed where the answer repeats it alone.
type withholder struct {
	lines  int
	values []string
	refuse bool
	kept   bool // some text of the answer is still there
}

func (w *withholder) clean(text string) string {
	if pemBlock.MatchString(text) || credentialRule(text) == "xml_credential" {
		w.refuse = true
		return text
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if line == withheldLine {
			continue
		}
		if credentialRule(line) != "" {
			w.remember(line)
		} else if !slices.ContainsFunc(w.values, func(v string) bool { return strings.Contains(line, v) }) {
			w.kept = w.kept || strings.IndexFunc(line, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) >= 0
			continue
		}
		lines[i] = withheldLine
		w.lines++
	}
	return strings.Join(lines, "\n")
}

func (w *withholder) remember(line string) {
	if strings.Contains(line, `\`) {
		line = contentEscapes.Replace(line)
	}
	for _, at := range secretContent.FindAllStringIndex(line, -1) {
		hit := line[at[0]:at[1]]
		if !strings.HasSuffix(hit, "@") {
			// Some rules match only the first letters of a value.
			rest, _, _ := strings.Cut(line[at[1]:], " ")
			hit += rest
		}
		for _, value := range strings.FieldsFunc(hit, func(r rune) bool { return strings.ContainsRune(" \t:=\"'&@;,", r) }) {
			value = strings.Trim(value, "./")
			if len(value) >= 6 && strings.ContainsAny(value, "0123456789") && !slices.Contains(w.values, value) {
				w.values = append(w.values, value)
			}
		}
	}
}

func (w *withholder) walk(v any) any {
	switch x := v.(type) {
	case string:
		return w.clean(x)
	case json.Number:
		w.kept = true
	case []any:
		for i := range x {
			x[i] = w.walk(x[i])
		}
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(x)) {
			x[k] = w.walk(x[k])
		}
	}
	return v
}

// withholdLines keeps a paid answer when the filter matches single lines of
// it. JSON is cleaned inside its strings, so its shape stays valid. The answer
// is still refused when anything matches afterwards, when nothing is left, and
// always for private keys and XML credentials. No matching text is returned.
func withholdLines(text string) (string, int, error) { return new(withholder).answer(text) }

// answer cleans one text and keeps the found values for the next one. The
// summary, another recording or another group of pictures can repeat a value
// without its name.
func (w *withholder) answer(text string) (string, int, error) {
	w.lines, w.refuse, w.kept = 0, false, false
	var val any
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	structured := json.Valid([]byte(text)) && dec.Decode(&val) == nil
	plain := text
	switch val.(type) {
	case []any, map[string]any:
		plain = jsonLine(val) // an escaped letter must not hide a name
	default:
		structured = false
	}
	refused := checkMCPReport(text, "")
	if refused == nil && plain != text {
		refused = checkMCPReport(plain, "")
	}
	if refused == nil {
		if !slices.ContainsFunc(w.values, func(v string) bool { return strings.Contains(plain, v) }) {
			return text, 0, nil
		}
		refused = errors.New("rapor reddedildi: gizli değer algılandı")
	}
	if len(text) > maxMCPReport || credentialRule(text) == "xml_credential" || credentialRule(plain) == "xml_credential" {
		return "", 0, refused
	}
	// The second pass finds repeated values in front of the removed line.
	for range 2 {
		w.kept = false
		if structured {
			val = w.walk(val)
		} else {
			text = w.clean(text)
		}
	}
	if structured {
		text = jsonLine(val)
	}
	if w.refuse || w.lines == 0 || !w.kept || credentialRule(text) != "" {
		return "", 0, refused
	}
	return text, w.lines, nil
}

// jsonLine returns one line of JSON for a value that always encodes.
func jsonLine(v any) string {
	line, _ := marshalReply(v)
	return line
}
