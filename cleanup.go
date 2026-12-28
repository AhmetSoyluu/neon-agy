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
	Swarm, Restore, Previews, Transactions, Checkpoints, Steps int
	Bytes                                                      int64
}

func (r cleanupReport) Total() int {
	return r.Swarm + r.Restore + r.Previews + r.Transactions + r.Checkpoints + r.Steps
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
	if r.Steps > 0 {
		parts = append(parts, fmt.Sprintf("%d uzman kaydı", r.Steps))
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
	if !unredirected(path) {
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

// Treat an unverifiable directory as user data. A valid-looking name alone
// does not prove that Neon created the contents or has another copy of them.
func removableCopy(dir, commonDir string, discardEdits bool) bool {
	if commonDir == "" {
		return false
	}
	if _, ok := isRegularDir(dir); !ok {
		return false
	}
	entry, err := os.Lstat(filepath.Join(dir, ".git"))
	if err != nil || !entry.Mode().IsRegular() {
		return false
	}
	info, err := gitText(dir, "rev-parse", "--path-format=absolute", "--git-common-dir", "--absolute-git-dir", "--show-toplevel", "HEAD")
	parts := strings.Split(info, "\n")
	if err != nil || len(parts) != 4 || !sameLocalPath(parts[0], commonDir) || !sameLocalPath(parts[2], dir) {
		return false
	}
	meta := filepath.Clean(parts[1])
	if !sameLocalPath(filepath.Dir(meta), filepath.Join(commonDir, "worktrees")) {
		return false
	}
	if _, err = os.Lstat(filepath.Join(meta, "locked")); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	// Never prune an attached branch or a detached commit with no other ref.
	head, err := os.ReadFile(filepath.Join(meta, "HEAD"))
	if err != nil || strings.TrimSpace(string(head)) != parts[3] {
		return false
	}
	reachable, err := gitText(dir, "for-each-ref", "--count=1", "--contains=HEAD", "--format=%(refname)")
	if err != nil || reachable == "" {
		return false
	}
	if !discardEdits {
		status, err := gitText(dir, "status", "--porcelain", "--ignored", "--untracked-files=normal")
		if err != nil || status != "" {
			return false
		}
	}
	return true
}

func removableSwarm(parent, commonDir string, discardEdits bool) ([]string, bool) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return nil, false
	}
	var dirs []string
	for _, entry := range entries {
		switch entry.Name() {
		case "combined", "agent-1", "agent-2", "agent-3":
		default:
			return nil, false
		}
		dir := filepath.Join(parent, entry.Name())
		if !removableCopy(dir, commonDir, discardEdits) {
			return nil, false
		}
		dirs = append(dirs, dir)
	}
	return dirs, true
}

// Retention includes protected records, even when they are older than the
// newest N. If the protected count exceeds N, keep every protected record.
func trimCheckpoints(repo string, protected map[string]bool, limit int, dry bool) (int, error) {
	raw, err := gitText(repo, "for-each-ref", "--sort=-refname", "--format=%(refname) %(objectname)", checkpointPrefix)
	if err != nil {
		return 0, err
	}
	var candidates []string
	for _, row := range strings.Split(raw, "\n") {
		ref, oid, ok := strings.Cut(strings.TrimSpace(row), " ")
		id, isRef := strings.CutPrefix(ref, checkpointPrefix)
		if !ok || !isRef || !checkpointID.MatchString(id) || oid == "" {
			continue
		}
		if protected[id] {
			limit--
			continue
		}
		candidates = append(candidates, row)
	}
	drop := candidates[min(len(candidates), max(0, limit)):]
	if len(drop) != 0 && !dry {
		// Compare-and-delete the exact object IDs in a single Git transaction.
		var commands strings.Builder
		for _, row := range drop {
			fmt.Fprintln(&commands, "delete", row)
		}
		if _, err := gitCall(repo, []byte(commands.String()), "update-ref", "--stdin"); err != nil {
			return 0, err
		}
	}
	return len(drop), nil
}

func (a *App) cleanup(dryRun, all bool) (cleanupReport, error) {
	if !dryRun {
		releaseQueue, lockErr := a.lockQueue()
		if lockErr != nil {
			return cleanupReport{}, lockErr
		}
		defer releaseQueue()
	}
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
	knownWS := map[string]bool{}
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
				if t.WorkerDir != "" {
					knownWS[t.WorkerDir] = true
					if t.WorkersPending || t.Owner != "" || t.Phase == "kesildi" {
						protectedWS[t.WorkerDir] = true
					} else if t.Phase == "iptal" {
						completedWS[t.WorkerDir] = true
					}
				}
				if t.Workspace == "" {
					continue
				}
				knownWS[t.Workspace] = true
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
	} else if !errors.Is(err, os.ErrNotExist) {
		studioReadable = false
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

		// An unfinished plan is the only copy of already collected workers.
		// A cancelled/removed task can release its private journal.
		stepDir := filepath.Join(a.root, "steps", projectHash(repo))
		if _, ok := isRegularDir(stepDir); ok {
			entries, err := os.ReadDir(stepDir)
			if err != nil {
				return rep, err
			}
			for _, entry := range entries {
				id, ok := strings.CutSuffix(entry.Name(), ".bin")
				if !ok || !checkpointID.MatchString(id) || entry.IsDir() {
					continue
				}
				t := curBoard.find(id)
				if t != nil && (t.WorkersPending || t.Owner != "" || t.Phase == "kesildi") {
					continue
				}
				info, err := entry.Info()
				if err != nil || !info.Mode().IsRegular() {
					continue
				}
				if !dryRun {
					if err = os.Remove(filepath.Join(stepDir, entry.Name())); err != nil {
						return rep, err
					}
				}
				rep.Steps++
				rep.Bytes += info.Size()
			}
		}
		// 2. Git Checkpoints
		keepRefs := map[string]bool{}
		for _, t := range curBoard.Tasks {
			if t.Checkpoint == "" {
				continue
			}
			if t.WorkersPending || t.Owner != "" || t.Phase == "kesildi" || (t.Phase == "tamamlandı" && currentHeadDoneIDs[t.ID]) {
				keepRefs[t.Checkpoint] = true
			}
		}
		keepCount := 20
		if all {
			keepCount = 5
		}
		trimmed, err := trimCheckpoints(repo, keepRefs, keepCount, dryRun)
		if err != nil {
			return rep, err
		}
		rep.Checkpoints = trimmed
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
				if !all && info.ModTime().After(cutoff) && !completedWS[name] {
					continue
				}
				subs, ok := removableSwarm(dir, allowRepo, knownWS[name])
				if !ok {
					continue
				}
				size := dirSize(dir)
				if !dryRun {
					for _, sub := range subs {
						args := []string{"worktree", "remove"}
						if knownWS[name] {
							args = append(args, "--force")
						}
						if _, err := gitText(repo, append(args, sub)...); err != nil {
							return rep, err
						}
					}
					// Remove only an empty container. Never fall back to recursive
					// deletion after Git has refused a worktree removal.
					if err := os.Remove(dir); err != nil {
						return rep, err
					}
					clearedWorkspaces[name] = true
				}
				rep.Swarm++
				rep.Bytes += size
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
				if !all && info.ModTime().After(cutoff) {
					continue
				}
				if !removableCopy(dir, allowRepo, false) {
					continue
				}
				size := dirSize(dir)
				if !dryRun {
					if _, err := gitText(repo, "worktree", "remove", dir); err != nil {
						return rep, err
					}
				}
				rep.Restore++
				rep.Bytes += size
			}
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
