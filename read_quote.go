package main

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxQuoteLine = 300  // characters of one long line around the quoted part
	maxQuoteText = 4000 // bytes of one quote
	minQuotePart = 8    // a shorter part of a line proves nothing
)

type localQuote struct {
	first, last int
	text        string
	clipped     bool
}

var numberedLine = regexp.MustCompile(`^[ \t]*([0-9]+)\|`)

// squeeze joins the words of a text with single spaces and remembers where
// each byte came from.
func squeeze(s string) (string, []int) {
	var b strings.Builder
	var from []int
	gap := false
	for i, size := 0, 0; i < len(s); i += size {
		var r rune
		if r, size = utf8.DecodeRuneInString(s[i:]); unicode.IsSpace(r) {
			gap = b.Len() > 0
			continue
		}
		if gap {
			b.WriteByte(' ')
			from = append(from, i)
			gap = false
		}
		b.WriteString(s[i : i+size])
		for k := range size {
			from = append(from, i+k)
		}
	}
	return b.String(), from
}

func wordEnds(text string, at int) bool {
	if at <= 0 || at >= len(text) {
		return true
	}
	word := func(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
	a, _ := utf8.DecodeLastRuneInString(text[:at])
	b, _ := utf8.DecodeRuneInString(text[at:])
	return !word(a) || !word(b)
}

// matchQuote finds a quote in the cited lines. A model often copies the number
// prefix, changes spaces or quotes only a part of a long line. The answer is
// always the local text, so a match cannot add or change a word.
func matchQuote(lines []string, first int, quote string) (localQuote, bool) {
	if len(lines) == 0 || len(quote) > maxConsultText {
		return localQuote{}, false
	}
	text := strings.Join(lines, "\n")
	have, from := squeeze(text)
	plain := strings.Split(quote, "\n")
	for i, l := range plain {
		if m := numberedLine.FindStringSubmatch(l); m != nil {
			if n, e := strconv.Atoi(m[1]); e == nil && n >= first && n < first+len(lines) {
				plain[i] = l[len(m[0]):]
			}
		}
	}
	for _, q := range []string{quote, strings.Join(plain, "\n")} {
		want, _ := squeeze(q)
		if want == "" || want != have && utf8.RuneCountInString(want) < minQuotePart {
			continue
		}
		for at := 0; ; at++ {
			n := strings.Index(have[at:], want)
			if n < 0 {
				break
			}
			at += n
			// "port = 80" must not pass for "port = 8080".
			if wordEnds(have, at) && wordEnds(have, at+len(want)) {
				return localText(lines, first, text, from[at], from[at+len(want)-1]+1), true
			}
		}
	}
	return localQuote{}, false
}

// localText returns the matched lines. A long line is cut around the match.
func localText(lines []string, first int, text string, start, end int) localQuote {
	q := localQuote{first: first + strings.Count(text[:start], "\n")}
	q.last = q.first - 1
	at := 0
	var out []string
	size := 0
	for i, line := range lines {
		from, to := max(0, start-at), min(len(line), end-at)
		at += len(line) + 1
		if first+i < q.first {
			continue
		}
		if to < 0 || first+i > q.first && at-len(line)-1 >= end {
			break
		}
		part := strings.TrimRightFunc(line, unicode.IsSpace)
		if utf8.RuneCountInString(part) > maxQuoteLine {
			part = around(line, from, to)
			q.clipped = true
		}
		if len(out) > 0 && size+len(part) > maxQuoteText {
			q.clipped = true
			break
		}
		size += len(part) + 1
		out = append(out, part)
		q.last++
	}
	q.text = strings.Join(out, "\n")
	return q
}

func around(line string, from, to int) string {
	left, hit, right := []rune(line[:from]), []rune(line[from:to]), []rune(line[to:])
	if len(hit) >= maxQuoteLine {
		return string(hit[:maxQuoteLine])
	}
	room := maxQuoteLine - len(hit)
	before := min(len(left), max(room/2, room-len(right)))
	after := min(len(right), room-before)
	return string(left[len(left)-before:]) + string(hit) + string(right[:after])
}
