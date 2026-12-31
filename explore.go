package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Match paths locally, never hand model input to a shell or a Git pathspec.
type pathSet []*regexp.Regexp

func compilePaths(paths []string) (pathSet, error) {
	var set pathSet
	bad := errors.New("proje içi göreli dosya, klasör veya glob gerekli")
	if len(paths) > 32 {
		return nil, bad
	}
	for _, raw := range paths {
		s := strings.TrimSuffix(filepath.ToSlash(raw), "/")
		if s == "." {
			s = "**"
		}
		if s == "" || len(s) > 240 || path.Clean(s) != s || !filepath.IsLocal(filepath.FromSlash(s)) || strings.ContainsAny(s, ":\x00\r\n<>|\"") || strings.HasPrefix(s, "/") || credentialRule(s) != "" {
			return nil, bad
		}
		var b strings.Builder
		b.WriteString("(?i)^")
		parts := strings.Split(s, "/")
		for i, p := range parts {
			if p == "" || p == ".." || strings.HasPrefix(p, ".") {
				return nil, bad
			}
			if i > 0 && parts[i-1] != "**" {
				b.WriteString("/")
			}
			if p == "**" {
				if i == len(parts)-1 {
					b.WriteString(".*")
				} else {
					b.WriteString("(?:[^/]+/)*")
				}
				continue
			}
			pat := regexp.QuoteMeta(p)
			pat = strings.ReplaceAll(pat, `\*`, "[^/]*")
			pat = strings.ReplaceAll(pat, `\?`, "[^/]")
			b.WriteString(pat)
		}
		expr := b.String()
		if !strings.ContainsAny(s, "*?") {
			expr += "(?:/.*)?"
		}
		re, e := regexp.Compile(expr + "$")
		if e != nil {
			return nil, bad
		}
		set = append(set, re)
	}
	return set, nil
}
func (set pathSet) matches(name string) bool {
	if len(set) == 0 {
		return true
	}
	for _, p := range set {
		if p.MatchString(filepath.ToSlash(name)) {
			return true
		}
	}
	return false
}

// An excerpt is a run of pieces of one source, see sourceLines.
type excerpt struct {
	Name, Digest string
	First, Last  int
	Truncated    bool
	Path         string `json:",omitempty"` // only for a file from an approved folder

	doc, at int  // staged file, counted from 1, and the lines before this part in it
	again   bool // sent a second time because the reader did not show it
}
type evidence struct {
	File     string `json:"file"`
	Start    int    `json:"line_start"`
	End      int    `json:"line_end"`
	Quote    string `json:"quote"`
	Page     int    `json:"page,omitempty"`
	Clipped  bool   `json:"clipped,omitempty"`
	Verified bool   `json:"verified"`
}
type exploration struct {
	Answer    json.RawMessage `json:"answer"`
	Evidence  []evidence      `json:"evidence"`
	NextTerms []string        `json:"next_terms,omitempty"`
	More      bool            `json:"need_more,omitempty"`
	Found     *bool           `json:"found,omitempty"`
	Status    string          `json:"answer_status,omitempty"`

	Unverified json.RawMessage `json:"unverified_answer,omitempty"`
}

func documentDigest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

var searchWords = regexp.MustCompile(`[\pL\pN_]{3,}`)

func cleanJSON(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") && strings.HasSuffix(s, "```") {
		if _, body, ok := strings.Cut(s, "\n"); ok {
			s = strings.TrimSpace(strings.TrimSuffix(body, "```"))
		}
	}
	return singleDocument(s)
}

// rowsFor returns the excerpts that a citation can mean. Several parts of one
// file share its name, and one staged file can hold several small sources.
func rowsFor(rows []excerpt, file string) []excerpt {
	alias := strings.TrimSuffix(file, ".txt")
	var out []excerpt
	for i, r := range rows {
		doc := r.doc
		if doc == 0 {
			doc = i + 1
		}
		if file == r.Name || alias == strings.TrimSuffix(docAlias(doc-1), ".txt") {
			out = append(out, r)
		}
	}
	return out
}

func sentSpans(rows []excerpt) map[string][]span {
	out := map[string][]span{}
	for _, r := range rows {
		out[r.Name] = append(out[r.Name], span{r.First, r.Last})
	}
	return out
}

// verifyEvidence compares every quote with the local file and replaces it with
// the exact local text. Only lines that were sent can be cited.
func verifyEvidence(roots []string, rows []excerpt, ev []evidence) error {
	var changed error
	texts := map[string]sourceLines{}
	sent := sentSpans(rows)
	open := func(r excerpt) (sourceLines, bool) {
		src, ok := texts[r.Name]
		if !ok {
			data, err := sourceDocument(roots, r.Name, r.Path)
			if err != nil || documentDigest(data) != r.Digest {
				changed = fmt.Errorf("kaynak istekten sonra değişti, yeni istek gönderin: %s", r.Name)
			} else {
				src = splitSource(data)
			}
			texts[r.Name] = src
		}
		return src, src.text != nil
	}
	for i := range ev {
		c := &ev[i]
		meant := rowsFor(rows, c.File)
		c.File, c.Page, c.Verified, c.Clipped = "", 0, false, false
		for _, r := range meant {
			if c.File == "" {
				c.File = r.Name
			}
			src, ok := open(r)
			if !ok {
				continue
			}
			var lines []string
			var q localQuote
			found := false
			for _, part := range mergeSpans(sent[r.Name]) {
				var whole bool
				lines, whole = src.cited(c.Start, c.End, part)
				if q, found = matchQuote(lines, c.Start, c.Quote); found {
					q.clipped = q.clipped || !whole
					break
				}
			}
			if !found {
				continue
			}
			if paged(r.Name) {
				if slices.Contains(lines[q.first-c.Start:q.last-c.Start+1], "\f") {
					continue // one quote cannot stand on two pages
				}
				at, _ := src.pieces(q.first, q.first)
				c.Page = pageOf(src.text, at[0])
			}
			c.File, c.Start, c.End, c.Quote, c.Clipped, c.Verified = r.Name, q.first, q.last, q.text, q.clipped, true
			break
		}
	}
	return changed
}
