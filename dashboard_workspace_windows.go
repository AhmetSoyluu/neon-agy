//go:build desktop

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type workspaceFile struct {
	Path           string
	Added, Removed int
	Binary         bool
}
type workspaceChanges struct {
	Files  []workspaceFile
	Hidden int
	Patch  string
}

func localDiff(root, path string) (workspaceChanges, error) {
	var out workspaceChanges
	raw, e := gitOutput(root, "", nil, 1<<20, "--literal-pathspecs", "diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--ignore-submodules=all", "--numstat", "-z", "HEAD", "--")
	if e != nil {
		return out, errors.New("Git farkı okunamadı. En az bir commit ve 1 MB'tan küçük dosya listesi gerekli")
	}
	var selected *workspaceFile
	for _, record := range strings.Split(string(raw), "\x00") {
		if record == "" {
			continue
		}
		fields := strings.SplitN(record, "\t", 3)
		if len(fields) != 3 {
			return out, errors.New("değişiklik listesi okunamadı")
		}
		p := fields[2]
		if !filepath.IsLocal(p) || sensitive(p) || hasSecret(p) || !utf8.ValidString(p) || strings.IndexFunc(p, unicode.IsControl) >= 0 {
			out.Hidden++
			continue
		}
		entry := workspaceFile{Path: p, Binary: fields[0] == "-" || fields[1] == "-"}
		entry.Added, _ = strconv.Atoi(fields[0])
		entry.Removed, _ = strconv.Atoi(fields[1])
		out.Files = append(out.Files, entry)
		if p == path {
			selected = &entry
		}
	}
	// No patch is read during automatic or background status updates.
	if path == "" {
		return out, nil
	}
	if selected == nil {
		return out, errors.New("dosya değişti veya gösterime uygun değil. Listeyi yenileyin")
	}
	if selected.Binary {
		return out, nil
	}
	f := filepath.Join(root, path)
	if info, err := os.Lstat(f); err == nil {
		if !info.Mode().IsRegular() || !unredirected(f) {
			return out, errors.New("yalnız normal yerel dosyalar okunabilir")
		}
	} else if !os.IsNotExist(err) {
		return out, errors.New("dosya açılamadı")
	}
	diff, e := gitOutput(root, "", nil, 128<<10, "--literal-pathspecs", "diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--no-color", "--ignore-submodules=all", "--unified=2", "HEAD", "--", path)
	if e != nil || !utf8.Valid(diff) {
		return out, errors.New("dosya farkı okunamadı. UTF-8 ve en fazla 128 KB destekleniyor")
	}
	lines := strings.Split(string(diff), "\n")
	for i, s := range lines {
		if hasSecret(s) {
			prefix := ""
			if len(s) > 0 && strings.ContainsAny(s[:1], "+- ") {
				prefix = s[:1]
			}
			lines[i] = prefix + "[hassas satır gizlendi]"
		}
	}
	out.Patch = strings.Join(lines, "\n")
	return out, nil
}
