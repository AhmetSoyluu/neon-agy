package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func handoffReadout(n int, left float64, reset time.Time) Account {
	return Account{slot: n, q: Quota{Short: &Bucket{Fraction: &left, Reset: reset.Format(time.RFC3339Nano)}}}
}

func TestHandoffAcrossModelGroupsPreservesIndependentAllowances(t *testing.T) {
	a := boundTestApp(t)
	id := randomConversation()
	writeDummyConversation(t, a, id)
	// The first Gemini slot is blocked. In the next terminal the user
	// chooses a different model group. Only slot 1 has room in that group.
	var turns []string
	until := time.Now().Add(5 * time.Hour)
	empty := map[string]bool{"3:3p": true}
	key := func(n int, model string) string { return fmt.Sprintf("%d:%s", n, group(model)) }
	err := a.execute(Options{Prompt: "sample", Model: "gemini"}, func(n int, o Options) Outcome {
		turns = append(turns, key(n, o.Model))
		if len(turns) > 1 && (o.ID != id || !o.Pending || o.Prompt != resumeMessage) {
			t.Fatal("lost pending conversation", o)
		}
		switch len(turns) {
		case 1:
			empty["1:gemini"] = true
			return Outcome{ID: id, Input: true, Quota: true, Model: "gemini-4-neon-medium"}
		case 2:
			empty["2:3p"] = true
			return Outcome{ID: id, Input: true, Quota: true, Model: "claude-sonnet"}
		case 3:
			return Outcome{ID: id, Finished: true, Model: "claude-sonnet"}
		default:
			t.Fatal("loop")
		}
		return Outcome{}
	}, func(n int, model string) Account {
		if empty[key(n, model)] {
			return handoffReadout(n, 0, until)
		}
		return handoffReadout(n, 1, until)
	})
	if err != nil || !slices.Equal(turns, []string{"1:gemini", "2:gemini", "1:3p"}) {
		t.Fatalf("model groups interfered with each other: %v %v", turns, err)
	}
	_, blocked, e := a.liveView()
	mustApply(t, e)
	if blocked[0][0] == 0 || blocked[0][1] != 0 || blocked[1][0] != 0 || blocked[1][1] == 0 || blocked[2][1] == 0 {
		t.Fatal("cross-group deadline", blocked)
	}
}

func TestHandoffEstimateNeverCreatesFiveHourLockout(t *testing.T) {
	a := boundTestApp(t)
	p := a.accountPool()
	p.remember(2, time.Time{})
	a.markEmpty(2, "gemini", time.Time{})
	_, blocked, e := a.liveView()
	mustApply(t, e)
	d := p.reset[1].Sub(time.UnixMilli(blocked[1][0]))
	if p.known[1] || d > 2*time.Second || d < -2*time.Second || time.Until(p.reset[1]) > 2*time.Minute {
		t.Fatalf("local/shared estimated resets disagree: %s, cooldown %s", d, time.Until(p.reset[1]))
	}
}

func TestHandoffArchiveRestoresReadOnlyModeAndRetryChoice(t *testing.T) {
	a := boundTestApp(t)
	id := randomConversation()
	writeDummyConversation(t, a, id)
	flags := Options{Args: []string{"--sandbox", "--mode", "plan", "--add-dir", "private-folder"}, noRetry: true}
	mustApply(t, a.backup(flags.bookmarkFor(id, "gemini", true, Outcome{}), false))
	mustApply(t, os.Remove(filepath.Join(a.data(1), "conversations", id+".db")))
	o, err := a.recoverOptions(id)
	mustApply(t, err)
	if !o.noRetry || !o.normalPermissions || o.Prompt != "" || !slices.Equal(o.Args, []string{"--sandbox", "--mode", "plan"}) {
		t.Fatal("recovery lost restrictions", o)
	}
}

func TestHandoffCancelDuringInspectionNeverLaunchesNewWork(t *testing.T) {
	a := boundTestApp(t)
	id := randomConversation()
	writeDummyConversation(t, a, id)
	interrupt := make(chan struct{})
	var calls int
	err := a.execute(Options{Model: "gemini", Prompt: "sample", interrupt: interrupt}, func(n int, o Options) Outcome {
		calls++
		if n != 1 {
			t.Fatalf("started slot %d after interruption", n)
		}
		return Outcome{ID: id, Input: true, Quota: true}
	}, func(n int, m string) Account {
		if n == 2 {
			close(interrupt)
		}
		return available(n, m)
	})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatal(err, calls)
	}
	b, e := a.selectBookmark(id)
	if e != nil || !b.Pending {
		t.Fatal("canceled pending work lost", b, e)
	}
}
