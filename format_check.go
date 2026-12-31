package main

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var formatRow = regexp.MustCompile(`^(.+?):(\d+): (.+?)\.?$`)

const (
	conflictRow = "leftover conflict marker"
	endRow      = "new blank line at EOF"
)

// In these files a blank at a line end has no meaning outside a text of
// several lines. Everywhere else, in data, documents, templates, scripts and
// patches, it can be part of a value, so it stays.
var blankFree = []string{".go", ".py", ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts", ".cs", ".java", ".kt", ".c", ".h", ".cpp", ".hpp", ".swift", ".dart", ".css", ".scss", ".json"}

// longText starts a text that can run over several lines in those languages.
var longText = regexp.MustCompile("`|\"\"\"|'''|@\\$?\"|R\"")

// Seven = signs also underline a heading.
var headingFiles = []string{".md", ".mdx", ".markdown", ".rst", ".txt", ".adoc"}

func hasExt(name string, list []string) bool {
	return slices.Contains(list, strings.ToLower(filepath.Ext(name)))
}

// formatRows runs git diff --check. A CRLF line end is not a mistake in a
// file that uses CRLF, whatever the Git settings on this computer say.
func formatRows(dir, base string) ([][]string, error) {
	rules, _ := gitText(dir, "config", "--get", "core.whitespace")
	rules = strings.TrimPrefix(rules+",cr-at-eol", ",")
	ctx, cancel := context.WithTimeout(lifetime, 90*time.Second)
	defer cancel()
	out, err := gitRun(ctx, dir, "", nil, 64<<20, "-c", "core.quotepath=false", "-c", "core.whitespace="+rules, "diff", "--cached", "--check", base)
	var rows [][]string
	text := false
	for line := range strings.SplitSeq(string(out), "\n") {
		if text {
			text = false // the reported line itself
			continue
		}
		if m := formatRow.FindStringSubmatch(strings.TrimRight(line, "\r")); m != nil {
			rows = append(rows, m[1:])
			text = m[3] != conflictRow && m[3] != endRow
		}
	}
	if len(rows) > 0 {
		err = nil // the exit code only says that there are rows
	}
	return rows, err
}

// tidyFormat removes blanks that the change left at line ends and at the end
// of a file, where they mean nothing. That needs no model call. It returns
// what is left to repair.
func tidyFormat(dir, base string) (left []string, changed bool, err error) {
	rows, err := formatRows(dir, base)
	if err != nil {
		return nil, false, err
	}
	trim := map[string][]int{}
	for _, row := range rows {
		n, _ := strconv.Atoi(row[1])
		for kind := range strings.SplitSeq(row[2], ", ") {
			switch kind {
			case "trailing whitespace":
				if hasExt(row[0], blankFree) {
					trim[row[0]] = append(trim[row[0]], n)
				}
			case endRow:
				if hasExt(row[0], blankFree) {
					trim[row[0]] = append(trim[row[0]], 0)
				}
			case "space before tab in indent":
				// Harmless in every language Neon tests.
			case conflictRow:
				if !hasExt(row[0], headingFiles) || !isHeading(filepath.Join(dir, filepath.FromSlash(row[0])), n) {
					left = append(left, row[0]+":"+row[1]+": "+kind)
				}
			default:
				left = append(left, row[0]+":"+row[1]+": "+kind)
			}
		}
	}
	for name, lines := range trim {
		path := filepath.Join(dir, filepath.FromSlash(name))
		st, e := os.Lstat(path)
		if e != nil || !filepath.IsLocal(name) || !st.Mode().IsRegular() || !unredirected(path) {
			continue
		}
		data, e := os.ReadFile(path)
		if e != nil {
			return nil, false, e
		}
		text := strings.Split(string(data), "\n")
		// From the first long text on, a line end may belong to that text.
		plain := slices.IndexFunc(text, longText.MatchString)
		if plain < 0 {
			plain = len(text)
		}
		for _, n := range lines {
			if n == 0 {
				for len(text) > 2 && strings.TrimSpace(text[len(text)-1]) == "" && strings.TrimSpace(text[len(text)-2]) == "" {
					text = text[:len(text)-1]
				}
				text[len(text)-1] = ""
			} else if n <= min(plain, len(text)) {
				line, cr := strings.CutSuffix(text[n-1], "\r")
				line = strings.TrimRight(line, " \t")
				if strings.HasSuffix(line, `\`) {
					continue // it would now join the next line
				}
				if cr {
					line += "\r"
				}
				text[n-1] = line
			}
		}
		if now := strings.Join(text, "\n"); now != string(data) {
			if e = os.WriteFile(path, []byte(now), st.Mode().Perm()); e != nil {
				return nil, false, e
			}
			changed = true
		}
	}
	return left, changed, nil
}

// isHeading tells an underline of seven = signs from the middle of a conflict.
func isHeading(path string, n int) bool {
	data, err := os.ReadFile(path)
	text := strings.Split(string(data), "\n")
	return err == nil && n > 0 && n <= len(text) && strings.HasPrefix(text[n-1], "=======") &&
		!slices.ContainsFunc(text, func(s string) bool { return strings.HasPrefix(s, "<<<<<<< ") || strings.HasPrefix(s, ">>>>>>> ") })
}
