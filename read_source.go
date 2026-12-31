package main

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"
)

// Types that only documents use. mapAllowed adds the source code types, so
// consult and explore accept the same files.
var textTypes = regexp.MustCompile("(?i)^[.](pdf|docx|txt|md|mdx|csv|tsv|log|rst|go|rs|py|js|ts|jsx|tsx|c|h|cpp|cs|java|rb|php|swift|kt|sql|html|css|xml|json|jsonl|ini|patch|diff|ipynb|toml|ya?ml|srt|vtt|tex|dart|lua|gd|shader)$")

func documentType(name string) bool {
	ext := path.Ext(name)
	if ext == "" {
		return mapAllowed(path.Base(name))
	}
	return textTypes.MatchString(ext) || mapAllowed("a"+ext)
}

// foreignVolume finds network and device paths outside the project. They are
// refused before anything resolves them, because that alone would sign in to
// another computer.
func foreignVolume(project, file string) bool {
	volume := func(p string) string { return filepath.VolumeName(filepath.FromSlash(p)) }
	return len(volume(file)) > 2 && !strings.EqualFold(volume(file), volume(project))
}

// insideRoot reports whether a checked path belongs to the project itself.
func insideRoot(root, file string) bool {
	if rel, e := filepath.Rel(root, file); e == nil && filepath.IsLocal(rel) {
		return true
	}
	rel, e := filepath.Rel(canonical(root), canonical(file))
	return e == nil && filepath.IsLocal(rel)
}

// approvedBelow is true for a file in a folder of the project that a person
// approved by itself, such as a hidden folder of a browser tool.
func approvedBelow(roots []string, file string) bool {
	n, _, _ := rootOf(roots, file)
	return n > 0
}

// localDocument adds the name rules for documents to localInput. The label is
// the only part of the path that a model or a reply can see. outside is true
// for a file from an approved folder.
func localDocument(roots []string, s string) (file, label string, outside bool, err error) {
	if file, label, err = localInput(roots, s); err != nil {
		return "", "", false, err
	}
	below := label
	if outside = !insideRoot(roots[0], file); outside {
		_, below, _ = strings.Cut(label, "/")
	} else if approvedBelow(roots, file) {
		_, _, below = rootOf(roots, file)
		outside = true
	}
	if protectedName(below) {
		return "", "", false, errors.New("korumalı dosya veya dizin")
	}
	if credentialRule(label) != "" || emailRE.MatchString(label) {
		return "", "", false, errors.New("dosya yolunda gizli değer veya e-posta adresi var. Dosyayı başka adla verin")
	}
	return file, label, outside, nil
}

// Two approved folders can have the same name. A number keeps labels unique.
func uniqueLabel(label string, taken func(string) bool) string {
	folder, rest, _ := strings.Cut(label, "/")
	for n := 2; taken(label); n++ {
		label = fmt.Sprintf("%s-%d/%s", folder, n, rest)
	}
	return label
}

// secretError says where a document was refused. It never quotes the text.
type secretError struct {
	Rule  string
	Paged bool
	Lines []int // page numbers in a paged document
}

func (e *secretError) Error() string {
	s := fmt.Sprintf("gizli değer algılandı [%s]", e.Rule)
	if len(e.Lines) == 0 {
		return s
	}
	unit := "satır"
	if e.Paged {
		unit = "sayfa"
	}
	var n []string
	for _, v := range e.Lines {
		n = append(n, strconv.Itoa(v))
	}
	return s + ", " + unit + " " + strings.Join(n, ", ")
}

func checkDocument(name, text string) error {
	rule := credentialRule(text)
	if rule == "" {
		return nil
	}
	e := &secretError{Rule: rule, Paged: paged(name), Lines: secretLines(text)}
	if e.Paged {
		lines := strings.Split(text, "\n")
		for i, n := range e.Lines {
			e.Lines[i] = pageOf(lines, n)
		}
		e.Lines = slices.Compact(e.Lines)
	}
	return e
}

func pageOf(lines []string, line int) int {
	page := 1
	for _, l := range lines[:line-1] {
		if l == "\f" {
			page++
		}
	}
	return page
}

func sourceText(root, name string) ([]byte, error) { return sourceDocument([]string{root}, name, "") }

// sourceDocument reads a source again and repeats every check. file is set
// only for a source from an approved folder, whose name is just a label.
func sourceDocument(roots []string, name, file string) ([]byte, error) {
	if file == "" {
		roots, file = roots[:1], name // a relative path in the project
	}
	p, _, _, e := localDocument(roots, file)
	if e != nil {
		return nil, e
	}
	data, e := readDocument(p)
	if e != nil {
		return nil, e
	}
	digest := documentDigest(data)
	if _, known := passedText.Load(digest); known {
		return data, nil
	}
	if e = checkDocument(p, string(data)); e != nil {
		return nil, fmt.Errorf("kaynak reddedildi: %w", e)
	}
	passedText.Store(digest, true)
	return data, nil
}

// passedText holds the digests of texts that passed the secret filter in this
// process. The filter needs seconds for a long log and depends only on the
// text, while every round of read_all opens the file again.
var passedText sync.Map

// PowerShell redirection writes UTF-16 with a byte order mark.
func decodeUTF16(data []byte) []byte {
	if len(data) < 2 || len(data)%2 != 0 {
		return data
	}
	little := data[0] == 0xff && data[1] == 0xfe
	if !little && (data[0] != 0xfe || data[1] != 0xff) {
		return data
	}
	units := make([]uint16, 0, len(data)/2)
	for i := 2; i < len(data); i += 2 {
		a, b := uint16(data[i]), uint16(data[i+1])
		if little {
			a, b = b, a
		}
		units = append(units, a<<8|b)
	}
	return []byte(string(utf16.Decode(units)))
}

// sourceLines is a text cut into lines. A line that is longer than one window
// becomes several pieces with the same number, so no text is out of reach.
// Excerpts count pieces. Citations and replies use line numbers.
type sourceLines struct {
	text []string
	no   []int // nil while every piece is a whole line
}

func splitSource(data []byte) sourceLines {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if !slices.ContainsFunc(lines, func(l string) bool { return len(l) > maxConsultText }) {
		return sourceLines{text: lines}
	}
	var s sourceLines
	for i, l := range lines {
		for len(l) > maxConsultText {
			cut := maxConsultText
			for cut > maxConsultText-utf8.UTFMax && !utf8.RuneStart(l[cut]) {
				cut--
			}
			s.text, s.no = append(s.text, l[:cut]), append(s.no, i+1)
			l = l[cut:]
		}
		s.text, s.no = append(s.text, l), append(s.no, i+1)
	}
	return s
}

func (s sourceLines) number(piece int) int {
	if s.no == nil {
		return piece
	}
	return s.no[piece-1]
}

func (s sourceLines) lines() int { return s.number(len(s.text)) }

// pieces translates line numbers into pieces.
func (s sourceLines) pieces(first, last int) (span, bool) {
	if first < 1 || last < first || last > s.lines() {
		return span{}, false
	}
	if s.no == nil {
		return span{first, last}, true
	}
	a, _ := slices.BinarySearch(s.no, first)
	b, _ := slices.BinarySearch(s.no, last+1)
	return span{a + 1, b}, true
}

// cited returns the lines first to last as far as they were sent in one run.
// It returns nil when a whole line is missing. A very long line can be sent in
// part, then whole is false.
func (s sourceLines) cited(first, last int, sent span) (lines []string, whole bool) {
	p, ok := s.pieces(first, last)
	from, to := max(p[0], sent[0]), min(p[1], sent[1])
	if !ok || from > to || s.number(from) != first || s.number(to) != last {
		return nil, false
	}
	if s.no == nil {
		return s.text[from-1 : to], true
	}
	lines = make([]string, last-first+1)
	for i := from; i <= to; i++ {
		lines[s.no[i-1]-first] += s.text[i-1]
	}
	return lines, p == span{from, to}
}

func (s sourceLines) size(p span) int {
	n := 0
	for _, l := range s.text[p[0]-1 : p[1]] {
		n += len(l) + 1
	}
	return n
}

// fill returns the last piece of a window that starts at first.
func (s sourceLines) fill(first, stop int) int {
	used, last := len(s.text[first-1])+1, first
	for last < stop && used+len(s.text[last]) <= maxConsultText {
		used += len(s.text[last]) + 1
		last++
	}
	return last
}

func (s sourceLines) windows(gap span) []span {
	var out []span
	for first := gap[0]; first <= gap[1]; {
		last := s.fill(first, gap[1])
		out = append(out, span{first, last})
		first = last + 1
	}
	return out
}
