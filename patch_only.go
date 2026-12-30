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
	skips := map[string]skipGroup{}
	skip := func(reason, rel string, dir bool) {
		skipped++
		name := filepath.ToSlash(rel)
		if dir {
			name += "/"
		}
		g := skips[reason]
		g.Count++
		if len(g.Files) < 10 && reason != "protected" && publicName(name) {
			g.Files = append(g.Files, name)
		}
		skips[reason] = g
	}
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
			if protectedName(rel) {
				skip("protected", rel, true)
				return filepath.SkipDir
			}
			if !unredirected(path) || !mapAllowed(filepath.ToSlash(rel)+"/file.txt") {
				skip("unsupported", rel, true)
				return filepath.SkipDir
			}
			if _, err := os.Lstat(filepath.Join(path, ".git")); !errors.Is(err, os.ErrNotExist) {
				skip("nested_repository", rel, true)
				return filepath.SkipDir
			}
			return nil
		}
		if protectedName(rel) {
			// Programs are blocked like keys, but their names are useful:
			// a build may need them. Name one unless the rest is protected.
			ext := strings.ToLower(filepath.Ext(rel))
			if (ext == ".exe" || ext == ".dll") && !protectedName(rel[:len(rel)-len(ext)]) {
				skip("binary", rel, false)
			} else {
				skip("protected", rel, false)
			}
			return nil
		}
		if tracked != nil && !tracked[filepath.ToSlash(rel)] {
			skip("untracked", rel, false)
			return nil
		}
		if !item.Type().IsRegular() || !unredirected(path) {
			skip("unsupported", rel, false)
			return nil
		}
		if !mapAllowed(filepath.ToSlash(rel)) {
			if binaryFile(path) {
				skip("binary", rel, false)
			} else {
				skip("unsupported", rel, false)
			}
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
		reason := ""
		switch {
		case len(data) > 2<<20:
			reason = "too_large"
		case !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0:
			reason = "binary"
		case credentialRule(string(data)) != "":
			reason = "secret"
		}
		if reason != "" {
			skip(reason, rel, false)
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
	if e = a.update(a.flow.id, fmt.Sprintf("Geçici kopya • %d dosya", copied), func(t *taskItem) { t.Delegate.Copied, t.Delegate.Skipped, t.Delegate.Skips = copied, skipped, skips }); e != nil {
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
