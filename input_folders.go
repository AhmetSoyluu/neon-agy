package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Screenshots, logs and recordings often lie outside the project, for example
// in a scratch folder. A person can approve such folders for one project.
// The approval only widens where an input may be read from. Sending it still
// needs allow_upload, and all type, secret and redirect checks stay in place.
const maxInputFolders = 8

const inputFolderHelp = `neon proje mcp klasor ekle "KLASÖR"`

func (a *App) inputFolderCommand(args []string) error {
	action := "liste"
	if len(args) > 0 {
		action = args[0]
	}
	if action != "liste" && len(args) != 2 || len(args) > 2 {
		return errors.New("neon proje mcp klasor liste | ekle KLASÖR | sil KLASÖR")
	}
	switch action {
	case "liste":
		b, err := a.view()
		if err != nil {
			return err
		}
		if len(b.InputFolders) == 0 {
			fmt.Println("  Neon • Ek girdi klasörü yok")
		}
		for _, dir := range b.InputFolders {
			fmt.Println("  Neon •", dir)
		}
		return nil
	case "ekle":
		dir, err := inputFolder(args[1])
		if err != nil {
			return err
		}
		if err = a.privateFolder(dir); err != nil {
			return err
		}
		return a.alter(func(b *board) error {
			if !b.AllowMCP {
				return errors.New("önce neon proje mcp ac çalıştırın")
			}
			if slices.ContainsFunc(b.InputFolders, func(x string) bool { return sameLocalPath(x, dir) }) {
				return nil
			}
			if len(b.InputFolders) >= maxInputFolders {
				return fmt.Errorf("en çok %d ek klasör tanımlanabilir", maxInputFolders)
			}
			b.InputFolders = append(b.InputFolders, dir)
			return nil
		})
	case "sil":
		want, err := filepath.Abs(args[1])
		if err != nil {
			return err
		}
		return a.alter(func(b *board) error {
			n := len(b.InputFolders)
			b.InputFolders = slices.DeleteFunc(b.InputFolders, func(x string) bool { return sameLocalPath(x, want) || strings.EqualFold(x, want) })
			if len(b.InputFolders) == n {
				return errors.New("bu klasör listede yok")
			}
			return nil
		})
	}
	return errors.New("neon proje mcp klasor liste | ekle KLASÖR | sil KLASÖR")
}

// A drive, the home folder or a system folder would open far more than one
// kind of input.
func inputFolder(dir string) (string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	dir = canonical(dir)
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() || len(filepath.VolumeName(dir)) != 2 || !unredirected(dir) {
		return "", errors.New("var olan, yönlendirilmemiş yerel bir klasör gerekli")
	}
	home, _ := os.UserHomeDir()
	for _, wide := range []string{home, os.Getenv("LOCALAPPDATA"), os.Getenv("APPDATA"), os.Getenv("SystemRoot"), os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramData"), os.TempDir()} {
		if wide == "" {
			continue
		}
		// The folder itself and everything above it.
		if rel, e := filepath.Rel(dir, canonical(wide)); e == nil && filepath.IsLocal(rel) {
			return "", errors.New("bu klasör çok geniş. Daha dar bir alt klasör seçin")
		}
	}
	return dir, nil
}

// inputRoots lists the project first, then the approved folders.
func (a *App) inputRoots() []string {
	roots := []string{a.project}
	if b, err := a.view(); err == nil && b.AllowMCP {
		roots = append(roots, b.InputFolders...)
	}
	return roots
}

// rootOf finds the folder that holds a path. The deepest one counts, because a
// person can approve a hidden folder that lies inside the project.
func rootOf(roots []string, s string) (n int, path, below string) {
	n = -1
	for i, root := range roots {
		p := s
		r, e := filepath.Rel(root, p)
		if e != nil || !filepath.IsLocal(r) {
			// Another spelling can name the same folder.
			p = canonical(s)
			if r, e = filepath.Rel(canonical(root), p); e != nil || !filepath.IsLocal(r) {
				continue
			}
		}
		if n < 0 || len(r) < len(below) {
			n, path, below = i, p, r
		}
	}
	return n, path, below
}

// localInput finds the approved root that holds a file. The label is a
// relative name without the private parent folders. A relative path always
// means the project. Dot folders are checked only below the root, so a person
// may approve a hidden folder itself.
func localInput(roots []string, s string) (path, label string, err error) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 4096 || len(roots) == 0 || strings.ContainsAny(s, "\x00\r\n\x1b") || strings.Contains(strings.TrimPrefix(s, filepath.VolumeName(s)), ":") {
		return "", "", errors.New("geçerli bir dosya yolu gerekli")
	}
	if foreignVolume(roots[0], s) {
		return "", "", errors.New("ağ veya aygıt yolu kullanılamaz, dosyayı yerel bir klasöre kopyalayın")
	}
	if !filepath.IsAbs(s) {
		if !filepath.IsLocal(s) {
			return "", "", errors.New("göreli yol proje kökünün içinde kalmalı")
		}
		s = filepath.Join(roots[0], s)
	}
	// The checks below need the real names, not their short 8.3 spelling.
	s = longPathSpelling(s)
	n, s, rel := rootOf(roots, s)
	if n < 0 {
		return "", "", fmt.Errorf("dosya projenin ve onaylı klasörlerin dışında. Kullanıcı onaylarsa klasör şöyle eklenir: %s", inputFolderHelp)
	}
	label = filepath.ToSlash(rel)
	if n > 0 {
		label = filepath.Base(roots[n]) + "/" + label
	}
	for p := range strings.SplitSeq(filepath.ToSlash(rel), "/") {
		if strings.HasPrefix(p, ".") && p != "." {
			return "", "", errors.New("gizli (noktayla başlayan) klasör veya dosya kullanılamaz")
		}
	}
	if sensitive(s) {
		return "", "", errors.New("korumalı dosya adı")
	}
	info, e := os.Lstat(s)
	switch {
	case errors.Is(e, os.ErrNotExist):
		return "", "", errors.New("dosya bulunamadı")
	case e != nil:
		return "", "", errors.New("dosya okunamadı")
	case !unredirected(s):
		return "", "", errors.New("yönlendirilmiş dosya veya klasör kullanılamaz")
	case !info.Mode().IsRegular():
		return "", "", errors.New("normal bir dosya gerekli")
	case info.Size() == 0:
		return "", "", errors.New("dosya boş")
	}
	return s, label, nil
}

// privateFolder refuses folders that hold keys, sign-ins or Neon's own data,
// anything inside them and anything around them.
func (a *App) privateFolder(dir string) error {
	private := []string{a.root}
	if home, err := os.UserHomeDir(); err == nil {
		for _, name := range []string{".ssh", ".gnupg", ".aws", ".azure", ".kube", ".docker"} {
			private = append(private, filepath.Join(home, name))
		}
	}
	for _, p := range private {
		if p == "" {
			continue
		}
		p = canonical(p)
		in, e1 := filepath.Rel(p, dir)
		out, e2 := filepath.Rel(dir, p)
		if e1 == nil && filepath.IsLocal(in) || e2 == nil && filepath.IsLocal(out) {
			return errors.New("bu klasör anahtar, oturum veya Neon verisi içeriyor. Başka bir klasör seçin")
		}
	}
	return nil
}
