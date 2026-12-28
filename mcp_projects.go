package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// 6.1 and older boards store a path hash only. Try known local folders,
// never walk drives or return a candidate without a matching enabled board.
func (a *App) enabledProjects() (string, error) {
	dir := filepath.Join(a.root, "studio")
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	candidates := map[string]string{}
	add := func(path string) {
		if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 || !unredirected(path) {
			return
		}
		st, e := os.Stat(path)
		if e != nil || !st.IsDir() {
			return
		}
		candidates[projectHash(path)] = canonical(path)
	}
	add(a.project)
	add(a.cwd)
	for _, p := range a.preferences().Recent {
		add(p)
	}
	var hub struct {
		Sessions map[string]struct{ Project string }
	}
	if raw, e := readStateFile(filepath.Join(a.root, "hub.json")); e == nil && json.Unmarshal(raw, &hub) == nil {
		for _, s := range hub.Sessions {
			add(s.Project)
		}
	}
	projects := []string{}
	unresolved, unreadable := 0, 0
	for _, ent := range entries {
		name := ent.Name()
		if !strings.HasSuffix(name, ".bin") || len(name) != 68 || !ent.Type().IsRegular() {
			continue
		}
		key := strings.TrimSuffix(name, ".bin")
		var meta struct {
			AllowMCP    bool
			ProjectRoot string
		}
		file := filepath.Join(dir, name)
		if !unredirected(file) || loadPrivate(file, &meta) != nil {
			unreadable++
			continue
		}
		if !meta.AllowMCP {
			continue
		}
		add(meta.ProjectRoot)
		root := candidates[key]
		if root == "" || !sameLocalPath(resolveProject(root), root) {
			unresolved++
			continue
		}
		projects = append(projects, root)
	}
	slices.Sort(projects)
	raw, err := json.Marshal(object{"projects": projects, "count": len(projects), "unresolved_count": unresolved, "unreadable_count": unreadable})
	return string(raw), err
}

func projectListTool() object {
	spec := toolSpec("neon_projects", "List local roots with existing Neon MCP permission. No input, grants or model calls. Counts older or unavailable entries that cannot be resolved.", nil, nil, true)
	spec["inputSchema"] = object{"type": "object", "properties": object{}, "additionalProperties": false}
	return spec
}
