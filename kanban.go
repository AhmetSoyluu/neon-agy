package main

import (
	"errors"
	"slices"
	"strings"
	"time"
)

func (a *App) addDraft(text string, agents int, branch bool) error {
	text = strings.TrimSpace(text)
	if agents < 0 || agents > slots || text == "" || len(text) > 6000 || strings.ContainsAny(text, "\x00\x1b") {
		return errors.New("taslak için 1–6000 bayt ve geçerli uzman sayısı gerekli")
	}
	return a.alter(func(b *board) error {
		if b.Blocked {
			return errors.New("otomasyon kapalı")
		}
		if err := b.makeRoom(); err != nil {
			return err
		}
		id := runID()
		b.Tasks = append(b.Tasks, taskItem{ID: id, Task: text, Phase: "taslak", Agents: agents, BranchOnly: branch, When: time.Now().UnixMilli()})
		b.log(id, "Taslak kaydedildi")
		return nil
	})
}

// A drag is committed in one encrypted transaction. Other tasks (including
// active and interrupted jobs) retain both their state and their array slot.
func (a *App) dropReviewedTask(id, from, to, before string, reviewed *taskItem) error {
	if from == "taslak" && to == "sırada" && reviewed == nil {
		return errors.New("önce taslağı inceleyin")
	}
	valid := func(s string) bool { return s == "sırada" || s == "taslak" }
	if !valid(from) || !valid(to) || id == before || !checkpointID.MatchString(id) || before != "" && !checkpointID.MatchString(before) {
		return errors.New("geçersiz taşıma")
	}
	return a.alter(func(b *board) error {
		if b.Blocked {
			return errors.New("otomasyon kapalı")
		}
		moving := b.find(id)
		if moving == nil || moving.Phase != from || moving.Owner != "" || moving.WorkersPending {
			return errors.New("görev değişti. Panoyu yenileyin")
		}
		if reviewed != nil && (moving.Task != reviewed.Task || moving.Agents != reviewed.Agents || moving.BranchOnly != reviewed.BranchOnly) {
			return errors.New("taslak değişti. Yeniden inceleyin")
		}
		var indices []int
		var movable []taskItem
		for i, row := range b.Tasks {
			if row.ID == id {
				indices = append(indices, i)
				continue
			}
			if row.Phase == to && row.Owner == "" && !row.WorkersPending {
				indices = append(indices, i)
				movable = append(movable, row)
			}
		}
		at := len(movable)
		if before != "" {
			at = slices.IndexFunc(movable, func(row taskItem) bool { return row.ID == before })
			if at < 0 {
				return errors.New("hedef görev değişti. Panoyu yenileyin")
			}
		}
		copyItem := *moving
		copyItem.Phase = to
		copyItem.When = time.Now().UnixMilli()
		movable = slices.Insert(movable, at, copyItem)
		for i, index := range indices {
			b.Tasks[index] = movable[i]
		}
		b.log(id, "Panoda taşındı · "+to)
		return nil
	})
}
