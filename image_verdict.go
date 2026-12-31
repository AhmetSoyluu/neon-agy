package main

import (
	"encoding/json"
	"math"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
)

func localBase(source string) string {
	if u, e := url.Parse(source); e == nil && u.Scheme == "https" {
		return source
	}
	return filepath.Base(source)
}

// imageFields puts the outcome of every picture into the reply, however long
// the report is. File names are joined only here. The report stays anonymous.
func (d *delegation) imageFields(res object, t *taskItem) {
	spec, err := loadImages(d.Source)
	if err != nil {
		return
	}
	groups := spec.groups()
	done := 0
	for _, p := range d.ImageParts {
		if p != nil && p.Done {
			done++
		}
	}
	if t.Phase == "tamamlandı" {
		done = len(groups)
	}
	if len(groups) > 1 {
		res["groups"], res["groups_done"] = len(groups), done
	}
	if d.EarlierCut {
		res["history_truncated"] = true
	}
	var report imageReport
	if d.Report == "" || json.Unmarshal([]byte(d.Report), &report) != nil {
		return
	}
	if len(groups) > 1 && spec.ReferenceIndex == 0 {
		res["note"] = "Görseller gruplar hâlinde ayrı ayrı değerlendirildi. Gruplar birbiriyle karşılaştırılmadı. Ortak ölçü için reference_index verin."
	}
	names := d.inputNames(spec)
	name := func(i int) string {
		if i < 1 || i > len(names) {
			return ""
		}
		return names[i-1]
	}
	if report.Passed != nil {
		res["passed"] = *report.Passed
	}
	if report.PassScore != nil {
		res["pass_score"] = *report.PassScore
	}
	if report.ScoreMax > 0 {
		res["score_max"] = report.ScoreMax
	}
	rows := []object{}
	unread := false
	for _, r := range report.Images {
		row := object{"index": r.Index, "file": name(r.Index)}
		if r.Passed != nil {
			row["passed"] = *r.Passed
		}
		if r.Score != nil {
			row["score"] = *r.Score
		}
		if len(r.Criteria) > 0 {
			scores, failed := object{}, []string{}
			var hidden, odd []string
			for _, c := range r.Criteria {
				if c.Score != nil {
					scores[c.Name] = *c.Score
				}
				if !c.Passed {
					failed = append(failed, c.Name)
				}
				if c.Status == cellNotVisible {
					hidden = append(hidden, c.Name)
				}
				if c.Consistent != nil && !*c.Consistent {
					odd = append(odd, c.Name)
				}
			}
			row["scores"], row["failed"] = scores, failed
			if len(hidden) > 0 {
				row["not_visible"] = hidden
			}
			if len(odd) > 0 {
				row["inconsistent"] = odd
			}
		}
		if r.Status == cellInvalid {
			unread = true
			row["status"], row["missing"] = cellInvalid, r.missing()
			if spec.scored() && !d.Unscored {
				row["passed"] = false
			}
		}
		rows = append(rows, row)
	}
	if report.ScoreMax > 0 || unread {
		res["images"] = rows
	}
	if delta := d.imageDelta(report, name); len(delta) > 0 {
		res["delta"] = delta
	}
	if d.Revised && spec.scored() {
		alone := []string{}
		for i := range spec.Files {
			old := d.Earlier[i+1]
			if old.Score == nil && !slices.ContainsFunc(old.Criteria, func(c criterionResult) bool { return c.Score != nil }) {
				alone = append(alone, name(i+1))
			}
		}
		if len(alone) > 0 {
			res["no_earlier_score"] = alone
		}
	}
}

// imageDelta compares two rounds here. The model never sees or computes it.
func (d *delegation) imageDelta(report imageReport, name func(int) string) []object {
	if len(d.Earlier) == 0 || d.Unscored {
		return nil
	}
	pair := func(before, after *float64) object {
		o := object{}
		if before != nil {
			o["before"] = *before
		}
		if after != nil {
			o["after"] = *after
		}
		if before != nil && after != nil {
			o["change"] = math.Round((*after-*before)*1000) / 1000
		}
		return o
	}
	var list []object
	for _, r := range report.Images {
		old, ok := d.Earlier[r.Index]
		if !ok {
			continue
		}
		row := object{"index": r.Index, "file": name(r.Index)}
		if old.Index != r.Index {
			row["before_index"] = old.Index
		}
		var cells []object
		for _, c := range r.Criteria {
			for _, o := range old.Criteria {
				if strings.EqualFold(o.Name, c.Name) && (o.Score != nil || c.Score != nil) {
					cell := pair(o.Score, c.Score)
					cell["name"] = c.Name
					cells = append(cells, cell)
				}
			}
		}
		switch {
		case len(cells) > 0:
			row["criteria"] = cells
		case len(r.Criteria) == 0 && old.Score != nil && r.Score != nil:
			for k, v := range pair(old.Score, r.Score) {
				row[k] = v
			}
		default:
			continue
		}
		list = append(list, row)
	}
	return list
}
