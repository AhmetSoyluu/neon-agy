package main

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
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
func (s imageSpec) evaluate(row *imageOpinion) error {
	bad := fmt.Errorf("görsel %d için eksik veya hatalı ölçüt [incomplete_criteria]", row.Index)
	if len(row.Criteria) != len(s.Criteria) || s.PassScore == nil {
		return bad
	}
	ordered := make([]criterionResult, len(s.Criteria))
	passed := true
	for i, name := range s.Criteria {
		found := false
		for _, c := range row.Criteria {
			if c.Name != name {
				continue
			}
			if found || strings.TrimSpace(c.Evidence) == "" {
				return bad
			}
			found = true
			if c.Deductions == nil {
				c.Deductions = []deduction{}
			}
			c.Passed = false
			if c.Status == "not_visible" {
				if c.Score != nil || len(c.Deductions) > 0 {
					return bad
				}
				if c.ToPass == "" {
					c.ToPass = "Ölçütü görünür bir kareyle yeniden değerlendir."
				}
			} else {
				if c.Score == nil || *c.Score < 0 || *c.Score > float64(s.ScoreMax) || c.Status != "" && c.Status != "scored" {
					return bad
				}
				c.Status = "scored"
				if *c.Score < float64(s.ScoreMax) && (len(c.Deductions) == 0 || strings.TrimSpace(c.ToPass) == "") {
					return bad
				}
				total := 0.0
				for _, d := range c.Deductions {
					if d.Amount <= 0 || strings.TrimSpace(d.Where) == "" || strings.TrimSpace(d.Reason) == "" {
						return bad
					}
					total += d.Amount
				}
				if math.Abs(total+*c.Score-float64(s.ScoreMax)) > 0.001 {
					return bad
				}
				c.Passed = *c.Score >= *s.PassScore
			}
			passed = passed && c.Passed
			ordered[i] = c
		}
		if !found {
			return bad
		}
	}
	row.Criteria = ordered
	row.Passed = &passed
	return nil
}
