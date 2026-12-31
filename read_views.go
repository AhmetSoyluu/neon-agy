package main

import (
	"bytes"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// One call of the file reader shows at most this many lines and bytes, measured
// with Gemini in December 2026. Its events name only the size of the whole
// file and not where a view ended. Too low a value costs an honest
// "partially_read", too high a value would hide unread lines.
const (
	readerLineLimit = 800
	readerByteLimit = 45 << 10
)

// fileView is one completed call of the file reader. Zero means that the
// argument was absent.
type fileView struct {
	Start, End, Offset int
	Cut                bool // the reader said that it stopped at its byte limit
	Next               int  // the ByteOffset it named for the rest
	Unknown            bool // a failed call or a range argument that Neon does not know
}

var readerCut = regexp.MustCompile(`truncated at the [0-9]+-byte limit\. To read the rest of this line range(?:.{0,200}?ByteOffset=([0-9]+))?`)

func parseView(info json.RawMessage) fileView {
	var v fileView
	var call struct {
		Parameters map[string]json.RawMessage
		Error      any
	}
	if json.Unmarshal(info, &call) != nil || call.Error != nil && call.Error != "" {
		return fileView{Unknown: true}
	}
	for key, raw := range call.Parameters {
		key = strings.NewReplacer("_", "", "-", "").Replace(strings.ToLower(key))
		if !strings.Contains(key, "line") && !strings.Contains(key, "offset") && !strings.Contains(key, "limit") && !strings.Contains(key, "range") {
			continue
		}
		text := strings.Trim(string(raw), `"`)
		if slices.Contains([]string{"", "null", "true", "false"}, text) {
			continue // a switch such as IncludeLineNumbers names no range
		}
		f, e := strconv.ParseFloat(text, 64)
		n := int(f)
		switch {
		case e != nil || n < 0 || float64(n) != f:
			v.Unknown = true
		case key == "startline":
			v.Start = n
		case key == "endline":
			v.End = n
		case key == "byteoffset":
			v.Offset = n
		case n != 0:
			v.Unknown = true
		}
	}
	if m := readerCut.FindSubmatch(info); m != nil {
		v.Cut = true
		v.Next, _ = strconv.Atoi(string(m[1]))
	}
	return v
}

// span is a closed range of lines, in JSON [first, last].
type span [2]int

func mergeSpans(in []span) []span {
	in = slices.Clone(in)
	slices.SortFunc(in, func(a, b span) int { return a[0] - b[0] })
	var out []span
	for _, s := range in {
		if s[1] < s[0] {
			continue
		}
		if n := len(out); n > 0 && s[0] <= out[n-1][1]+1 {
			out[n-1][1] = max(out[n-1][1], s[1])
			continue
		}
		out = append(out, s)
	}
	return out
}

// missingSpans returns what have leaves open between first and last.
func missingSpans(first, last int, have []span) []span {
	var out []span
	for _, s := range mergeSpans(have) {
		if s[0] > first {
			out = append(out, span{first, min(last, s[0]-1)})
		}
		first = max(first, s[1]+1)
		if first > last {
			return out
		}
	}
	return append(out, span{first, last})
}

func coversSpan(have []span, want span) bool {
	return slices.ContainsFunc(mergeSpans(have), func(s span) bool { return s[0] <= want[0] && want[1] <= s[1] })
}

// stageText writes a file for the reader. It returns the offset behind each line.
func stageText(path string, text []byte) ([]int, error) {
	return lineEnds(text), os.WriteFile(path, text, 0600)
}

func lineEnds(text []byte) []int {
	var ends []int
	at := 0
	for line := range bytes.SplitAfterSeq(text, []byte("\n")) {
		if at += len(line); len(line) > 0 || len(ends) == 0 {
			ends = append(ends, at)
		}
	}
	return ends
}

// viewedLines returns the lines of a staged file that the reader showed
// completely. ends comes from stageText.
func viewedLines(views []fileView, ends []int) []span {
	start := func(line int) int {
		if line < 2 {
			return 0
		}
		return ends[line-2]
	}
	var shown []span // bytes
	for _, v := range views {
		first, last := max(1, v.Start), len(ends)
		if v.End > 0 {
			last = min(last, v.End)
		}
		last = min(last, first+readerLineLimit-1)
		if v.Unknown || first > last || v.Cut && v.Next <= v.Offset {
			continue
		}
		from := start(first) + v.Offset
		to := min(ends[last-1], from+readerByteLimit)
		if v.Cut {
			to = min(to, start(first)+v.Next)
		}
		if from < to {
			shown = append(shown, span{from, to - 1})
		}
	}
	var out []span
	for _, s := range mergeSpans(shown) {
		first := sort.Search(len(ends), func(i int) bool { return start(i+1) >= s[0] }) + 1
		last := sort.Search(len(ends), func(i int) bool { return ends[i] > s[1]+1 })
		if first <= last {
			out = append(out, span{first, last})
		}
	}
	return mergeSpans(out)
}
