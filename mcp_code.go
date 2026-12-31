package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Tool arguments, stored job fields and reply fields for coding jobs. Each kind of
// work keeps its own additions, so the shared MCP files stay short.
type codeArgs struct {
	Quick           bool `json:"quick"`
	Undo            bool `json:"undo"`
	DryRun          bool `json:"dry_run"`
	AllowUnverified bool `json:"allow_unverified"`
}

type codeRecord struct {
	// One worker, no planner and no model review.
	Quick bool `json:",omitempty"`
	// Edits in the project that a Git job did not see.
	LeftOut *leftOutEdits `json:",omitempty"`
	// New files that a temporary copy did include.
	Untracked int `json:",omitempty"`
	// A correction starts from this job's saved patch.
	SeedFrom  string `json:",omitempty"`
	SeedDraft bool   `json:",omitempty"`
	SeedState string `json:",omitempty"`
	// Files of that patch that the copy already held. This job's patch builds
	// on them and does not contain them.
	SeedKept []string `json:",omitempty"`
	// Why the saved patch counts as unverified, or why none was saved.
	Draft        string `json:",omitempty"`
	DraftProblem string `json:",omitempty"`
	// Files that neon_apply wrote to the project.
	Applied []string `json:",omitempty"`
	// Set while the tests run, with the new files from before them. After a
	// crash the rest is test output and must not get into the result.
	Checking   bool     `json:",omitempty"`
	CheckFiles []string `json:",omitempty"`
	// Set while a model call waits for quota.
	QuotaUntil int64 `json:",omitempty"`
}

type leftOutEdits struct {
	Modified  int      `json:"modified"`
	Untracked int      `json:"untracked"`
	Files     []string `json:"files,omitempty"`
}

const (
	defaultCodeCalls  = 12
	defaultQuickCalls = 4
)

// acceptCode checks the new arguments of one request and fills the job record.
// The returned value becomes part of the request fingerprint. nil adds nothing.
func (a *App) acceptCode(req *toolArgs, parent *delegation, job *codeRecord) (any, error) {
	if req.Mode != "" {
		if req.Quick {
			return nil, errors.New("quick yalnız kod işi içindir")
		}
		return nil, nil
	}
	if req.Quick && req.Agents != nil && *req.Agents > 1 {
		return nil, errors.New("quick tek uzmanla çalışır, agents değerini vermeyin")
	}
	job.Quick = req.Quick
	if req.PatchOnly {
		if !a.knownRequest(req.RequestID) {
			if req.ID != "" && len(req.Paths) > 0 {
				req.Paths = a.correctionPaths(req.ID, req.Paths)
			}
			// Refuse a scope that is too large before any job exists.
			var known map[string]bool
			var err error
			if req.IncludeUncommitted {
				if known, err = gitCopyNames(a.project); err != nil {
					return nil, err
				}
			}
			plan, err := planCopy(a.project, req.Paths, known)
			if err != nil {
				return nil, err
			}
			if err = plan.tooLarge(); err != nil {
				return nil, err
			}
		}
	} else {
		job.LeftOut = a.leftOut(req.ID)
	}
	if req.Quick {
		return "quick", nil
	}
	return nil, nil
}

func (a *App) knownRequest(key string) bool {
	b, err := a.view()
	if err != nil {
		return false
	}
	for _, t := range b.Tasks {
		if t.Delegate != nil && t.Delegate.Key == key {
			return true
		}
	}
	return false
}

// leftOut counts edits that are not in the commit a Git job starts from.
// It is a warning only. A failed status check must not stop the job.
// A correction starts from its earlier result, so what neon_apply wrote of
// that result is not missing.
func (a *App) leftOut(earlier string) *leftOutEdits {
	raw, err := gitOutput(a.project, "", nil, 4<<20, "status", "--porcelain=v1", "-z", "--untracked-files=normal", "--no-renames")
	if err != nil {
		return nil
	}
	after := map[string]string{}
	if b, e := a.view(); e == nil {
		for range 50 {
			var applied appliedPatch
			if !checkpointID.MatchString(earlier) {
				break
			}
			_ = loadPrivate(a.appliedFile(earlier), &applied)
			for name, hash := range applied.After {
				if _, nearer := after[name]; !nearer {
					after[name] = hash
				}
			}
			t := b.find(earlier)
			if t == nil || t.Delegate == nil {
				break
			}
			earlier = t.Delegate.Parent
		}
	}
	var carried func(name string) bool
	carried = func(name string) bool {
		if strings.HasSuffix(name, "/") {
			below := false
			for n := range after {
				below = below || strings.HasPrefix(n, name)
			}
			if !below {
				return false // one Git call per new folder takes long
			}
			// Git names only the folder when everything in it is new.
			list, e := gitOutput(a.project, "", nil, 4<<20, "--literal-pathspecs", "ls-files", "-z", "--others", "--exclude-standard", "--", name)
			files := strings.Split(strings.TrimSuffix(string(list), "\x00"), "\x00")
			return e == nil && !slices.ContainsFunc(files, func(f string) bool { return strings.HasSuffix(f, "/") || !carried(f) })
		}
		want, ok := after[name]
		if !ok {
			return false
		}
		data, exists, e := readTarget(filepath.Join(a.project, filepath.FromSlash(name)))
		return e == nil && exists == (want != "") && (!exists || contentHash(data) == want)
	}
	var l leftOutEdits
	for row := range strings.SplitSeq(string(raw), "\x00") {
		if len(row) < 4 || carried(row[3:]) {
			continue
		}
		if strings.HasPrefix(row, "??") {
			l.Untracked++
		} else {
			l.Modified++
		}
		if name := row[3:]; len(l.Files) < 10 && !protectedName(name) && publicName(name) {
			l.Files = append(l.Files, name)
		}
	}
	if l.Modified+l.Untracked == 0 {
		return nil
	}
	return &l
}

func (d *delegation) codeFields(res object, t *taskItem) {
	if d.Mode == "review" && d.Report != "" {
		// success only says that a report exists. Show the decision itself.
		var v struct {
			Approved, Complete *bool
			Findings           []json.RawMessage
		}
		if json.Unmarshal([]byte(d.Report), &v) == nil {
			res["approved"] = v.Approved
			if v.Complete != nil {
				res["review_complete"], res["findings_count"] = *v.Complete, len(v.Findings)
			}
		}
	}
	if d.Mode != "" {
		return
	}
	if d.Quick {
		res["quick"] = true
	}
	if delegationFinished(t) {
		res["reviewed"] = t.Phase == "tamamlandı" && !d.Quick
	}
	if d.LeftOut != nil {
		res["uncommitted_not_included"] = d.LeftOut
		res["uncommitted_note"] = "Bu iş son commit üzerinde çalıştı. Kaydedilmemiş düzenlemeler gerekiyorsa include_uncommitted=true ile yeni iş açın."
	}
	if d.Untracked > 0 {
		res["untracked_copied"] = d.Untracked
	}
	if d.PatchOnly && len(d.Paths) > 0 {
		res["paths"] = d.Paths
	}
	if d.SeedState != "" {
		res["seed_state"] = d.SeedState
	}
	if len(d.Applied) > 0 {
		res["applied_files"] = d.Applied
	}
	if d.DraftProblem != "" {
		res["draft_problem"] = d.DraftProblem
		if hasSecret(d.DraftProblem) || emailRE.MatchString(d.DraftProblem) {
			res["draft_problem"] = "Taslak saklanmadı. Ayrıntı yerel panelde."
		}
	}
}

// checkBranch withdraws success when the branch was moved or deleted with Git
// after the job.
func (a *App) checkBranch(res object, t *taskItem) {
	if res["success"] != true || !t.BranchOnly || t.Delegate.PatchOnly {
		return
	}
	tip, err := a.verifiedBranchTip(t)
	if err != nil && !errors.Is(err, errPatchGone) {
		res["success"], res["error"] = false, sanitizeError(err)
		return
	}
	res["commit"] = tip
}

// jobState adds what only the project can tell: which saved patch can still
// be read, whether HEAD moved, and what an unfinished job is waiting for.
func (a *App) jobState(res object, t *taskItem, b *board) {
	d := t.Delegate
	if d == nil {
		return
	}
	if !delegationFinished(t) {
		switch {
		case d.QuotaUntil > time.Now().UnixMilli():
			res["waiting_for"] = "quota"
			res["retry_at"] = time.UnixMilli(d.QuotaUntil).UTC().Format(time.RFC3339)
		case d.Mode == "" && t.Owner == "":
			running, before, exclusive := 0, 0, false
			for i := range b.Tasks {
				o := &b.Tasks[i]
				code := o.Delegate != nil && o.Delegate.Mode == ""
				switch {
				case o.ID == t.ID:
				case o.Owner != "" && code:
					running++
				case o.Owner != "" && o.Delegate == nil:
					exclusive = true
				case code && !delegationFinished(o) && o.ID < t.ID:
					before++
				}
			}
			if exclusive || running >= maxProjectJobs {
				res["waiting_for"] = "queue"
				res["jobs_ahead"] = before
			}
		}
		return
	}
	if d.Mode != "" {
		return
	}
	v, reason, err := a.jobPatch(t)
	switch {
	case err == nil && reason != "":
		res["unverified_patch"] = true
		res["draft_reason"] = reason
		if res["files"] == nil || len(t.Files) == 0 {
			res["files"] = v.Files
		}
		res["next_step"] = "Taslağı neon_task_diff ile okuyun. Düzeltmek için neon_revise, kullanmak için neon_apply allow_unverified=true."
	case err == nil && t.Phase != "tamamlandı":
		// It stopped between saving the checked patch and the end.
		res["patch_available"] = true
		res["next_step"] = "İş son adımda durdu, denetlenmiş yaması kayıtlı. neon_task_diff ile okuyun, neon_apply ile kullanın."
	case err != nil && t.Phase == "tamamlandı" && len(t.Files) > 0:
		res["patch_expired"] = true
		if d.PatchOnly {
			res["patch_available"] = false
		}
	}
	if !d.PatchOnly && d.Head != "" {
		if head, err := gitText(a.project, "rev-parse", "--verify", "HEAD"); err == nil && head != d.Head {
			res["head_moved"] = true
		}
	}
}

func extendCodeTools(tools []object, props map[string]object) []object {
	flag := func(text string) object { return object{"type": "boolean", "description": text} }
	quick := flag("Small, clear job: one worker, no planner and no model review (reviewed:false), one repair. Checks, tests and filters stay. You review the diff. Default budget 4.")
	for _, name := range []string{"neon_delegate", "neon_revise"} {
		props[name]["quick"] = quick
		props[name]["max_calls"].(object)["description"] = fmt.Sprintf("Model call budget including retries, repairs and review. Default %d, with quick %d. Also limited by project settings.", defaultCodeCalls, defaultQuickCalls)
	}
	props["neon_revise"]["max_calls"].(object)["description"] = fmt.Sprintf("Model call budget including retries, repairs and review. Default %d for code, with quick %d, and %d for a follow-up of another job. Also limited by project settings.", defaultCodeCalls, defaultQuickCalls, defaultCalls)
	d := props["neon_delegate"]
	d["paths"] = object{"type": "array", "maxItems": 32, "items": object{"type": "string"}, "description": "Only with patch_only or include_uncommitted: project folders, files or globs to copy for the workers. Required in a big folder (limit 4096 text files, 64 MB). Include the tests and build files the job needs."}
	d["include_uncommitted"] = flag("Git only. Work on a filtered copy of the current files, with uncommitted edits and new files that are not ignored. Returns a patch, no branch.")
	for name, text := range map[string]string{
		"task":       fmt.Sprintf("Goal, constraints, acceptance criteria. No secrets. Up to %d UTF-8 bytes. Workers see only files in the last commit (Git) or the copy (patch_only, include_uncommitted). For more detail name such a text file by its relative path.", maxCodeTask),
		"patch_only": "Non-Git folder: work on a filtered text copy and return a patch (neon_task_diff, neon_apply). Nothing changes in the folder. In a big folder also give paths.",
	} {
		d[name].(object)["description"] = text
	}
	for name, text := range map[string]string{
		"base":       "Commit, branch or tag to compare the working files with. Default HEAD (uncommitted work). HEAD~1 adds the last commit.",
		"before_dir": "Project folder with the old version. Needs after_dir and allow_upload.",
		"after_dir":  "Project folder with the new version",
		"patch_file": "Unified diff file in the project or an approved input folder. Needs allow_upload. Not together with paths.",
		"background": "Start a background job without a request_id",
	} {
		props["neon_review"][name].(object)["description"] = text
	}
	props["neon_task_diff"]["stat_only"].(object)["description"] = "Only file names with added and deleted line counts"
	for i := range tools {
		switch tools[i]["name"] {
		case "neon_review":
			tools[i]["description"] = "Independent code review of the working files, new files included, against base, or of before_dir + after_dir, or of patch_file. Returns approved (null: no decision), complete, findings (file, quote, severity, problem, fix, and line when the quote fits exactly one line) and skipped_by_reason. Never approves while changed text was left unread. With goal alone it answers directly. With request_id, base, paths or max_calls it runs in the background." + waitHint
		case "neon_task_diff":
			tools[i]["description"] = "Read the patch of a coding job. verified:false with draft_reason marks work that did not pass Neon's checks. Start with stat_only, then read one file with file. save stores the unchanged patch as a private file."
		case "neon_resume":
			tools[i]["description"] = "Continue a failed or interrupted job when can_resume is true. Keeps finished workers, verified media slices and spent calls. A question runs again within the rest of its budget. If resume_needs_budget is true, get approval before raising the total. A cancelled job, or a patch_only job that failed after planning, has no resume: use neon_revise on its draft or start a new job." + waitHint
		}
	}
	apply := toolSpec("neon_apply", "Write a finished coding result into the project's working files. Never commits, stages or merges. All files change or none. Handles CRLF and reports conflicts. Read neon_task_diff first. Use dry_run to check, undo to restore the previous content. Applying a correction replaces the earlier result it came from. Check files listed in edited_since_start yourself.", object{
		"id":               object{"type": "string", "description": "Finished Neon coding job"},
		"files":            object{"type": "array", "maxItems": 200, "items": object{"type": "string"}, "description": "Only these files of the patch. Omit for all."},
		"dry_run":          flag("Report conflicts without writing"),
		"undo":             flag("Restore all files of this job as they were before neon_apply. Send no files with it. Refused if a file changed since."),
		"allow_unverified": flag("Also accept the saved draft of a failed job"),
	}, []string{"id"}, false)
	apply["annotations"] = object{"readOnlyHint": false, "destructiveHint": true, "openWorldHint": false, "idempotentHint": false}
	return append(tools, apply)
}

// Saved patches of one job. A draft has its own name, because recovery after
// a crash delivers whatever the verified name holds.
func (a *App) draftFile(id string) string {
	return strings.TrimSuffix(a.patchFile(id), ".bin") + ".draft.bin"
}

func (a *App) dropDraft(t *taskItem) {
	if t.Delegate != nil {
		t.Delegate.Draft, t.Delegate.DraftProblem = "", ""
	}
	_ = os.Remove(a.draftFile(t.ID))
}

// jobPatch returns the saved result. A reason marks it as unverified. A
// verified result removes the draft, so a draft is always the newer one. A
// completed job ignores a draft that was open elsewhere and could not go.
func (a *App) jobPatch(t *taskItem) (verifiedPatch, string, error) {
	var v verifiedPatch
	if t == nil {
		return v, "", errors.New("bu kimlikte bir iş yok. neon_status ile listeleyin")
	}
	if t.Phase != "tamamlandı" && loadPrivate(a.draftFile(t.ID), &v) == nil && len(v.Patch) > 0 {
		reason := "iş tamamlanmadı"
		if t.Delegate != nil && t.Delegate.Draft != "" {
			reason = t.Delegate.Draft
		}
		return v, reason, nil
	}
	v = verifiedPatch{}
	if loadPrivate(a.patchFile(t.ID), &v) == nil && len(v.Patch) > 0 {
		return v, "", nil
	}
	switch {
	case t.Phase == "tamamlandı":
		return v, "", errors.New("bu işin yaması artık kayıtlı değil (süresi dolmuş veya temizlenmiş)")
	case t.Delegate != nil && !delegationFinished(t):
		return v, "", errors.New("iş sürüyor, yama henüz yok. neon_wait ile bekleyin")
	}
	return v, "", fmt.Errorf("bu işte kayıtlı yama yok (durum: %s)", t.Phase)
}

// disabledProject names the enabled folder when the caller stands in a
// subfolder or in another worktree of the same repository. Permission belongs
// to one folder and is not inherited.
func (a *App) disabledProject() error {
	const plain = "bu klasörde önce neon proje mcp ac çalıştırın"
	var near []string
	if root := repository(a.project); root != "" {
		near = append(near, root)
	}
	if common, err := gitText(a.project, "rev-parse", "--path-format=absolute", "--git-common-dir"); err == nil && strings.EqualFold(filepath.Base(common), ".git") {
		near = append(near, canonical(filepath.Dir(common)))
	}
	for _, dir := range near {
		o := *a
		o.project = dir
		if b, err := o.view(); !sameLocalPath(dir, a.project) && err == nil && b.AllowMCP {
			return fmt.Errorf("%s. İzin bu deponun ana klasöründe açık: project=%s kullanın", plain, dir)
		}
	}
	return errors.New(plain)
}
