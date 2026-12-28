package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// A private headless browser may return after writing the PNG but before
// its helper releases an exclusively opened metrics file. Reproduce the
// Windows handle lifetime using only child copies of this test executable.
func TestDisposablePreviewPeer(t *testing.T) {
	mode := os.Args[len(os.Args)-1]
	if mode != "preview-fixture-browser" && mode != "preview-fixture-helper" {
		t.Skip("child helper")
	}
	if _, err := os.Stat("neon-fixture-only"); err != nil {
		t.Fatal(err)
	}
	waitFor := func(file string, wait time.Duration) bool {
		until := time.Now().Add(wait)
		for time.Now().Before(until) {
			if _, err := os.Stat(file); err == nil {
				return true
			}
			time.Sleep(30 * time.Millisecond)
		}
		return false
	}
	if mode == "preview-fixture-helper" {
		file, err := os.OpenFile("CrashpadMetrics-active.pma", os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		mustApply(t, err)
		defer file.Close()
		mustApply(t, os.WriteFile("helper-ready", []byte("1"), 0600))
		waitFor("allow-close", 40*time.Second)
		return
	}
	if !waitFor("tracked", 20*time.Second) {
		t.Fatal("browser not attached")
	}
	exe, err := os.Executable()
	mustApply(t, err)
	child := exec.Command(exe, "-test.run=^TestDisposablePreviewPeer$", "--", "preview-fixture-helper")
	hideConsole(child)
	mustApply(t, child.Start())
	mustApply(t, child.Process.Release())
	if !waitFor("helper-ready", 20*time.Second) {
		t.Fatal("no child")
	}
}

func TestPreviewReleaseClosesOnlyItsOwnHelpers(t *testing.T) {
	dir, _ := previewFixtureDirectory(t, t.TempDir())
	mustApply(t, os.WriteFile(filepath.Join(dir, "neon-fixture-only"), []byte("fixture"), 0600))
	metrics := filepath.Join(dir, "CrashpadMetrics-active.pma")
	exe, err := os.Executable()
	mustApply(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestDisposablePreviewPeer$", "--", "preview-fixture-browser")
	cmd.Dir = dir
	hideConsole(cmd)
	mustApply(t, cmd.Start())
	release := trackPreview(ctx, cmd)
	ack := os.WriteFile(filepath.Join(dir, "tracked"), []byte("1"), 0600)
	wait := cmd.Wait()
	release()
	t.Cleanup(func() {
		// Clean up even if the test fails with an untracked helper.
		_ = os.WriteFile(filepath.Join(dir, "allow-close"), []byte("1"), 0600)
		until := time.Now().Add(5 * time.Second)
		for time.Now().Before(until) {
			if e := os.Remove(metrics); e == nil || os.IsNotExist(e) {
				return
			}
			time.Sleep(40 * time.Millisecond)
		}
	})
	mustApply(t, ack)
	mustApply(t, wait)
	if _, err := os.Stat(metrics); err != nil {
		t.Fatal("child did not create metrics file", err)
	}
	until := time.Now().Add(5 * time.Second)
	for {
		err = os.Remove(metrics)
		if err == nil {
			break
		}
		if time.Now().After(until) {
			t.Fatal("browser helper survived normal browser exit", err)
		}
		time.Sleep(45 * time.Millisecond)
	}
	if ctx.Err() != nil || lifetime.Err() != nil {
		t.Fatal("normal release canceled the parent")
	}
}
