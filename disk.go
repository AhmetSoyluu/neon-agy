package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const diskGuard = statsGuard + 1
const defaultDiskDays = 14

type artifactReport struct {
	Days, Count, Protected int
	Bytes                  int64
}
type artifact struct {
	Dir    string
	Closed time.Time
	Files  map[string]string
}

var scratchName = regexp.MustCompile("^(preview|review|turn)-[0-9]{1,12}$")

func (a *App) artifactPath(dir string) string {
	key := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(dir))))
	return filepath.Join(a.root, "artifacts", fmt.Sprintf("%x.bin", key))
}
func (a *App) ownedFolder(dir string) bool {
	parent, name := filepath.Dir(dir), filepath.Base(dir)
	return sameLocalPath(parent, filepath.Join(a.root, "previews")) && checkpointID.MatchString(name) ||
		sameLocalPath(parent, a.root) && scratchName.MatchString(name)
}
func artifactFile(dir, name string) bool {
	if strings.HasPrefix(filepath.Base(dir), "turn-") {
		return name == "_stop.json" || name == "_status.json"
	}
	if strings.HasPrefix(filepath.Base(dir), "review-") {
		return name == "review.diff" || name == "changes.diff" || name == "review.patch"
	}
	return strings.HasSuffix(name, ".png")
}

// Called only after the creating operation has finished. Work in progress and
// process crashes leave no receipt and are never selected by a scheduled sweep.
func (a *App) trackPreviewOutput(dir string) {
	if _, err := os.Lstat(dir); err != nil || !a.ownedFolder(dir) || !unredirected(dir) {
		return
	}
	entries, e := os.ReadDir(dir)
	if e != nil || len(entries) > 64 {
		return
	}
	m := artifact{Dir: dir, Closed: time.Now(), Files: map[string]string{}}
	for _, f := range entries {
		if !artifactFile(dir, f.Name()) {
			return
		}
		digest, e := payloadDigest(filepath.Join(dir, f.Name()))
		if e != nil {
			return
		}
		m.Files[f.Name()] = digest
	}
	path := a.artifactPath(dir)
	if os.MkdirAll(filepath.Dir(path), 0700) != nil || !unredirected(filepath.Dir(path)) {
		return
	}
	if _, e = os.Lstat(path); !os.IsNotExist(e) {
		return
	}
	_ = savePrivate(path, m)
}

func (a *App) retentionPath() string { return filepath.Join(a.root, "retention.bin") }
func (a *App) retentionDays() (int, error) {
	var days int
	e := loadPrivate(a.retentionPath(), &days)
	if e != nil || days < 0 || days > 365 {
		return 0, errors.New("disk ayarı okunamadı. Otomatik temizlik kapalı")
	}
	return days, nil
}
func (a *App) setRetention(days int) error {
	if days < 0 || days > 365 {
		return errors.New("0 ile 365 arasında gün sayısı girin")
	}
	unlock, e := a.guard(diskGuard)
	if e != nil {
		return e
	}
	defer unlock()
	return savePrivate(a.retentionPath(), days)
}
func (a *App) sweepIfDue() error {
	if _, e := os.Lstat(a.retentionPath()); os.IsNotExist(e) {
		return nil
	}
	unlock, e := a.guard(diskGuard)
	if e != nil {
		return e
	}
	defer unlock()
	days, e := a.retentionDays()
	if e != nil || days == 0 {
		return e
	}
	path := filepath.Join(a.root, "last-sweep.bin")
	var last time.Time
	if e = loadPrivate(path, &last); e != nil || time.Since(last) < 24*time.Hour {
		return e
	}
	if _, e = a.scanOutputs(days, true, false); e != nil {
		return e
	}
	return savePrivate(path, time.Now())
}

func (a *App) diskReport(days int, apply bool) (artifactReport, error) {
	if days < 1 || days > 365 {
		return artifactReport{}, errors.New("1 ile 365 arasında gün sayısı girin")
	}
	unlock, e := a.guard(diskGuard)
	if e != nil {
		return artifactReport{}, e
	}
	defer unlock()
	return a.scanOutputs(days, apply, false)
}
func (a *App) scanOutputs(days int, apply, legacy bool) (artifactReport, error) {
	r := artifactReport{Days: days}
	now := time.Now()
	if !unredirected(a.root) {
		return r, errors.New("Neon klasörü yönlendirilmiş")
	}
	for _, base := range []string{a.root, filepath.Join(a.root, "previews")} {
		if !unredirected(base) {
			continue
		}
		entries, e := os.ReadDir(base)
		if e != nil {
			return r, e
		}
		for _, entry := range entries {
			name := entry.Name()
			dir := filepath.Join(base, name)
			temp := strings.HasPrefix(name, "preview-") && base == a.root
			if !a.ownedFolder(dir) && !(legacy && temp) {
				continue
			}
			stat, ok := isRegularDir(dir)
			if !ok || !unredirected(dir) {
				r.Protected++
				continue
			}
			cutoff := now.Add(-time.Duration(days) * 24 * time.Hour)
			if legacy && temp {
				cutoff = now.Add(-time.Hour)
			}
			m := artifact{}
			path := a.artifactPath(dir)
			st, e := os.Lstat(path)
			if os.IsNotExist(e) && legacy && (temp || base != a.root) && !stat.ModTime().After(cutoff) {
				// v5 only: never recursively delete an unregistered directory.
				if files, err := os.ReadDir(dir); err == nil && len(files) == 0 && (!apply || os.Remove(dir) == nil) {
					r.Count++
					continue
				}
			}
			if e != nil || st.Size() > 32<<10 || !st.Mode().IsRegular() || !unredirected(path) || loadPrivate(path, &m) != nil || m.Dir != dir || m.Closed.IsZero() || m.Closed.After(cutoff) || m.Files == nil {
				r.Protected++
				continue
			}
			before := len(m.Files)
			size, ok := processArtifact(dir, m.Files, apply)
			if apply && !ok && len(m.Files) < before {
				r.Bytes += size
				if e := savePrivate(path, m); e != nil {
					return r, e
				}
			}
			if !ok {
				r.Protected++
				continue
			}
			if apply {
				_ = os.Remove(path)
			}
			r.Count++
			r.Bytes += size
		}
	}
	return r, nil
}

func processArtifact(dir string, files map[string]string, apply bool) (int64, bool) {
	entries, e := os.ReadDir(dir)
	if e != nil || len(entries) != len(files) {
		return 0, false
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return 0, false
	}
	defer root.Close()
	var size int64
	for _, entry := range entries {
		name := entry.Name()
		info, e := entry.Info()
		if e != nil || !artifactFile(dir, name) || !unredirected(filepath.Join(dir, name)) || !verifiedPredecessor(root, name, files[name]) {
			return 0, false
		}
		size += info.Size()
	}
	if apply {
		size = 0
		for _, entry := range entries {
			name := entry.Name()
			info, e := entry.Info()
			if e != nil || !verifiedPredecessor(root, name, files[name]) || root.Remove(name) != nil {
				return size, false
			}
			delete(files, name)
			size += info.Size()
		}
		root.Close()
		if os.Remove(dir) != nil {
			return size, false
		}
	}
	return size, true
}

func (a *App) diskCommand(args []string) error {
	syntax := errors.New("neon disk [--kuru | --json | temizle | sure 0–365]")
	if len(args) == 2 && args[0] == "sure" {
		days, e := strconv.Atoi(args[1])
		if e != nil {
			return syntax
		}
		if e = a.setRetention(days); e != nil {
			return e
		}
		if days == 0 {
			fmt.Println("Otomatik disk temizliği kapalı.")
		} else {
			fmt.Printf("Saklama süresi %d gün.\n", days)
		}
		return nil
	}
	mode := ""
	if len(args) > 1 {
		return syntax
	}
	if len(args) == 1 {
		mode = args[0]
	}
	if mode != "" && mode != "--kuru" && mode != "--json" && mode != "temizle" {
		return syntax
	}
	d, e := a.retentionDays()
	if e != nil {
		return e
	}
	days := d
	if days == 0 {
		days = defaultDiskDays
	}
	r, e := a.diskReport(days, mode == "temizle")
	if e != nil {
		return e
	}
	if mode == "--json" {
		return json.NewEncoder(os.Stdout).Encode(struct {
			artifactReport
			Automatic bool
		}{r, d > 0})
	}
	label := "Aday"
	if mode == "temizle" {
		label = "Temizlendi"
	}
	fmt.Printf("%s • %d gün • %d klasör • %d bayt • %d korundu • otomatik saklama %d gün (0 kapalı)\n", label, r.Days, r.Count, r.Bytes, r.Protected, d)
	return nil
}
