package main

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"time"
)

// jobList returns a compact JSON index of jobs on the board so an agent
// can recover job IDs and states after losing its conversation context.
func (a *App) jobList(b *board, limit int, active bool) (string, error) {
	if limit == 0 {
		limit = 20
	}
	if limit < 1 || limit > 150 {
		return "", errors.New("limit 1–150 aralığında olmalı")
	}

	type row struct {
		ID         string `json:"id"`
		Kind       string `json:"kind"`
		Phase      string `json:"phase"`
		Done       bool   `json:"done"`
		Goal       string `json:"goal,omitempty"`
		GoalHidden bool   `json:"goal_hidden,omitempty"`
		RequestID  string `json:"request_id,omitempty"`
		ParentID   string `json:"parent_id,omitempty"`
		Success    *bool  `json:"success,omitempty"`
		ModelCalls int    `json:"model_calls,omitempty"`
		Requested  string `json:"requested,omitempty"`
		Finished   string `json:"finished,omitempty"`
		TestState  string `json:"test_state,omitempty"`
		Error      string `json:"error,omitempty"`
	}
	type reply struct {
		Jobs       []row `json:"jobs"`
		Shown      int   `json:"shown"`
		Total      int   `json:"total"`
		Unfinished int   `json:"unfinished"`
	}

	var tasks []taskItem
	if b != nil {
		tasks = b.Tasks
	}

	var indices []int
	unfinished := 0
	for i := range tasks {
		t := &tasks[i]
		done := t.Owner == "" && t.Phase != "sırada"
		if t.Delegate != nil {
			done = delegationFinished(t)
		}
		if !done {
			unfinished++
		}
		if active && done {
			continue
		}
		indices = append(indices, i)
	}

	slices.SortFunc(indices, func(i, j int) int {
		if d := cmp.Compare(tasks[j].When, tasks[i].When); d != 0 {
			return d
		}
		return cmp.Compare(j, i)
	})

	// One Git call tells which result branches are still there.
	var branches map[string]bool
	gone := func(name string) bool {
		if branches == nil {
			branches = map[string]bool{}
			refs, err := gitText(a.project, "for-each-ref", "--format=%(refname)", "refs/heads/neon/")
			branches["unknown"] = err != nil
			for ref := range strings.FieldsSeq(refs) {
				branches[strings.TrimPrefix(ref, "refs/heads/")] = true
			}
		}
		return !branches[name] && !branches["unknown"]
	}

	total := len(indices)
	if len(indices) > limit {
		indices = indices[:limit]
	}

	jobs := make([]row, 0, len(indices))
	for _, i := range indices {
		t := &tasks[i]
		d := t.Delegate
		kind := "queue"
		phase := t.Phase
		done := t.Owner == "" && t.Phase != "sırada"
		if d != nil {
			if d.Mode == "" {
				kind = "code"
			} else {
				kind = d.Mode
			}
			if d.Resuming {
				phase = "sürdürülüyor"
			}
			done = delegationFinished(t)
		}

		item := row{
			ID:         t.ID,
			Kind:       kind,
			Phase:      phase,
			Done:       done,
			ModelCalls: t.ModelCalls,
		}

		if d == nil {
			// Queue tasks are entered locally in the panel, so never expose their text.
			item.GoalHidden = true
			if t.When != 0 {
				item.Requested = time.UnixMilli(t.When).UTC().Format(time.RFC3339)
			}
		} else {
			item.RequestID = d.Key
			item.ParentID = d.Parent
			if d.Requested != 0 {
				item.Requested = time.UnixMilli(d.Requested).UTC().Format(time.RFC3339)
			}
			if d.Mode == "" && d.TestState != "" {
				item.TestState = d.TestState
			}
			if hasSecret(t.Task) || emailRE.MatchString(t.Task) || credentialRule(t.Task) != "" {
				item.GoalHidden = true
			} else {
				first, _, _ := strings.Cut(strings.ReplaceAll(strings.TrimSpace(t.Task), "\r\n", "\n"), "\n")
				first, _, _ = strings.Cut(first, "\r")
				item.Goal = short(first, 120)
			}
			if done {
				var ok bool
				switch {
				case d.Mode != "":
					ok = t.Phase == "tamamlandı" && d.Report != ""
				case d.PatchOnly:
					ok = t.Phase == "tamamlandı" && len(t.Files) > 0
				default:
					ok = t.Phase == "tamamlandı" && t.Branch != "" && !t.BranchDeleted && !gone(t.Branch)
				}
				item.Success = &ok
			}
		}

		if t.Finished != 0 {
			item.Finished = time.UnixMilli(t.Finished).UTC().Format(time.RFC3339)
		}
		if t.Error != "" && !hasSecret(t.Error) && !emailRE.MatchString(t.Error) {
			item.Error = short(t.Error, 200)
		}

		jobs = append(jobs, item)
	}

	return marshalReply(reply{
		Jobs:       jobs,
		Shown:      len(jobs),
		Total:      total,
		Unfinished: unfinished,
	})
}
