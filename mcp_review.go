package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

func (a *App) checkAllowedFiles(names []string) error {
	if !a.delegated() || len(a.flow.delegation.AllowedPaths) == 0 {
		return nil
	}
	set, e := compilePaths(a.flow.delegation.AllowedPaths)
	if e != nil {
		return e
	}
	for _, name := range names {
		if !set.matches(name) {
			return fmt.Errorf("allowed_paths kapsamı dışında dosya: %s", short(name, 220))
		}
	}
	return nil
}

var gitReviewBase = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_./~-]{0,160}$`)

func (a *App) reviewRequest(r toolArgs) (_ []byte, skips map[string]skipGroup, _ error) {
	set, e := compilePaths(r.Paths)
	if e != nil {
		return nil, nil, e
	}
	var diff []byte
	switch {
	case r.PatchFile != "":
		if !r.AllowUpload || r.BeforeDir != "" || r.AfterDir != "" || r.Base != "" || len(r.Paths) > 0 {
			return nil, nil, errors.New("tek yama dosyası ve allow_upload gerekli")
		}
		p, e := projectMediaPath(a.project, r.PatchFile)
		if e != nil {
			return nil, nil, e
		}
		rel, _ := filepath.Rel(a.project, p)
		if protectedName(rel) {
			return nil, nil, errors.New("korumalı yama")
		}
		diff, e = readDocument(p)
		if e != nil {
			return nil, nil, e
		}
		if !bytes.HasPrefix(diff, []byte("diff --git ")) && !bytes.HasPrefix(diff, []byte("--- ")) {
			return nil, nil, errors.New("birleşik Git yaması gerekli")
		}
		stats, e := gitOutput(a.project, "", diff, 1<<20, "apply", "--numstat", "-z", "-")
		if e != nil || len(stats) == 0 {
			return nil, nil, errors.New("geçersiz yama")
		}
		for _, row := range strings.Split(string(stats), "\x00") {
			if row == "" {
				continue
			}
			fields := strings.SplitN(row, "\t", 3)
			if len(fields) != 3 || !filepath.IsLocal(fields[2]) || protectedName(fields[2]) || fields[0] == "-" {
				return nil, nil, errors.New("yama yolu veya türü reddedildi")
			}
		}
	case r.BeforeDir != "" || r.AfterDir != "":
		if !r.AllowUpload || r.Base != "" || r.BeforeDir == "" || r.AfterDir == "" {
			return nil, nil, errors.New("iki proje klasörü ve allow_upload gerekli")
		}
		diff, skips, e = a.compareFolders(r.BeforeDir, r.AfterDir, set)
		if e != nil {
			return nil, nil, e
		}
	default:
		if !sameLocalPath(repository(a.project), a.project) {
			return nil, nil, errors.New("Git tabanı, iki klasör veya yama gerekli")
		}
		if r.Base == "" {
			r.Base = "HEAD"
		}
		if !gitReviewBase.MatchString(r.Base) || strings.Contains(r.Base, "..") {
			return nil, nil, errors.New("geçersiz Git tabanı")
		}
		base, e := gitText(a.project, "rev-parse", "--verify", "--end-of-options", r.Base+"^{commit}")
		if e != nil {
			return nil, nil, errors.New("Git tabanı bulunamadı")
		}
		baseArgs := []string{"diff", "--no-ext-diff", "--no-textconv", "--no-renames"}
		files, e := gitOutput(a.project, "", nil, 2<<20, append(baseArgs, "--name-only", "-z", base, "--")...)
		if e != nil {
			return nil, nil, e
		}
		var names []string
		for _, p := range strings.Split(string(files), "\x00") {
			if p == "" || !set.matches(p) {
				continue
			}
			if !filepath.IsLocal(p) || protectedName(p) {
				return nil, nil, errors.New("korumalı dosyayı kapsamdan çıkarın")
			}
			target := filepath.Join(a.project, p)
			if _, e := os.Lstat(target); !errors.Is(e, os.ErrNotExist) && !unredirected(target) {
				return nil, nil, errors.New("yönlendirilmiş yol")
			}
			names = append(names, p)
		}
		if len(names) == 0 {
			return nil, nil, nil
		}
		if len(strings.Join(names, " ")) > 18000 {
			return nil, nil, errors.New("paths ile kapsamı daraltın")
		}
		args := append([]string{"--literal-pathspecs"}, baseArgs...)
		args = append(args, base, "--")
		args = append(args, names...)
		diff, e = gitOutput(a.project, "", nil, 144001, args...)
		if e != nil {
			return nil, nil, e
		}
	}
	if len(diff) > 144000 || !utf8.Valid(diff) || bytes.Contains(diff, []byte("GIT binary patch")) || bytes.Contains(diff, []byte("Binary files ")) || bytes.IndexByte(diff, 0) >= 0 {
		return nil, nil, errors.New("inceleme için en fazla 144 KB metin yaması gerekli")
	}
	if e = checkMCPContent("inceleme", string(diff)); e != nil {
		return nil, nil, e
	}
	return diff, skips, nil
}

// Compare locally. Anything that cannot be read counts as different.
func sameFile(x, y string) bool {
	var sums [2][sha256.Size]byte
	for i, p := range []string{x, y} {
		st, err := os.Lstat(p)
		if err != nil || !st.Mode().IsRegular() || !unredirected(p) {
			return false
		}
		f, err := os.Open(p)
		if err != nil {
			return false
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return false
		}
		h.Sum(sums[i][:0])
	}
	return sums[0] == sums[1]
}

func (a *App) compareFolders(before, after string, set pathSet) ([]byte, map[string]skipGroup, error) {
	dir, e := os.MkdirTemp("", "Neon-review-")
	if e != nil {
		return nil, nil, e
	}
	defer os.RemoveAll(dir)
	total, count := 0, 0
	unsafe := map[string]bool{}
	var roots []string
	for i, rel := range []string{before, after} {
		if !filepath.IsLocal(rel) || protectedName(rel) || strings.Contains(rel, ":") {
			return nil, nil, errors.New("proje içi alt klasör gerekli")
		}
		root := filepath.Join(a.project, rel)
		st, e := os.Stat(root)
		if e != nil || !st.IsDir() || !unredirected(root) {
			return nil, nil, errors.New("geçersiz klasör")
		}
		roots = append(roots, root)
		dst := filepath.Join(dir, []string{"before", "after"}[i])
		if e = os.Mkdir(dst, 0700); e != nil {
			return nil, nil, e
		}
		e = filepath.WalkDir(root, func(p string, f fs.DirEntry, err error) error {
			if err != nil || p == root {
				return err
			}
			name, e := filepath.Rel(root, p)
			if e != nil || !filepath.IsLocal(name) {
				return errors.New("korumalı yol")
			}
			if f.IsDir() {
				if protectedName(name) || !mapAllowed(filepath.ToSlash(name)+"/f.txt") || !unredirected(p) {
					return filepath.SkipDir
				}
				return nil
			}
			if !set.matches(name) || !mapAllowed(filepath.ToSlash(name)) || protectedName(name) {
				return nil
			}
			var data []byte
			// An emptied file is a change to review, not an unsafe one.
			if st, x := f.Info(); x != nil || !st.Mode().IsRegular() || st.Size() != 0 || !unredirected(p) {
				data, e = sourceText(root, name)
			}
			if e != nil {
				unsafe[filepath.ToSlash(name)] = true
				return nil
			}
			total += len(data)
			count++
			if total > 32<<20 || count > 4096 {
				return errors.New("klasör karşılaştırma sınırı aşıldı")
			}
			target := filepath.Join(dst, name)
			if e = os.MkdirAll(filepath.Dir(target), 0700); e != nil {
				return e
			}
			return os.WriteFile(target, data, 0600)
		})
		if e != nil {
			return nil, nil, e
		}
	}
	// Leave an unsafe file out on both sides, or it would look added or
	// deleted. Report only those that differ: they were not reviewed.
	var skips map[string]skipGroup
	if len(unsafe) > 0 {
		var g skipGroup
		for _, name := range slices.Sorted(maps.Keys(unsafe)) {
			for _, side := range []string{"before", "after"} {
				if e = os.Remove(filepath.Join(dir, side, filepath.FromSlash(name))); e != nil && !errors.Is(e, os.ErrNotExist) {
					return nil, nil, e
				}
			}
			if sameFile(filepath.Join(roots[0], name), filepath.Join(roots[1], name)) {
				continue
			}
			g.Count++
			if len(g.Files) < 10 && publicName(name) {
				g.Files = append(g.Files, name)
			}
		}
		if g.Count > 0 {
			skips = map[string]skipGroup{"unsafe_content": g}
		}
	}
	ctx, cancel := context.WithTimeout(lifetime, 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-c", "core.hooksPath=NUL", "diff", "--no-index", "--no-renames", "--no-ext-diff", "--no-textconv", "--", "before", "after")
	cmd.Dir = dir
	hideConsole(cmd)
	out := gitBuffer{limit: 144000}
	cmd.Stdout = &out
	e = cmd.Run()
	if out.overflow || e != nil && (cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1) {
		return nil, nil, errors.New("klasörler karşılaştırılamadı veya 144 KB sınırı aşıldı")
	}
	return out.data.Bytes(), skips, nil
}
