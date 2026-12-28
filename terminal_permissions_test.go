package main

import (
	"os"
	"slices"
	"testing"
)

func TestTerminalPermissionPreference(t *testing.T) {
	a := testApp(t)
	check := func(want bool, argv ...string) {
		t.Helper()
		o, err := options(argv)
		if err != nil {
			t.Fatal(err)
		}
		// A new process reads the preference from this Windows user only.
		(&App{root: a.root}).applyTerminalPermissions(&o)
		got := slices.Contains(o.cliArgs(liveSettings()), skipPermissionFlag)
		if got != want {
			t.Fatalf("args %v, skip = %t", argv, got)
		}
	}
	check(false)
	if err := a.permissionCommand([]string{"atla"}); err != nil {
		t.Fatal(err)
	}
	check(true)
	check(true, "devam")
	check(true, "--conversation", testID)
	check(true, "-i", "hello")
	check(false, "-p", "hello")
	check(false, "--onayli")
	check(false, "devam", "--onayli")
	check(true)
	if err := a.permissionCommand([]string{"normal"}); err != nil {
		t.Fatal(err)
	}
	check(false)
	if err := a.permissionCommand([]string{"unknown"}); err == nil {
		t.Fatal("unknown mode accepted")
	}
	if err := os.WriteFile(a.permissionPath(), []byte("unrecognized preference"), 0600); err != nil {
		t.Fatal(err)
	}
	check(false)
}

func TestTerminalPermissionQuotaHandoff(t *testing.T) {
	a := testApp(t)
	if err := a.permissionCommand([]string{"atla"}); err != nil {
		t.Fatal(err)
	}
	o := Options{Model: "gemini", Prompt: "hello"}
	a.applyTerminalPermissions(&o)
	var slots []int
	err := a.execute(o, func(n int, current Options) Outcome {
		slots = append(slots, n)
		args := current.cliArgs(liveSettings())
		index := slices.Index(args, skipPermissionFlag)
		if index < 0 || slices.Contains(args[index+1:], skipPermissionFlag) {
			t.Fatalf("slot %d unexpected permissions %v", n, args)
		}
		if n > 1 && (!current.Pending || current.ID != testID || current.Prompt != resumeMessage) {
			t.Fatalf("lost session for slot %d", n)
		}
		return Outcome{ID: testID, Input: true, Quota: n < 3, Finished: n == 3, Mode: "accept-edits"}
	}, available)
	if err != nil || !slices.Equal(slots, []int{1, 2, 3}) {
		t.Fatal(err, slots)
	}
}

func TestPendingConversationKeepsExplicitSafetyFlags(t *testing.T) {
	for i, cmd := range [][]string{
		{"--onayli", "--sandbox", "--mode", "plan", "--tekrar-yok", "--bekleme", "-i", "example"},
		{"--onayli", "--tekrar-yok", "--bekleme", "-i", "new turn"},
	} {
		a := testApp(t)
		mustApply(t, a.permissionCommand([]string{"atla"}))
		a.cfg.Manual = true
		o, e := options(cmd)
		mustApply(t, e)
		a.applyTerminalPermissions(&o)
		a.cfg.Active = 1
		e = a.execute(o, func(n int, current Options) Outcome {
			r := Outcome{ID: testID, Input: true, Quota: true}
			if i == 1 {
				r.Mode = "plan"
				r.Sandbox = true
			}
			return r
		}, available)
		if e == nil {
			t.Fatal("expected a manual-mode stop")
		}
		for _, selector := range []string{"", testID, testID[:8]} {
			next := Options{Continue: true, selector: selector}
			a.applyTerminalPermissions(&next)
			mustApply(t, a.restore(&next))
			args := next.cliArgs(liveSettings())
			if !next.Pending || next.ID != testID || slices.Contains(args, skipPermissionFlag) || !slices.Contains(args, "--sandbox") || !next.noRetry || !slices.Contains(args, "plan") {
				t.Fatalf("lost safeguards on continue: %v", args)
			}
		}
		// A per-conversation override must not silently alter the default.
		fresh := Options{}
		a.applyTerminalPermissions(&fresh)
		if !slices.Contains(fresh.cliArgs(liveSettings()), skipPermissionFlag) {
			t.Fatal("new terminal inherited restrictions")
		}
	}
}
