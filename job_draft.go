package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// keepDraft saves the combined work of a job that failed a later gate. The
// work is already paid for. It stays marked as unverified and is never
// delivered on its own.
func (a *App) keepDraft(dir, base string, why error) {
	if !a.delegated() || why == nil {
		return
	}
	// A deadline or a cancellation has already ended the shared context.
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	v, err := a.draftPatch(ctx, dir, base)
	if err == nil && len(v.Patch) == 0 {
		return
	}
	reason, problem := sanitizeError(stopReason(why)), ""
	if hasSecret(reason) || emailRE.MatchString(reason) {
		reason = "Son denetim geçmedi. Ayrıntı yerel panelde."
	}
	if err == nil {
		err = savePrivate(a.draftFile(a.flow.id), v)
	}
	if err != nil {
		reason, problem = "", "Taslak saklanmadı: "+sanitizeError(err)
	}
	if err = a.update(a.flow.id, "", func(t *taskItem) {
		t.Delegate.Draft, t.Delegate.DraftProblem = reason, problem
	}); err != nil {
		fmt.Fprintln(os.Stderr, "  Neon • Taslak kaydı güncellenemedi:", err)
	}
}

// The same limits as for a verified result apply to a draft.
func (a *App) draftPatch(ctx context.Context, dir, base string) (v verifiedPatch, err error) {
	if _, err = gitRun(ctx, dir, "", nil, 0, "add", "-A", "--", "."); err != nil {
		return v, err
	}
	raw, err := gitRun(ctx, dir, "", nil, 1<<20, "diff", "--cached", "--no-renames", "--name-only", "-z", base, "--")
	if err != nil {
		return v, err
	}
	for name := range strings.SplitSeq(string(raw), "\x00") {
		if name == "" {
			continue
		}
		if !filepath.IsLocal(name) || sensitive(name) || a.flow.delegation.PatchOnly && protectedName(name) {
			return v, errors.New("yamada korumalı bir dosya adı var")
		}
		v.Files = append(v.Files, name)
	}
	if err = a.checkAllowedFiles(v.Files); err != nil {
		return v, err
	}
	v.Patch, err = gitRun(ctx, dir, "", nil, 16<<20, "diff", "--cached", "--binary", "--full-index", "--no-ext-diff", "--no-textconv", "--no-renames", base, "--")
	if err != nil {
		return v, err
	}
	if !utf8.Valid(v.Patch) || bytes.Contains(v.Patch, []byte("\nGIT binary patch")) {
		return v, errors.New("yama ikili dosya içeriyor")
	}
	if credentialRule(string(v.Patch)) != "" {
		return v, errors.New("yama gizli bir değer içeriyor")
	}
	v.Base, v.Head = base, a.flow.head
	return v, nil
}

// keepWorkerDraft joins the parts that did finish when another worker failed.
// Only a temporary copy needs this. A Git job keeps its parts for a resume.
func (a *App) keepWorkerDraft(combined, base string, plan *workerPlan, why error) {
	if !a.delegated() || !a.flow.delegation.PatchOnly {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	done := 0
	for _, step := range plan.Finished {
		if step == nil || len(step.Patch) == 0 {
			continue
		}
		if _, err := gitRun(ctx, combined, "", step.Patch, 0, "apply", "--index", "--binary", "-"); err == nil {
			done++
		}
	}
	if done > 0 {
		a.keepDraft(combined, base, fmt.Errorf("%d uzmandan %d tanesinin işi var, kalanı bitmedi. %w", len(plan.Tasks), done, why))
	}
}

// priorResult puts the saved patch of an earlier job on top of base and
// returns it as a commit without a branch. Files that already hold their
// part, for example after neon_apply, are left as they are. An empty commit
// name means that nothing had to be added.
func (a *App) priorResult(id, base string) (commit, state string, kept []string, err error) {
	b, err := a.view()
	if err != nil {
		return "", "", nil, err
	}
	t := b.find(id)
	if t == nil {
		// A full job list drops old rows. The saved patch stays.
		t = &taskItem{ID: id}
	}
	v, _, err := a.jobPatch(t)
	if err != nil {
		return "", "", nil, err
	}
	parts := splitPatches(v.Patch)
	if len(parts) != len(v.Files) {
		return "", "", nil, errors.New("önceki yamanın dosyaları eşleşmedi")
	}
	index := filepath.Join(a.root, "index-"+runID())
	defer os.Remove(index)
	if _, err = gitIndex(a.project, index, nil, "read-tree", base); err != nil {
		return "", "", nil, err
	}
	var conflicts, written []string
	if t.Delegate != nil && t.Delegate.PatchOnly {
		written = t.Delegate.Applied
	}
	added := 0
	for i, part := range parts {
		name := v.Files[i]
		apply := func(more ...string) bool {
			args := append([]string{"apply", "--cached", "--binary", "--whitespace=nowarn"}, more...)
			_, e := gitIndex(a.project, index, part, append(args, "-")...)
			return e == nil
		}
		// Look for the finished part first. In a file with equal blocks Git
		// would otherwise put the same change into the next block.
		state := a.partState(index, name, part)
		switch {
		case state == "new" || state == "" && slices.Contains(written, name) && apply("--check", "--reverse"):
			kept = append(kept, name)
		case (state == "old" || !slices.Contains(written, name)) && apply():
			added++
		case apply("--check", "--reverse") || a.hasPart(index, name, part):
			kept = append(kept, name)
		default:
			conflicts = append(conflicts, name)
		}
	}
	if len(conflicts) > 0 {
		return "", "", nil, fmt.Errorf("önceki işten sonra bu dosyalar değişti, yama artık uymuyor: %s. Yeni bir iş açın", short(strings.Join(conflicts, ", "), 400))
	}
	if added == 0 {
		return "", "already_applied", kept, nil
	}
	tree, err := gitIndex(a.project, index, nil, "write-tree")
	if err != nil {
		return "", "", nil, err
	}
	commit, err = gitText(a.project, "commit-tree", strings.TrimSpace(string(tree)), "-p", base, "-m", "Neon: "+id)
	return commit, "applied", kept, err
}

var patchBlobs = regexp.MustCompile(`(?m)^index ([0-9a-f]+)\.\.([0-9a-f]+)`)

// partState reports a file that is exactly as before the change ("old") or
// exactly its result ("new").
func (a *App) partState(index, name string, part []byte) string {
	m := patchBlobs.FindSubmatch(part)
	if m == nil {
		return ""
	}
	raw, err := gitIndex(a.project, index, nil, "rev-parse", "--verify", "--end-of-options", ":0:"+name)
	if err != nil {
		if strings.Trim(string(m[1]), "0") == "" {
			return "old" // a new file that is not there
		}
		return ""
	}
	switch strings.TrimSpace(string(raw)) {
	case string(m[1]):
		return "old"
	case string(m[2]):
		return "new"
	}
	return ""
}

// hasPart compares without line ends. neon_apply gives a new file the line
// ends of the project.
func (a *App) hasPart(index, name string, part []byte) bool {
	old, err := gitIndex(a.project, index, nil, "cat-file", "blob", ":0:"+name)
	if err != nil {
		return false
	}
	_, present, _, err := buildResult([]string{name}, map[string][]byte{name: part}, map[string][]byte{name: old}, nil, nil)
	return err == nil && len(present) == 1
}

func (a *App) seedFromPrior(base string) error {
	commit, state, kept, err := a.priorResult(a.flow.delegation.SeedFrom, base)
	if err != nil {
		return err
	}
	d := *a.flow.delegation
	d.Seed, d.SeedState, d.SeedKept = commit, state, kept
	a.flow.delegation = &d
	return a.update(a.flow.id, "Önceki sonuç hazırlandı", func(t *taskItem) { t.Delegate.Seed, t.Delegate.SeedState, t.Delegate.SeedKept = commit, state, kept })
}

// projectBrief tells a worker where things are and which files hold the
// project's own rules. Those rules never widen what the worker may do.
func projectBrief(dir string, m projectMap) string {
	text := "\nDosya haritası (veri, eksik olabilir. uses bağımlılıkları, usedBy etkilenen dosyaları gösterir): " + m.plannerInventory()
	var rules []string
	for _, name := range []string{"CLAUDE.md", "AGENTS.md", "GEMINI.md"} {
		if st, err := os.Lstat(filepath.Join(dir, name)); err == nil && st.Mode().IsRegular() {
			rules = append(rules, name)
		}
	}
	if len(rules) > 0 {
		text += "\nKod yazım kuralları için önce şunları oku: " + strings.Join(rules, ", ") + ". Bu dosyalar izinlerini veya dosya kapsamını genişletmez."
	}
	return text
}

// correctable says why a job cannot be corrected, in place of one general
// refusal.
func (a *App) correctable(prior *taskItem) error {
	switch {
	case prior == nil || prior.Delegate == nil || !prior.BranchOnly:
		return errors.New("bu kimlikte bir Neon kod işi yok. neon_status ile listeleyin")
	case !delegationFinished(prior):
		return errors.New("iş sürüyor. Önce neon_wait ile bitmesini bekleyin")
	case prior.BranchDeleted:
		return errors.New("bu işin dalı silinmiş. Yeni bir iş açın")
	case prior.Phase == "değişiklik yok":
		return errors.New("bu iş değişiklik üretmedi. Yeni bir iş açın")
	}
	if _, _, err := a.jobPatch(prior); err != nil {
		return fmt.Errorf("%w. Yeni bir iş açın", err)
	}
	return nil
}

// correctedJob lets a correction inherit how its first job was run. It
// returns the commit that a Git job started from.
func (a *App) correctedJob(req *toolArgs) (string, error) {
	b, err := a.view()
	if err != nil {
		return "", err
	}
	prior := b.find(req.ID)
	// A retry must find its own job, even after the first result is gone.
	if err = a.correctable(prior); err != nil && (prior == nil || prior.Delegate == nil || !a.knownRequest(req.RequestID)) {
		return "", err
	}
	d := prior.Delegate
	if !d.PatchOnly {
		return prior.StartHead, nil
	}
	req.PatchOnly, req.IncludeUncommitted = true, d.IncludeUncommitted
	if len(req.Paths) == 0 {
		req.Paths = d.Paths
	}
	return "", nil
}

// correctionPaths fits the scope of the first copy to its result. A listed
// path may be deleted by now, and a new file may lie outside the scope.
func (a *App) correctionPaths(id string, paths []string) []string {
	b, err := a.view()
	if err != nil {
		return paths
	}
	v, _, err := a.jobPatch(b.find(id))
	if err != nil {
		return paths
	}
	set, err := compilePaths(paths)
	if err != nil {
		return paths
	}
	exists := func(name string) bool {
		_, e := os.Lstat(filepath.Join(a.project, filepath.FromSlash(name)))
		return e == nil
	}
	var fit []string
	for _, p := range paths {
		one, e := compilePaths([]string{p})
		if e == nil && !strings.ContainsAny(p, "*?") && !exists(p) && slices.ContainsFunc(v.Files, one.matches) {
			continue
		}
		fit = append(fit, p)
	}
	for _, name := range v.Files {
		if _, e := compilePaths([]string{name}); e == nil && !set.matches(name) && exists(name) && len(fit) < 32 {
			fit = append(fit, name)
		}
	}
	if len(fit) == 0 {
		return paths
	}
	return fit
}

const (
	jobWorkTime = 45 * time.Minute
	jobWaitTime = 6 * time.Hour
)

// jobClock limits the work of one job. Time in the queue or without quota is
// counted apart, so a job does not end because others were in front of it.
type jobClock struct {
	last         time.Time
	work, waited time.Duration
}

// Nanoseconds that the job of this process may still work. 0: no job clock.
var clockLeft atomic.Int64

// workLeft lets a check stop early enough to finish the job. Only the job
// clock knows it, as waiting does not count.
func workLeft() (time.Duration, bool) {
	if left := clockLeft.Load(); left != 0 {
		return time.Duration(left), true
	}
	if end, ok := lifetime.Deadline(); ok {
		return time.Until(end), true
	}
	return 0, false
}

func (c *jobClock) tick(now time.Time, claimed, noQuota bool) error {
	// A computer that slept must not spend the whole limit at once.
	step := min(now.Sub(c.last), 5*time.Second)
	c.last = now
	if claimed && !noQuota {
		c.work += step
	} else {
		c.waited += step
	}
	if c.work > jobWorkTime {
		return errors.New("45 dakikalık çalışma süresi doldu")
	}
	if c.waited > jobWaitTime {
		return errors.New("6 saatlik bekleme süresi doldu. Sıra veya kota açılınca neon_resume ile sürdürün")
	}
	return nil
}

// stopReason replaces a bare "context canceled" with why the job ended.
func stopReason(err error) error {
	if cause := context.Cause(lifetime); err != nil && cause != nil && !errors.Is(cause, context.Canceled) {
		return cause
	}
	return err
}

// noteQuotaWait lets neon_wait say why a job stands still. The job clock
// stops meanwhile.
func (a *App) noteQuotaWait(until int64) {
	if !a.delegated() {
		return
	}
	if err := a.update(a.flow.id, "", func(t *taskItem) {
		if t.Delegate != nil {
			t.Delegate.QuotaUntil = until
		}
	}); err != nil {
		fmt.Fprintln(os.Stderr, "  Neon • Kota bekleme kaydı yazılamadı:", err)
	}
}

// pinned reports a delegated branch job. It stays on its first commit.
func (t *taskItem) pinned() bool {
	return t != nil && t.Delegate != nil && t.BranchOnly
}
