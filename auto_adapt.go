package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

func (a *App) adaptTask(id string, agent swarmAgent, check func(string) error) error {
	if a.cli != "" {
		end := markSession()
		defer end()
		_ = ensureTray()
	}
	return a.processQueueMode(id, true, true, agent, check)
}

// Only explicitly scoped work can be adapted. A shared build input or a
// code change outside the plan can invalidate all three contracts.
func adaptationChanges(raw []byte, scopes [][]string) ([]string, error) {
	var changes []string
	for p := range strings.SplitSeq(string(raw), "\x00") {
		if p == "" {
			continue
		}
		normalized, e := normalizeScopePath(p)
		if e != nil || !mapAllowed(p) || normalized != strings.ToLower(p) || len(changes) >= 256 {
			return nil, errors.New("uyarlama için değişen dosyalar doğrulanamadı")
		}
		switch path.Base(normalized) {
		case "makefile", "dockerfile", "go.mod", "go.sum", "package.json", "cargo.toml", "requirements.txt", "pyproject.toml", "tsconfig.json", "claude.md", "gemini.md", "agents.md", pageFlowFile:
			return nil, errors.New("proje ayarları değişti, yeni görev başlatın")
		}
		if ext := path.Ext(normalized); ext != ".txt" && ext != ".md" && !slices.ContainsFunc(scopes, func(group []string) bool {
			return slices.ContainsFunc(group, func(s string) bool { return scopesOverlap(s, normalized) })
		}) {
			return nil, errors.New("kapsam dışı kaynak değişti, yeni plan gerekli")
		}
		changes = append(changes, normalized)
	}
	return changes, nil
}

func affectedWorker(task string, step *workerStep, scope, changes []string) bool {
	if len(changes) == 0 {
		return false
	}
	task = strings.ToLower(task)
	patch := bytes.ToLower(step.Patch)
	for _, changed := range changes {
		for _, s := range scope {
			if scopesOverlap(s, changed) || (path.Ext(changed) == ".go" && path.Dir(changed) == path.Dir(s)) {
				return true
			}
		}
		// A peer may explicitly depend on another specialist's changed file.
		leaf := path.Base(changed)
		if strings.Contains(task, leaf) || bytes.Contains(patch, []byte(leaf)) {
			return true
		}
		if ext := path.Ext(leaf); ext != ".txt" && ext != ".md" {
			stem := strings.TrimSuffix(leaf, ext)
			if strings.Contains(task, stem) || bytes.Contains(patch, []byte(stem)) {
				return true
			}
		}
	}
	return false
}

// Replay into a disposable Git index only. Compare both the affected paths
// and the canonical full patch; an offset, a rename, a mode change or an
// unexpected path must not silently change the meaning of the saved result.
func (a *App) validateWorkerPatch(step *workerStep, head string, scope []string) error {
	bad := errors.New("uzman yaması yeni sürümle veya dosya kapsamıyla eşleşmiyor")
	for _, name := range step.Files {
		if !mapAllowed(name) || !matchesScopeDigests(name, scope) {
			return bad
		}
	}
	if bytes.Contains(step.Patch, []byte(" 120000\n")) || bytes.Contains(step.Patch, []byte(" 160000\n")) {
		return bad
	}
	index := filepath.Join(a.root, "index-"+runID())
	defer os.Remove(index)
	defer os.Remove(index + ".lock")
	if _, e := gitIndex(a.project, index, nil, "read-tree", head); e != nil {
		return e
	}
	if _, e := gitIndex(a.project, index, step.Patch, "apply", "--cached", "--binary", "--whitespace=nowarn", "-"); e != nil {
		return bad
	}
	names, e := gitOutput(a.project, index, nil, 1<<20, "diff", "--cached", "--no-renames", "--name-only", "-z", head, "--")
	if e != nil || string(names) != strings.Join(step.Files, "\x00")+"\x00" {
		return bad
	}
	patch, e := gitOutput(a.project, index, nil, 16<<20, "diff", "--cached", "--binary", "--full-index", "--no-ext-diff", "--no-textconv", "--no-renames", head, "--")
	if e != nil || !bytes.Equal(step.Patch, patch) {
		return bad
	}
	return nil
}

// Called while holding the project queue lock. Keep the old journal intact
// until the replacement is durable and linked in one atomic board update.
func (a *App) prepareAdapted(id string) (string, error) {
	old, e := a.readWorkerJournal(id, true)
	if e != nil {
		return "", e
	}
	scopes, digests, e := validatePlanScopes(len(old.Tasks), old.Scopes)
	if e != nil || len(scopes) < 2 || old.Head != old.Base {
		return "", errors.New("yalnız temiz bir commit üzerinde açık dosya kapsamıyla başlayan uzmanlar uyarlanabilir")
	}
	head, e := gitText(a.project, "rev-parse", "--verify", "HEAD")
	if e != nil || head == old.Head {
		return "", errors.New("farklı HEAD gerekli. Aynı sürüm için neon kuyruk surdur kullanın")
	}
	if _, e = gitText(a.project, "merge-base", "--is-ancestor", old.Head, head); e != nil {
		return "", errors.New("yeni HEAD başlangıç commit'inin devamı değil")
	}
	raw, e := gitOutput(a.project, "", nil, 1<<20, "diff", "--no-ext-diff", "--no-textconv", "--no-renames", "--name-only", "-z", old.Head, head, "--")
	if e != nil {
		return "", e
	}
	changes, e := adaptationChanges(raw, scopes)
	if e != nil {
		return "", e
	}
	next := *old
	next.Finished = make([]*workerStep, len(scopes))
	kept := 0
	for i, step := range old.Finished {
		if step == nil || len(step.Patch) == 0 || affectedWorker(old.Tasks[i], step, scopes[i], changes) {
			continue
		}
		if e = a.validateWorkerPatch(step, head, digests[i]); e != nil {
			return "", e
		}
		next.Finished[i] = step
		kept++
	}
	if kept == 0 {
		return "", errors.New("korunabilecek uzman kalmadı, yeni görev başlatın")
	}
	if status, e := gitText(a.project, "status", "--porcelain", "--untracked-files=all"); e != nil || status != "" {
		return "", errors.New("uyarlama için temiz Git çalışma alanı gerekli")
	}
	next.ID = runID()
	next.Branch = true
	next.Checkpoint, next.Base, next.Head, e = a.taskSnapshot(true)
	if e != nil || next.Head != head {
		return "", errors.New("uyarlama sırasında HEAD değişti")
	}
	if e = savePrivate(a.stepFile(next.ID), &next); e != nil {
		return "", e
	}
	e = a.alter(func(b *board) error {
		if b.Blocked || b.Paused || !old.matches(b.find(id)) {
			return errors.New("görev durumu değişti")
		}
		if err := b.makeRoom(); err != nil {
			return err
		}
		prior := b.find(id)
		if !old.matches(prior) {
			return errors.New("ilk görev kaydı bulunamadı")
		}
		if prior.Delegate != nil {
			return errors.New("MCP devri aynı başlangıç commitinde sürdürülmeli")
		}
		if err := budgetError(prior, b); err != nil {
			return err
		}
		item := taskItem{
			ID: next.ID, Task: next.Goal, StartHead: head, Base: head, Checkpoint: next.Checkpoint,
			Agents: len(next.Tasks), Model: next.Model, BranchOnly: true, When: time.Now().UnixMilli(),
			WorkersPending: true, Phase: "kesildi", IssueRef: prior.IssueRef,
			ModelCalls: prior.ModelCalls, CallsByRole: prior.CallsByRole,
		}
		for i, role := range workerRoles(item.Agents) {
			row := specialistRun{Role: role, State: "bekliyor"}
			if step := next.Finished[i]; step != nil {
				row.State = "korundu"
				row.Files = step.Files
				row.DurationMs = step.DurationMs
			}
			item.Specialists = append(item.Specialists, row)
		}
		prior.AdaptedTo, prior.Phase, prior.WorkersPending = next.ID, "iptal", false
		b.Tasks = append(b.Tasks, item)
		b.log(id, "Yeni sürüme aktarıldı • "+next.ID)
		b.log(next.ID, fmt.Sprintf("%s üzerinden %d uzman korundu • ayrı dal", id, kept))
		return nil
	})
	if e != nil {
		_ = os.Remove(a.stepFile(next.ID))
		return "", e
	}
	return next.ID, nil
}
