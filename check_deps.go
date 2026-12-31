package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// A worktree has no node_modules and no .venv. While a check runs, it may use
// those of the user's project.
//
// Node and npm also search the parent folders, so the packages are offered in
// a folder next to the worktree, outside the Git tree. It is a real folder
// with one junction per package. Three things follow from that: a cache that a
// tool writes stays out of the project, a workspace package can point to its
// changed source instead of the user's copy, and Git never sees a link.
const (
	moduleDir   = "node_modules"
	moduleMark  = ".neon-links" // says that Neon made the folder
	packageDir  = ".neon-packages"
	launcherDir = ".neon-programs"
)

var errForeignModules = errors.New("bu node_modules klasörü Neon'a ait değil")

type linkedModules struct {
	dir    string   // the folder next to the worktree
	inside []string // links in the worktree, for configs that name node_modules by path
	empty  bool     // the project has no packages
	cut    bool     // too many packages to link them all
}

func isLink(path string) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return false
	}
	attr, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return info.Mode()&os.ModeSymlink != 0 || ok && attr.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

// finalPath follows every link. Go's EvalSymlinks stops at a junction, which
// is what npm and pnpm use on Windows.
func finalPath(path string) (string, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	h, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 32768)
	n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0)
	if err != nil || n >= uint32(len(buf)) {
		return "", errors.Join(err, errors.New("yol çözülemedi"))
	}
	full := strings.TrimPrefix(windows.UTF16ToString(buf[:n]), `\\?\`)
	if len(filepath.VolumeName(full)) != 2 {
		return "", errors.New("yerel bir klasör gerekli")
	}
	return full, nil
}

// newJunction needs no administrator right and no shell. It never replaces
// anything.
func newJunction(target, link string) error {
	target = filepath.Clean(target)
	if len(filepath.VolumeName(target)) != 2 || !filepath.IsAbs(target) {
		return errors.New("yerel bir klasör gerekli")
	}
	if err := os.Mkdir(link, 0700); err != nil {
		return err
	}
	err := func() error {
		name, err := windows.UTF16PtrFromString(link)
		if err != nil {
			return err
		}
		h, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
		if err != nil {
			return err
		}
		defer windows.CloseHandle(h)
		sub, shown := utf16.Encode([]rune(`\??\`+target)), utf16.Encode([]rune(target))
		size := func(v []uint16) uint16 { return uint16(2 * len(v)) }
		names := append(append(append([]uint16{}, sub...), 0), append(shown, 0)...)
		data := binary.LittleEndian.AppendUint32(nil, windows.IO_REPARSE_TAG_MOUNT_POINT)
		for _, v := range append([]uint16{8 + size(names), 0, 0, size(sub), size(sub) + 2, size(shown)}, names...) {
			data = binary.LittleEndian.AppendUint16(data, v)
		}
		var n uint32
		return windows.DeviceIoControl(h, windows.FSCTL_SET_REPARSE_POINT, &data[0], uint32(len(data)), nil, 0, &n, nil)
	}()
	if err != nil {
		_ = os.Remove(link)
	}
	return err
}

// removeTree deletes a folder that Neon made. A link is only unlinked, never
// entered, so nothing behind it can be lost.
func removeTree(dir string) error {
	if isLink(dir) {
		return os.Remove(dir)
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if entry.IsDir() && !isLink(path) {
			err = removeTree(path)
		} else {
			err = os.Remove(path)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return os.Remove(dir)
}

// A process that is just ending can hold a folder for a moment.
func retryRemove(remove func() error) error {
	var err error
	for range 20 {
		if err = remove(); err == nil || errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if errors.Is(err, errForeignModules) {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
	return err
}

// removeModules only deletes a folder that carries Neon's mark. The mark goes
// last, so a deletion that was cut short can be finished later.
func removeModules(dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	mark := filepath.Join(dir, moduleMark)
	if _, err = os.Lstat(mark); isLink(dir) || err != nil && len(entries) > 0 {
		return errForeignModules
	}
	for _, entry := range entries {
		if entry.Name() == moduleMark {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if entry.IsDir() || isLink(path) {
			err = removeTree(path)
		} else {
			err = os.Remove(path)
		}
		if err != nil {
			return err
		}
	}
	if err = os.Remove(mark); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Remove(dir)
}

// remove reports only a link that stayed in the worktree, because Git would
// see it. The folder next to it may stay until the next run or cleanup.
func (m *linkedModules) remove() error {
	if m == nil {
		return nil
	}
	var failed error
	for _, link := range m.inside {
		if isLink(link) {
			failed = errors.Join(failed, retryRemove(func() error { return os.Remove(link) }))
		}
	}
	// The mark must stay as long as a link does, or no later run looks for it.
	if failed == nil {
		_ = retryRemove(func() error { return removeModules(m.dir) })
	}
	return failed
}

// dropModuleLinks clears what a killed process left behind. work is one of
// Neon's own worktrees. All worktrees of a run share one folder of packages, so
// the links of the others go too. No link outlives that folder.
func dropModuleLinks(work string) error {
	home := filepath.Dir(work)
	if final, err := finalPath(home); err == nil {
		home = final // the links name it in this spelling
	}
	m := &linkedModules{dir: filepath.Join(home, moduleDir)}
	if _, err := os.Lstat(filepath.Join(m.dir, moduleMark)); err != nil {
		return nil
	}
	err := filepath.WalkDir(home, func(path string, entry os.DirEntry, err error) error {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if entry.IsDir() && (entry.Name() == ".git" || path == m.dir) {
			return filepath.SkipDir
		}
		if entry.Name() == moduleDir && isLink(path) {
			if target, e := os.Readlink(path); e == nil {
				if rel, e := filepath.Rel(m.dir, target); e == nil && filepath.IsLocal(rel) {
					m.inside = append(m.inside, path)
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return m.remove()
}

// Dot folders hold caches and generated files. A tool that finds none makes its
// own, and that must not land in the project.
func skipModule(name string) bool {
	return strings.HasPrefix(name, ".") && name != ".bin"
}

// A tool may leave a cache such as node_modules/.vite in the worktree. That
// alone must not hide the packages from the next check.
func holdsPackages(dir string) bool {
	entries, err := os.ReadDir(dir)
	return slices.ContainsFunc(entries, func(e os.DirEntry) bool { return !strings.HasPrefix(e.Name(), ".") }) || err != nil && !errors.Is(err, os.ErrNotExist)
}

// linkModules offers the packages of every folder between dir and work. A
// deeper folder wins, as it does in Node. Without packages the folder stays
// empty: Bun downloads missing packages when it finds no node_modules at all.
func linkModules(project, work, dir string) (*linkedModules, error) {
	rel, err := filepath.Rel(work, dir)
	if err != nil || !filepath.IsLocal(rel) {
		return nil, nil
	}
	if project, err = finalPath(project); err != nil {
		return nil, nil
	}
	// The folder next to the worktree must be Neon's own, never the user's.
	// Both in the same spelling, or a short 8.3 name hides that they nest.
	home, err := finalPath(filepath.Dir(work))
	if err != nil {
		return nil, nil
	}
	for _, pair := range [][2]string{{home, project}, {project, home}} {
		if between, e := filepath.Rel(pair[0], pair[1]); e == nil && filepath.IsLocal(between) {
			return nil, errors.New("çalışma alanı proje klasörüyle iç içe")
		}
	}
	// Links of a killed run would look like packages of the worktree.
	if err = dropModuleLinks(work); err != nil {
		return nil, err
	}
	var levels, sources []string
	named := false
	for r := rel; ; r = filepath.Dir(r) {
		named = named || namesModuleDir(filepath.Join(work, r))
		own := filepath.Join(project, r, moduleDir)
		if st, e := os.Stat(own); e == nil && st.IsDir() {
			// A tracked node_modules is already there and may be changed.
			if !holdsPackages(filepath.Join(work, r, moduleDir)) {
				if own, e = finalPath(own); e == nil {
					levels = append(levels, r)
					sources = append(sources, own)
				}
			}
		}
		if r == "." {
			break
		}
	}
	m := &linkedModules{dir: filepath.Join(home, moduleDir), empty: len(sources) == 0}
	if err = retryRemove(func() error { return removeModules(m.dir) }); err != nil {
		return m, err
	}
	if err = os.Mkdir(m.dir, 0700); err != nil {
		return m, err
	}
	if err = os.WriteFile(filepath.Join(m.dir, moduleMark), nil, 0600); err != nil {
		return m, err
	}
	more, seen, err := m.linkPackages(project, work, rel)
	if err != nil {
		return m, err
	}
	for _, dir := range sources {
		delete(seen, strings.ToLower(dir)) // a package may use the folder of the root by a link
	}
	sources = append(sources, more...)
	for i := 0; i < len(sources); i++ {
		if key := strings.ToLower(sources[i]); seen[key] {
			continue
		} else {
			seen[key] = true
		}
		more, err := m.offer(project, work, sources[i], m.dir)
		if err != nil {
			return m, err
		}
		// A workspace package may need packages of its own folder.
		sources = append(sources, more...)
	}
	if !named {
		return m, nil
	}
	for _, r := range levels {
		link := filepath.Join(work, r, moduleDir)
		if err = newJunction(m.dir, link); err == nil {
			m.inside = append(m.inside, link)
		} else if !errors.Is(err, os.ErrExist) { // a cache may be there already
			return m, err
		}
	}
	return m, nil
}

// linkPackages gives each package below the started folder a node_modules of
// its own, as in the project. It returns further folders for the shared one and
// those that must stay out of it: a package may not find what only its
// neighbour has.
func (m *linkedModules) linkPackages(project, work, rel string) (more []string, own map[string]bool, err error) {
	own = map[string]bool{}
	var packages []string
	packages, m.cut = workspacePackages(project, work, rel)
	type part struct {
		source, into string
		more         []string
		err          error
	}
	parts := make([]part, len(packages))
	var wait sync.WaitGroup
	gate := make(chan struct{}, 8) // mostly small launcher files
	for i, r := range packages {
		wait.Go(func() {
			gate <- struct{}{}
			defer func() { <-gate }()
			p := &parts[i]
			if p.source, p.err = finalPath(filepath.Join(project, r, moduleDir)); p.err != nil {
				return
			}
			// Node looks for a node_modules folder in the real path too.
			p.into = filepath.Join(m.dir, packageDir, strconv.Itoa(i), moduleDir)
			if p.err = os.MkdirAll(p.into, 0700); p.err == nil {
				p.more, p.err = m.offer(project, work, p.source, p.into)
			}
		})
	}
	wait.Wait()
	for i, r := range packages {
		p := parts[i]
		if p.err != nil {
			return nil, nil, p.err
		}
		m.empty = false
		more = append(more, p.more...)
		link := filepath.Join(work, r, moduleDir)
		err := newJunction(p.into, link)
		if errors.Is(err, os.ErrExist) {
			// An earlier check left a cache there. Only a tracked file stays.
			tracked, e := gitOutput(work, "", nil, 1<<20, "ls-files", "-z", "--", ":(literal)"+filepath.ToSlash(filepath.Join(r, moduleDir)))
			if e != nil || len(tracked) > 0 {
				more = append(more, p.source)
				continue
			}
			if err = removeTree(link); err == nil {
				err = newJunction(p.into, link)
			}
		}
		if err != nil {
			return nil, nil, err
		}
		m.inside = append(m.inside, link)
		own[strings.ToLower(p.source)] = true
	}
	return more, own, nil
}

// workspacePackages lists the packages below a folder whose scripts may start
// theirs, for example "pnpm -r test". Only those with installed packages count.
func workspacePackages(project, work, rel string) (out []string, cut bool) {
	raw, _ := os.ReadFile(filepath.Join(work, rel, "package.json"))
	if _, err := os.Stat(filepath.Join(work, rel, "pnpm-workspace.yaml")); err != nil && !otherPackages.Match(raw) {
		return nil, false
	}
	list, err := gitOutput(filepath.Join(work, rel), "", nil, 4<<20, "ls-files", "-z", "--", "*package.json")
	if err != nil {
		return nil, false
	}
	for name := range strings.SplitSeq(string(list), "\x00") {
		dir := filepath.Dir(filepath.FromSlash(name))
		if path.Base(name) != "package.json" || dir == "." || !filepath.IsLocal(dir) || strings.Contains(`\`+strings.ToLower(dir)+`\`, `\`+moduleDir+`\`) || !unredirected(filepath.Join(work, rel, dir)) {
			continue
		}
		r := filepath.Join(rel, dir)
		if own, e := os.Stat(filepath.Join(project, r, moduleDir)); e != nil || !own.IsDir() || !holdsPackages(filepath.Join(project, r, moduleDir)) || holdsPackages(filepath.Join(work, r, moduleDir)) {
			continue
		}
		if len(out) == 300 {
			return out, true
		}
		out = append(out, r)
	}
	return out, false
}

// inCopy tells where a package of the project itself lies in the copy.
func inCopy(project, work, target string) (string, bool) {
	rel, err := filepath.Rel(project, target)
	if err != nil || !filepath.IsLocal(rel) || strings.Contains(`\`+strings.ToLower(rel)+`\`, `\`+moduleDir+`\`) {
		return target, false
	}
	return filepath.Join(work, rel), true
}

func (m *linkedModules) offer(project, work, source, into string) ([]string, error) {
	entries, err := os.ReadDir(source)
	if err != nil {
		return nil, err
	}
	var more []string
	for _, entry := range entries {
		if err = lifetime.Err(); err != nil {
			return nil, err
		}
		name := entry.Name()
		target, dst := filepath.Join(source, name), filepath.Join(into, name)
		link := isLink(target)
		if skipModule(name) || !entry.IsDir() && !link {
			continue
		}
		if !link && (strings.HasPrefix(name, "@") || name == ".bin") {
			if err = os.Mkdir(dst, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return nil, err
			}
			if isLink(dst) {
				continue // a deeper folder offered it as a whole, and behind it lie user files
			}
			if name == ".bin" {
				err = copyLaunchers(project, work, target, dst)
			} else {
				var found []string
				found, err = m.offer(project, work, target, dst)
				more = append(more, found...)
			}
			if err != nil {
				return nil, err
			}
			continue
		}
		if _, err = os.Lstat(dst); err == nil {
			continue
		}
		if link {
			if target, err = finalPath(target); err != nil {
				continue // it points nowhere
			}
			// A workspace package lies in the project itself. Use the copy
			// under test, or the check would read the unchanged source.
			if copied, ok := inCopy(project, work, target); ok {
				more = append(more, filepath.Join(target, moduleDir))
				target = copied
			}
		}
		if st, e := os.Stat(target); e != nil || !st.IsDir() {
			continue
		}
		if err = newJunction(target, dst); err != nil {
			return nil, err
		}
	}
	kept := more[:0]
	for _, dir := range more {
		if st, e := os.Stat(dir); e == nil && st.IsDir() {
			kept = append(kept, dir)
		}
	}
	return kept, nil
}

// A launcher of a workspace package that starts a program of a folder above.
var climbingLauncher = regexp.MustCompile(`((?:%~dp0|%dp0%|\$basedir)[\\/]?)((?:\.\.[\\/]){2,}[^"';:\r\n]+)`)

// The launchers are small files that find their package by a relative path.
func copyLaunchers(project, work, from, to string) error {
	entries, err := os.ReadDir(from)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		dst := filepath.Join(to, entry.Name())
		if info, e := entry.Info(); e != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 {
			continue
		}
		if _, e := os.Lstat(dst); e == nil {
			continue
		}
		data, e := os.ReadFile(filepath.Join(from, entry.Name()))
		data = climbingLauncher.ReplaceAllFunc(data, func(hit []byte) []byte {
			part := climbingLauncher.FindSubmatch(hit)
			rel := climb(project, work, filepath.Dir(to), filepath.Join(from, filepath.FromSlash(string(part[2]))))
			if rel == "" {
				return hit
			}
			if !bytes.Contains(part[2], []byte(`\`)) {
				rel = filepath.ToSlash(rel)
			}
			return append(bytes.Clone(part[1]), rel...)
		})
		if e == nil {
			e = os.WriteFile(dst, data, 0600)
		}
		if e != nil {
			return e
		}
	}
	return nil
}

// climb links the folder of such a program below the node_modules folder that
// holds the launcher. The way there is then the same through every link, and it
// stays relative, as the command interpreter misreads some letters of a path.
func climb(project, work, modules, target string) string {
	if strings.EqualFold(filepath.Base(target), moduleDir) {
		return "" // a search path and no program
	}
	dir, err := finalPath(filepath.Dir(target))
	if err != nil {
		return ""
	}
	dir, _ = inCopy(project, work, dir)
	name := filepath.Join(launcherDir, fmt.Sprintf("%08x", crc32.ChecksumIEEE([]byte(strings.ToLower(dir)))))
	if link := filepath.Join(modules, name); !isLink(link) {
		if os.MkdirAll(filepath.Dir(link), 0700) != nil || newJunction(dir, link) != nil {
			return ""
		}
	}
	return filepath.Join("..", name, filepath.Base(target))
}

var modulePath = regexp.MustCompile(`(?:^|["'\s=(])(?:(?:\.\.?[/\\]+)+|<rootDir>/)?node_modules[/\\]`)

// Some configs name a file below node_modules by its path, for example a jest
// script or typeRoots. Only then a link is needed inside the worktree.
func namesModuleDir(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		name := strings.ToLower(entry.Name())
		info, e := entry.Info()
		if e != nil || !info.Mode().IsRegular() || info.Size() > 256<<10 || strings.Contains(name, "lock") {
			continue
		}
		switch filepath.Ext(name) {
		case ".json", ".js", ".cjs", ".mjs", ".ts", ".mts", ".cts":
			data, e := os.ReadFile(filepath.Join(dir, entry.Name()))
			if e == nil && modulePath.Match(data) {
				return true
			}
		}
	}
	return false
}

// packageProgram finds the script behind "npx NAME" without npx: no download,
// no command interpreter, and a pattern may contain spaces.
func packageProgram(name, dir, stop string) (string, error) {
	pkg := name
	if name == "tsc" {
		pkg = "typescript"
	}
	for d := dir; ; d = filepath.Dir(d) {
		root := filepath.Join(d, moduleDir, pkg)
		if raw, err := os.ReadFile(filepath.Join(root, "package.json")); err == nil {
			var info struct{ Bin json.RawMessage }
			var one string
			var many map[string]string
			if json.Unmarshal(raw, &info) == nil && json.Unmarshal(info.Bin, &one) != nil && json.Unmarshal(info.Bin, &many) == nil {
				one = many[name]
			}
			one = filepath.Clean(filepath.FromSlash(one))
			if st, e := os.Stat(filepath.Join(root, one)); filepath.IsLocal(one) && e == nil && st.Mode().IsRegular() {
				return filepath.Join(root, one), nil
			}
		}
		if sameLocalPath(d, stop) || filepath.Dir(d) == d {
			return "", fmt.Errorf("%s: %w", pkg, exec.ErrNotFound)
		}
	}
}

// projectPython finds the virtual environment next to the checked folder.
func projectPython(project, rel string) string {
	for r := rel; filepath.IsLocal(r); r = filepath.Dir(r) {
		if exe := ownPython(project, r); exe != "" || r == "." {
			return exe
		}
	}
	return ""
}

func ownPython(project, rel string) string {
	for _, name := range []string{".venv", "venv"} {
		exe := filepath.Join(project, rel, name, "Scripts", "python.exe")
		if st, err := os.Stat(exe); project != "" && err == nil && st.Mode().IsRegular() {
			return exe
		}
	}
	return ""
}

var quotedPath = regexp.MustCompile(`['"]([A-Za-z]:\\[^'"\r\n]+)['"]`)

// A project installed with "pip install -e ." is imported from the user's
// folder. PYTHONPATH comes first, so name the same folders of the copy under
// test. Otherwise the tests would pass or fail on the unchanged source.
func editablePaths(project, python, work string) []string {
	site := filepath.Join(filepath.Dir(filepath.Dir(python)), "Lib", "site-packages")
	entries, err := os.ReadDir(site)
	if err != nil {
		return nil
	}
	project = canonical(project)
	env := canonical(filepath.Dir(filepath.Dir(python)))
	var out []string
	seen := map[string]bool{}
	use := func(dir string) {
		dir = canonical(strings.ReplaceAll(dir, `\\`, `\`))
		rel, err := filepath.Rel(project, dir)
		if err != nil || !filepath.IsLocal(rel) || seen[rel] {
			return
		}
		if inside, e := filepath.Rel(env, dir); e == nil && filepath.IsLocal(inside) {
			return
		}
		if st, e := os.Stat(filepath.Join(work, rel)); e == nil && st.IsDir() {
			seen[rel] = true
			out = append(out, filepath.Join(work, rel))
		}
	}
	for _, entry := range entries {
		name := strings.ToLower(entry.Name())
		finder := strings.HasPrefix(name, "__editable__") && strings.HasSuffix(name, ".py")
		if !finder && !strings.HasSuffix(name, ".pth") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(site, entry.Name()))
		if err != nil || len(raw) > 1<<20 {
			continue
		}
		if finder {
			for _, m := range quotedPath.FindAllStringSubmatch(string(raw), -1) {
				use(filepath.Dir(m[1]))
			}
			continue
		}
		for line := range strings.Lines(string(raw)) {
			if line = strings.TrimSpace(line); filepath.IsAbs(line) {
				use(line)
			}
		}
	}
	return out
}
