package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

const (
	maxCopyFiles    = 4096
	maxCopyBytes    = 64 << 20
	maxCopyFileSize = 2 << 20
	// Opening a file to see whether it is binary is slow in a big folder.
	maxBinaryProbes = 200
)

type folderUse struct {
	Files int
	Bytes int64
}

// copyPlan lists the files that a temporary copy needs. Making it reads only
// names and sizes, so a scope that is too large is refused at submission,
// before a job exists or a model call is spent.
type copyPlan struct {
	Files     []string
	Bytes     int64
	Untracked int
	Skipped   int
	Skips     map[string]skipGroup
	folders   map[string]folderUse
}

func (p *copyPlan) skip(reason, rel string, dir bool) {
	p.Skipped++
	name := filepath.ToSlash(rel)
	if dir {
		name += "/"
	}
	g := p.Skips[reason]
	g.Count++
	if len(g.Files) < 10 && reason != "protected" && publicName(name) {
		g.Files = append(g.Files, name)
	}
	p.Skips[reason] = g
}

// plainEntry reports an entry that is neither a link nor another reparse
// point. The walk has already checked every folder above it, and copySource
// checks the full path again before it reads a file. Doing that here for each
// of a hundred thousand files would take minutes.
func plainEntry(info fs.FileInfo) bool {
	attr, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && info.Mode()&os.ModeSymlink == 0 && attr.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0
}

// skipCopyDir names the reason to stay out of a folder whose parents passed.
func skipCopyDir(full, rel string) string {
	if protectedName(rel) {
		return "protected"
	}
	if st, err := os.Lstat(full); err != nil || !plainEntry(st) || !mapAllowed(filepath.ToSlash(rel)+"/file.txt") {
		return "unsupported"
	}
	if _, err := os.Lstat(filepath.Join(full, ".git")); !errors.Is(err, os.ErrNotExist) {
		return "nested_repository"
	}
	return ""
}

// gitCopyNames returns the tracked and the new, not ignored files of a Git
// project. A new file is part of the current work, so workers must see it.
func gitCopyNames(source string) (map[string]bool, error) {
	if !unredirected(source) || !sameLocalPath(repository(source), source) {
		return nil, errors.New("Git kökü gerekli")
	}
	known := map[string]bool{}
	for _, args := range [][]string{{"--cached"}, {"--others", "--exclude-standard"}} {
		raw, err := gitOutput(source, "", nil, 8<<20, append(append([]string{"ls-files"}, args...), "-z", "--")...)
		if err != nil {
			return nil, err
		}
		for name := range strings.SplitSeq(string(raw), "\x00") {
			if name != "" && !known[name] {
				known[name] = args[0] == "--cached"
			}
		}
	}
	return known, nil
}

// planCopy walks only the requested folders. known is nil outside Git.
func planCopy(source string, paths []string, known map[string]bool) (*copyPlan, error) {
	set, err := compilePaths(paths)
	if err != nil {
		return nil, err
	}
	p := &copyPlan{Skips: map[string]skipGroup{}, folders: map[string]folderUse{}}
	roots, patterns := scopeRoots(paths)
	probes := 0
	// Git keeps the old spelling of a name after a change of case only. Such
	// a file is still the tracked one.
	var spelling map[string]string
	inGit := func(name, full string) (tracked, ok bool) {
		if tracked, ok = known[name]; ok {
			return tracked, true
		}
		if spelling == nil {
			spelling = map[string]string{}
			for k := range known {
				spelling[strings.ToLower(k)] = k
			}
		}
		other := spelling[strings.ToLower(name)]
		if other == "" {
			return false, false
		}
		x, e1 := os.Lstat(full)
		y, e2 := os.Lstat(filepath.Join(source, filepath.FromSlash(other)))
		return known[other], e1 == nil && e2 == nil && os.SameFile(x, y)
	}
	for _, base := range roots {
		start := filepath.Join(source, filepath.FromSlash(base))
		if _, err := os.Lstat(start); err != nil {
			return nil, fmt.Errorf("paths içindeki yol projede yok: %s", base)
		}
		// A short 8.3 name hides the real name from the checks below.
		if !strings.EqualFold(longPathSpelling(start), filepath.Join(longPathSpelling(source), filepath.FromSlash(base))) {
			return nil, fmt.Errorf("paths içinde kısa (8.3) ad kullanılamaz: %s", base)
		}
		if !unredirected(start) {
			return nil, fmt.Errorf("paths içindeki yol başka bir yere yönleniyor: %s", base)
		}
		// Every folder above the start must pass the same checks.
		reason := ""
		for at := path.Dir(base); base != "" && at != "." && reason == ""; at = path.Dir(at) {
			reason = skipCopyDir(filepath.Join(source, filepath.FromSlash(at)), filepath.FromSlash(at))
		}
		if reason != "" {
			return nil, fmt.Errorf("paths içindeki yol kopyalanamaz (%s): %s", reason, base)
		}
		err := filepath.WalkDir(start, func(full string, item fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err = lifetime.Err(); err != nil {
				return err
			}
			if full == source {
				return nil
			}
			rel, err := filepath.Rel(source, full)
			if err != nil || !filepath.IsLocal(rel) {
				return errors.New("geçersiz kopya yolu")
			}
			name := filepath.ToSlash(rel)
			if item.IsDir() {
				if !relevantDir(patterns, name) {
					return filepath.SkipDir
				}
				if reason := skipCopyDir(full, rel); reason != "" {
					p.skip(reason, rel, true)
					return filepath.SkipDir
				}
				return nil
			}
			if !set.matches(name) {
				return nil
			}
			if protectedName(rel) {
				// Programs are blocked like keys, but their names are useful:
				// a build may need them. Name one unless the rest is protected.
				ext := strings.ToLower(filepath.Ext(rel))
				if (ext == ".exe" || ext == ".dll") && !protectedName(rel[:len(rel)-len(ext)]) {
					p.skip("binary", rel, false)
				} else {
					p.skip("protected", rel, false)
				}
				return nil
			}
			isNew := false
			if known != nil {
				tracked, ok := inGit(name, full)
				if !ok {
					p.skip("ignored", rel, false)
					return nil
				}
				isNew = !tracked
			}
			info, err := item.Info()
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() || !plainEntry(info) {
				p.skip("unsupported", rel, false)
				return nil
			}
			if !mapAllowed(name) {
				reason := "unsupported"
				if probes < maxBinaryProbes {
					probes++
					if binaryFile(full) {
						reason = "binary"
					}
				}
				p.skip(reason, rel, false)
				return nil
			}
			if info.Size() > maxCopyFileSize {
				p.skip("too_large", rel, false)
				return nil
			}
			if isNew {
				p.Untracked++
			}
			p.Bytes += info.Size()
			if len(p.Files) <= maxCopyFiles {
				p.Files = append(p.Files, rel)
			}
			// Count per folder below the start, which is what the caller
			// can choose from next.
			key, _ := strings.CutPrefix(name, base)
			key = strings.TrimPrefix(key, "/")
			top, _, deeper := strings.Cut(key, "/")
			if !deeper {
				top = "."
			}
			use := p.folders[path.Join(base, top)]
			use.Files++
			use.Bytes += info.Size()
			p.folders[path.Join(base, top)] = use
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	if len(paths) > 0 && len(p.Files) == 0 {
		return nil, errors.New("paths kapsamında kopyalanabilecek metin dosyası yok")
	}
	slices.Sort(p.Files)
	return p, nil
}

func megabytes(n int64) string { return fmt.Sprintf("%.1f MB", float64(n)/(1<<20)) }

// tooLarge tells the caller which folders to choose from.
func (p *copyPlan) tooLarge() error {
	files := 0
	for _, use := range p.folders {
		files += use.Files
	}
	if files <= maxCopyFiles && p.Bytes <= maxCopyBytes {
		return nil
	}
	var names []string
	for name := range p.folders {
		if publicName(name) {
			names = append(names, name)
		}
	}
	slices.SortFunc(names, func(a, b string) int {
		if d := p.folders[b].Bytes - p.folders[a].Bytes; d != 0 {
			return int(max(-1, min(1, d)))
		}
		return strings.Compare(a, b)
	})
	var rows []string
	for _, name := range names[:min(12, len(names))] {
		rows = append(rows, fmt.Sprintf("%s (%d dosya, %s)", name, p.folders[name].Files, megabytes(p.folders[name].Bytes)))
	}
	return fmt.Errorf("kopya için kapsam çok büyük: %d metin dosyası, %s. Sınır %d dosya ve %s. İşin gerektirdiği klasörleri paths ile verin. Klasörler: %s",
		files, megabytes(p.Bytes), maxCopyFiles, megabytes(maxCopyBytes), strings.Join(rows, ", "))
}
