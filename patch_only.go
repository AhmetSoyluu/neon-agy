package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

func (a *App) boardProject() string {
	if a.originalProject != "" {
		return a.originalProject
	}
	return a.project
}

// Non-Git work is opt-in. Give workers a disposable repository containing
// source and tests only. Never initialize, stage or apply in the user's folder.
func (a *App) patchOnlyRun(task string, agent swarmAgent, check func(string) error) error {
	source := a.project
	var known map[string]bool
	var e error
	if a.flow.delegation.IncludeUncommitted {
		if known, e = gitCopyNames(source); e != nil {
			return e
		}
	} else if repository(source) != "" || !unredirected(source) {
		return errors.New("yalnız Git dışı yerel klasörde patch_only kullanın")
	}
	plan, e := planCopy(source, a.flow.delegation.Paths, known)
	if e == nil {
		e = plan.tooLarge()
	}
	if e != nil {
		return e
	}
	root, done, e := newWorkCopy()
	if e != nil {
		return e
	}
	defer done()
	if rel, err := filepath.Rel(source, root); err == nil && filepath.IsLocal(rel) {
		return errors.New("geçici dizinin üst klasörünü proje olarak kullanmayın")
	}
	repo := filepath.Join(root, "project")
	if e = os.Mkdir(repo, 0700); e != nil {
		return e
	}
	a.originalProject = source
	a.project = repo
	a.cwd = repo
	if _, e = gitText(repo, "init", "-q"); e != nil {
		return e
	}
	for _, set := range [][2]string{{"core.autocrlf", "false"}, {"core.longpaths", "true"}} {
		if _, e = gitText(repo, "config", set[0], set[1]); e != nil {
			return e
		}
	}
	copied := 0
	for _, rel := range plan.Files {
		if e = lifetime.Err(); e != nil {
			return e
		}
		data, reason, e := copySource(filepath.Join(source, rel))
		if e != nil {
			return e
		}
		if reason != "" {
			plan.skip(reason, rel, false)
			continue
		}
		dst := filepath.Join(repo, rel)
		if e = os.MkdirAll(filepath.Dir(dst), 0700); e != nil {
			return e
		}
		if e = os.WriteFile(dst, data, 0600); e != nil {
			return e
		}
		copied++
	}
	if _, e = gitText(repo, "add", "-f", "--", "."); e != nil {
		return e
	}
	if _, e = gitText(repo, "commit", "-qm", "Temporary baseline", "--allow-empty"); e != nil {
		return e
	}
	head, e := gitText(repo, "rev-parse", "HEAD")
	if e != nil {
		return e
	}
	for _, g := range plan.Skips {
		slices.Sort(g.Files)
	}
	d := *a.flow.delegation
	d.Head = head
	if d.SeedFrom != "" {
		d.Seed = "" // it belonged to the copy of an earlier attempt
	}
	a.flow.delegation = &d
	if e = a.update(a.flow.id, fmt.Sprintf("Geçici kopya • %d dosya", copied), func(t *taskItem) {
		t.Delegate.Copied, t.Delegate.Skipped, t.Delegate.Skips, t.Delegate.Untracked = copied, plan.Skipped, plan.Skips, plan.Untracked
	}); e != nil {
		return e
	}
	defer os.Remove(a.stepFile(a.flow.id))
	return a.swarm([]string{task}, agent, check)
}

// copySource reads one planned file. A file can change after the plan, so all
// checks on its content happen here.
func copySource(path string) ([]byte, string, error) {
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || !unredirected(path) {
		return nil, "unsupported", nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxCopyFileSize+1))
	f.Close()
	switch {
	case err != nil:
		return nil, "", err
	case len(data) > maxCopyFileSize:
		return nil, "too_large", nil
	case !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0:
		return nil, "binary", nil
	case credentialRule(string(data)) != "":
		return nil, "secret", nil
	}
	return data, "", nil
}

func (a *App) saveStandalonePatch(patch []byte, files []string) error {
	if e := a.checkAllowedFiles(files); e != nil {
		return e
	}
	if bytes.Contains(patch, []byte("\nGIT binary patch")) || !utf8.Valid(patch) {
		return errors.New("patch_only yalnız metin yaması döndürür")
	}
	for _, name := range files {
		if !filepath.IsLocal(name) || protectedName(name) || strings.HasPrefix(name, "-") {
			return errors.New("korumalı yama yolu")
		}
	}
	if err := a.alter(func(b *board) error {
		t := b.find(a.flow.id)
		if t == nil || t.Delegate == nil || !t.Delegate.PatchOnly || t.Owner == "" {
			return errors.New("geçici iş devri kapandı")
		}
		if e := t.Delegate.allowed(b); e != nil {
			return e
		}
		if e := savePrivate(a.patchFile(t.ID), verifiedPatch{Patch: patch, Files: files}); e != nil {
			return e
		}
		a.dropDraft(t)
		t.Files = files
		b.log(t.ID, "Yama hazır • neon_task_diff")
		return nil
	}); err != nil {
		return err
	}
	return nil
}

// Tell the caller which inputs the temporary copy lacks. A build that needs
// a skipped file can then be tested in the real project instead.
type skipGroup struct {
	Count int      `json:"count"`
	Files []string `json:"files,omitempty"`
}

func publicName(name string) bool {
	if len(name) > 300 || !utf8.ValidString(name) || credentialRule(name) != "" || emailRE.MatchString(name) {
		return false
	}
	// A long path is not a long token. Check its parts.
	for part := range strings.SplitSeq(name, "/") {
		if hasSecret(part) {
			return false
		}
	}
	return true
}

func binaryFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head, err := io.ReadAll(io.LimitReader(f, 8192))
	return err == nil && bytes.IndexByte(head, 0) >= 0
}
