package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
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
	var tracked map[string]bool
	if a.flow.delegation.IncludeUncommitted {
		if !unredirected(source) || !sameLocalPath(repository(source), source) {
			return errors.New("Git kökü gerekli")
		}
		raw, e := gitOutput(source, "", nil, 8<<20, "ls-files", "--cached", "-z", "--")
		if e != nil {
			return e
		}
		tracked = map[string]bool{}
		for _, name := range strings.Split(string(raw), "\x00") {
			tracked[name] = true
		}
	} else if repository(source) != "" || !unredirected(source) {
		return errors.New("yalnız Git dışı yerel klasörde patch_only kullanın")
	}
	root, e := os.MkdirTemp("", "Neon-Patch-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(root)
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
	if _, e = gitText(repo, "config", "core.autocrlf", "false"); e != nil {
		return e
	}
	var total int64
	var copied, skipped int
	e = filepath.WalkDir(source, func(path string, item fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err = lifetime.Err(); err != nil {
			return err
		}
		if path == source {
			return nil
		}
		rel, e := filepath.Rel(source, path)
		if e != nil || !filepath.IsLocal(rel) {
			return errors.New("geçersiz kopya yolu")
		}
		if item.IsDir() {
			if protectedName(rel) || !unredirected(path) || !mapAllowed(filepath.ToSlash(rel)+"/file.txt") {
				skipped++
				return filepath.SkipDir
			}
			if _, err := os.Lstat(filepath.Join(path, ".git")); !errors.Is(err, os.ErrNotExist) {
				skipped++
				return filepath.SkipDir
			}
			return nil
		}
		if tracked != nil && !tracked[filepath.ToSlash(rel)] {
			skipped++
			return nil
		}
		if !item.Type().IsRegular() || !mapAllowed(filepath.ToSlash(rel)) || protectedName(rel) || !unredirected(path) {
			skipped++
			return nil
		}
		f, e := os.Open(path)
		if e != nil {
			return e
		}
		data, e := io.ReadAll(io.LimitReader(f, (2<<20)+1))
		f.Close()
		if e != nil {
			return e
		}
		if len(data) > 2<<20 || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 || credentialRule(string(data)) != "" {
			skipped++
			return nil
		}
		total += int64(len(data))
		copied++
		if copied > 4096 || total > 64<<20 {
			return errors.New("geçici kopya için daha küçük bir kaynak klasörü seçin (4096 dosya / 64 MiB)")
		}
		dst := filepath.Join(repo, rel)
		if e = os.MkdirAll(filepath.Dir(dst), 0700); e != nil {
			return e
		}
		return os.WriteFile(dst, data, 0600)
	})
	if e != nil {
		return e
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
	d := *a.flow.delegation
	d.Head = head
	a.flow.delegation = &d
	if e = a.update(a.flow.id, fmt.Sprintf("Geçici kopya • %d dosya", copied), func(t *taskItem) { t.Delegate.Copied = copied; t.Delegate.Skipped = skipped }); e != nil {
		return e
	}
	defer os.Remove(a.stepFile(a.flow.id))
	return a.swarm([]string{task}, agent, check)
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
		t.Files = files
		b.log(t.ID, "Yama hazır • neon_task_diff")
		return nil
	}); err != nil {
		return err
	}
	return nil
}
