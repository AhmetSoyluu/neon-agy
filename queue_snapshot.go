package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// A completed task can add a file which is not yet in the user's Git index.
// Reuse only these paths. Never stage unrelated local or ignored files.
func (a *App) includePrevious(id, base string) (string, string, error) {
	b, e := a.view()
	if e != nil {
		return "", "", e
	}
	paths := map[string]bool{}
	for _, t := range b.Tasks {
		if t.Phase == "tamamlandı" && t.Branch == "" {
			for _, p := range t.Files {
				paths[p] = true
			}
		}
	}
	if len(paths) == 0 {
		return id, base, nil
	}
	raw, e := gitCall(a.project, nil, "ls-files", "--others", "--exclude-standard", "-z")
	if e != nil {
		return "", "", e
	}
	var extra []string
	for _, p := range strings.Split(string(raw), "\x00") {
		if !paths[p] || p == "" {
			continue
		}
		f := filepath.Join(a.project, p)
		if info, err := os.Lstat(f); err != nil || !info.Mode().IsRegular() || sensitive(p) || !strings.EqualFold(canonical(f), f) {
			return "", "", errors.New("önceki görevin dosyası doğrulanamadı")
		}
		extra = append(extra, p)
	}
	if len(extra) == 0 {
		return id, base, nil
	}
	unlock, e := a.guard(checkpointGuard)
	if e != nil {
		return "", "", e
	}
	defer unlock()
	path := filepath.Join(a.root, "index-"+runID())
	defer os.Remove(path)
	if _, e = gitIndex(a.project, path, nil, "read-tree", base); e != nil {
		return "", "", e
	}
	input := []byte(strings.Join(extra, "\x00") + "\x00")
	if _, e = gitIndex(a.project, path, input, "--literal-pathspecs", "add", "--pathspec-from-file=-", "--pathspec-file-nul"); e != nil {
		return "", "", e
	}
	tree, e := gitIndex(a.project, path, nil, "write-tree")
	if e != nil {
		return "", "", e
	}
	full, e := gitText(a.project, "commit-tree", strings.TrimSpace(string(tree)), "-p", base, "-m", "Neon queue checkpoint")
	if e != nil {
		return "", "", e
	}
	id = runID()
	_, e = gitText(a.project, "update-ref", checkpointPrefix+id, full, "")
	return id, full, e
}
func (a *App) verifyBase(base string) error {
	path := filepath.Join(a.root, "index-"+runID())
	defer os.Remove(path)
	if _, e := gitIndex(a.project, path, nil, "read-tree", base); e != nil {
		return e
	}
	_, e := gitIndex(a.project, path, nil, "diff", "--no-ext-diff", "--quiet", base, "--")
	return e
}
