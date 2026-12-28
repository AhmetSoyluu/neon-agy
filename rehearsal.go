package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

type rehearsalTerminal struct {
	Terminal                   int
	Order                      []int
	Restored, Backup, NoReplay bool
}

type rehearsalReport struct {
	Mode                                        string
	Sessions                                    [3]rehearsalTerminal
	MissingRecordStopped, LocksReleased, Passed bool
	ModelCalls                                  int
	DurationMs                                  int64
}

// Run the normal scheduler, lease, bookmark and encrypted backup paths.
// Only the account probe and CLI turn are simulated. No real profile is opened.
func rehearse() (report rehearsalReport, err error) {
	started := time.Now()
	report.Mode = "offline"
	root, err := os.MkdirTemp("", "neon-prova-")
	if err != nil {
		return report, err
	}
	defer func() {
		if e := os.RemoveAll(root); e != nil {
			err = errors.Join(err, e)
		}
		report.DurationMs = time.Since(started).Milliseconds()
		report.Passed = err == nil
	}()
	project := filepath.Join(root, "proje")
	a := App{root: root, user: filepath.Join(root, "home"), cwd: project, project: project, cfg: Config{Active: 1}, turnLog: io.Discard}
	for i := range slots {
		a.cfg.IDs[i] = fingerprint(fmt.Sprintf("demo-%d@example.invalid", i))
	}
	for _, dir := range []string{project, filepath.Join(a.data(1), "conversations")} {
		if err = os.MkdirAll(dir, 0700); err != nil {
			return report, err
		}
	}
	if err = a.savePrefs(Preferences{NoBalance: true, Muted: true, Refresh: 60}); err != nil {
		return report, err
	}
	inspect := func(n int, _ string) Account { return Account{slot: n} }
	ctx, cancel := context.WithTimeout(lifetime, 30*time.Second)
	defer cancel()
	// Three independent sessions must reach each account before any one
	// publishes the simulated exhausted marker shared by all terminals.
	type barrier struct {
		arrived chan int
		release chan struct{}
	}
	var stages [slots]barrier
	for i := range stages {
		stages[i] = barrier{make(chan int, len(report.Sessions)), make(chan struct{})}
	}
	var wg sync.WaitGroup
	var failures [3]error
	var ids [3]string
	for i := range report.Sessions {
		var token [16]byte
		if _, err = rand.Read(token[:]); err != nil {
			return report, err
		}
		ids[i] = fmt.Sprintf("%x-%x-%x-%x-%x", token[:4], token[4:6], token[6:8], token[8:10], token[10:])
	}
	for i, id := range ids {
		wg.Go(func() {
			worker := a
			row := &report.Sessions[i]
			row.Terminal = i + 1
			file := filepath.Join(worker.data(1), "conversations", id+".db")
			input := fmt.Sprintf("prova-%d", i+1)
			state := input
			failures[i] = worker.execute(Options{Print: true, Prompt: input, Model: "gemini", Args: []string{"--sandbox"}}, func(n int, o Options) Outcome {
				row.Order = append(row.Order, n)
				if n < 1 || n > slots || n != len(row.Order) || o.Model != "gemini" {
					return Outcome{Err: errors.New("beklenmeyen hesap veya model")}
				}
				if n == 1 {
					if o.ID != "" || o.Pending || o.Prompt != input {
						return Outcome{Err: errors.New("ilk görev karıştı")}
					}
				} else {
					if o.ID != id || !o.Pending || o.Prompt != resumeMessage {
						return Outcome{Err: errors.New("bağlam kimliği veya devam mesajı değişti")}
					}
					prior, e := os.ReadFile(file)
					if e != nil || string(prior) != state {
						return Outcome{Err: errors.New("önceki adım bulunamadı")}
					}
					cp, body, e := worker.readBackup(id, true)
					if e != nil || cp.Project != project || !cp.Sandbox || string(body) != state {
						return Outcome{Err: errors.New("geçiş yedeği uyuşmuyor")}
					}
					row.Backup = true
				}
				state += fmt.Sprintf("-%d", n)
				if e := os.WriteFile(file, []byte(state), 0600); e != nil {
					return Outcome{Err: e}
				}
				stages[n-1].arrived <- i
				select {
				case <-stages[n-1].release:
				case <-ctx.Done():
					return Outcome{Err: ctx.Err()}
				}
				return Outcome{ID: id, Input: true, Progress: true, Quota: n < slots, Finished: n == slots}
			}, inspect)
			if failures[i] != nil {
				cancel()
				return
			}
			row.NoReplay = slices.Equal(row.Order, []int{1, 2, 3}) && state == input+"-1-2-3"
		})
	}
	for _, stage := range stages {
		for range report.Sessions {
			select {
			case <-stage.arrived:
			case <-ctx.Done():
				wg.Wait()
				return report, errors.Join(append(failures[:], ctx.Err())...)
			}
		}
		close(stage.release)
	}
	wg.Wait()
	if e := errors.Join(failures[:]...); e != nil {
		return report, e
	}
	for i, id := range ids {
		o := Options{Continue: true, selector: id}
		if e := a.restore(&o); e != nil {
			return report, e
		}
		row := &report.Sessions[i]
		row.Restored = o.ID == id && o.Model == "gemini" && !o.Pending && o.Prompt == ""
		if !row.Restored || !row.NoReplay || !row.Backup || conversationBusy(id) {
			return report, errors.New("oturum veya yedek kontrolü başarısız")
		}
	}
	// A distinct model group has no simulated cooldowns. It must stop on
	// a missing conversation after a partial tool action, not resend input.
	calls := 0
	problem := a.execute(Options{Print: true, Prompt: "offline", Model: "claude"}, func(n int, o Options) Outcome {
		calls++
		return Outcome{Quota: true, Progress: true, Input: true, Tool: true}
	}, inspect)
	report.MissingRecordStopped = calls == 1 && problem != nil && strings.Contains(problem.Error(), "kaydedilmedi")
	live, _, e := a.liveView()
	report.LocksReleased = e == nil && len(live) == 0
	if !report.MissingRecordStopped || !report.LocksReleased {
		return report, errors.New("eksik kayıt veya kilit sınaması başarısız")
	}
	return report, nil
}

func rehearsalCommand(args []string) error {
	if len(args) > 1 || len(args) == 1 && args[0] != "--json" {
		return errors.New("neon prova [--json]")
	}
	report, err := rehearse()
	if len(args) > 0 {
		if e := json.NewEncoder(os.Stdout).Encode(report); e != nil {
			return e
		}
		return err
	}
	if err != nil {
		return err
	}
	fmt.Println("  Neon • Çevrimdışı kota geçiş provası")
	fmt.Println("  Gerçek hesap kullanılmadı. Model çağrısı ve kredi tüketimi yok.")
	for _, row := range report.Sessions {
		fmt.Printf("  Terminal %d   1 → 2 → 3   Konuşma, adımlar ve şifreli yedek doğrulandı.\n", row.Terminal)
	}
	fmt.Printf("  Eksik kayıt tekrarlanmadı. Oturum kilitleri bırakıldı. %d ms\n", report.DurationMs)
	return nil
}
