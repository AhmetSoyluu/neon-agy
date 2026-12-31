package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

const maxCompareNotes = 24000

// compareNotes turns verified slice reports into the input of the comparison.
// Summaries of all slices come first, then the most certain findings, so a
// long recording loses details before it loses a whole part. The second value
// counts the characters that did not fit.
func compareNotes(reports []string, room int) (string, int) {
	type source struct {
		lines []string
		order []int // most important first
		size  int
	}
	list := make([]source, len(reports))
	for n, raw := range reports {
		var r mediaReport
		s := &list[n]
		if json.Unmarshal([]byte(raw), &r) != nil {
			s.lines = []string{strings.Join(strings.Fields(raw), " ")}
			s.order = []int{0}
		} else {
			for _, c := range r.Chunks {
				line := c.Range + " summary: " + strings.Join(strings.Fields(c.Summary), " ")
				if c.Proof.Silent {
					line += " (this recording has no sound track)"
				}
				s.order = append(s.order, len(s.lines))
				s.lines = append(s.lines, line)
			}
			rank := map[int]int{}
			var findings []int
			for _, f := range r.Findings {
				text := func(key string) string {
					var v string
					_ = json.Unmarshal(f[key], &v)
					return strings.Join(strings.Fields(v), " ")
				}
				line := strings.TrimSpace(text("an") + " " + text("tur") + ": " + text("not"))
				if q := text("alinti"); q != "" {
					line += " Quote: " + q
				}
				sure := text("guven")
				if sure != "" {
					line += " [" + sure + "]"
				}
				rank[len(s.lines)] = slices.Index([]string{"yuksek", "orta", "dusuk", sure}, sure)
				findings = append(findings, len(s.lines))
				s.lines = append(s.lines, line)
			}
			slices.SortStableFunc(findings, func(x, y int) int { return rank[x] - rank[y] })
			s.order = append(s.order, findings...)
		}
		for _, line := range s.lines {
			s.size += commandUnits(line) + 1
		}
	}
	// Short sources give their unused share to the longer ones.
	bySize := make([]int, len(list))
	for i := range bySize {
		bySize[i] = i
	}
	slices.SortStableFunc(bySize, func(x, y int) int { return list[x].size - list[y].size })
	texts := make([]string, len(list))
	cut := 0
	for done, n := range bySize {
		s := list[n]
		left := room / (len(list) - done)
		keep := make([]bool, len(s.lines))
		for _, i := range s.order {
			need := commandUnits(s.lines[i]) + 1
			if need > left && len(s.lines) == 1 {
				// One huge note. Part of it is better than nothing.
				part := []rune(s.lines[i])
				part = part[:min(len(part), max(0, left/3))]
				cut += utf8.RuneCountInString(s.lines[i]) - len(part)
				s.lines[i] = string(part)
				need = commandUnits(s.lines[i]) + 1
			}
			if need > left {
				cut += utf8.RuneCountInString(s.lines[i])
				continue
			}
			left -= need
			room -= need
			keep[i] = true
		}
		var b strings.Builder
		for i, line := range s.lines {
			if keep[i] {
				b.WriteString(line + "\n")
			}
		}
		texts[n] = b.String()
	}
	var all strings.Builder
	for n, text := range texts {
		fmt.Fprintf(&all, "\nSource %d:\n%s", n+1, text)
	}
	return all.String(), cut
}
