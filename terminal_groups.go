package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Entries select working directories only. There is no prompt or shell command
// field. Each console starts via the same child process path as a normal launch.
type groupEntry struct{ Label, Dir string }
type terminalGroup struct {
	Name    string
	Entries []groupEntry
}

func (a *App) groupFile() string {
	return filepath.Join(a.root, "terminal-groups", projectHash(a.project)+".bin")
}

func validGroupName(s string) bool {
	return strings.TrimSpace(s) == s && s != "" && utf8.RuneCountInString(s) <= 36 && !strings.ContainsAny(s, "=\u202e") && strings.IndexFunc(s, unicode.IsControl) < 0
}
func (a *App) groupDirs(g terminalGroup) ([]string, error) {
	if !validGroupName(g.Name) || len(g.Entries) < 1 || len(g.Entries) > 3 || !unredirected(a.project) {
		return nil, errors.New("1–3 yerel terminal ve geçerli grup adı gerekli")
	}
	var dirs, labels []string
	for _, entry := range g.Entries {
		if !validGroupName(entry.Label) || slices.ContainsFunc(labels, func(s string) bool { return strings.EqualFold(s, entry.Label) }) {
			return nil, errors.New("her terminal için farklı bir etiket seçin")
		}
		labels = append(labels, entry.Label)
		rel := filepath.FromSlash(entry.Dir)
		if !filepath.IsLocal(rel) || strings.Contains(rel, ":") || strings.IndexFunc(rel, unicode.IsControl) >= 0 || len(rel) > 240 {
			return nil, errors.New("klasör proje içinde olmalı")
		}
		for _, part := range strings.Split(rel, string(filepath.Separator)) {
			if part == ".." || strings.EqualFold(part, ".git") || part != "." && strings.TrimRight(part, " .") != part {
				return nil, errors.New("klasör yolu geçersiz")
			}
		}
		path := filepath.Join(a.project, rel)
		info, err := os.Stat(path)
		if err != nil || !info.IsDir() || !unredirected(path) {
			return nil, fmt.Errorf("%s için geçerli bir yerel klasör seçin", entry.Label)
		}
		dirs = append(dirs, path)
	}
	return dirs, nil
}

func (a *App) terminalGroups() ([]terminalGroup, error) {
	var groups []terminalGroup
	if a.project == "" {
		return nil, errors.New("önce bir proje seçin")
	}
	err := loadPrivate(a.groupFile(), &groups)
	return groups, err
}
func (a *App) saveGroup(g terminalGroup, remove bool) error {
	if !validGroupName(g.Name) {
		return errors.New("grup adı 1–36 karakter olmalı")
	}
	if !remove {
		if _, err := a.groupDirs(g); err != nil {
			return err
		}
	}
	release, err := a.guard(studioGuard)
	if err != nil {
		return err
	}
	defer release()
	rows, err := a.terminalGroups()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(rows, func(row terminalGroup) bool { return strings.EqualFold(row.Name, g.Name) })
	switch {
	case remove && i < 0:
		return errors.New("terminal grubu artık yok")
	case remove:
		rows = slices.Delete(rows, i, i+1)
	case i >= 0:
		rows[i] = g
	case len(rows) >= 12:
		return errors.New("proje başına en fazla 12 grup saklanır")
	default:
		rows = append(rows, g)
	}
	return savePrivate(a.groupFile(), rows)
}

func (a *App) launchGroup(name string, start func(string, string) error) error {
	if a.editing() || a.cfg.IDs == [slots]string{} {
		return errors.New("önce Google girişini tamamlayın")
	}
	rows, err := a.terminalGroups()
	if err != nil {
		return err
	}
	for _, row := range rows {
		if !strings.EqualFold(row.Name, name) {
			continue
		}
		// Validate all paths before the first console to avoid a partial group.
		dirs, err := a.groupDirs(row)
		if err != nil {
			return err
		}
		for i, dir := range dirs {
			label := row.Entries[i].Label
			if err := start(dir, label); err != nil {
				return fmt.Errorf("%d terminal açıldı. %s başlatılamadı. %w", i, label, err)
			}
		}
		return nil
	}
	return errors.New("terminal grubu bulunamadı")
}
func (a *App) openTerminalGroup(name string) error {
	return a.launchGroup(name, func(path, label string) error { return a.titledChild(path, false, "Neon · "+label, "_project") })
}
func (a *App) groupCommand(args []string) error {
	if a.project == "" {
		a.project = resolveProject(a.cwd)
	}
	switch {
	case len(args) == 0 || len(args) == 1 && args[0] == "liste":
		rows, err := a.terminalGroups()
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			fmt.Println("  Kayıtlı terminal grubu yok.")
		}
		for _, row := range rows {
			fmt.Println("  " + row.Name)
			for _, entry := range row.Entries {
				fmt.Printf("    %s · %s\n", entry.Label, entry.Dir)
			}
		}
		return nil
	case len(args) == 2 && args[0] == "ac":
		return a.openTerminalGroup(args[1])
	case len(args) == 2 && args[0] == "sil":
		return a.saveGroup(terminalGroup{Name: args[1]}, true)
	case len(args) >= 3 && args[0] == "kaydet":
		g := terminalGroup{Name: args[1]}
		for _, line := range args[2:] {
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				return errors.New("terminal yolu için ETİKET=KLASÖR kullanın")
			}
			g.Entries = append(g.Entries, groupEntry{Label: k, Dir: v})
		}
		return a.saveGroup(g, false)
	default:
		return errors.New("neon grup liste | kaydet AD ETİKET=KLASÖR ... | ac AD | sil AD")
	}
}
func (a *App) saveGroupJSON(name, text string) error {
	var g = terminalGroup{Name: name}
	if len(text) > 8192 || json.Unmarshal([]byte(text), &g.Entries) != nil {
		return errors.New("terminal klasörlerini kontrol edin")
	}
	return a.saveGroup(g, false)
}
