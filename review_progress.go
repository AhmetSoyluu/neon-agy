package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

// Approvals belong to a single task and an exact review input. The encrypted
// task board stores only the successful prefix, never negative decisions.
type reviewProgress struct {
	Key     string
	Total   int
	Reports []string
}

func reviewKey(values ...any) string {
	h := sha256.New()
	enc := json.NewEncoder(h)
	_ = enc.Encode(currentVersion)
	for _, v := range values {
		_ = enc.Encode(v)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func (a *App) beginReview(goal string, diff []byte, n int) (*reviewProgress, error) {
	if a.flow == nil || a.flow.id == "" || a.flow.qualityKey == "" || n < 2 {
		return nil, nil
	}
	p := &reviewProgress{Key: reviewKey(a.flow.qualityKey, goal, sha256.Sum256(diff), n), Total: n}
	err := a.alter(func(b *board) error {
		t := b.find(a.flow.id)
		if t == nil || t.Owner == "" {
			return errors.New("inceleme görevi artık etkin değil")
		}
		old := t.Review
		if a.flow.reuse && old != nil && old.Key == p.Key && old.Total == n && len(old.Reports) < n {
			p.Reports = slices.Clone(old.Reports)
			if b.NoMemory {
				clear(p.Reports)
			}
			if count := len(p.Reports); count != 0 {
				t.SavedChecks += count
				b.log(t.ID, fmt.Sprintf("%d inceleme bölümü doğrulanmış kayıttan alındı", count))
			}
		}
		t.Review = p
		t.ReviewChunks = p.Total
		t.ApprovedChunks = len(p.Reports)
		return nil
	})
	return p, err
}

func (a *App) saveApproval(p *reviewProgress, report string) error {
	if p == nil {
		return nil
	}
	return a.alter(func(b *board) error {
		t := b.find(a.flow.id)
		if t == nil || t.Owner == "" || t.Review == nil || t.Review.Key != p.Key {
			return errors.New("inceleme bağlamı değişti")
		}
		if b.NoMemory || hasSecret(report) {
			report = ""
		}
		t.Review.Reports = append(t.Review.Reports, short(report, 240))
		t.ApprovedChunks = len(t.Review.Reports)
		t.ReviewChunks = p.Total
		return nil
	})
}

func (a *App) screenApproval(dir string, req mediaRequest) (string, bool, error) {
	raw, e := os.ReadFile(filepath.Join(dir, req.File))
	if e != nil {
		return "", false, e
	}
	key := reviewKey(a.flow.id, a.flow.qualityKey, req, sha256.Sum256(raw))
	reused := false
	e = a.alter(func(b *board) error {
		t := b.find(a.flow.id)
		if t == nil || t.Owner == "" {
			return errors.New("görsel inceleme görevi artık etkin değil")
		}
		if a.flow.reuse && a.flow.qualityKey != "" && t.ScreenChecks[req.File] == key {
			reused = true
			t.SavedChecks++
			b.log(t.ID, "Görsel onayı korundu • "+req.File)
		} else {
			// A failed fresh inspection cannot fall back to an older approval.
			delete(t.ScreenChecks, req.File)
		}
		return nil
	})
	return key, reused, e
}
