package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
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
// stores the result of a call. The type list is closed on purpose.
var codeTyped = regexp.MustCompile(`^[ \t]*:[ \t]*(?:str|int|float|bool|bytes|object|Any|string|number|boolean)(?:[ \t]*\|[ \t]*(?:None|null|undefined))?[ \t]*(?:[,)]|=[ \t]*(?:None|null)[ \t]*[,)]|\r?\n|$)`)
var codeResult = regexp.MustCompile(`^[ \t]+=[ \t]+` + codeName + `\((?:[\pL_][\pL_.]*(?:\([\pL_., \t]*\))?(?:,[ \t]*[\pL_][\pL_.]*)*)?\)[ \t]*(?:\r?\n|$)`)
var codeNextLine = regexp.MustCompile("^(?:[\\pL_$@})\\]]|```|\"[ \t]*[,}\\]])")
var codeWordOperator = regexp.MustCompile(`(?i)^(?:or|and|xor)\b`)
var codeLineStart = regexp.MustCompile(`^[+-]?[ \t]*$`)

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
	if m := codeTyped.FindStringIndex(after); m != nil && (strings.ContainsRune(",)", rune(after[m[1]-1])) || statementEnds(text, end+m[1])) {
		return true
	}
	if m := codeResult.FindStringIndex(after); m != nil && codeLineStart.MatchString(before) && statementEnds(text, end+m[1]) {
		return true
	}
	if codeAssigned.MatchString(after) && (codeDeclared.MatchString(before) || name == "anahtar" && codeMember.MatchString(before)) {
		return true
	}
	return name == "anahtar" && plainKeyText.MatchString(after)
}

// XML keeps a value in an element, an attribute pair or a resource entry. The
// name comes from the tag, so the assignment rule above cannot see it.
const xmlName = `[\pL\pN_.:-]*(?:api[_-]?key|password|passwd|pwd|parola|ş[iİı]fre|secret|token|(?:private|access|secret)[_-]?key)`
const xmlNamed = `\b(?:name|key)[ \t]*=[ \t]*["'](?P<name>` + xmlName + `)["']`
const xmlValued = `\bvalue[ \t]*=[ \t]*["'](?P<value>[^"'<>]+)["']`

var xmlCredentials = []*regexp.Regexp{
	regexp.MustCompile(`(?i)<(?P<name>` + xmlName + `)(?:\s[^<>]*)?>[\s+-]*(?P<value>[^<>\s][^<>]*)</`),
	regexp.MustCompile(`(?i)<[^<>]*` + xmlNamed + `[^<>]*>[\s+-]*<value>[\s+-]*(?P<value>[^<>\s][^<>]*)</value>`),
	regexp.MustCompile(`(?i)<[^<>]*` + xmlNamed + `[^<>]*` + xmlValued),
	regexp.MustCompile(`(?i)<[^<>]*` + xmlValued + `[^<>]*` + xmlNamed),
}

// A reference, a switch, a caption of several plain words or the bare word
// itself is not a stored value.
var xmlHarmless = regexp.MustCompile(`(?i)^(?:\$\([^()]*\)|\$?\{[^{}]*\}|\{\{[^{}]*\}\}|%[^%]+%|true|false|\pL+(?:[ ]\pL+)+[ ]?[.:?!…*]*|(?:password|parola|şifre|token|api key)[ ]?[:?*]?)$`)

func xmlCredential(text string) bool {
	if !strings.Contains(text, "<") {
		return false
	}
	for _, re := range xmlCredentials {
		name, value := re.SubexpIndex("name"), re.SubexpIndex("value")
		for _, m := range re.FindAllStringSubmatch(text, -1) {
			// The public key token of an assembly is published with it.
			if !strings.HasSuffix(strings.ToLower(m[name]), "publickeytoken") && !xmlHarmless.MatchString(strings.TrimSpace(m[value])) {
				return true
			}
		}
	}
	return false
}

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
		if hit[assigned] >= 0 && codeAssignment(text, from+hit[assigned], from+hit[assigned+1]) {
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
