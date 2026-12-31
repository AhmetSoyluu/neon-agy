package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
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
		roots := a.inputRoots()
		p, _, e := localInput(roots, r.PatchFile)
		if e != nil {
			return nil, nil, e
		}
		// The approved folder itself may be hidden. Judge what lies below it.
		if _, _, below := rootOf(roots, p); protectedName(below) {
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
		skips = map[string]skipGroup{}
		diff = readableParts(a.project, diff, skips)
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
		// Fixed names and prefixes, also when the user's Git settings differ.
		baseArgs := []string{"-c", "core.quotepath=false", "diff", "--src-prefix=a/", "--dst-prefix=b/", "--no-ext-diff", "--no-textconv", "--no-renames"}
		files, e := gitOutput(a.project, "", nil, 2<<20, append(baseArgs, "--name-only", "-z", base, "--")...)
		if e != nil {
			return nil, nil, e
		}
		var names []string
		skips = map[string]skipGroup{}
		for _, p := range strings.Split(string(files), "\x00") {
			if p == "" || !set.matches(p) {
				continue
			}
			if !filepath.IsLocal(p) || protectedName(p) {
				noteSkip(skips, "protected", p)
				continue
			}
			target := filepath.Join(a.project, p)
			if _, e := os.Lstat(target); !errors.Is(e, os.ErrNotExist) && !unredirected(target) {
				return nil, nil, errors.New("yönlendirilmiş yol")
			}
			names = append(names, p)
		}
		if len(strings.Join(names, " ")) > 18000 {
			return nil, nil, errors.New("paths ile kapsamı daraltın")
		}
		if len(names) > 0 {
			args := append([]string{"--literal-pathspecs"}, baseArgs...)
			args = append(args, base, "--")
			args = append(args, names...)
			diff, e = gitOutput(a.project, "", nil, maxReviewDiff+1, args...)
			if e != nil {
				return nil, nil, fmt.Errorf("fark okunamadı veya %d KB sınırını aşıyor. paths ile bölerek inceletin: %w", maxReviewDiff/1000, e)
			}
			diff = readableParts(a.project, diff, skips)
		}
		added, e := a.newFilePatches(set, maxReviewDiff-len(diff), skips)
		if e != nil {
			return nil, nil, e
		}
		diff = append(diff, added...)
		if len(diff) == 0 && len(skips) == 0 {
			return nil, nil, errNoChanges
		}
	}
	if len(diff) > maxReviewDiff || !utf8.Valid(diff) || bytes.Contains(diff, []byte("\nGIT binary patch")) || bytes.Contains(diff, []byte("\nBinary files ")) || bytes.IndexByte(diff, 0) >= 0 {
		return nil, nil, errors.New("inceleme için en fazla 144 KB metin yaması gerekli")
	}
	if e = checkMCPContent("inceleme", string(diff)); e != nil {
		return nil, nil, e
	}
	return diff, skips, nil
}

// Files of other kinds are compared by content only, up to this size in all.
const maxFolderHash = 1 << 30

// nested reports whether one of two folders holds the other.
func nested(x, y string) bool {
	down, e := filepath.Rel(x, y)
	up, e2 := filepath.Rel(y, x)
	return e != nil || e2 != nil || filepath.IsLocal(down) || filepath.IsLocal(up)
}

// Compare locally. Anything that cannot be read counts as different.
func sameFile(x, y string) bool {
	var sums [2][sha256.Size]byte
	var size [2]int64
	for i, p := range []string{x, y} {
		st, err := os.Lstat(p)
		if err != nil || !st.Mode().IsRegular() || !unredirected(p) {
			return false
		}
		if size[i] = st.Size(); i == 1 && size[0] != size[1] {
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

// Folders with a dot are not read. These often hold code that runs, so a
// change in them must not stay unnoticed. Other caches and build output are
// only listed. A folder left out for its long or unusual name is compared too.
func runsFrom(folder string) bool {
	base := strings.ToLower(path.Base(strings.TrimSuffix(folder, "/")))
	if !strings.HasPrefix(base, ".") {
		return !generatedFolder(base)
	}
	switch base {
	case ".github", ".gitlab", ".gitea", ".forgejo", ".circleci", ".buildkite", ".azuredevops", ".husky", ".githooks", ".vscode", ".devcontainer", ".config", ".claude", ".cursor":
		return true
	}
	return false
}

// hiddenFiles limits the comparison of such folders. They are small.
type hiddenFiles struct {
	count int
	size  int64
}

// compare returns the reason to report for a folder that is not read, or ""
// when both sides hold the same files.
func (h *hiddenFiles) compare(roots []string, folder string, set pathSet) string {
	files, found, left := map[string]bool{}, 0, false
	for _, root := range roots {
		top := filepath.Join(root, filepath.FromSlash(folder))
		if _, err := os.Lstat(top); errors.Is(err, os.ErrNotExist) {
			continue
		}
		found++
		err := errors.New("redirected")
		if unredirected(top) {
			err = filepath.WalkDir(top, func(p string, f fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if f.IsDir() {
					// An action may bring its node_modules along, so only
					// Git's own data is left out.
					if strings.EqualFold(f.Name(), ".git") {
						left = true
						return filepath.SkipDir
					}
					return nil
				}
				// A link may lead to any file, so it always counts.
				rel, err := filepath.Rel(root, p)
				if err == nil && (!f.Type().IsRegular() || set.matches(filepath.ToSlash(rel))) {
					files[rel] = true
				}
				return err
			})
		}
		if err != nil {
			if len(set) > 0 && !set.matches(strings.TrimSuffix(folder, "/")) {
				return "folder_not_compared"
			}
			return "folder_unreadable"
		}
	}
	if found == 0 {
		return "folder_unreadable"
	}
	reason := ""
	if left {
		reason = "folder_not_compared"
	}
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		x, y := filepath.Join(roots[0], rel), filepath.Join(roots[1], rel)
		if st, err := os.Lstat(x); err == nil {
			h.size += st.Size()
		}
		if h.count++; h.count > 1000 || h.size > 256<<20 {
			return "not_compared"
		}
		switch {
		case sameFile(x, y):
		case onlyBinary(x, y):
			reason = cmp.Or(reason, "binary")
		default:
			return "folder_changed"
		}
	}
	return reason
}

// onlyBinary reports a change between two pictures or other binary files.
func onlyBinary(x, y string) bool {
	found := false
	for _, p := range []string{x, y} {
		if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if found = true; !unredirected(p) || unreadReason(p) != "binary" {
			return false
		}
	}
	return found
}

func (a *App) compareFolders(before, after string, set pathSet) ([]byte, map[string]skipGroup, error) {
	dir, e := os.MkdirTemp("", "Neon-review-")
	if e != nil {
		return nil, nil, e
	}
	defer os.RemoveAll(dir)
	total, count := 0, 0
	unsafe, left, folders, links := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	var roots []string
	// Keep the folder names, so that a finding names a file of the project.
	sides := []string{"before", "after"}
	if !nested(before, after) {
		sides = []string{filepath.Clean(before), filepath.Clean(after)}
	}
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
		dst := filepath.Join(dir, sides[i])
		if e = os.MkdirAll(dst, 0700); e != nil {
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
				// A name such as TokenService protects source code as well.
				// Look inside, so that a change there is at least counted.
				open := mapAllowed(filepath.ToSlash(name) + "/f.txt")
				if protectedName(name) {
					open = !strings.HasPrefix(f.Name(), ".")
				}
				if !open || !unredirected(p) {
					folders[filepath.ToSlash(name)+"/"] = true
					return filepath.SkipDir
				}
				return nil
			}
			if !set.matches(name) {
				if !f.Type().IsRegular() { // a link, perhaps to a wanted folder
					links[filepath.ToSlash(name)] = true
				}
				return nil
			}
			if !mapAllowed(filepath.ToSlash(name)) || protectedName(name) {
				left[filepath.ToSlash(name)] = true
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
	skips := map[string]skipGroup{}
	for _, name := range slices.Sorted(maps.Keys(unsafe)) {
		for _, side := range sides {
			if e = os.Remove(filepath.Join(dir, side, filepath.FromSlash(name))); e != nil && !errors.Is(e, os.ErrNotExist) {
				return nil, nil, e
			}
		}
		x, y := filepath.Join(roots[0], name), filepath.Join(roots[1], name)
		switch {
		case sameFile(x, y):
		case onlyBinary(x, y):
			noteSkip(skips, "binary", name)
		default:
			noteSkip(skips, "unsafe_content", name)
		}
	}
	room := int64(maxFolderHash)
	for _, name := range slices.Sorted(maps.Keys(left)) {
		x, y := filepath.Join(roots[0], name), filepath.Join(roots[1], name)
		if st, e := os.Lstat(x); e == nil {
			room -= st.Size()
		}
		switch {
		case room < 0:
			noteSkip(skips, "not_compared", name)
		case sameFile(x, y):
		case protectedName(name):
			noteSkip(skips, "protected", name)
		case onlyBinary(x, y):
			noteSkip(skips, "binary", name)
		default:
			noteSkip(skips, "unsupported", name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(links)) {
		// It may lead to a wanted folder. One that did not change matters less.
		reason := "folder_unreadable"
		x, e := os.Readlink(filepath.Join(roots[0], name))
		y, e2 := os.Readlink(filepath.Join(roots[1], name))
		if e == nil && e2 == nil && x == y {
			reason = "folder_not_compared"
		}
		if protectedName(name) {
			name = ""
		}
		noteSkip(skips, reason, name)
	}
	var hidden hiddenFiles
	for _, name := range slices.Sorted(maps.Keys(folders)) {
		reason := "folder_not_compared"
		if runsFrom(name) {
			if reason = hidden.compare(roots, name, set); reason == "" {
				continue
			}
		}
		if protectedName(name) {
			name = "" // counted, not named
		}
		noteSkip(skips, reason, name)
	}
	ctx, cancel := context.WithTimeout(lifetime, 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-c", "core.hooksPath=NUL", "-c", "core.quotepath=false", "-c", "core.longpaths=true", "diff", "--no-index", "--src-prefix=a/", "--dst-prefix=b/", "--no-renames", "--no-ext-diff", "--no-textconv", "--", filepath.ToSlash(sides[0]), filepath.ToSlash(sides[1]))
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
