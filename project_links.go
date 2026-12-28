package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// This is an estimate, not a build. Resolve only references whose target is
// already in the filtered Git inventory. Never execute project code or follow
// import paths on disk.
var (
	localImport  = regexp.MustCompile(`(?:\bfrom\s*|\bimport\s*(?:\(\s*)?|\brequire\s*\(\s*|@import\s*)['"](\.\.?/[^'"\s?#]+)`)
	localAsset   = regexp.MustCompile(`(?i)<(?:script|link)\b[^>]{0,512}?\b(?:src|href)\s*=\s*["']([^"'\s?#]+)`)
	pythonImport = regexp.MustCompile(`(?m)^[ \t]*(?:import|from)[ \t]+([a-zA-Z0-9_.]+)`)
	goModule     = regexp.MustCompile(`(?m)^module[ \t]+"?([^"\s]+)`)
)

func (g *mapGraph) connect(root *os.Root) error {
	remaining := mapMaxBytes
	if n := g.nodes["go.mod"]; n != nil {
		if data := readMapSource(root, n.Path, remaining); data != nil {
			remaining -= len(data)
			if found := goModule.FindSubmatch(data); found != nil {
				g.module = string(found[1])
			}
		}
	}
	attempts := 0
	for _, n := range g.ordered {
		if err := lifetime.Err(); err != nil {
			return err
		}
		ext := strings.ToLower(path.Ext(n.Path))
		switch ext {
		case ".js", ".ts", ".tsx", ".jsx", ".mjs", ".cjs", ".mts", ".cts", ".vue", ".svelte", ".css", ".scss", ".html", ".htm", ".py", ".go":
		default:
			continue
		}
		if attempts >= mapMaxScan || remaining <= 0 {
			g.summary.Limited = true
			break
		}
		attempts++
		data := readMapSource(root, n.Path, remaining)
		if data == nil {
			g.summary.Limited = true
			continue
		}
		remaining -= len(data)
		g.summary.Scanned++
		switch ext {
		case ".go":
			g.goFile(n, data)
		case ".py":
			for _, ref := range pythonImport.FindAllSubmatch(data, 128) {
				spec := string(ref[1])
				parts := strings.TrimLeft(spec, ".")
				if parts == "" {
					continue
				}
				name := strings.ReplaceAll(parts, ".", "/")
				if dots := len(spec) - len(parts); dots > 0 {
					name = path.Join(path.Dir(n.Path), strings.Repeat("../", dots-1), name)
				}
				if !g.link(n, name+".py") {
					g.link(n, name+"/__init__.py")
				}
			}
		default:
			for _, ref := range localImport.FindAllSubmatch(data, 128) {
				g.webLink(n, string(ref[1]))
			}
			if ext == ".html" || ext == ".htm" || ext == ".svelte" || ext == ".vue" {
				for _, ref := range localAsset.FindAllSubmatch(data, 128) {
					g.webLink(n, string(ref[1]))
				}
			}
		}
	}
	for _, n := range g.ordered {
		if n.Test {
			g.pairedTest(n)
		}
		for _, ref := range g.goRefs[n.Path] {
			if name, ok := g.goNames[ref]; ok {
				g.link(n, name)
			}
		}
	}
	return nil
}

func (g *mapGraph) webLink(n *mapNodeInfo, spec string) {
	if strings.HasPrefix(spec, "//") || strings.ContainsAny(spec, ":\\") {
		return
	}
	name := path.Join(path.Dir(n.Path), spec)
	if strings.HasPrefix(spec, "/") {
		name = path.Clean(spec[1:])
	}
	if g.link(n, name) {
		return
	}
	if ext := path.Ext(name); ext == ".js" || ext == ".jsx" || ext == ".mjs" || ext == ".cjs" {
		name = strings.TrimSuffix(name, ext)
	}
	for _, stem := range []string{name, name + "/index"} {
		for _, ext := range []string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".mts", ".cts", ".vue", ".svelte", ".json"} {
			if g.link(n, stem+ext) {
				return
			}
		}
	}
}

func (g *mapGraph) goFile(n *mapNodeInfo, data []byte) {
	file, err := parser.ParseFile(token.NewFileSet(), n.Path, data, parser.SkipObjectResolution|parser.ParseComments)
	if err != nil || file == nil {
		g.summary.Limited = true
		return
	}
	dir := path.Dir(n.Path)
	for _, comments := range file.Comments {
		for _, c := range comments.List {
			if specs, ok := strings.CutPrefix(c.Text, "//go:embed "); ok {
				for _, file := range strings.Fields(specs) {
					if s, err := strconv.Unquote(file); err == nil {
						file = s
					}
					if !strings.ContainsAny(file, "*?[") {
						g.link(n, path.Join(dir, file))
					}
				}
			}
		}
	}
	aliases := map[string]string{}
	for _, imp := range file.Imports {
		module, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			continue
		}
		alias := path.Base(module)
		if imp.Name != nil {
			alias = imp.Name.Name
		}
		target := ""
		if g.module != "" && (module == g.module || strings.HasPrefix(module, g.module+"/")) {
			target = path.Clean(strings.TrimPrefix(strings.TrimPrefix(module, g.module), "/"))
		}
		aliases[alias] = target
	}
	def := func(id *ast.Ident, method bool) {
		if id.Name == "_" || id.Name == "init" {
			return
		}
		key := dir + ":"
		if method {
			key += "."
		}
		key += id.Name
		if prev, ok := g.goNames[key]; ok && prev != n.Path {
			g.goNames[key] = "" // ambiguous receiver or build constraint
		} else {
			g.goNames[key] = n.Path
		}
		if g.terms[foldSearch(id.Name)] {
			n.relevance += 100
		}
	}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			def(d.Name, d.Recv != nil)
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					def(s.Name, false)
				case *ast.ValueSpec:
					for _, name := range s.Names {
						def(name, false)
					}
				}
			}
		}
	}
	// Names stay in memory only until all local files have been parsed.
	seen := map[string]bool{}
	ref := func(dir, name string) {
		k := dir + ":" + name
		if !seen[k] && len(seen) < 2048 {
			g.goRefs[n.Path] = append(g.goRefs[n.Path], k)
			seen[k] = true
		}
	}
	skip := map[*ast.Ident]bool{}
	ast.Inspect(file, func(node ast.Node) bool {
		switch x := node.(type) {
		case *ast.Ident:
			if !skip[x] {
				ref(dir, x.Name)
			}
		case *ast.SelectorExpr:
			skip[x.Sel] = true
			if pkg, ok := x.X.(*ast.Ident); ok {
				if target, ok := aliases[pkg.Name]; ok {
					if target != "" {
						ref(target, x.Sel.Name)
					}
					return false
				}
			}
			ref(dir, "."+x.Sel.Name)
		}
		return true
	})
}

func mapStem(name string) string {
	stem := strings.TrimSuffix(name, path.Ext(name))
	dir, base := path.Split(stem)
	base = strings.TrimPrefix(base, "test_")
	for _, suffix := range []string{".test", ".spec", "_test"} {
		base = strings.TrimSuffix(base, suffix)
	}
	return dir + base
}

// Same-directory companions can use a test loader instead of an import.
func (g *mapGraph) pairedTest(n *mapNodeInfo) {
	stem, ext := mapStem(n.Path), path.Ext(n.Path)
	if stem+ext == n.Path || g.link(n, stem+ext) {
		return
	}
	switch ext {
	case ".ts", ".tsx", ".jsx", ".mjs", ".cjs", ".js", ".mts", ".cts":
		for _, suffix := range []string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".vue", ".svelte"} {
			if g.link(n, stem+suffix) {
				return
			}
		}
	}
}
