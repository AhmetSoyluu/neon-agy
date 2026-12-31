package main

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	cellInvalid    = "invalid"
	cellNotVisible = "not_visible"
)

type deduction struct {
	Where  string  `json:"where"`
	Amount float64 `json:"amount"`
	Reason string  `json:"reason"`
}
type criterionResult struct {
	Name       string      `json:"name"`
	Score      *float64    `json:"score,omitempty"`
	Status     string      `json:"status"`
	Evidence   string      `json:"evidence"`
	Deductions []deduction `json:"deductions"`
	ToPass     string      `json:"to_pass"`
	Passed     bool        `json:"passed"`
	// Set locally, never taken from the model.
	Consistent *bool  `json:"consistent,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

func (s *imageSpec) validateRubric(count int) error {
	if s.ReferenceIndex < 0 || s.ReferenceIndex > count {
		return errors.New("referans sıra numarası geçersiz")
	}
	if len(s.Criteria) == 0 && s.PassScore == nil {
		return nil
	}
	if s.ScoreMax == 0 {
		s.ScoreMax = 100
	}
	if len(s.Criteria) < 1 || len(s.Criteria) > 12 || s.PassScore == nil || *s.PassScore < 0 || *s.PassScore > float64(s.ScoreMax) {
		return errors.New("1–12 ölçüt ve ölçeğe uygun pass_score gerekli")
	}
	seen := map[string]bool{}
	for i, n := range s.Criteria {
		n = strings.TrimSpace(n)
		k := strings.ToLower(n)
		if n == "" || utf8.RuneCountInString(n) > 64 || strings.IndexFunc(n, unicode.IsControl) >= 0 || credentialRule(n) != "" || seen[k] {
			return errors.New("benzersiz ve güvenli ölçüt adları gerekli")
		}
		seen[k] = true
		s.Criteria[i] = n
	}
	return nil
}

// grade gives the row exactly one cell per criterion. Only a cell without a
// usable score is invalid and worth another question to the model. Wrong sums
// and missing hints keep the score and leave a warning, because pass or fail
// depends on the score alone.
func (s imageSpec) grade(row *imageOpinion) {
	cells := make([]criterionResult, len(s.Criteria))
	for i, name := range s.Criteria {
		cells[i] = s.cell(name, row.Criteria)
	}
	row.Criteria = cells
	row.settle()
}

// settle derives the outcome of a row from its cells.
func (r *imageOpinion) settle() {
	passed := !slices.ContainsFunc(r.Criteria, func(c criterionResult) bool { return !c.Passed })
	r.Passed, r.Status, r.Reason = &passed, "", ""
	if missing := r.missing(); len(missing) > 0 {
		r.Status, r.Reason = cellInvalid, strings.Join(missing, ", ")
	}
}

func (s imageSpec) cell(name string, rows []criterionResult) criterionResult {
	var c criterionResult
	found := false
	for _, r := range rows {
		if !strings.EqualFold(strings.TrimSpace(r.Name), name) {
			continue
		}
		if found && (c.Status != r.Status || (c.Score == nil) != (r.Score == nil) || c.Score != nil && *c.Score != *r.Score) {
			return invalidCell(name, "iki farklı değerlendirme")
		}
		if !found {
			c, found = r, true
		}
	}
	if !found {
		return invalidCell(name, "ölçüt yok")
	}
	c.Name, c.Passed, c.Consistent, c.Reason = name, false, nil, ""
	c.Status = strings.NewReplacer(" ", "_", "-", "_").Replace(strings.ToLower(c.Status))
	if c.Deductions == nil {
		c.Deductions = []deduction{}
	}
	var slips []string
	if strings.TrimSpace(c.Evidence) == "" {
		slips = append(slips, "gözlem yazılmadı")
	}
	if c.Status == cellNotVisible {
		if c.Score != nil || len(c.Deductions) > 0 {
			c.Score = nil
			slips = append(slips, "görünmeyen ölçüte yazılan puan kullanılmadı")
		}
		if c.ToPass == "" {
			c.ToPass = "Ölçütü görünür bir kareyle yeniden değerlendir."
		}
	} else {
		switch {
		case c.Score == nil:
			return invalidCell(name, "puan yok")
		case *c.Score < 0 || *c.Score > float64(s.ScoreMax):
			return invalidCell(name, fmt.Sprintf("puan %s, ölçek 0–%d", secondsText(*c.Score), s.ScoreMax))
		}
		c.Status = "scored"
		c.Passed = s.PassScore != nil && *c.Score >= *s.PassScore
		slips = append(slips, s.slips(c)...)
	}
	if len(slips) > 0 {
		no := false
		c.Consistent, c.Reason = &no, strings.Join(slips, ", ")
	}
	return c
}

func (s imageSpec) slips(c criterionResult) []string {
	lost := float64(s.ScoreMax) - *c.Score
	var slips []string
	total, vague := 0.0, false
	for _, d := range c.Deductions {
		total += d.Amount
		vague = vague || d.Amount <= 0 || strings.TrimSpace(d.Where) == "" || strings.TrimSpace(d.Reason) == ""
	}
	switch {
	case lost > 0 && len(c.Deductions) == 0:
		slips = append(slips, "kesinti açıklanmadı")
	case math.Abs(total-lost) > 0.001:
		slips = append(slips, fmt.Sprintf("kesintilerin toplamı %s, puana göre %s olmalı", secondsText(math.Round(total*1000)/1000), secondsText(math.Round(lost*1000)/1000)))
	}
	if vague {
		slips = append(slips, "kesintinin yeri, nedeni veya miktarı eksik")
	}
	if lost > 0 && strings.TrimSpace(c.ToPass) == "" {
		slips = append(slips, "düzeltme önerisi yok")
	}
	return slips
}

func invalidCell(name, why string) criterionResult {
	return criterionResult{Name: name, Status: cellInvalid, Deductions: []deduction{}, Reason: why}
}

// missing names what still has to be asked for in this row.
func (r imageOpinion) missing() []string {
	var out []string
	for _, c := range r.Criteria {
		if c.Status == cellInvalid {
			out = append(out, c.Name+": "+c.Reason)
		}
	}
	if len(out) == 0 && r.Status == cellInvalid {
		out = append(out, r.Reason)
	}
	return out
}
