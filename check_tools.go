package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/windows/registry"
)

// A long-running server keeps the PATH of its start. A tool that was installed
// later is missing there, or it never was in PATH at all. Checks also look at
// the current PATH in the registry, at the usual install places and in folders
// that a person approved for the project.
const maxToolFolders = 8

const toolFolderHelp = `neon proje arac ekle "KLASÖR"`

func (a *App) toolFolderCommand(args []string) error {
	usage := errors.New("neon proje arac liste | ekle KLASÖR | sil KLASÖR")
	action := "liste"
	if len(args) > 0 {
		action = args[0]
	}
	if action != "liste" && len(args) != 2 || len(args) > 2 {
		return usage
	}
	switch action {
	case "liste":
		b, err := a.view()
		if err != nil {
			return err
		}
		if len(b.ToolFolders) == 0 {
			fmt.Println("  Neon • Ek araç klasörü yok")
		}
		for _, dir := range b.ToolFolders {
			fmt.Println("  Neon •", dir)
		}
		return nil
	case "ekle":
		dir, err := inputFolder(args[1])
		if err != nil {
			return err
		}
		return a.alter(func(b *board) error {
			if !b.AllowMCP {
				return errors.New("önce neon proje mcp ac çalıştırın")
			}
			if slices.ContainsFunc(b.ToolFolders, func(x string) bool { return sameLocalPath(x, dir) }) {
				return nil
			}
			if len(b.ToolFolders) >= maxToolFolders {
				return fmt.Errorf("en çok %d araç klasörü tanımlanabilir", maxToolFolders)
			}
			b.ToolFolders = append(b.ToolFolders, dir)
			return nil
		})
	case "sil":
		want, err := filepath.Abs(args[1])
		if err != nil {
			return err
		}
		return a.alter(func(b *board) error {
			n := len(b.ToolFolders)
			b.ToolFolders = slices.DeleteFunc(b.ToolFolders, func(x string) bool { return sameLocalPath(x, want) || strings.EqualFold(x, want) })
			if len(b.ToolFolders) == n {
				return errors.New("bu klasör listede yok")
			}
			return nil
		})
	}
	return usage
}

// Replaced in tests.
var registryPath = func() []string {
	var out []string
	for _, place := range []struct {
		root registry.Key
		name string
	}{{registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`}, {registry.CURRENT_USER, "Environment"}} {
		key, err := registry.OpenKey(place.root, place.name, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		text, kind, err := key.GetStringValue("Path")
		key.Close()
		if err == nil && kind == registry.EXPAND_SZ {
			text, err = registry.ExpandString(text)
		}
		if err == nil {
			out = append(out, filepath.SplitList(text)...)
		}
	}
	return out
}

func usualToolFolders() []string {
	var out []string
	for _, place := range []struct{ base, tail string }{
		{"ProgramFiles", `Go\bin`}, {"SystemDrive", `\Go\bin`}, {"LOCALAPPDATA", `Programs\Go\bin`}, {"USERPROFILE", `sdk\go*\bin`},
		{"ProgramFiles", "dotnet"}, {"USERPROFILE", ".dotnet"}, {"USERPROFILE", `.cargo\bin`},
		{"ProgramFiles", "nodejs"}, {"LOCALAPPDATA", `Programs\nodejs`}, {"APPDATA", "npm"}, {"LOCALAPPDATA", "pnpm"}, {"USERPROFILE", `.bun\bin`}, {"USERPROFILE", `.deno\bin`},
		{"LOCALAPPDATA", `Programs\Python\Python3*`}, {"ProgramFiles", `Python3*`}, {"LOCALAPPDATA", `Programs\Python\Launcher`},
	} {
		base := os.Getenv(place.base)
		if base == "" {
			continue
		}
		found, _ := filepath.Glob(filepath.Join(base, place.tail))
		slices.Reverse(found) // a newer version first
		out = append(out, found...)
	}
	return out
}

// searchPath lists the folders in the order in which they are tried.
func searchPath(approved []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, group := range [][]string{approved, filepath.SplitList(os.Getenv("PATH")), registryPath(), usualToolFolders()} {
		for _, dir := range group {
			dir = strings.Trim(strings.TrimSpace(dir), `"`)
			// A relative entry would search the worktree.
			if !filepath.IsAbs(dir) {
				continue
			}
			dir = filepath.Clean(dir)
			if key := strings.ToLower(dir); !seen[key] {
				seen[key] = true
				out = append(out, dir)
			}
		}
	}
	return out
}

func findTool(name string, folders []string) (string, error) {
	if filepath.IsAbs(name) {
		return name, nil
	}
	names := []string{name}
	switch name {
	case "python":
		names = []string{"python", "python3", "py"}
	case "python3":
		names = []string{"python3", "python", "py"}
	case "py":
		names = []string{"py", "python"}
	}
	store := ""
	for _, name := range names {
		for _, dir := range folders {
			for _, ext := range []string{".exe", ".cmd", ".bat"} {
				if filepath.Ext(name) == ext {
					ext = ""
				}
				path := filepath.Join(dir, name+ext)
				if strings.HasPrefix(name, "py") && strings.EqualFold(filepath.Base(dir), "WindowsApps") {
					// Often it only opens the Store. Prefer any real program.
					if _, err := os.Lstat(path); err == nil && store == "" {
						store = path
					}
					continue
				}
				if st, err := os.Stat(path); err == nil && !st.IsDir() {
					return path, nil
				}
			}
		}
	}
	if store != "" {
		return store, nil
	}
	return "", fmt.Errorf("%s: %w", name, exec.ErrNotFound)
}
