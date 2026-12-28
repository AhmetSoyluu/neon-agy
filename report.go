package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type dailyStat struct {
	Day       string `json:"day"`
	Done      int    `json:"done"`
	Failed    int    `json:"failed"`
	Switches  int    `json:"switches"`
	Empty     int    `json:"empty"`
	ElapsedMs int64  `json:"elapsed_ms"`
}

type reportTaskSummary struct {
	Total           int            `json:"total"`
	Queued          int            `json:"queued"`
	Drafts          int            `json:"drafts"`
	Done            int            `json:"done"`
	Failed          int            `json:"failed"`
	Canceled        int            `json:"canceled"`
	Undone          int            `json:"undone"`
	Interrupted     int            `json:"interrupted"`
	Branches        int            `json:"branches"`
	AvgDurationMs   int64          `json:"avg_duration_ms"`
	TotalDurationMs int64          `json:"total_duration_ms"`
	Models          map[string]int `json:"models,omitempty"`
}

type reportRecentItem struct {
	ID         string `json:"id"`
	Task       string `json:"task"`
	Model      string `json:"model,omitempty"`
	Branch     string `json:"branch,omitempty"`
	Files      int    `json:"files"`
	DurationMs int64  `json:"duration_ms,omitempty"`
}

type projectReport struct {
	Version    string             `json:"version"`
	Generated  int64              `json:"generated"`
	Project    string             `json:"project,omitempty"`
	Tasks      reportTaskSummary  `json:"tasks"`
	Daily      []dailyStat        `json:"daily"`
	RecentDone []reportRecentItem `json:"recent_done,omitempty"`
	Markdown   string             `json:"markdown"`
}

func (a *App) statsPath() string {
	return filepath.Join(a.root, "stats.bin")
}

// Keep compact 7-day rolling counters in DPAPI-encrypted storage.
// Never store emails, prompts, file paths or secrets.
func (a *App) recordDailyAt(kind string, elapsedMs int64, now time.Time) {
	if a.root == "" {
		return
	}
	unlock, err := a.guard(statsGuard)
	if err != nil {
		return
	}
	defer unlock()
	var rows []dailyStat
	if loadPrivate(a.statsPath(), &rows) != nil {
		rows = nil
	}
	today := now.Format("2006-01-02")
	cutoff := now.AddDate(0, 0, -6).Format("2006-01-02")
	kept := rows[:0]
	idx := -1
	for _, r := range rows {
		if r.Day < cutoff || len(r.Day) != 10 {
			continue
		}
		if r.Day == today {
			idx = len(kept)
		}
		kept = append(kept, r)
	}
	if idx < 0 {
		idx = len(kept)
		kept = append(kept, dailyStat{Day: today})
	}
	switch kind {
	case "done":
		kept[idx].Done++
		if elapsedMs > 0 {
			kept[idx].ElapsedMs += elapsedMs
		}
	case "failed":
		kept[idx].Failed++
		if elapsedMs > 0 {
			kept[idx].ElapsedMs += elapsedMs
		}
	case "switched":
		kept[idx].Switches++
	case "empty":
		kept[idx].Empty++
	default:
		return
	}
	_ = savePrivate(a.statsPath(), kept)
}

func (a *App) recordDaily(kind string, elapsedMs int64) {
	a.recordDailyAt(kind, elapsedMs, time.Now())
}

func (a *App) readDailyStats(now time.Time) []dailyStat {
	var raw []dailyStat
	if a.root != "" {
		if unlock, err := a.guard(statsGuard); err == nil {
			_ = loadPrivate(a.statsPath(), &raw)
			unlock()
		}
	}
	byDay := map[string]dailyStat{}
	for _, r := range raw {
		byDay[r.Day] = r
	}
	out := make([]dailyStat, 0, 7)
	for offset := -6; offset <= 0; offset++ {
		day := now.AddDate(0, 0, offset).Format("2006-01-02")
		if r, ok := byDay[day]; ok {
			out = append(out, r)
		} else {
			out = append(out, dailyStat{Day: day})
		}
	}
	return out
}

func formatDurationShort(ms int64) string {
	if ms <= 0 {
		return "—"
	}
	sec := max(int64(1), (ms+500)/1000)
	if sec < 60 {
		return fmt.Sprintf("%d sn", sec)
	}
	min := sec / 60
	rem := sec % 60
	if rem == 0 {
		return fmt.Sprintf("%d dk", min)
	}
	return fmt.Sprintf("%d dk %d sn", min, rem)
}

func formatReportMarkdown(rep projectReport) string {
	var b strings.Builder
	title := "Neon Raporu"
	if rep.Project != "" {
		title += " · " + rep.Project
	}
	fmt.Fprintf(&b, "## %s\n\n", title)
	t := rep.Tasks
	fmt.Fprintf(&b, "- **Görev özeti** · %d toplam · %d tamamlandı · %d sırada · %d taslak · %d başarısız · %d dal\n", t.Total, t.Done, t.Queued, t.Drafts, t.Failed, t.Branches)
	if t.AvgDurationMs > 0 {
		fmt.Fprintf(&b, "- **Ortalama süre**: %s (toplam %s)\n", formatDurationShort(t.AvgDurationMs), formatDurationShort(t.TotalDurationMs))
	}
	if len(t.Models) > 0 {
		keys := make([]string, 0, len(t.Models))
		for k := range t.Models {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("`%s` (%d)", k, t.Models[k]))
		}
		fmt.Fprintf(&b, "- **Modeller**: %s\n", strings.Join(parts, ", "))
	}
	weekDone, weekFail, weekSwitch := 0, 0, 0
	for _, d := range rep.Daily {
		weekDone += d.Done
		weekFail += d.Failed
		weekSwitch += d.Switches
	}
	fmt.Fprintf(&b, "- **Son 7 gün**: %d tamamlandı · %d hata · %d hesap geçişi\n", weekDone, weekFail, weekSwitch)
	if len(rep.RecentDone) > 0 {
		b.WriteString("\n### Son Tamamlanan İşler\n")
		for _, item := range rep.RecentDone {
			meta := []string{}
			if item.Files > 0 {
				meta = append(meta, fmt.Sprintf("%d dosya", item.Files))
			}
			if item.Branch != "" {
				meta = append(meta, "`"+item.Branch+"`")
			}
			if item.DurationMs > 0 {
				meta = append(meta, formatDurationShort(item.DurationMs))
			}
			suffix := ""
			if len(meta) > 0 {
				suffix = " (" + strings.Join(meta, " · ") + ")"
			}
			fmt.Fprintf(&b, "- %s%s\n", item.Task, suffix)
		}
	}
	return b.String()
}

func (a *App) buildReport(now time.Time) (projectReport, error) {
	rep := projectReport{
		Version:   currentVersion,
		Generated: now.UnixMilli(),
		Daily:     a.readDailyStats(now),
	}
	if a.project != "" {
		rep.Project = filepath.Base(a.project)
		b, err := a.view()
		if err != nil {
			return rep, err
		}
		models := map[string]int{}
		var durCount int64
		for _, t := range b.Tasks {
			rep.Tasks.Total++
			switch t.Phase {
			case "sırada":
				rep.Tasks.Queued++
			case "taslak":
				rep.Tasks.Drafts++
			case "tamamlandı":
				rep.Tasks.Done++
			case "başarısız":
				rep.Tasks.Failed++
			case "iptal":
				rep.Tasks.Canceled++
			case "geri alındı":
				rep.Tasks.Undone++
			case "kesildi":
				rep.Tasks.Interrupted++
			}
			if t.Branch != "" && !t.BranchDeleted {
				rep.Tasks.Branches++
			}
			if t.Model != "" {
				models[t.Model]++
			}
			if t.Started > 0 && t.Finished >= t.Started {
				rep.Tasks.TotalDurationMs += t.Finished - t.Started
				durCount++
			}
		}
		if durCount > 0 {
			rep.Tasks.AvgDurationMs = rep.Tasks.TotalDurationMs / durCount
		}
		if len(models) > 0 {
			rep.Tasks.Models = models
		}
		for _, t := range slices.Backward(b.Tasks) {
			if t.Phase != "tamamlandı" {
				continue
			}
			var dur int64
			if t.Started > 0 && t.Finished >= t.Started {
				dur = t.Finished - t.Started
			}
			label := short(t.Task, 90)
			if hasSecret(label) {
				label = "Görev " + t.ID
			}
			rep.RecentDone = append(rep.RecentDone, reportRecentItem{
				ID:         t.ID,
				Task:       label,
				Model:      t.Model,
				Branch:     t.Branch,
				Files:      len(t.Files),
				DurationMs: dur,
			})
			if len(rep.RecentDone) >= 6 {
				break
			}
		}
	}
	rep.Markdown = formatReportMarkdown(rep)
	return rep, nil
}

func (a *App) reportCommand(args []string) error {
	mode := "text"
	if len(args) == 1 {
		switch args[0] {
		case "--json":
			mode = "json"
		case "--md":
			mode = "md"
		default:
			return errors.New("neon rapor [--json | --md]")
		}
	} else if len(args) > 1 {
		return errors.New("neon rapor [--json | --md]")
	}
	rep, err := a.buildReport(time.Now())
	if err != nil {
		return err
	}
	switch mode {
	case "json":
		data, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(data))
	case "md":
		fmt.Print(rep.Markdown)
	default:
		title := "Genel"
		if rep.Project != "" {
			title = rep.Project
		}
		fmt.Printf("\n  NEON %s  /  Proje ve 7 günlük rapor (%s)\n\n", rep.Version, title)
		t := rep.Tasks
		fmt.Printf("  Görevler    %d toplam · %d tamamlandı · %d sırada · %d taslak · %d başarısız · %d aktif dal\n", t.Total, t.Done, t.Queued, t.Drafts, t.Failed, t.Branches)
		if t.AvgDurationMs > 0 {
			fmt.Printf("  Süre        Ortalama %s · Toplam %s\n", formatDurationShort(t.AvgDurationMs), formatDurationShort(t.TotalDurationMs))
		}
		fmt.Println("\n  Son 7 gün:")
		for _, d := range rep.Daily {
			fmt.Printf("    %s   tamam: %-3d  hata: %-3d  geçiş: %-3d\n", d.Day, d.Done, d.Failed, d.Switches)
		}
		fmt.Println()
	}
	return nil
}
