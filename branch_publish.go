package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Initial delivery, recheck and crash recovery must all respect --dal.
// Rebuild from the verified patch. A worktree can change after review or
// disappear between updating the ref and recording completion.
func (a *App) deliverVerified(id string, branch bool) error {
	if !branch {
		return a.applyVerified(id, false)
	}
	if !checkpointID.MatchString(id) {
		return errors.New("geçersiz görev kimliği")
	}
	var v verifiedPatch
	if e := loadPrivate(a.patchFile(id), &v); e != nil || len(v.Patch) == 0 || len(v.Files) == 0 || len(v.After) != len(v.Files) {
		return errors.New("doğrulanmış dal yaması bulunamadı")
	}
	name, e := a.publishBranch(id, v)
	if e != nil {
		return e
	}
	if e = a.update(id, "Dal oluşturuldu • "+name, func(t *taskItem) { t.Branch = name }); e != nil {
		return e
	}
	fmt.Println("  Neon • Dal oluşturuldu", name, len(v.Files), "dosya")
	return nil
}

// Use an alternate index. Neither a user's staged files nor uncommitted
// working copy can enter a published branch via a checkpoint.
func (a *App) publishBranch(id string, v verifiedPatch) (string, error) {
	name, _, e := validNeonBranch(id)
	if e != nil {
		return "", e
	}
	if v.Base == "" || v.Base != v.Head || len(v.Patch) == 0 {
		return "", errors.New("dalın temiz bir başlangıç commit’i yok. Yeni bir dal görevi başlatın")
	}
	unlock, e := a.guard(checkpointGuard)
	if e != nil {
		return "", e
	}
	defer unlock()
	// The branch of a delegated job grows from the commit it started with.
	// The user may have committed other work since.
	at := "HEAD"
	if b, e := a.view(); e == nil && b.find(id).pinned() {
		at = v.Head
	}
	head, e := gitText(a.project, "rev-parse", "--verify", "--end-of-options", at+"^{commit}")
	if e != nil || head != v.Head {
		return "", errors.New("Git HEAD değişti veya başlangıç commit'i silindi, dal oluşturulmadı")
	}
	index := filepath.Join(a.root, "index-"+runID())
	defer os.Remove(index)
	if _, e = gitIndex(a.project, index, nil, "read-tree", head); e != nil {
		return "", e
	}
	if _, e = gitIndex(a.project, index, v.Patch, "apply", "--cached", "--binary", "--whitespace=nowarn", "-"); e != nil {
		return "", e
	}
	raw, e := gitIndex(a.project, index, nil, "write-tree")
	if e != nil {
		return "", e
	}
	tree := strings.TrimSpace(string(raw))
	ref := "refs/heads/" + name
	if existing, err := gitText(a.project, "show", "-s", "--format=%P %T", ref, "--"); err == nil {
		if existing == head+" "+tree {
			return name, nil
		}
		return "", errors.New("aynı isimde farklı bir dal var. Dal korundu")
	}
	// A commit message may be shared later. Keep prompts local.
	commit, e := gitText(a.project, "commit-tree", tree, "-p", head, "-m", "Neon: "+id)
	if e != nil {
		return "", e
	}
	if _, e = gitText(a.project, "update-ref", ref, commit, ""); e != nil {
		return "", e
	}
	return name, nil
}
