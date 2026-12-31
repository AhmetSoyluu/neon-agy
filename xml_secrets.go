package main

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// XML keeps a value in an element, an attribute or a named entry. The name comes
// from the tag, so the assignment rule cannot see it. This reader walks the tags
// once and judges every value by the place it was found in. It also has to cope
// with diffs, cut text, HTML, JSX and source code that only looks like XML.

const xmlName = `[\pL\pN_.:-]*(?:api[._-]?key|password|passwd|passphrase|pwd|parola|ş[iİı]fre|secret|token|(?:private|access|secret)[._-]?key|(?:key|store|signing|db|database|smtp|mail|ftp|user|admin|root|login)[._-]?pass)`

var xmlNamed = regexp.MustCompile(`(?i)^` + xmlName + `$`)

const xmlFieldWord = `(?:password|passwd|passwort|kennwort|parola|ş[iİı]fre|token|anahtar|secret|key|mot de passe|contraseña|senha|wachtwoord|hasło|парол|clave|clé|lösenord|passord|adgangskode|salasana|heslo|jelszó|jeton|schlüssel|mật khẩu|密码|密碼|パスワード|비밀번호)`

var (
	// A value kept elsewhere, a placeholder, a mask or a switch.
	xmlReference = regexp.MustCompile(`(?i)^(?:(?:` +
		`\$\([^()]*\)|\$\(\[(?:system\.)?environment\]::getenvironmentvariable\(['"]?[\pL\pN_]+['"]?\)\)` +
		`|\$\{(?:[\pL]+[:.])?[\pL\pN_.-]+(?::-?(?:\$\{[\pL\pN_.:-]+\})?|:\?[^{}]*)?\}` +
		`|\$\{\{[^{}"']*\}\}|\{\{[^{}"']*\}\}|#\{[\pL\pN_.:-]+\}|%[\pL\pN_]+%)+` +
		`|\{(?:binding|compiledbinding|reflectionbinding|staticresource|dynamicresource|templatebinding|x:static|x:bind)(?:[ \t](?:[^{}]|\{(?:[^{}]|\{[^{}]*\})*\})*)?\}` +
		`|@null|@empty|""|''` +
		`|\{[0-9]{1,2}\}|%(?:[0-9]\$)?[sd@]|(?-i:__[\p{Lu}_]+__)|[*•●]+|x{4,}` +
		`|[@?](?:\+|android:)?(?:string|color|attr|style|dimen|drawable|id|integer|bool|array|font|mipmap|layout|xml|raw|menu)/[\pL_][\pL\pN_.]*` +
		`|@(?:model|viewbag|viewdata|item|context)\.[\pL_.]+` +
		`|true|false|yes|no|on|off|null|none|[01])$`)
	// ${DB:kedicik99} names a real fallback. Only known prefixes may use a colon.
	xmlFallback = regexp.MustCompile(`(?i)\$\{[^{}:]*:[^-?{}$][^{}]*\}`)
	// ${DB_PASS-kedicik99} is the shell form. Lower case names may hold a dash.
	xmlShell    = regexp.MustCompile(`\$\{[A-Z][A-Z0-9_]*-[^{}$]+\}`)
	xmlPrefixed = regexp.MustCompile(`(?i)\$\{(?:env|sys|ctx|main|bundle|vault|secret|secrets|sm|ssm|java|docker|k8s|spring):[\pL\pN_./-]+\}`)

	xmlCode    = regexp.MustCompile(`^(?:\.\.\.|!+|(?:await|new|typeof|async|function)[ \t]+)?(?:\(|[\pL_$][\pL_$]*(?:[?!]?\.[\pL_$][\pL\pN_$]*)*!?(?:$|\??\.?[(\[]|[ \t\r\n]+(?:\?|&&|\|\||[=!]==?|[+<>]|as |=>)))`)
	xmlLiteral = regexp.MustCompile("([=!]=|.)?[ \t]*(?:\"([^\"]*)\"|'([^']*)'|`([^`]*)`)")
	xmlCodeKey = regexp.MustCompile(`^[\pL_.:/ -]*$`)
	xmlRemark  = regexp.MustCompile(`(?s)\{/\*.*?\*/\}`)
	xmlBound   = regexp.MustCompile(`^(?::|@|#|\*|\[|\(|v-)`)
	xmlHandler = regexp.MustCompile(`^(?:@|\(|v-on:|[oO]n[A-Z:])`)

	xmlField     = regexp.MustCompile(`(?i)(?:^|[^\pL])` + xmlFieldWord)
	xmlFieldOnly = regexp.MustCompile(`(?i)^` + xmlFieldWord + `\pL{0,6}[ ]?[:?*]*$`)
	xmlWord      = regexp.MustCompile(`^\pL+(?:['’/-]\pL+)*$`)
	xmlSlot      = regexp.MustCompile(`^(?:\{[\pL\pN_]+\}|%(?:[0-9]\$)?[sd@])$`)
	xmlCount     = regexp.MustCompile(`^(?:[0-9]{1,3}(?:-\pL+)?|[0-9]-[0-9]|[A-Za-z]-[A-Za-z])$`)
	xmlMark      = regexp.MustCompile(`(?m)^[ \t]*[+-]`)
	xmlCamel     = regexp.MustCompile(`(\p{Ll}|\pN)(\p{Lu})`)
	// A route, an anchor or a colour, not a value that merely starts like one.
	xmlPath   = regexp.MustCompile(`^(?:/[\pL_/.:-]*|#[\pL_-]+|#[0-9a-fA-F]{3,8})$`)
	xmlSuffix = regexp.MustCompile(`(?i)(?:api[_-]?key|password|passwd|passphrase|pwd|parola|ş[iİı]fre|secret|token|key)$`)
)

// Words that make a name an interface text rather than a stored value.
var xmlInterface = wordSet("show hide forgot forgotten reset change confirm repeat retype invalid incorrect wrong enter weak missing empty expired require requires required choose toggle remember label")

// Entries that can hold their value as plain text. <param name="token"> in a C#
// comment is documentation, so it is not one of them.
var xmlDirect = wordSet("string property prop config-property xa-datasource-property entry setting add item parameter env variable")
var xmlVoid = wordSet("input br img meta hr link")
var xmlControl = wordSet("option button menuitem tab tabitem tabstrigger selectitem togglebutton radio")

func wordSet(words string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(words) {
		out[w] = true
	}
	return out
}

type xmlPlace int

const (
	placeStored  xmlPlace = iota // configuration: only a reference is harmless
	placeText                    // translated text: a caption is harmless too
	placeControl                 // the caption of a button or an option
)

type xmlAttribute struct {
	name, value string
	bare        bool // no quotes, so it can be an assignment in source code
}

type xmlFrame struct {
	name  string // element name in lower case
	kind  string // the same without its namespace prefix
	raw   string
	entry string // credential name given by name="…" or key="…"
	label string // credential name given by a <key> or <name> child
	text  []string
	notes []string
}

func xmlCredential(text string) bool {
	return strings.Contains(text, "<") && readXML(text, true)
}

func readXML(text string, comments bool) bool {
	stack := []xmlFrame{{}} // the first one stands for a parent outside the text
	openComment, openData := true, true
	add := func(s string) {
		if n := len(stack); n > 1 && strings.TrimSpace(s) != "" {
			stack[n-1].text = append(stack[n-1].text, s)
		}
	}
	for at := 0; at < len(text); {
		n := strings.IndexByte(text[at:], '<')
		if n < 0 {
			break
		}
		add(text[at : at+n])
		at += n
		rest := text[at:]
		switch {
		case strings.HasPrefix(rest, "<!--"):
			n = -1
			if openComment {
				n = strings.Index(rest[4:], "-->")
			}
			if n < 0 {
				openComment = false
				at += 4
				continue
			}
			// A disabled setting still holds its value.
			body := rest[4 : 4+n]
			if comments && strings.Contains(body, "<") && readXML(body, false) {
				return true
			}
			if k := len(stack); k > 1 {
				stack[k-1].notes = append(stack[k-1].notes, body)
			}
			at += 4 + n + 3
		case strings.HasPrefix(rest, "<![CDATA["):
			n = -1
			if openData {
				n = strings.Index(rest[9:], "]]>")
			}
			if n < 0 {
				openData = false
				at += 9
				continue
			}
			if body := rest[9 : 9+n]; comments && strings.Contains(body, "<") && readXML(body, false) {
				return true
			}
			add(rest[9 : 9+n])
			at += 9 + n + 3
		case strings.HasPrefix(rest, "</"):
			end := 2 + xmlNameLength(rest[2:])
			name := strings.ToLower(rest[2:end])
			at += end
			if n = strings.IndexAny(text[at:], "<>"); n >= 0 && text[at+n] == '>' {
				at += n + 1
			}
			for i := len(stack) - 1; i > 0 && i >= len(stack)-64; i-- {
				if stack[i].name != name {
					continue
				}
				// A diff that renames an element closes the old name first.
				for k := len(stack) - 1; k > i && xmlNamed.MatchString(stack[i].raw); k-- {
					if xmlNamed.MatchString(stack[k].raw) && closedCredential(&stack[k], &stack[k-1]) {
						return true
					}
				}
				if closedCredential(&stack[i], &stack[i-1]) {
					return true
				}
				stack = stack[:i]
				break
			}
		default:
			size := xmlNameLength(rest[1:])
			if size == 0 {
				add("<")
				at++
				continue
			}
			attributes, end, closed := readTag(rest, 1+size)
			frame := xmlFrame{raw: rest[1 : 1+size], name: strings.ToLower(rest[1 : 1+size])}
			frame.kind = frame.name[strings.LastIndexByte(frame.name, ':')+1:]
			if tagCredential(&frame, attributes) {
				return true
			}
			if end == 0 { // a comparison, or a tag that is cut or holds another tag
				add(rest[:1+size])
				at += 1 + size
				continue
			}
			at += end
			if closed || xmlVoid[frame.name] {
				continue
			}
			if len(stack) >= 512 { // generics in source code never close
				stack = append(stack[:1], stack[256:]...)
			}
			stack = append(stack, frame)
		}
	}
	return false
}

func xmlNameLength(s string) int {
	for i, r := range s {
		if !(unicode.IsLetter(r) || r == '_' || i > 0 && (unicode.IsDigit(r) || strings.ContainsRune(".:-", r))) {
			return i
		}
	}
	return len(s)
}

// readTag returns the attributes, the length of the tag and whether it closes
// itself. A tag never contains another "<", so the whole walk stays linear.
func readTag(s string, at int) (attributes []xmlAttribute, end int, closed bool) {
	limit := len(s)
	if n := strings.IndexByte(s[at:], '<'); n >= 0 {
		limit = at + n
	}
	first := strings.IndexByte(s[at:limit], '>')
	start := at
	for at < limit {
		c := s[at]
		switch {
		case c == '>':
			return attributes, at + 1, s[at-1] == '/'
		case c == ';' || c == ')': // a statement ends here, so "<" was a comparison
			return attributes, 0, false
		case strings.IndexByte(" \t\r\n/+-,\"'", c) >= 0:
			at++
			continue
		}
		from := at
		for at < limit && strings.IndexByte(" \t\r\n=>\"'", s[at]) < 0 && !(s[at] == '/' && at+1 < limit && s[at+1] == '>') {
			at++
		}
		name := s[from:at]
		if strings.Contains(name, ";") || strings.Contains(name, ")") && name[0] != '(' && name[0] != '[' {
			return attributes, 0, false
		}
		eq := at
		for eq < limit && strings.IndexByte(" \t\r\n", s[eq]) >= 0 {
			eq++
		}
		if eq >= limit || s[eq] != '=' {
			if at == from {
				at++
			}
			continue
		}
		at = eq + 1
		for at < limit && strings.IndexByte(" \t\r\n", s[at]) >= 0 {
			at++
		}
		if at >= limit {
			break
		}
		var size int
		switch q := s[at]; q {
		case '"', '\'':
			if size = strings.IndexByte(s[at+1:limit], q); size < 0 {
				at = limit
				continue
			}
			attributes = append(attributes, xmlAttribute{name: name, value: s[at+1 : at+1+size]})
			at += size + 2
		case '{':
			depth := 0
			for size = 0; at+size < limit; size++ {
				if s[at+size] == '{' {
					depth++
				} else if s[at+size] == '}' {
					if depth--; depth == 0 {
						size++
						break
					}
				}
			}
			if depth == 0 { // otherwise the expression holds a tag of its own
				attributes = append(attributes, xmlAttribute{name: name, value: s[at : at+size]})
			}
			at += size
		default:
			for at+size < limit && strings.IndexByte(" \t\r\n>", s[at+size]) < 0 {
				size++
			}
			attributes = append(attributes, xmlAttribute{name, s[at : at+size], true})
			at += size
		}
	}
	if first < 0 {
		return attributes, 0, false
	}
	// A stray quote hid the end. Take the first ">" instead.
	return attributes, start + first + 1, s[start+first-1] == '/'
}

func localName(name string) string {
	return strings.ToLower(name[strings.LastIndexAny(name, ":-.")+1:])
}

func tagCredential(f *xmlFrame, attributes []xmlAttribute) bool {
	kind := ""
	for _, a := range attributes {
		switch localName(a.name) {
		case "name", "key":
			// <member name="P:App.Token"> documents a C# property.
			if f.kind != "member" && len(a.value) <= 256 && xmlNamed.MatchString(a.value) {
				f.entry = a.value
			}
		case "type":
			kind = strings.ToLower(a.value)
		}
	}
	place := placeStored
	if xmlControl[f.name[strings.LastIndexAny(f.name, ":.")+1:]] || f.name == "input" && (kind == "submit" || kind == "button" || kind == "radio" || kind == "checkbox") {
		place = placeControl
	}
	for _, a := range attributes {
		local := localName(a.name)
		bound := xmlBound.MatchString(a.name)
		if f.entry != "" && (local == "value" || local == "defaultvalue" || local == "content" && f.name == "meta") {
			if !harmlessValue(f.entry, a.value, place) && !(bound && codeOnly(a.value)) {
				return true
			}
			continue
		}
		if f.kind == "machinekey" && (local == "validationkey" || local == "decryptionkey") {
			if !strings.HasPrefix(strings.ToLower(a.value), "autogenerate") && !harmlessValue(local, a.value, placeStored) {
				return true
			}
			continue
		}
		if a.bare || len(a.name) > 256 || !xmlNamed.MatchString(a.name) && !(bound && xmlNamed.MatchString(strings.TrimLeft(a.name, ":@#*[("))) {
			continue
		}
		v := strings.TrimSpace(a.value)
		if strings.HasPrefix(strings.ToLower(a.name), "xmlns") || xmlPath.MatchString(v) || bound && codeOnly(v) ||
			// An event handler holds code. Razor marks an expression with "@".
			xmlHandler.MatchString(a.name) && codeLiterals(v) || strings.HasPrefix(v, "@") && codeOnly(v[1:]) {
			continue
		}
		// accesskey="h" is a keyboard shortcut in HTML.
		if local == "accesskey" && utf8.RuneCountInString(v) <= 1 {
			continue
		}
		// token="primary" picks a design token.
		if strings.HasSuffix(strings.ToLower(a.name), "token") && xmlCodeKey.MatchString(v) {
			continue
		}
		if !harmlessValue(a.name, v, place) {
			return true
		}
	}
	return false
}

func closedCredential(f, parent *xmlFrame) bool {
	text := strings.Join(f.text, " ")
	if len(f.name) <= 256 && xmlNamed.MatchString(f.raw) {
		if !harmlessValue(f.raw, text, placeStored) {
			return true
		}
		// The old key left beside the new reference.
		for _, note := range f.notes {
			if note = strings.TrimSpace(note); note != "" && !strings.ContainsAny(note, " \t\r\n<") && strings.ContainsAny(note, "0123456789") && !harmlessValue(f.raw, note, placeStored) {
				return true
			}
		}
	}
	if f.entry != "" && xmlDirect[f.kind] {
		place := placeStored
		if f.kind == "string" || f.kind == "entry" {
			place = placeText
		}
		if !harmlessValue(f.entry, text, place) {
			return true
		}
	}
	switch f.kind {
	case "value":
		switch {
		case parent.entry != "" && parent.kind == "data":
			return !harmlessValue(parent.entry, text, placeText)
		case parent.entry != "":
			return !harmlessValue(parent.entry, text, placeStored)
		case xmlNamed.MatchString(parent.raw):
			return !harmlessValue(parent.raw, text, placeStored)
		}
		return parent.label != "" && !harmlessValue(parent.label, text, placeStored)
	case "string", "param-value", "env-entry-value": // property lists and web.xml
		return parent.label != "" && !harmlessValue(parent.label, text, placeStored)
	case "key", "name", "param-name", "env-entry-name":
		parent.label = ""
		if text = strings.TrimSpace(text); len(text) <= 256 && xmlNamed.MatchString(text) {
			parent.label = text
		}
	}
	return false
}

func harmlessValue(name, value string, place xmlPlace) bool {
	value = strings.TrimSpace(xmlRemark.ReplaceAllString(value, ""))
	lower := strings.ToLower(name)
	// The public key token of an assembly is published with it.
	if value == "" || strings.HasSuffix(lower, "publickeytoken") || strings.HasSuffix(lower, "cancellationtoken") {
		return true
	}
	if !xmlMark.MatchString(value) && harmlessLine(name, value, place) {
		return true
	}
	// A diff shows the old and the new text of one element. Check them all.
	for _, line := range strings.Split(value, "\n") {
		if line = strings.TrimLeft(strings.TrimSpace(line), "+- \t"); line != "" && !harmlessLine(name, line, place) {
			return false
		}
	}
	return true
}

func harmlessLine(name, value string, place xmlPlace) bool {
	if xmlReference.MatchString(value) {
		return !xmlShell.MatchString(value) && !xmlFallback.MatchString(xmlPrefixed.ReplaceAllString(value, ""))
	}
	if strings.HasPrefix(value, "{") && strings.HasSuffix(value, "}") && codeOnly(value[1:len(value)-1]) {
		return true
	}
	if place == placeControl && strings.EqualFold(value, name) {
		return true
	}
	words, ok := plainWords(value)
	if !ok {
		return false
	}
	field := xmlField.MatchString(value)
	switch place {
	case placeControl:
		return field
	case placeStored:
		return words > 1 && field && interfaceName(name)
	}
	last, _ := utf8.DecodeLastRuneInString(value)
	if words > 1 {
		return field || strings.ContainsRune(".:?…", last) || interfaceName(name)
	}
	return xmlFieldOnly.MatchString(value) || strings.ContainsRune(":…", last) || interfaceName(name)
}

// codeOnly reports an expression such as t("login.token") or item?.token. A text
// literal in it must look like a key, not like a stored value.
func codeOnly(code string) bool {
	code = strings.TrimSpace(code)
	return xmlCode.MatchString(code) && codeLiterals(code)
}

func codeLiterals(code string) bool {
	for _, m := range xmlLiteral.FindAllStringSubmatch(code, -1) {
		text := m[2] + m[3] + m[4]
		if !xmlCodeKey.MatchString(text) {
			return false
		}
		if strings.IndexFunc(text, unicode.IsLetter) >= 0 && m[1] != "(" && m[1] != "[" && len(m[1]) != 2 && !strings.Contains(text, ".") && !xmlField.MatchString(text) {
			return false
		}
	}
	return true
}

// plainWords counts the words of a sentence. A digit inside a word, or a sign
// that no sentence uses, means the text is something else.
func plainWords(text string) (int, bool) {
	fields := strings.Fields(text)
	words := 0
	for _, f := range fields {
		if xmlSlot.MatchString(strings.Trim(f, ".,:;?!…*()'\"’“”«»")) {
			continue
		}
		f = strings.Trim(f, ".,:;?!…*()'\"’“”«»–-/&")
		switch {
		case f == "" || xmlCount.MatchString(f) && len(fields) >= 3:
		case xmlWord.MatchString(f):
			words++
		default:
			return 0, false
		}
	}
	return words, words > 0
}

func interfaceName(name string) bool {
	for _, w := range strings.FieldsFunc(strings.ToLower(xmlCamel.ReplaceAllString(name, "$1 $2")), func(r rune) bool { return !unicode.IsLetter(r) }) {
		if xmlInterface[w] || xmlInterface[xmlSuffix.ReplaceAllString(w, "")] {
			return true
		}
	}
	return false
}
