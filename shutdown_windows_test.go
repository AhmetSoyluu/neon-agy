package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestExitBroadcastAndReopen(t *testing.T) {
	name := fmt.Sprintf("Local\\Neon.Test.%d.%d", os.Getpid(), time.Now().UnixNano())
	join := func() (context.Context, func()) {
		t.Helper()
		c, leave, err := joinLifetime(name)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(leave)
		return c, leave
	}
	if err := signalExit(name); err != nil {
		t.Fatal(err)
	}
	tray, closeTray := join()
	panel, closePanel := join()
	cli, closeCLI := join()
	closeTray()
	if panel.Err() != nil || cli.Err() != nil {
		t.Fatal("hiding the icon closed another process")
	}
	tray, closeTray = join()
	if err := signalExit(name); err != nil {
		t.Fatal(err)
	}
	for _, ctx := range []context.Context{tray, panel, cli} {
		select {
		case <-ctx.Done():
		case <-time.After(2 * time.Second):
			t.Fatal("missed exit event")
		}
	}
	closePanel()
	closeTray()
	// A new instance must wait for the old CLI to finish cleaning up.
	timer := time.AfterFunc(150*time.Millisecond, closeCLI)
	defer timer.Stop()
	next, _ := join()
	if next.Err() != nil {
		t.Fatal("restart inherited previous shutdown")
	}
}

func TestExitWorkerFixture(t *testing.T) {
	if os.Getenv("NEON_TEST_WAIT_CHILD") == "1" {
		time.Sleep(30 * time.Second)
	}
}

func TestExitOnlyStopsTrackedWorker(t *testing.T) {
	start := func() *exec.Cmd {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestExitWorkerFixture$")
		cmd.Env = append(os.Environ(), "NEON_TEST_WAIT_CHILD=1")
		hideConsole(cmd)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		})
		return cmd
	}
	other, worker := start(), start()
	ctx, cancel := context.WithCancel(context.Background())
	defer trackWorker(ctx, worker)()
	cancel()
	wait := make(chan error, 1)
	go func() { wait <- worker.Wait() }()
	select {
	case err := <-wait:
		if err == nil {
			t.Fatal("fixture should be stopped before it exits normally")
		}
	case <-time.After(4 * time.Second):
		_ = worker.Process.Kill()
		<-wait
		t.Fatal("worker survived exit")
	}
	if err := other.Process.Kill(); err != nil {
		t.Fatal("unrelated process was stopped", err)
	}
}
