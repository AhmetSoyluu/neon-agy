package main

import (
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
)

// A handoff can have side effects before a response arrives. Simulate loss
// of the terminal after the continuation has been sent, then reopen the ID.
func TestPendingDispatchDoesNotReplayAfterAbnormalStop(t *testing.T) {
	a := boundTestApp(t)
	a.turnLog = io.Discard
	id := randomConversation()
	writeDummyConversation(t, a, id)
	mustApply(t, a.bookmark(Bookmark{ID: id, Pending: true, Model: "gemini", Confirm: true, Sandbox: true, Plan: true}))
	interrupted := errors.New("terminal ended unexpectedly")
	calls := 0
	e := a.execute(Options{Continue: true, selector: id}, func(n int, o Options) Outcome {
		calls++
		if !o.Pending || o.Prompt != resumeMessage || o.ID != id {
			t.Fatal("missing first continuation")
		}
		afterCrash := Options{Continue: true, selector: id}
		mustApply(t, a.restore(&afterCrash))
		if afterCrash.Prompt != "" || afterCrash.Pending {
			t.Error("in-flight continuation can be sent twice after a hard exit")
		}
		return Outcome{Err: interrupted, ID: id, Tool: true}
	}, available)
	if !errors.Is(e, interrupted) || calls != 1 {
		t.Fatal("unexpected retry", calls, e)
	}
	e = a.execute(Options{Continue: true, selector: id}, func(n int, o Options) Outcome {
		calls++
		if o.Pending || o.Prompt != "" || o.ID != id || !o.normalPermissions || !slices.Contains(o.Args, "--sandbox") || !slices.Contains(o.Args, "plan") {
			t.Fatalf("resubmission or lost restrictions: %+v", o)
		}
		return Outcome{ID: id, Finished: true}
	}, available)
	mustApply(t, e)
	if calls != 2 {
		t.Fatal("ran more than once")
	}
}

func TestExplicitInspectOpensPendingSessionWithoutStartMessage(t *testing.T) {
	a := boundTestApp(t)
	id := randomConversation()
	writeDummyConversation(t, a, id)
	mustApply(t, a.bookmark(Bookmark{ID: id, Pending: true, Model: "claude", Sandbox: true}))
	o, e := options([]string{"devam", id[:8], "--incele"})
	mustApply(t, e)
	mustApply(t, a.restore(&o))
	if o.Pending || o.Prompt != "" || o.ID != id || o.Model != "claude" || !slices.Contains(o.Args, "--sandbox") {
		t.Fatalf("unexpected prompt or lost state %+v", o)
	}
	for _, arg := range o.cliArgs("{}") {
		if arg == "-p" || arg == "-i" || arg == "--incele" || strings.Contains(arg, resumeMessage) {
			t.Fatal("injected prompt", arg)
		}
	}
	for _, args := range [][]string{{"--incele"}, {"devam", "--incele", "-i", "task"}, {"devam", "--incele", "-p", "x"}, {"devam", "--incele", "--incele"}} {
		if _, e := options(args); e == nil {
			t.Fatal("accepted unsafe combination", args)
		}
	}
	normal := Options{Continue: true}
	mustApply(t, a.restore(&normal))
	if normal.Prompt != resumeMessage || !normal.Pending {
		t.Fatal("preview mutated pending bookmark")
	}
}

func TestUncertainQuotaStopReopensForInspection(t *testing.T) {
	a := boundTestApp(t)
	a.turnLog = io.Discard
	id := randomConversation()
	writeDummyConversation(t, a, id)
	e := a.execute(Options{Prompt: "sample"}, func(n int, o Options) Outcome {
		return Outcome{ID: id, Quota: true, Input: true, Tool: true, Err: errors.New("unknown child exit")}
	}, available)
	if e == nil {
		t.Fatal("lost child error")
	}
	again := Options{Continue: true}
	mustApply(t, a.restore(&again))
	if again.ID != id || again.Prompt != "" || again.Pending {
		t.Fatal("ambiguous operation was scheduled twice")
	}
}

func TestInspectionDoesNotConsumePendingConversation(t *testing.T) {
	for _, mode := range []string{"clean", "uncertain", "transient", "stale-quota", "explicit-work"} {
		t.Run(mode, func(t *testing.T) {
			a := boundTestApp(t)
			a.turnLog = io.Discard
			id, latest := randomConversation(), randomConversation()
			writeDummyConversation(t, a, id)
			writeDummyConversation(t, a, latest)
			kept := Bookmark{ID: id, Model: "gemini", Pending: true, Confirm: true, Sandbox: true, Plan: true, NeedsCheck: mode == "uncertain"}
			mustApply(t, a.bookmark(kept))
			mustApply(t, a.bookmark(Bookmark{ID: latest}))
			count := 0
			fault := errors.New("connection closed")
			err := a.execute(Options{Continue: true, selector: id, inspectOnly: true, noWait: true}, func(n int, o Options) Outcome {
				count++
				if o.Pending || o.Prompt != "" || count > 1 {
					return Outcome{Err: errors.New("unexpected inspection dispatch")}
				}
				switch mode {
				case "transient":
					return Outcome{ID: id, Err: fault, Transient: true}
				case "stale-quota":
					return Outcome{ID: id, Quota: true}
				case "explicit-work":
					return Outcome{ID: id, Input: true, Finished: true}
				default:
					return Outcome{ID: id, Finished: true}
				}
			}, available)
			if count != 1 || mode == "transient" && !errors.Is(err, fault) || mode != "transient" && mode != "stale-quota" && err != nil {
				t.Fatalf("unexpected dispatch, calls=%d err=%v", count, err)
			}
			s, e := a.selectBookmark(id)
			mustApply(t, e)
			recent, e := a.selectBookmark("")
			mustApply(t, e)
			if mode == "explicit-work" {
				if s.Pending || s.NeedsCheck || recent.ID != id {
					t.Fatal("finished a new task but left it pending")
				}
			} else if s != kept || recent.ID != latest {
				t.Fatal("opening for inspection changed the pending conversation or selection", s, recent.ID)
			}
		})
	}
}

func TestInspectionHonorsNewQuotaAfterDirectInput(t *testing.T) {
	a := boundTestApp(t)
	a.turnLog = io.Discard
	id := randomConversation()
	writeDummyConversation(t, a, id)
	mustApply(t, a.bookmark(Bookmark{ID: id, Model: "gemini", Pending: true, Plan: true}))
	count := 0
	mustApply(t, a.execute(Options{Continue: true, selector: id, inspectOnly: true}, func(n int, o Options) Outcome {
		count++
		if count == 1 {
			if !o.inspectOnly || o.Prompt != "" || o.Pending {
				t.Fatal("unexpected prompt")
			}
			return Outcome{ID: id, Input: true, Quota: true}
		}
		if count != 2 || n != 2 || o.inspectOnly || !o.Pending || o.Prompt != resumeMessage || o.ID != id {
			t.Fatal("fresh work cannot be resumed correctly")
		}
		return Outcome{ID: id, Finished: true}
	}, available))
	if count != 2 {
		t.Fatal("missed handoff")
	}
}
