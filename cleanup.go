package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type cleanupReport struct {
	Swarm, Restore, Previews, Transactions, Checkpoints int
	Bytes                                               int64
}

func (r cleanupReport) Total() int {
	return r.Swarm + r.Restore + r.Previews + r.Transactions + r.Checkpoints
}

func formatBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func (r cleanupReport) Summary() string {
	var parts []string
	if worktrees := r.Swarm + r.Restore; worktrees > 0 {
		parts = append(parts, fmt.Sprintf("%d çalışma alanı", worktrees))
	}
	if r.Transactions > 0 {
		parts = append(parts, fmt.Sprintf("%d yama", r.Transactions))
	}
	if r.Previews > 0 {
		parts = append(parts, fmt.Sprintf("%d önizleme", r.Previews))
	}
	if r.Checkpoints > 0 {
		parts = append(parts, fmt.Sprintf("%d kontrol noktası", r.Checkpoints))
	}
	if len(parts) == 0 {
		return "Temizlenecek öğe yok"
	}
	if r.Bytes > 0 {
		return strings.Join(parts, ", ") + " (" + formatBytes(r.Bytes) + ")"
	}
	return strings.Join(parts, ", ")
}

func dirSize(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		if info, e := d.Info(); e == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total
}

func isRegularDir(path string) (os.FileInfo, bool) {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, false
	}
	if !strings.EqualFold(canonical(path), filepath.Clean(path)) {
		return nil, false
	}
	return info, true
}

func overlapsLive(path string, livePaths []string) bool {
	clean := strings.ToLower(canonical(path))
	sep := string(os.PathSeparator)
	for _, live := range livePaths {
		if live == "" {
			continue
		}
		if clean == live || strings.HasPrefix(clean, live+sep) || strings.HasPrefix(live, clean+sep) {
			return true
		}
	}
	return false
}

// Check whether a git worktree directory belongs to commonDir, belongs to
// another live repository, or is orphaned (no valid repository left).
func singleWorktreeOrigin(dir, commonDir string) (sameRepo, orphaned, otherRepo bool) {
	gitEntry := filepath.Join(dir, ".git")
	info, err := os.Lstat(gitEntry)
	if errors.Is(err, os.ErrNotExist) {
		return false, true, false
	}
	if err != nil {
		return false, false, true
	}
	if got, e := gitText(dir, "rev-parse", "--path-format=absolute", "--git-common-dir"); e == nil && got != "" {
		if commonDir != "" && strings.EqualFold(filepath.Clean(got), filepath.Clean(commonDir)) {
			return true, false, false
		}
		return false, false, true
	}
	if info.Mode().IsRegular() {
		raw, e := os.ReadFile(gitEntry)
		if e == nil {
			line := strings.TrimSpace(string(raw))
			if target, ok := strings.CutPrefix(line, "gitdir:"); ok {
				target = strings.TrimSpace(target)
				if !filepath.IsAbs(target) {
					target = filepath.Join(dir, target)
				}
				if _, statErr := os.Stat(target); errors.Is(statErr, os.ErrNotExist) {
					return false, true, false
				}
			}
		}
	}
	return false, false, true
}

func worktreeOrigin(parent, commonDir string, isSwarm bool) (sameRepo, orphaned bool, subs []string) {
	if !isSwarm {
		same, orph, other := singleWorktreeOrigin(parent, commonDir)
		if other {
			return false, false, nil
		}
		if same {
			return true, false, []string{parent}
		}
		return false, orph, nil
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		return false, false, nil
	}
	seenGit := false
	for _, entry := range entries {
		sub := filepath.Join(parent, entry.Name())
		if _, ok := isRegularDir(sub); !ok {
			return false, false, nil
		}
		same, orph, other := singleWorktreeOrigin(sub, commonDir)
		if other {
			return false, false, nil
		}
		if same {
			seenGit = true
			sameRepo = true
			subs = append(subs, sub)
		} else if !orph {
			return false, false, nil
		}
	}
	if !seenGit {
		return false, true, nil
	}
	return sameRepo, false, subs
}

func (a *App) cleanup(dryRun, all bool) (cleanupReport, error) {
	var rep cleanupReport
	now := time.Now()
	cutoff := now.Add(-7 * 24 * time.Hour)
	previewTempCutoff := now.Add(-1 * time.Hour)

	sessions, _, hubErr := a.liveView()
	var livePaths []string
	if hubErr == nil {
		for _, s := range sessions {
			if s.Project != "" {
				livePaths = append(livePaths, strings.ToLower(canonical(s.Project)))
			}
		}
	}

	// Collect protected workspace IDs across all project boards.
	protectedWS := map[string]bool{}
	completedWS := map[string]bool{}
	studioReadable := true
	studioDir := filepath.Join(a.root, "studio")
	if entries, err := os.ReadDir(studioDir); err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".bin") {
				continue
			}
			var b board
			if loadErr := loadPrivate(filepath.Join(studioDir, e.Name()), &b); loadErr != nil {
				studioReadable = false
				break
			}
			for _, t := range b.Tasks {
				if t.Workspace == "" {
					continue
				}
				ts := t.When
				if t.Finished > 0 {
					ts = t.Finished
				}
				switch {
				case t.Owner != "" || t.Phase == "kesildi":
					protectedWS[t.Workspace] = true
				case t.Phase == "başarısız" && !all && ts > cutoff.UnixMilli():
					protectedWS[t.Workspace] = true
				case slices.Contains([]string{"tamamlandı", "geri alındı", "değişiklik yok", "iptal"}, t.Phase):
					completedWS[t.Workspace] = true
				}
			}
		}
	}

	repo := ""
	if a.project != "" {
		repo = repository(a.project)
	}
	var commonDir, head string
	var commonErr, headErr error
	var curBoard board
	boardOK := false
	if repo != "" {
		commonDir, commonErr = gitText(repo, "rev-parse", "--path-format=absolute", "--git-common-dir")
		head, headErr = gitText(repo, "rev-parse", "HEAD")
		p := *a
		p.project = repo
		var err error
		curBoard, err = p.view()
		boardOK = err == nil
	}

	currentHeadDoneIDs := map[string]bool{}
	if repo != "" && boardOK && headErr == nil {
		// 1. Transactions
		txDir := filepath.Join(a.root, "transactions", projectHash(repo))
		if entries, err := os.ReadDir(txDir); err == nil {
			for _, entry := range entries {
				name := entry.Name()
				if entry.IsDir() || !strings.HasSuffix(name, ".bin") {
					continue
				}
				id := strings.TrimSuffix(name, ".bin")
				if !checkpointID.MatchString(id) {
					continue
				}
				full := filepath.Join(txDir, name)
				info, err := os.Lstat(full)
				if err != nil || !info.Mode().IsRegular() {
					continue
				}
				t := curBoard.find(id)
				keep := false
				if t != nil {
					if t.Owner != "" || t.Phase == "kesildi" {
						keep = true
					} else if t.Phase == "tamamlandı" {
						var v verifiedPatch
						if loadPrivate(full, &v) == nil && v.Head == head {
							keep = true
							currentHeadDoneIDs[id] = true
						}
					}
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
		}

		// 2. Git Checkpoints
		keepRefs := map[string]bool{}
		for _, t := range curBoard.Tasks {
			if t.Checkpoint == "" {
				continue
			}
			if t.Owner != "" || t.Phase == "kesildi" || (t.Phase == "tamamlandı" && currentHeadDoneIDs[t.ID]) {
				keepRefs[t.Checkpoint] = true
			}
		}
		keepCount := 20
		if all {
			keepCount = 5
		}
		if raw, err := gitText(repo, "for-each-ref", "--sort=-refname", "--format=%(refname)", checkpointPrefix); err == nil && raw != "" {
			for i, ref := range strings.Split(raw, "\n") {
				ref = strings.TrimSpace(ref)
				if ref == "" || !strings.HasPrefix(ref, checkpointPrefix) {
					continue
				}
				id := strings.TrimPrefix(ref, checkpointPrefix)
				if i < keepCount || keepRefs[id] {
					continue
				}
				rep.Checkpoints++
				if !dryRun {
					_, _ = gitText(repo, "update-ref", "-d", ref)
				}
			}
		}
	}

	// 3. Swarm and 4. Restore worktrees
	clearedWorkspaces := map[string]bool{}
	if hubErr == nil && studioReadable {
		swarmRoot := filepath.Join(a.root, "swarm")
		if entries, err := os.ReadDir(swarmRoot); err == nil {
			for _, entry := range entries {
				name := entry.Name()
				if !checkpointID.MatchString(name) || protectedWS[name] {
					continue
				}
				dir := filepath.Join(swarmRoot, name)
				info, ok := isRegularDir(dir)
				if !ok || overlapsLive(dir, livePaths) {
					continue
				}
				allowRepo := ""
				if commonErr == nil {
					allowRepo = commonDir
				}
				sameRepo, orphaned, subs := worktreeOrigin(dir, allowRepo, true)
				if !sameRepo && !orphaned {
					continue
				}
				if !all && info.ModTime().After(cutoff) && !orphaned && !completedWS[name] {
					continue
				}
				rep.Swarm++
				rep.Bytes += dirSize(dir)
				if !dryRun {
					for _, sub := range subs {
						if repo != "" {
							_, _ = gitText(repo, "worktree", "remove", "--force", sub)
						}
					}
					_ = os.RemoveAll(dir)
					clearedWorkspaces[name] = true
				}
			}
		}

		restoreRoot := filepath.Join(a.root, "restore")
		if entries, err := os.ReadDir(restoreRoot); err == nil {
			for _, entry := range entries {
				name := entry.Name()
				if !checkpointID.MatchString(name) {
					continue
				}
				dir := filepath.Join(restoreRoot, name)
				info, ok := isRegularDir(dir)
				if !ok || overlapsLive(dir, livePaths) {
					continue
				}
				allowRepo := ""
				if commonErr == nil {
					allowRepo = commonDir
				}
				sameRepo, orphaned, subs := worktreeOrigin(dir, allowRepo, false)
				if !sameRepo && !orphaned {
					continue
				}
				if !all && info.ModTime().After(cutoff) && !orphaned {
					continue
				}
				rep.Restore++
				rep.Bytes += dirSize(dir)
				if !dryRun {
					for _, sub := range subs {
						if repo != "" {
							_, _ = gitText(repo, "worktree", "remove", "--force", sub)
						}
					}
					_ = os.RemoveAll(dir)
				}
			}
		}
		if !dryRun && (rep.Swarm > 0 || rep.Restore > 0) && repo != "" {
			_, _ = gitText(repo, "worktree", "prune")
		}
		if !dryRun && len(clearedWorkspaces) > 0 && repo != "" && boardOK {
			p := *a
			p.project = repo
			_ = p.alter(func(b *board) error {
				for i := range b.Tasks {
					if clearedWorkspaces[b.Tasks[i].Workspace] && b.Tasks[i].Owner == "" && b.Tasks[i].Phase != "kesildi" {
						b.Tasks[i].Workspace = ""
					}
				}
				return nil
			})
		}
	}

	// 5. Previews
	previewsRoot := filepath.Join(a.root, "previews")
	if entries, err := os.ReadDir(previewsRoot); err == nil {
		for _, entry := range entries {
			name := entry.Name()
			if !checkpointID.MatchString(name) {
				continue
			}
			dir := filepath.Join(previewsRoot, name)
			info, ok := isRegularDir(dir)
			if !ok {
				continue
			}
			if !all && info.ModTime().After(cutoff) {
				continue
			}
			rep.Previews++
			rep.Bytes += dirSize(dir)
			if !dryRun {
				_ = os.RemoveAll(dir)
			}
		}
	}
	if entries, err := os.ReadDir(a.root); err == nil {
		for _, entry := range entries {
			name := entry.Name()
			if !strings.HasPrefix(name, "preview-") {
				continue
			}
			dir := filepath.Join(a.root, name)
			info, ok := isRegularDir(dir)
			if !ok || info.ModTime().After(previewTempCutoff) {
				continue
			}
			rep.Previews++
			rep.Bytes += dirSize(dir)
			if !dryRun {
				_ = os.RemoveAll(dir)
			}
		}
	}

	if !dryRun && rep.Total() > 0 && repo != "" {
		p := *a
		p.project = repo
		_ = p.alter(func(b *board) error {
			b.log("temizlik", "Temizlik • "+rep.Summary())
			return nil
		})
	}
	return rep, nil
}

func (a *App) cleanupCommand(args []string) error {
	dryRun, all := false, false
	for _, arg := range args {
		switch arg {
		case "--kuru":
			dryRun = true
		case "--tumu":
			all = true
		default:
			return errors.New("neon temizle [--kuru] [--tumu]")
		}
	}
	rep, err := a.cleanup(dryRun, all)
	if err != nil {
		return err
	}
	if dryRun {
		fmt.Println("  Neon • Önizleme (silinmedi):", rep.Summary())
	} else {
		fmt.Println("  Neon • Temizlik:", rep.Summary())
	}
	return nil
}
