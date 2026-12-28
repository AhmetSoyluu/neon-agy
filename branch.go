package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type neonBranch struct {
	Name    string `json:"name"`
	ID      string `json:"id"`
	Commit  string `json:"commit"`
	Subject string `json:"subject"`
	When    int64  `json:"when,omitempty"`
	Phase   string `json:"phase,omitempty"`
	Applied bool   `json:"applied,omitempty"`
}

// Accept only strict neon/<checkpointID> branch names or bare <checkpointID>.
// Never allow arbitrary refs, flags or non-neon branches to be applied or deleted.
func validNeonBranch(ref string) (branchName, id string, err error) {
	s := strings.TrimSpace(ref)
	s = strings.TrimPrefix(s, "refs/heads/")
	s = strings.TrimPrefix(s, "neon/")
	if !checkpointID.MatchString(s) {
		return "", "", errors.New("geçersiz Neon dal kimliği (ör. neon/20260101-120000-abcdef1234)")
	}
	return "neon/" + s, s, nil
}

func (a *App) listBranches() ([]neonBranch, error) {
	if repository(a.project) == "" {
		return nil, errors.New("Git projesi gerekli")
	}
	out, err := gitText(a.project, "for-each-ref", "--sort=-committerdate", "--format=%(refname:short)\x1f%(objectname:short)\x1f%(committerdate:unix)\x1f%(subject)", "refs/heads/neon/")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(out) == "" {
		return []neonBranch{}, nil
	}
	b, _ := a.view()
	byBranch := map[string]taskItem{}
	for _, t := range b.Tasks {
		if t.Branch != "" {
			byBranch[t.Branch] = t
		}
	}
	var list []neonBranch
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\x1f", 4)
		if len(parts) < 4 {
			continue
		}
		name, id, e := validNeonBranch(parts[0])
		if e != nil {
			continue
		}
		sec, _ := strconv.ParseInt(strings.TrimSpace(parts[2]), 10, 64)
		item := neonBranch{
			Name:    name,
			ID:      id,
			Commit:  strings.TrimSpace(parts[1]),
			When:    sec * 1000,
			Subject: short(parts[3], 120),
		}
		if t, ok := byBranch[name]; ok {
			item.Phase = t.Phase
			item.Applied = t.BranchApplied
		}
		list = append(list, item)
	}
	return list, nil
}

func (a *App) applyBranch(ref string) (string, error) {
	releaseQueue, lockErr := a.lockQueue()
	if lockErr != nil {
		return "", lockErr
	}
	defer releaseQueue()
	if repository(a.project) == "" {
		return "", errors.New("Git projesi gerekli")
	}
	branchName, id, err := validNeonBranch(ref)
	if err != nil {
		return "", err
	}
	fullRef := "refs/heads/" + branchName
	if _, err = gitText(a.project, "rev-parse", "--verify", fullRef); err != nil {
		return "", errors.New("Neon dalı bulunamadı: " + branchName)
	}
	if cur, e := gitText(a.project, "symbolic-ref", "--short", "-q", "HEAD"); e == nil && strings.EqualFold(cur, branchName) {
		return "", errors.New("zaten bu daldasınız: " + branchName)
	}
	parent, err := gitText(a.project, "rev-parse", "--verify", fullRef+"^")
	if err != nil {
		return "", errors.New("dalın temel commit kaydı bulunamadı")
	}
	rawPaths, err := gitCall(a.project, nil, "diff", "--no-renames", "--name-only", "-z", parent, fullRef, "--")
	if err != nil {
		return "", err
	}
	var files []string
	for _, p := range strings.Split(string(rawPaths), "\x00") {
		if p == "" {
			continue
		}
		if !filepath.IsLocal(p) || sensitive(p) {
			return "", errors.New("dal korumalı veya geçersiz dosya değişikliği içeriyor")
		}
		files = append(files, p)
	}
	merge := *a
	merge.cwd = a.project
	end, err := merge.startJob("merge", "")
	if err != nil {
		return "", err
	}
	defer end()
	merge.progress("merging", "")
	for _, p := range files {
		if err = merge.claimFile(p); err != nil {
			return "", err
		}
	}
	unlock, err := a.guard(checkpointGuard)
	if err != nil {
		return "", err
	}
	defer unlock()
	if lifetime.Err() != nil {
		return "", lifetime.Err()
	}
	dirty, err := gitText(a.project, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return "", err
	}
	if dirty != "" {
		return "", errors.New("çalışma klasöründe kaydedilmemiş değişiklik var. Önce commit veya stash yapın")
	}
	mode := "yama"
	if _, ffErr := gitText(a.project, "merge-base", "--is-ancestor", "HEAD", fullRef); ffErr == nil {
		if _, err = gitText(a.project, "merge", "--ff-only", fullRef); err != nil {
			return "", err
		}
		mode = "ileri-sarma"
	} else {
		patch, e := gitCall(a.project, nil, "diff", "--binary", "--full-index", "--no-ext-diff", "--no-textconv", parent, fullRef, "--")
		if e != nil {
			return "", e
		}
		if len(patch) == 0 {
			return "", errors.New("dalda uygulanacak değişiklik yok")
		}
		if _, e = gitCall(a.project, patch, "apply", "--check", "--binary", "-"); e != nil {
			return "", fmt.Errorf("dal mevcut kodla çakışıyor, elle birleştirin: %w", e)
		}
		if _, e = gitCall(a.project, patch, "apply", "--binary", "-"); e != nil {
			return "", e
		}
	}
	_ = a.alter(func(b *board) error {
		t := b.find(id)
		if t == nil {
			for i := range b.Tasks {
				if b.Tasks[i].Branch == branchName {
					t = &b.Tasks[i]
					break
				}
			}
		}
		if t != nil {
			t.BranchApplied = true
			t.When = time.Now().UnixMilli()
			b.log(t.ID, "Dal uygulandı • "+branchName)
		}
		return nil
	})
	return mode, nil
}

func (a *App) deleteBranch(ref string) (string, error) {
	releaseQueue, lockErr := a.lockQueue()
	if lockErr != nil {
		return "", lockErr
	}
	defer releaseQueue()
	if repository(a.project) == "" {
		return "", errors.New("Git projesi gerekli")
	}
	branchName, id, err := validNeonBranch(ref)
	if err != nil {
		return "", err
	}
	fullRef := "refs/heads/" + branchName
	if _, err = gitText(a.project, "rev-parse", "--verify", fullRef); err != nil {
		return "", errors.New("Neon dalı bulunamadı: " + branchName)
	}
	if cur, e := gitText(a.project, "symbolic-ref", "--short", "-q", "HEAD"); e == nil && strings.EqualFold(cur, branchName) {
		return "", errors.New("etkin olan dal silinemez: " + branchName)
	}
	unlock, err := a.guard(checkpointGuard)
	if err != nil {
		return "", err
	}
	defer unlock()
	if _, err = gitText(a.project, "branch", "-D", "--", branchName); err != nil {
		return "", err
	}
	_ = a.alter(func(b *board) error {
		t := b.find(id)
		if t == nil {
			for i := range b.Tasks {
				if b.Tasks[i].Branch == branchName {
					t = &b.Tasks[i]
					break
				}
			}
		}
		if t != nil {
			t.BranchDeleted = true
			t.When = time.Now().UnixMilli()
			b.log(t.ID, "Dal silindi • "+branchName)
		}
		return nil
	})
	return branchName, nil
}

func (a *App) branchCommand(args []string) error {
	if len(args) == 0 || (len(args) == 1 && args[0] == "liste") {
		branches, err := a.listBranches()
		if err != nil {
			return err
		}
		if len(branches) == 0 {
			fmt.Println("  Neon • Kayıtlı Neon dalı yok.")
			return nil
		}
		for _, br := range branches {
			when := ""
			if br.When > 0 {
				when = time.UnixMilli(br.When).Format("02.01 15:04")
			}
			extra := ""
			if br.Applied {
				extra = " [uygulandı]"
			}
			fmt.Printf("%s  %s  %s  %s%s\n", br.Name, br.Commit, when, br.Subject, extra)
		}
		return nil
	}
	if len(args) == 2 {
		switch args[0] {
		case "uygula":
			mode, err := a.applyBranch(args[1])
			if err != nil {
				return err
			}
			fmt.Printf("  Neon • Dal uygulandı (%s).\n", mode)
			return nil
		case "sil":
			name, err := a.deleteBranch(args[1])
			if err != nil {
				return err
			}
			fmt.Printf("  Neon • Dal silindi: %s\n", name)
			return nil
		}
	}
	return errors.New("neon dal [liste | uygula ID | sil ID]")
}
