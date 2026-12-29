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
	if strings.Contains(s.prompt("grade"), "8.75") {
		t.Fatal("threshold leak")
	}
	data := `{"answer":"sample","passed":true,"images":[{"index":1,"evidence":"portrait","criteria":[{"name":"eyes","score":10,"evidence":"clear","deductions":[]},{"name":"hair","score":8,"evidence":"curl","deductions":[{"where":"edge","reason":"blur","amount":2}],"to_pass":"focus"}]}]}`
	for _, p := range []struct {
		src  string
		pass bool
	}{
		{data, false}, {strings.Replace(data, `"score":10`, `"status":"not_visible"`, 1), false}, {strings.Replace(strings.Replace(data, `"score":8`, `"score":9`, 1), `"amount":2`, `"amount":1`, 1), true}} {
		raw, _, e := s.report(p.src)
		mustApply(t, e)
		var res struct {
			Passed bool
			Images []imageOpinion
		}
		mustApply(t, json.Unmarshal([]byte(raw), &res))
		if res.Passed != p.pass || *res.Images[0].Passed != p.pass {
			t.Fatal(raw)
		}
	}
	if _, _, e := s.report(strings.Replace(data, "hair", "eyes", 1)); e == nil {
		t.Fatal("missing dimension")
	}
}
