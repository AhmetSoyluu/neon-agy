package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// A finished result waits this long for someone to use it, whatever was
// committed meanwhile. The record that undoes an applied patch may be the
// only copy of the old files, so even a full cleanup keeps it as long.
const savedResultTime = 14 * 24 * time.Hour

var savedResultName = regexp.MustCompile(`^(.+?)(\.draft|\.applied)?\.bin$`)

func (a *App) cleanResults(root string, b *board, head string, all, dryRun bool, rep *cleanupReport) map[string]bool {
	current := map[string]bool{}
	dir := filepath.Join(a.root, "transactions", projectHash(root))
	entries, err := os.ReadDir(dir)
	if err != nil || !unredirected(dir) {
		return current
	}
	// A correction that has not finished still reads its prior result.
	needed := map[string]bool{}
	for i := range b.Tasks {
		if t := &b.Tasks[i]; t.Delegate != nil && t.Delegate.SeedFrom != "" && (!delegationFinished(t) || t.Phase == "kesildi") {
			needed[t.Delegate.SeedFrom] = true
		}
	}
	for _, entry := range entries {
		m := savedResultName.FindStringSubmatch(entry.Name())
		if m == nil || entry.IsDir() || !checkpointID.MatchString(m[1]) {
			continue
		}
		full := filepath.Join(dir, entry.Name())
		info, err := os.Lstat(full)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		recent := time.Since(info.ModTime()) < savedResultTime
		t := b.find(m[1])
		keep := needed[m[1]] || t != nil && (t.Owner != "" || t.Phase == "kesildi" || t.Delegate != nil && !delegationFinished(t))
		switch m[2] {
		case ".applied":
			keep = keep || recent
		case ".draft":
			keep = keep || t != nil && recent && !all
		default:
			if t != nil && t.Phase == "tamamlandı" {
				var v verifiedPatch
				if head != "" && loadPrivate(full, &v) == nil && v.Head == head {
					keep = true
					current[m[1]] = true
				}
				// Only a Git project has queue tasks. No HEAD then means that
				// Git failed, and the record may still undo the current state.
				keep = keep || head == "" && t.Delegate == nil
			}
			// A verified patch counts even if its delivery failed.
			keep = keep || t != nil && t.Delegate != nil && recent && !all
		}
		if keep {
			continue
		}
		rep.Transactions++
		rep.Bytes += info.Size()
		if !dryRun {
			_ = os.Remove(full)
		}
	}
	return current
}

// Plain-text exports expire like the encrypted results they were copied from.
// The reply to save=true names the day.
func (a *App) cleanExports(root string, dryRun bool, rep *cleanupReport) {
	dir := filepath.Join(a.root, "exports", projectHash(root))
	entries, err := os.ReadDir(dir)
	if err != nil || !unredirected(dir) {
		return
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || time.Since(info.ModTime()) < savedResultTime {
			continue
		}
		rep.Previews++
		rep.Bytes += info.Size()
		if !dryRun {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}

const (
	workCopyPrefix = "Neon-Patch-"
	workCopyMark   = ".neon-calisma-kopyasi"
)

// newWorkCopy marks its folder, so that a later cleanup can tell a leftover
// of a crashed job from a folder of someone else with a similar name. The mark
// stays open while the job runs. Age alone is no proof: a computer can sleep.
func newWorkCopy() (root string, done func(), err error) {
	if root, err = os.MkdirTemp("", workCopyPrefix); err != nil {
		return "", nil, err
	}
	mark, err := windows.CreateFile(winText(filepath.Join(root, workCopyMark)), windows.GENERIC_WRITE, windows.FILE_SHARE_READ, nil, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		os.RemoveAll(root)
		return "", nil, err
	}
	return root, func() {
		windows.CloseHandle(mark)
		os.RemoveAll(root)
	}, nil
}

// workCopyInUse also says yes when it cannot tell.
func workCopyInUse(dir string) bool {
	h, err := windows.CreateFile(winText(filepath.Join(dir, workCopyMark)), windows.DELETE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return true
	}
	windows.CloseHandle(h)
	return false
}

func cleanWorkCopies(dryRun bool, rep *cleanupReport) error {
	dirs, err := filepath.Glob(filepath.Join(os.TempDir(), workCopyPrefix+"*"))
	if err != nil {
		return err
	}
	for _, dir := range dirs {
		mark, err := os.Lstat(filepath.Join(dir, workCopyMark))
		if err != nil || !mark.Mode().IsRegular() || !unredirected(dir) || time.Since(mark.ModTime()) < 24*time.Hour || workCopyInUse(dir) {
			continue
		}
		size := dirSize(dir)
		if !dryRun {
			if err = os.RemoveAll(dir); err != nil {
				if errors.Is(err, fs.ErrPermission) || strings.Contains(err.Error(), "being used") {
					continue
				}
				return err
			}
		}
		rep.Previews++
		rep.Bytes += size
	}
	return nil
}
