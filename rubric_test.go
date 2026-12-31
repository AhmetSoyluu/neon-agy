package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRubricBlindGrading(t *testing.T) {
	threshold := 8.75
	s := imageSpec{ScoreMax: 10, Files: []imageSource{{}}, Criteria: []string{"eyes", "hair"}, PassScore: &threshold, ReferenceIndex: 1}
	mustApply(t, s.validateRubric(1))
	if strings.Contains(s.prompt("grade", imageTurn{files: []int{0}, want: []int{0}, parts: 1}), "8.75") {
		t.Fatal("threshold leak")
	}
	data := `{"answer":"sample","passed":true,"images":[{"index":1,"evidence":"portrait","criteria":[{"name":"eyes","score":10,"evidence":"clear","deductions":[]},{"name":"hair","score":8,"evidence":"curl","deductions":[{"where":"edge","reason":"blur","amount":2}],"to_pass":"focus"}]}]}`
	for _, p := range []struct {
		src  string
		pass bool
	}{
		{data, false}, {strings.Replace(data, `"score":10`, `"status":"not_visible"`, 1), false}, {strings.Replace(strings.Replace(data, `"score":8`, `"score":9`, 1), `"amount":2`, `"amount":1`, 1), true}} {
		raw, _ := gradeReply(t, s, p.src)
		var res struct {
			Passed bool
			Images []imageOpinion
		}
		mustApply(t, json.Unmarshal([]byte(raw), &res))
		if res.Passed != p.pass || *res.Images[0].Passed != p.pass {
			t.Fatal(raw)
		}
	}
	raw, _ := gradeReply(t, s, strings.Replace(data, "hair", "eyes", 1))
	if !strings.Contains(raw, "hair: ölçüt yok") || !strings.Contains(raw, "eyes: iki farklı değerlendirme") {
		t.Fatal(raw)
	}
}

// A wrong sum or a missing hint must not cost the whole job. The score decides.
func TestRubricSlipsKeepTheScore(t *testing.T) {
	threshold := 8.0
	s := imageSpec{ScoreMax: 10, Files: []imageSource{{}}, Criteria: []string{"eyes"}, PassScore: &threshold}
	reply := func(cell string) string {
		return `{"answer":"a","images":[{"index":1,"evidence":"e","criteria":[` + cell + `]}]}`
	}
	for _, c := range []struct {
		cell, reason, status string
		score                float64
		passed               bool
	}{
		{`{"name":"eyes","score":9,"evidence":"x","deductions":[{"where":"lid","amount":2,"reason":"blur"}],"to_pass":"focus"}`, "toplamı 2, puana göre 1", "scored", 9, true},
		{`{"name":" Eyes ","score":9,"evidence":"x","deductions":[],"to_pass":"focus"}`, "kesinti açıklanmadı", "scored", 9, true},
		{`{"name":"eyes","score":7,"evidence":"x","deductions":[{"where":"lid","amount":3,"reason":"blur"}]}`, "düzeltme önerisi yok", "scored", 7, false},
		{`{"name":"eyes","score":10,"deductions":[]}`, "gözlem yazılmadı", "scored", 10, true},
		{`{"name":"eyes","score":7,"evidence":"x","deductions":[{"where":"","amount":3,"reason":"blur"}],"to_pass":"focus"}`, "yeri, nedeni veya miktarı", "scored", 7, false},
		{`{"name":"eyes","status":"not_visible","score":10,"evidence":"x"}`, "puan kullanılmadı", "not_visible", -1, false},
		{`{"name":"eyes","score":11,"evidence":"x"}`, "ölçek 0–10", "invalid", -1, false},
		{`{"name":"eyes","score":"high","evidence":"x"}`, "puan yok", "invalid", -1, false},
		{`{"name":"eyes","score":[9],"evidence":"x"}`, "puan yok", "invalid", -1, false},
		{`{"name":"eyes","score":"10","evidence":"x","deductions":[]}`, "", "scored", 10, true},
		{`{"name":"eyes","score":9,"evidence":"x","consistent":false,"reason":"made up","passed":false,"deductions":[{"where":"lid","amount":1,"reason":"blur"}],"to_pass":"focus"}`, "", "scored", 9, true},
	} {
		raw, _ := gradeReply(t, s, reply(c.cell))
		var res imageReport
		mustApply(t, json.Unmarshal([]byte(raw), &res))
		cell := res.Images[0].Criteria[0]
		if cell.Status != c.status || cell.Passed != c.passed || *res.Passed != c.passed || !strings.Contains(cell.Reason, c.reason) || (c.reason == "") != (cell.Reason == "") {
			t.Error(c.cell, raw)
		}
		if (cell.Score == nil) != (c.score < 0) || cell.Score != nil && *cell.Score != c.score {
			t.Error("score", raw)
		}
		if warned := cell.Consistent != nil; warned != (c.reason != "" && c.status != "invalid") {
			t.Error("warning", raw)
		}
	}
}
