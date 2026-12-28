package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// A background MCP or tray process may keep an older image mapped until it
// exits. Clean only completed installation receipts. No wildcard deletion,
// directory recursion, process termination or scheduled task is needed.
var retiredDirectory = regexp.MustCompile(`^\.neon-update-[a-f0-9]{32}$`)

func cleanPreviousInstall() {
	exe, e := os.Executable()
	home := os.Getenv("USERPROFILE")
	if e != nil || !filepath.IsAbs(home) {
		return
	}
	dir := filepath.Join(home, ".local", "bin")
	if sameLocalPath(dir, filepath.Dir(exe)) {
		cleanRetired(dir)
	}
}

func cleanRetired(dir string) {
	if !unredirected(dir) {
		return
	}
	names, e := os.ReadDir(dir)
	if e != nil {
		return
	}
	for _, entry := range names {
		if !retiredDirectory.MatchString(entry.Name()) || !entry.IsDir() {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if unredirected(path) && cleanRetiredStage(path) {
			_ = os.Remove(path) // only empty directories
		}
	}
}

func cleanRetiredStage(dir string) bool {
	const receipt = "retired.json"
	root, e := os.OpenRoot(dir)
	if e != nil {
		return false
	}
	defer root.Close()
	info, e := root.Lstat(receipt)
	if e != nil || !info.Mode().IsRegular() || info.Size() > 2048 {
		return false
	}
	data, e := root.ReadFile(receipt)
	var manifest struct {
		Version int
		Files   map[string]string
	}
	if e != nil || json.Unmarshal(data, &manifest) != nil || manifest.Version != 1 || len(manifest.Files) == 0 || len(manifest.Files) > 3 {
		return false
	}
	for name, hash := range manifest.Files {
		switch name {
		case "neon.exe.previous", "Neon Panel.exe.previous", "Neon_THIRD_PARTY_NOTICES.txt.previous":
		default:
			return false
		}
		if !sha256HexPattern.MatchString(hash) {
			return false
		}
	}
	listing, e := os.ReadDir(dir)
	if e != nil {
		return false
	}
	for _, entry := range listing {
		name := entry.Name()
		if name == receipt {
			continue
		}
		expected, ok := manifest.Files[name]
		if !ok || !verifiedPredecessor(root, name, expected) {
			return false
		}
	}
	finished := true
	for _, entry := range listing {
		if entry.Name() != receipt && root.Remove(entry.Name()) != nil {
			finished = false
		}
	}
	return finished && root.Remove(receipt) == nil
}

func verifiedPredecessor(root *os.Root, name, expected string) bool {
	const ceiling = 128 << 20
	st, e := root.Lstat(name)
	if e != nil || !st.Mode().IsRegular() || st.Size() > ceiling {
		return false
	}
	f, e := root.Open(name)
	if e != nil {
		return false
	}
	defer f.Close()
	digest := sha256.New()
	count, e := io.Copy(digest, io.LimitReader(f, ceiling+1))
	return e == nil && count == st.Size() && strings.EqualFold(hex.EncodeToString(digest.Sum(nil)), expected)
}
