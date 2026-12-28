package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

// One manual-reset event per Windows logon session. Every Neon process
// holds its own handle. The last one out destroys the signalled event.
// Nothing is written to the project, profiles, registry or startup folder.
const exitEvent = "Local\\Neon.Agy.Exit.1"

// Set once in main, before starting any workers. Tests and status helpers
// that don't join a session retain an independent background context.
var lifetime = context.Background()

func joinLifetime(name string) (context.Context, func(), error) {
	deadline := time.Now().Add(10 * time.Second)
	for {
		h, err := windows.CreateEvent(nil, 1, 0, winText(name))
		if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			return nil, nil, err
		}
		state, err := windows.WaitForSingleObject(h, 0)
		if err != nil {
			windows.CloseHandle(h)
			return nil, nil, err
		}
		if state == windows.WAIT_OBJECT_0 {
			// A fast relaunch must not reset another process's exit request.
			windows.CloseHandle(h)
			if time.Now().After(deadline) {
				return nil, nil, errors.New("önceki Neon oturumu hâlâ kapanıyor")
			}
			time.Sleep(80 * time.Millisecond)
			continue
		}
		stop, err := windows.CreateEvent(nil, 1, 0, nil)
		if err != nil {
			windows.CloseHandle(h)
			return nil, nil, err
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			s, err := windows.WaitForMultipleObjects([]windows.Handle{h, stop}, false, windows.INFINITE)
			if err == nil && s == windows.WAIT_OBJECT_0 {
				cancel()
			}
		}()
		return ctx, sync.OnceFunc(func() {
			_ = windows.SetEvent(stop)
			<-done
			windows.CloseHandle(stop)
			windows.CloseHandle(h)
			cancel()
		}), nil
	}
}

func signalExit(name string) error {
	h, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, winText(name))
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return nil
	}
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	return windows.SetEvent(h)
}

func exitNeon() error {
	if err := signalExit(exitEvent); err != nil {
		return err
	}
	for end := time.Now().Add(12 * time.Second); time.Now().Before(end); {
		h, err := windows.OpenEvent(windows.SYNCHRONIZE, false, winText(exitEvent))
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			fmt.Println("  Neon kapalı")
			return nil
		}
		if err != nil {
			return err
		}
		state, err := windows.WaitForSingleObject(h, 0)
		windows.CloseHandle(h)
		if err != nil {
			return err
		}
		if state != windows.WAIT_OBJECT_0 {
			return errors.New("Neon yeniden açıldı")
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("Neon kapanışı henüz tamamlanmadı")
}

// Only target the exact process that Neon started. Never enumerate processes
// by name or signal the parent shell. A job also tracks its child workers.
func childJob(process windows.Handle) windows.Handle {
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0
	}
	if windows.AssignProcessToJobObject(h, process) != nil {
		windows.CloseHandle(h)
		return 0
	}
	return h
}

func stopChild(job, process windows.Handle) {
	if job != 0 && windows.TerminateJobObject(job, 130) == nil {
		return
	}
	_ = windows.TerminateProcess(process, 130)
}

// Call immediately after Start and release after Wait. The extra handle
// stays valid until any concurrent exit callback has returned.
func trackWorker(ctx context.Context, cmd *exec.Cmd) func() {
	return trackProcess(ctx, cmd, false)
}

// Only a disposable preview owns all of its children. Normal agy sessions
// may intentionally leave a server running and must retain that behavior.
func trackPreview(ctx context.Context, cmd *exec.Cmd) func() {
	return trackProcess(ctx, cmd, true)
}

func trackProcess(ctx context.Context, cmd *exec.Cmd, disposable bool) func() {
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err != nil {
		stop := context.AfterFunc(ctx, func() { _ = cmd.Process.Kill() })
		return func() { stop() }
	}
	job := childJob(h)
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		stopChild(job, h)
		close(done)
	})
	return func() {
		if !stop() {
			<-done
		}
		if job != 0 {
			// Wait has returned. Release helpers left behind by this
			// specific browser, including its metrics file writer.
			if disposable {
				_ = windows.TerminateJobObject(job, 0)
			}
			windows.CloseHandle(job)
		}
		windows.CloseHandle(h)
	}
}
