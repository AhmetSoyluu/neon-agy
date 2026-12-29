package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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

func (a *App) reviewRequest(r toolArgs) ([]byte, error) {
	set, e := compilePaths(r.Paths)
	if e != nil {
		return nil, e
	}
	var diff []byte
	switch {
	case r.PatchFile != "":
		if !r.AllowUpload || r.BeforeDir != "" || r.AfterDir != "" || r.Base != "" || len(r.Paths) > 0 {
			return nil, errors.New("tek yama dosyası ve allow_upload gerekli")
		}
		p, e := projectMediaPath(a.project, r.PatchFile)
		if e != nil {
			return nil, e
		}
		rel, _ := filepath.Rel(a.project, p)
		if protectedName(rel) {
			return nil, errors.New("korumalı yama")
		}
		diff, e = readDocument(p)
		if e != nil {
			return nil, e
		}
		if !bytes.HasPrefix(diff, []byte("diff --git ")) && !bytes.HasPrefix(diff, []byte("--- ")) {
			return nil, errors.New("birleşik Git yaması gerekli")
		}
		stats, e := gitOutput(a.project, "", diff, 1<<20, "apply", "--numstat", "-z", "-")
		if e != nil || len(stats) == 0 {
			return nil, errors.New("geçersiz yama")
		}
		for _, row := range strings.Split(string(stats), "\x00") {
			if row == "" {
				continue
			}
			fields := strings.SplitN(row, "\t", 3)
			if len(fields) != 3 || !filepath.IsLocal(fields[2]) || protectedName(fields[2]) || fields[0] == "-" {
				return nil, errors.New("yama yolu veya türü reddedildi")
			}
		}
	case r.BeforeDir != "" || r.AfterDir != "":
		if !r.AllowUpload || r.Base != "" || r.BeforeDir == "" || r.AfterDir == "" {
			return nil, errors.New("iki proje klasörü ve allow_upload gerekli")
		}
		diff, e = a.compareFolders(r.BeforeDir, r.AfterDir, set)
		if e != nil {
			return nil, e
		}
	default:
		if !sameLocalPath(repository(a.project), a.project) {
			return nil, errors.New("Git tabanı, iki klasör veya yama gerekli")
		}
		if r.Base == "" {
			r.Base = "HEAD"
		}
		if !gitReviewBase.MatchString(r.Base) || strings.Contains(r.Base, "..") {
			return nil, errors.New("geçersiz Git tabanı")
		}
		base, e := gitText(a.project, "rev-parse", "--verify", "--end-of-options", r.Base+"^{commit}")
		if e != nil {
			return nil, errors.New("Git tabanı bulunamadı")
		}
		baseArgs := []string{"diff", "--no-ext-diff", "--no-textconv", "--no-renames"}
		files, e := gitOutput(a.project, "", nil, 2<<20, append(baseArgs, "--name-only", "-z", base, "--")...)
		if e != nil {
			return nil, e
		}
		var names []string
		for _, p := range strings.Split(string(files), "\x00") {
			if p == "" || !set.matches(p) {
				continue
			}
			if !filepath.IsLocal(p) || protectedName(p) {
				return nil, errors.New("korumalı dosyayı kapsamdan çıkarın")
			}
			target := filepath.Join(a.project, p)
			if _, e := os.Lstat(target); !errors.Is(e, os.ErrNotExist) && !unredirected(target) {
				return nil, errors.New("yönlendirilmiş yol")
			}
			names = append(names, p)
		}
		if len(names) == 0 {
			return nil, nil
		}
		if len(strings.Join(names, " ")) > 18000 {
			return nil, errors.New("paths ile kapsamı daraltın")
		}
		args := append([]string{"--literal-pathspecs"}, baseArgs...)
		args = append(args, base, "--")
		args = append(args, names...)
		diff, e = gitOutput(a.project, "", nil, 144001, args...)
		if e != nil {
			return nil, e
		}
	}
	if len(diff) > 144000 || !utf8.Valid(diff) || bytes.Contains(diff, []byte("GIT binary patch")) || bytes.Contains(diff, []byte("Binary files ")) || bytes.IndexByte(diff, 0) >= 0 {
		return nil, errors.New("inceleme için en fazla 144 KB metin yaması gerekli")
	}
	if e = checkMCPContent("inceleme", string(diff)); e != nil {
		return nil, e
	}
	return diff, nil
}
func (a *App) compareFolders(before, after string, set pathSet) ([]byte, error) {
	dir, e := os.MkdirTemp("", "Neon-review-")
	if e != nil {
		return nil, e
	}
	defer os.RemoveAll(dir)
	total, count := 0, 0
	for i, rel := range []string{before, after} {
		if !filepath.IsLocal(rel) || protectedName(rel) || strings.Contains(rel, ":") {
			return nil, errors.New("proje içi alt klasör gerekli")
		}
		root := filepath.Join(a.project, rel)
		st, e := os.Stat(root)
		if e != nil || !st.IsDir() || !unredirected(root) {
			return nil, errors.New("geçersiz klasör")
		}
		dst := filepath.Join(dir, []string{"before", "after"}[i])
		if e = os.Mkdir(dst, 0700); e != nil {
			return nil, e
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
			data, e := sourceText(root, name)
			if e != nil {
				return errors.New("karşılaştırmada güvenli olmayan dosya")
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
			return nil, e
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
		return nil, errors.New("klasörler karşılaştırılamadı veya 144 KB sınırı aşıldı")
	}
	return out.data.Bytes(), nil
}
