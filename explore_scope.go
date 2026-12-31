package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

const maxExploreEntries = 16000

type folderSize struct {
	Path    string `json:"path"`
	Entries int    `json:"entries"`
}

// Only the input manifest and bounded diagnostics are persisted, never source
// bodies or the transient model index.
type exploreCoverage struct {
	Total, Eligible, Rounds    int
	NeedsPaths, IndexTruncated bool
	Status                     string
	Largest                    []folderSize
	Skips                      map[string][]string
	Refused                    []refusedFile `json:",omitempty"`
}

// refusedFile tells where the secret filter found something, never what.
type refusedFile struct {
	File  string `json:"file"`
	Rule  string `json:"rule"`
	Lines []int  `json:"lines,omitempty"`
	Pages []int  `json:"pages,omitempty"`
}

type sourceCandidate struct {
	Name    string
	Text    []byte
	Symbols []string
	Path    string // only for a file from an approved folder
}

type searchInventory struct {
	Files []sourceCandidate
	*exploreCoverage
}

func (c *exploreCoverage) skip(reason, name string) {
	if credentialRule(name) != "" || emailRE.MatchString(name) || len(name) > 300 {
		name = "[korumalı ad]"
	}
	c.Skips[reason] = append(c.Skips[reason], name)
}

const maxRefused = 10

func (c *exploreCoverage) refuse(name string, hit *secretError) {
	c.skip("secret", name)
	if len(c.Refused) == maxRefused {
		return
	}
	row := refusedFile{File: name, Rule: hit.Rule, Lines: hit.Lines}
	if hit.Paged {
		row.Lines, row.Pages = nil, hit.Lines
	}
	c.Refused = append(c.Refused, row)
}

func skipTree(name string) bool {
	name = strings.ToLower(name)
	switch name {
	case "node_modules", "vendor", "target", "out", "build", "bin", "obj", "dist", "venv", "coverage", "__pycache__", "backups", "backup", "bak", "yedek", "yedekler", "cmake-build-debug", "cmake-build-release":
		return true
	}
	for _, prefix := range []string{"backup-", "backup_", "backups-", "backups_", "yedek-", "yedek_", "cmake-build-"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

type scopeGlob struct {
	base      string
	parts     []string
	recursive bool
}

// paths have already been checked by compilePaths. A literal names a file
// or a whole subtree, while a wildcard component has segment semantics.
func scopeRoots(paths []string) ([]string, []scopeGlob) {
	if len(paths) == 0 {
		return []string{""}, nil
	}
	var patterns []scopeGlob
	var bases []string
	for _, p := range paths {
		p = strings.TrimSuffix(filepath.ToSlash(p), "/")
		if p == "." {
			p = "**"
		}
		parts := strings.Split(strings.ToLower(p), "/")
		prefix := p
		if star := strings.IndexAny(p, "*?"); star >= 0 {
			prefix = p[:max(0, strings.LastIndex(p[:star], "/"))]
		}
		patterns = append(patterns, scopeGlob{strings.ToLower(prefix), parts, prefix == p})
		bases = append(bases, prefix)
	}
	sort.Slice(bases, func(i, j int) bool { return len(bases[i]) < len(bases[j]) })
	var roots []string
	for _, p := range bases {
		if !slices.ContainsFunc(roots, func(parent string) bool {
			return parent == "" || strings.EqualFold(parent, p) || strings.HasPrefix(strings.ToLower(p), strings.ToLower(parent)+"/")
		}) {
			roots = append(roots, p)
		}
	}
	return roots, patterns
}
func relevantDir(patterns []scopeGlob, name string) bool {
	if len(patterns) == 0 {
		return true
	}
	dir := strings.ToLower(name)
	parts := strings.Split(dir, "/")
nextPattern:
	for _, g := range patterns {
		if g.recursive {
			if dir == g.base || strings.HasPrefix(dir, g.base+"/") || strings.HasPrefix(g.base, dir+"/") {
				return true
			}
			continue
		}
		for i, p := range parts {
			if i >= len(g.parts) {
				continue nextPattern
			}
			if g.parts[i] == "**" {
				return true
			}
			pat := strings.NewReplacer("[", `\[`, "]", `\]`).Replace(g.parts[i])
			if ok, _ := path.Match(pat, p); !ok {
				continue nextPattern
			}
		}
		if len(parts) < len(g.parts) {
			return true
		}
	}
	return false
}

func visitDir(full, name string) bool {
	if skipTree(path.Base(name)) || protectedName(name) || !mapAllowed(name+"/file.txt") || !unredirected(full) {
		return false
	}
	_, e := os.Lstat(filepath.Join(full, ".git"))
	return errors.Is(e, os.ErrNotExist)
}

// A narrow root must pass the same checks as if each ancestor had been
// visited by WalkDir. This includes junctions and nested Git repositories.
func safeStart(root, base string) bool {
	if base == "" {
		return true
	}
	// A short 8.3 name hides the real name from the checks below.
	if !strings.EqualFold(longPathSpelling(filepath.Join(root, base)), filepath.Join(longPathSpelling(root), base)) {
		return false
	}
	p := root
	parts := strings.Split(base, "/")
	for i, part := range parts {
		p = filepath.Join(p, part)
		st, e := os.Lstat(p)
		if e != nil || !unredirected(p) {
			return false
		}
		if st.IsDir() {
			if !visitDir(p, strings.Join(parts[:i+1], "/")) {
				return false
			}
		} else if i+1 < len(parts) {
			return false
		}
	}
	return true
}

// Count first. Even an oversized project gets navigation hints without
// reading its contents, probing PDFs, or spending a model call.
func (inv *searchInventory) scope(root string, paths []string) ([]string, error) {
	set, e := compilePaths(paths)
	if e != nil {
		return nil, e
	}
	if !unredirected(root) {
		return nil, errors.New("geçersiz proje kökü")
	}
	roots, patterns := scopeRoots(paths)
	sizes := map[string]int{}
	var selected []string
	entries := 0
	for _, base := range roots {
		if !safeStart(root, base) {
			inv.skip("protected", base)
			continue
		}
		start := filepath.Join(root, base)
		err := filepath.WalkDir(start, func(p string, f fs.DirEntry, walkErr error) error {
			if e := lifetime.Err(); e != nil {
				return e
			}
			if p == root {
				return walkErr
			}
			rel, e := filepath.Rel(root, p)
			if e != nil || !filepath.IsLocal(rel) {
				return errors.New("geçersiz inceleme yolu")
			}
			name := filepath.ToSlash(rel)
			if walkErr != nil {
				inv.skip("unreadable", name)
				return nil
			}
			if f.IsDir() {
				if !relevantDir(patterns, name) {
					return filepath.SkipDir
				}
				if !visitDir(p, name) {
					if !skipTree(f.Name()) && !strings.HasPrefix(f.Name(), ".") {
						inv.skip("protected", name)
					}
					return filepath.SkipDir
				}
			} else {
				if !set.matches(name) {
					return nil
				}
				inv.Total++
				if entries < maxExploreEntries {
					selected = append(selected, name)
				}
			}
			if !f.IsDir() || set.matches(name) {
				entries++
			} else {
				return nil
			}
			if top, _, has := strings.Cut(name, "/"); has {
				sizes[top]++
			} else if !f.IsDir() {
				sizes["."]++
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	if entries > maxExploreEntries {
		for p, n := range sizes {
			if credentialRule(p) == "" && !emailRE.MatchString(p) {
				inv.Largest = append(inv.Largest, folderSize{p, n})
			}
		}
		sort.Slice(inv.Largest, func(i, j int) bool {
			if inv.Largest[i].Entries == inv.Largest[j].Entries {
				return inv.Largest[i].Path < inv.Largest[j].Path
			}
			return inv.Largest[i].Entries > inv.Largest[j].Entries
		})
		inv.Largest = inv.Largest[:min(10, len(inv.Largest))]
		inv.Status = "partial"
		inv.NeedsPaths = true
		return nil, nil
	}
	return selected, nil
}

var declaredSymbol = regexp.MustCompile(`(?i)^\s*(?:(?:pub|export|public|private|protected|static|async|abstract|final|default|override|internal)\s+)*(?:(?:func|fn|def|function|class|interface|struct|enum|trait|type|const|let|var|record|module|sub|fun)\s+(?:\([^)]*\)\s*)?)([\pL_$][\pL\pN_.$-]{0,95})`)
var methodSymbol = regexp.MustCompile(`^\s*(?:(?:public|private|protected|static|async|virtual|inline|internal|override|final)\s+)*[\w.<>\[\]*]+\s+([a-zA-Z_]\w{1,90})\s*\(`)
var titleSymbol = regexp.MustCompile(`^\s*#{1,6}\s+([^#]{2,96})`)

// maxSymbols is the number of names that one file gives to the planner when
// the whole catalogue fits.
const maxSymbols = 400

func symbols(name string, data []byte) []string {
	var out []string
	ext := strings.ToLower(path.Ext(name))
	for line := range strings.SplitSeq(string(data), "\n") {
		if len(out) >= maxSymbols {
			break
		}
		line = short(line, 300)
		m := declaredSymbol.FindStringSubmatch(line)
		if m == nil && (ext == ".md" || ext == ".mdx" || ext == ".rst") {
			m = titleSymbol.FindStringSubmatch(line)
		}
		if m == nil && (ext == ".java" || ext == ".cs" || ext == ".cpp" || ext == ".c") {
			m = methodSymbol.FindStringSubmatch(line)
		}
		if m == nil {
			continue
		}
		sym := strings.TrimSpace(m[1])
		if sym != "" && !hasSecret(sym) && !emailRE.MatchString(sym) && credentialRule(sym) == "" && !slices.Contains(out, sym) {
			out = append(out, sym)
		}
	}
	return out
}

// splitScope separates absolute paths from project patterns. An absolute path
// inside the project is only another spelling. Any other one has to be a file
// that localInput accepts from an approved folder.
func splitScope(roots, paths []string) (patterns []string, files []sourceCandidate, err error) {
	for i, p := range paths {
		if !filepath.IsAbs(p) {
			patterns = append(patterns, p)
			continue
		}
		if clean := filepath.Clean(p); !foreignVolume(roots[0], p) && insideRoot(roots[0], clean) {
			rel, e := filepath.Rel(roots[0], clean)
			if e != nil || !filepath.IsLocal(rel) {
				rel, e = filepath.Rel(canonical(roots[0]), canonical(clean))
			}
			if e != nil {
				return nil, nil, fmt.Errorf("paths %d geçersiz", i+1)
			}
			// Only a folder that the search leaves out needs its own approval.
			rel = filepath.ToSlash(rel)
			if out := protectedName(rel) || slices.ContainsFunc(strings.Split(rel, "/"), skipTree); !out || !approvedBelow(roots, clean) {
				patterns = append(patterns, rel)
				continue
			}
		}
		file, label, _, e := localDocument(roots, p)
		if e == nil && !documentType(label) {
			e = errors.New("desteklenmeyen dosya türü")
		}
		if e == nil && hasSecret(path.Base(label)) {
			e = errors.New("dosya adı gizli değere benziyor. Dosyayı kısa bir adla kopyalayıp onu verin")
		}
		if e != nil {
			return nil, nil, fmt.Errorf("paths %d: %w", i+1, e)
		}
		if slices.ContainsFunc(files, func(f sourceCandidate) bool { return strings.EqualFold(f.Path, file) }) {
			continue
		}
		label = uniqueLabel(label, func(label string) bool {
			return slices.ContainsFunc(files, func(f sourceCandidate) bool { return strings.EqualFold(f.Name, label) })
		})
		files = append(files, sourceCandidate{Name: label, Path: file})
	}
	if len(paths) > 32 {
		return nil, nil, errors.New("en çok 32 yol verilebilir")
	}
	if len(patterns) > 0 {
		_, err = compilePaths(patterns)
	}
	return patterns, files, err
}

func indexSources(roots, paths []string) (*searchInventory, error) {
	inv := &searchInventory{exploreCoverage: &exploreCoverage{Skips: map[string][]string{}}}
	patterns, files, e := splitScope(roots, paths)
	if e != nil {
		return inv, e
	}
	inv.Total = len(files)
	if len(files) == 0 || len(patterns) > 0 {
		names, e := inv.scope(roots[0], patterns)
		if e != nil || inv.NeedsPaths {
			return inv, e
		}
		for _, name := range names {
			// A project folder can have the name of an approved one.
			if i := slices.IndexFunc(files, func(f sourceCandidate) bool { return strings.EqualFold(f.Name, name) }); i >= 0 {
				files[i].Name = uniqueLabel(name, func(label string) bool {
					return slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, label) }) || slices.ContainsFunc(files, func(f sourceCandidate) bool { return strings.EqualFold(f.Name, label) })
				})
			}
		}
		for _, name := range names {
			files = append(files, sourceCandidate{Name: name})
		}
	}
	total := 0
	for _, f := range files {
		if e = lifetime.Err(); e != nil {
			return inv, e
		}
		name := f.Name
		// localDocument has checked an outside file below its approved folder.
		if f.Path == "" && protectedName(name) || credentialRule(name) != "" || emailRE.MatchString(name) || hasSecret(path.Base(name)) {
			inv.skip("protected", name)
			continue
		}
		if !documentType(name) {
			inv.skip("unsupported", name)
			continue
		}
		p := f.Path
		if p == "" {
			if st, x := os.Stat(filepath.Join(roots[0], filepath.FromSlash(name))); x == nil && st.Mode().IsRegular() && st.Size() == 0 {
				continue // nothing to read, so nothing is missing either
			}
			if p, e = projectMediaPath(roots[0], name); e != nil {
				inv.skip("unreadable", name)
				continue
			}
		}
		st, e := os.Stat(p)
		if e != nil {
			inv.skip("unreadable", name)
			continue
		}
		if st.Size() > docLimit {
			inv.skip("too_large", name)
			continue
		}
		total += int(st.Size())
		if total > 128<<20 {
			return inv, errors.New("inceleme kapsamını paths ile daraltın (128 MiB)")
		}
		data, e := readDocument(p)
		if hit := (*secretError)(nil); errors.As(e, &hit) {
			inv.refuse(name, hit) // PDF and DOCX text is checked while reading
			continue
		}
		if e != nil {
			inv.skip("unreadable", name)
			continue
		}
		total += max(0, len(data)-int(st.Size()))
		if total > 128<<20 {
			return inv, errors.New("inceleme kapsamını paths ile daraltın (128 MiB)")
		}
		if rule := credentialRule(string(data)); rule != "" {
			hit := &secretError{Rule: rule}
			if len(inv.Refused) < maxRefused {
				hit.Lines = secretLines(string(data)) // costs more than the check itself
			}
			inv.refuse(name, hit)
			continue
		}
		passedText.Store(documentDigest(data), true)
		f.Text, f.Symbols = data, symbols(name, data)
		inv.Files = append(inv.Files, f)
	}
	inv.Eligible = len(inv.Files)
	return inv, nil
}

var skipReasons = []string{"secret", "protected", "unreadable", "too_large", "unsupported", "not_selected"}

func (d *delegation) coverageFields(out object, all bool) {
	c := d.Coverage
	if c == nil {
		c = &exploreCoverage{Total: len(d.FilesRead) + len(d.SkippedFiles), Skips: map[string][]string{"legacy": d.SkippedFiles}}
	}
	groups := object{}
	ranges := []object{}
	sample := []string{}
	for _, reason := range append(slices.Clone(skipReasons), "legacy") {
		names := c.Skips[reason]
		if len(names) == 0 {
			continue
		}
		if all {
			// Store each name once, with a reason for its span. A reason is a
			// label, never a credential assignment such as "secret":{...}.
			ranges = append(ranges, object{"reason": reason, "start": len(sample), "count": len(names)})
			sample = append(sample, names...)
			continue
		}
		groups[reason] = object{"count": len(names), "files": names[:min(10, len(names))]}
		sample = append(sample, names[:min(10-len(sample), len(names))]...)
	}
	out["skipped_files"] = sample
	if all {
		out["skip_ranges"] = ranges
	} else {
		out["skipped_by_reason"] = groups
	}
	out["files_total"], out["files_read_count"] = c.Total, len(d.FilesRead)
	if c.Status != "" {
		out["answer_status"] = c.Status
	}
	if c.NeedsPaths {
		out["needs_paths"] = true
	}
	if len(c.Largest) > 0 {
		out["largest_folders"] = c.Largest
	}
	if len(c.Refused) > 0 {
		out["refused_files"] = c.Refused
	}
	if c.IndexTruncated {
		out["index_truncated"] = true
	}
	if c.Rounds > 0 {
		out["search_rounds"] = c.Rounds
	}
	if c.NeedsPaths {
		out["scope_note"] = "16.000 giriş sınırı aşıldı. largest_folders listesinden daha dar bir paths seçip yeni istek gönderin."
	} else if c.Status == "partial" {
		out["scope_note"] = "Kapsam veya kanıt eksik. Bu sonuç tüm projede yokluk kanıtı değildir."
	}
	if c.Status == "not_found_in_scope" {
		out["scope_note"] = "Okunan kapsamda doğrulanmış kanıt bulunamadı."
	}
}

func (d *delegation) exportReport() ([]byte, error) {
	if d.Mode != "explore" {
		return []byte(d.Report), nil
	}
	var obj object
	if json.Unmarshal([]byte(d.Report), &obj) != nil || obj == nil {
		return nil, errors.New("inceleme raporu okunamadı")
	}
	d.coverageFields(obj, true)
	obj["files_read"], obj["truncated_files"] = d.FilesRead, d.Truncated
	d.readCounts(obj, true)
	return json.Marshal(obj)
}
