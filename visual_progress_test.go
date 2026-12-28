package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestResumeReusesOnlyUnchangedValidatedScreens(t *testing.T) {
	a := gitFixture(t)
	id, e := a.addTaskWithAgents("check layout", 1)
	mustApply(t, e)
	stop, e := a.startJob("auto", "gemini-test")
	mustApply(t, e)
	defer stop()
	mustApply(t, a.update(id, "", func(item *taskItem) { item.Owner = a.job.Key; item.Phase = "Görsel inceleme" }))
	a.flow = &automation{id: id, model: "gemini-test", qualityKey: "first"}
	dir := t.TempDir()
	copySample := func(src, dst string) {
		raw, e := os.ReadFile(filepath.Join("panel", src))
		mustApply(t, e)
		mustApply(t, os.WriteFile(filepath.Join(dir, dst), raw, 0600))
	}
	copySample("neon.png", "masaustu.png")
	copySample("mark.png", "mobil.png")
	calls := map[string]int{}
	check := func(req mediaRequest) (mediaReply, error) {
		calls[req.File]++
		if req.File == "mobil.png" && calls[req.File] == 1 {
			return mediaReply{}, errors.New("interrupted mobile inspection")
		}
		return mediaReply{Read: true, Response: "TAMAM"}, nil
	}
	if _, e = a.reviewScreens(dir, check); e == nil {
		t.Fatal("missing mobile review ignored")
	}
	a.flow.reuse = true
	verify := func(desktop, mobile int) {
		t.Helper()
		issue, e := a.reviewScreens(dir, check)
		if e != nil || issue != "" || calls["masaustu.png"] != desktop || calls["mobil.png"] != mobile {
			t.Fatalf("unexpected calls: %v, %s %v", calls, issue, e)
		}
	}
	verify(1, 2)
	copySample("neon.png", "mobil.png")
	verify(1, 3)
	a.flow.qualityKey = "other"
	verify(2, 4)
	a.flow.reuse = false
	verify(3, 5)
	if _, e := a.reviewScreens(dir, func(mediaRequest) (mediaReply, error) { return mediaReply{Response: "TAMAM"}, nil }); e == nil {
		t.Fatal("approval without reading screenshot")
	}
}
