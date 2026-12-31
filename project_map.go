package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The same local, read-only description drives CLI, MCP, panel and planner.
// Deliberately never serialize the search terms, symbols, source or root.
type projectMap struct {
	Total   int        `json:"total"`
	Scanned int        `json:"scanned"`
	Links   int        `json:"links"`
	Limited bool       `json:"limited"`
	Matched bool       `json:"matched"`
	Files   []mapEntry `json:"files"`
}

type mapEntry struct {
	Path   string   `json:"path"`
	Test   bool     `json:"test,omitempty"`
	Uses   []string `json:"uses,omitempty"`
	UsedBy []string `json:"usedBy,omitempty"`
	Tests  []string `json:"tests,omitempty"`
}

type mapNodeInfo struct {
	mapEntry
	relevance, neighbors int
}

type mapGraph struct {
	nodes   map[string]*mapNodeInfo
	ordered []*mapNodeInfo
	summary projectMap
	goNames map[string]string
	goRefs  map[string][]string
	module  string
	terms   map[string]bool
}

const (
	mapMaxFiles   = 20000
	mapMaxScan    = 768
	mapFileSize   = 256 << 10
	mapMaxBytes   = 12 << 20
	mapMaxResults = 48
	mapMaxLinks   = 6
)

func mapAllowed(name string) bool {
	if name == "" || len(name) > 220 || !utf8.ValidString(name) || name != path.Clean(name) ||
		strings.ContainsAny(name, "\\:<>|\"?*") || !filepath.IsLocal(filepath.FromSlash(name)) ||
		strings.IndexFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) != -1 {
		return false
	}
	for part := range strings.SplitSeq(strings.ToLower(name), "/") {
		if part == "" || part[0] == '.' || strings.HasSuffix(part, ".") || strings.TrimSpace(part) != part ||
			sensitive(part) || hasSecret(part) || strings.HasPrefix(part, "id_rsa") || strings.HasPrefix(part, "id_ed25519") {
			return false
		}
		if generatedFolder(part) {
			return false
		}
	}
	switch strings.ToLower(path.Ext(name)) {
	case ".go", ".mod", ".sum", ".rs", ".toml", ".py", ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts", ".html", ".htm", ".css", ".scss", ".vue", ".svelte", ".json", ".md", ".txt", ".yml", ".yaml", ".java", ".kt", ".c", ".h", ".hpp", ".cpp", ".cs", ".rb", ".php", ".xml", ".sql", ".ps1", ".sh", ".swift", ".dart", ".bat", ".gradle", ".proto", ".graphql",
		".csproj", ".fsproj", ".vbproj", ".fs", ".vb", ".sln", ".slnx", ".props", ".targets", ".xaml", ".axaml", ".razor", ".cshtml", ".resx", ".manifest":
		return true
	}
	switch strings.ToLower(path.Base(name)) {
	case "dockerfile", "makefile", "gemfile", "procfile":
		return true
	}
	return false
}

func generatedFolder(part string) bool {
	switch strings.ToLower(part) {
	case "node_modules", "vendor", "dist", "coverage", "build", "__pycache__", "venv", "target", "out", "bin", "obj":
		return true
	}
	return false
}

func mapIsTest(name string) bool {
	lower := strings.ToLower(name)
	stem := strings.TrimSuffix(path.Base(lower), path.Ext(lower))
	if strings.HasPrefix(stem, "test_") || strings.HasSuffix(stem, "_test") || strings.HasSuffix(stem, ".test") || strings.HasSuffix(stem, ".spec") {
		return true
	}
	for part := range strings.SplitSeq(path.Dir(lower), "/") {
		if part == "tests" || part == "test" || part == "__tests__" {
			return true
		}
	}
	return false
}

func mapWords(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

var searchAccents = strings.NewReplacer("ı", "i", "ş", "s", "ü", "u", "ö", "o", "ç", "c", "ğ", "g", "\\", "/")

func foldSearch(s string) string { return searchAccents.Replace(strings.ToLower(s)) }

// Common Turkish search words used with English source trees.
var mapTerms = map[string]string{
	"kota": "quota", "hesap": "account", "oturum": "session", "ayar": "settings", "ayarlar": "settings", "giris": "login", "cikis": "logout",
	"yedek": "backup", "gorev": "task", "dogrulama": "validation", "kuyruk": "queue", "rapor": "report", "arama": "search",
	"hafiza": "memory", "kullanici": "user", "kurtarma": "recovery", "odeme": "payment", "sure": "time", "gecmis": "history",
	"stil": "style", "sayfa": "page", "izin": "permission", "testler": "test", "kullanim": "usage", "tema": "theme", "bildirim": "notification",
}

func (g *mapGraph) index(raw []byte, goal string) error {
	focus := foldSearch(goal)
	for _, word := range mapWords(focus) {
		if len(word) > 2 {
			g.terms[word] = true
			if translated := mapTerms[word]; translated != "" {
				g.terms[translated] = true
			}
		}
	}
	for part := range bytes.SplitSeq(raw, []byte{0}) {
		info, name, ok := strings.Cut(string(part), "\t")
		if !ok || !strings.HasSuffix(info, " 0") || !(strings.HasPrefix(info, "100644 ") || strings.HasPrefix(info, "100755 ")) || !mapAllowed(name) {
			continue // unmerged paths, submodules, symlinks, private names
		}
		g.summary.Total++
		n := &mapNodeInfo{mapEntry: mapEntry{Path: name, Test: mapIsTest(name)}}
		fold := foldSearch(name)
		base := path.Base(fold)
		switch {
		case focus == fold:
			n.relevance = 5000
		case strings.Contains(focus, fold):
			n.relevance = 2000
		case strings.Contains(focus, base):
			n.relevance = 1000
		}
		for _, word := range mapWords(fold) {
			if g.terms[word] {
				n.relevance += 60
			}
		}
		switch base {
		case "package.json", "go.mod", "pyproject.toml", "cargo.toml", "readme.md", "index.html", "main.go", "app.js", "main.py":
			n.relevance += 5
		}
		g.ordered = append(g.ordered, n)
		if len(g.ordered) == mapMaxFiles*2 {
			g.sort()
			clear(g.ordered[mapMaxFiles:])
			g.ordered = g.ordered[:mapMaxFiles]
			g.summary.Limited = true
		}
	}
	g.sort()
	if len(g.ordered) > mapMaxFiles {
		g.summary.Limited = true
		g.ordered = g.ordered[:mapMaxFiles]
	}
	for _, n := range g.ordered {
		k := strings.ToLower(n.Path)
		if g.nodes[k] != nil {
			return errors.New("büyük/küçük harf dışında aynı olan dosya adları var")
		}
		g.nodes[k] = n
	}
	return nil
}

func (g *mapGraph) sort() {
	rank := func(n *mapNodeInfo) int {
		links := len(n.UsedBy) + len(n.Uses) + len(n.Tests)*2
		return n.relevance + n.neighbors + min(links, 24)
	}
	slices.SortFunc(g.ordered, func(a, b *mapNodeInfo) int {
		if v := cmp.Compare(rank(b), rank(a)); v != 0 {
			return v
		}
		return cmp.Compare(a.Path, b.Path)
	})
}

func (g *mapGraph) link(n *mapNodeInfo, target string) bool {
	to := g.nodes[strings.ToLower(target)]
	if to == nil || to == n {
		return false
	}
	if !slices.Contains(n.Uses, to.Path) {
		if len(n.Uses) >= 64 {
			g.summary.Limited = true
			return true
		}
		n.Uses = append(n.Uses, to.Path)
		g.summary.Links++
		if n.Test {
			to.Tests = append(to.Tests, n.Path)
		} else {
			to.UsedBy = append(to.UsedBy, n.Path)
		}
	}
	return true
}

func (g *mapGraph) finish() projectMap {
	for _, n := range g.ordered {
		if n.relevance >= 60 {
			g.summary.Matched = true
		}
		for _, name := range n.Uses {
			to := g.nodes[strings.ToLower(name)]
			n.neighbors = max(n.neighbors, to.relevance/3)
			to.neighbors = max(to.neighbors, n.relevance/3)
		}
	}
	g.sort()
	clip := func(p string, names []string) []string {
		stem := mapStem(p)
		score := func(name string) int {
			rank := g.nodes[strings.ToLower(name)].relevance
			if mapStem(name) == stem {
				rank += 10000
			}
			if path.Dir(p) == path.Dir(name) {
				rank += 1
			}
			return rank
		}
		slices.SortFunc(names, func(a, b string) int {
			if v := cmp.Compare(score(b), score(a)); v != 0 {
				return v
			}
			return cmp.Compare(a, b)
		})
		if len(names) > mapMaxLinks {
			g.summary.Limited = true
			names = names[:mapMaxLinks]
		}
		return names
	}
	result := make([]mapEntry, 0, min(len(g.ordered), mapMaxResults))
	for _, n := range g.ordered {
		if len(result) >= mapMaxResults {
			g.summary.Limited = true
			break
		}
		e := n.mapEntry
		e.Uses, e.UsedBy, e.Tests = clip(e.Path, e.Uses), clip(e.Path, e.UsedBy), clip(e.Path, e.Tests)
		result = append(result, e)
	}
	g.summary.Files = result
	return g.summary
}

func readMapSource(root *os.Root, name string, remaining int) []byte {
	file := filepath.FromSlash(name)
	if remaining <= 0 || !unredirected(filepath.Join(root.Name(), file)) {
		return nil
	}
	f, err := root.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	ceiling := int64(min(remaining, mapFileSize))
	if err != nil || !st.Mode().IsRegular() || st.Size() > ceiling {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, ceiling+1))
	if err != nil || int64(len(data)) > ceiling || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return nil
	}
	return data
}

func mapProject(dir, goal string) (projectMap, error) {
	if !sameLocalPath(repository(dir), dir) || !unredirected(dir) {
		return projectMap{}, errors.New("harita için yönlendirilmemiş yerel Git proje kökü gerekli")
	}
	raw, err := gitOutput(dir, "", nil, 16<<20, "ls-files", "--stage", "-z")
	if err != nil {
		return projectMap{}, errors.New("projenin izlenen dosya listesi alınamadı veya 16 MB sınırını aştı")
	}
	g := mapGraph{
		nodes: map[string]*mapNodeInfo{}, goNames: map[string]string{}, goRefs: map[string][]string{}, terms: map[string]bool{},
	}
	if err = g.index(raw, goal); err != nil {
		return projectMap{}, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return projectMap{}, errors.New("proje kökü açılamadı")
	}
	defer root.Close()
	if err = g.connect(root); err != nil {
		return projectMap{}, err
	}
	return g.finish(), nil
}

// Keep complete JSON objects, including relationships, even at the limit.
// Names are untrusted data. There is no raw file or partial line in this block.
func (m projectMap) plannerInventory() string {
	var b strings.Builder
	b.WriteString("[")
	for _, entry := range m.Files {
		raw, _ := json.Marshal(entry)
		if b.Len()+len(raw)+2 > 3800 {
			raw, _ = json.Marshal(mapEntry{Path: entry.Path, Test: entry.Test})
		}
		if b.Len()+len(raw)+2 > 3800 {
			break
		}
		if b.Len() > 1 {
			b.WriteByte(',')
		}
		b.Write(raw)
	}
	b.WriteByte(']')
	return b.String()
}

func projectMapQuery(dir, query string) (projectMap, error) {
	if utf8.RuneCountInString(query) > 1200 {
		return projectMap{}, errors.New("harita araması 1.200 karakterle sınırlı")
	}
	return mapProject(dir, strings.TrimSpace(query))
}

func (a *App) mapCommand(args []string, w io.Writer) error {
	var words []string
	jsonOutput := false
	for _, s := range args {
		switch {
		case s == "--json" && !jsonOutput:
			jsonOutput = true
		case strings.HasPrefix(s, "-"):
			return errors.New("neon harita [HEDEF] [--json]")
		default:
			words = append(words, s)
		}
	}
	m, e := projectMapQuery(a.project, strings.Join(words, " "))
	if e != nil {
		return e
	}
	if jsonOutput {
		return json.NewEncoder(w).Encode(m)
	}
	fmt.Fprintf(w, "  Neon • %d dosya • %d kaynak tarandı • %d tahmini bağlantı • 0 model çağrısı\n", m.Total, m.Scanned, m.Links)
	for _, n := range m.Files[:min(len(m.Files), 12)] {
		fmt.Fprintln(w, "\n ", n.Path)
		line := func(label string, paths []string) {
			if len(paths) > 0 {
				fmt.Fprintf(w, "    %s • %s\n", label, strings.Join(paths, ", "))
			}
		}
		line("Kullanıyor", n.Uses)
		line("Kullananlar", n.UsedBy)
		line("Testler", n.Tests)
	}
	if m.Limited || len(m.Files) > 12 {
		fmt.Fprintln(w, "\n  Kısmi harita. Bir dosyaya odaklanmak için neon harita DOSYA yazın.")
	}
	return nil
}
