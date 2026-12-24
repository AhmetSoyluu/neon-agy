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
