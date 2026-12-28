package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"unicode"
)

type turnResult struct {
	ID                      string `json:"conversation_id"`
	Status, Response, Error string
	Usage                   json.RawMessage
}

type turnEvent struct {
	Event string
	ID    string `json:"conversation_id"`
	Step  struct {
		Type  string          `json:"step_type"`
		Tool  string          `json:"tool_name"`
		Text  string          `json:"text_delta"`
		Info  json.RawMessage `json:"tool_info"`
		State string
	} `json:"step_update"`
	Result        *turnResult
	Status, Error string
}

func readTurn(src io.Reader, stdout, progress io.Writer) Outcome {
	return scanTurn(src, stdout, progress, nil)
}

// An optional observer can reject a media turn before its answer is used.
// Only the CLI's final result determines success or quota exhaustion.
func scanTurn(src io.Reader, stdout, progress io.Writer, observe func(turnEvent) error) Outcome {
	return scanExpectedTurn(src, stdout, progress, "", observe)
}

// Validate each envelope before any observer can claim a lease, accept a
// media read or print text. A resume may receive a quota error before init,
// but a successful result must belong to the requested conversation.
func scanExpectedTurn(src io.Reader, stdout, progress io.Writer, expected string, observe func(turnEvent) error) Outcome {
	var o Outcome
	var final *turnResult
	printed, initialized := false, false
	reject := func() Outcome {
		o.Err = errors.New("beklenmeyen CLI akışı veya konuşma kimliği. Güvenlik için iş tekrarlanmadı")
		return o
	}
	scan := bufio.NewScanner(src)
	scan.Buffer(make([]byte, 64*1024), 64*1024*1024)
	for scan.Scan() {
		var event turnEvent
		if len(bytes.TrimSpace(scan.Bytes())) == 0 {
			continue
		}
		if final != nil || json.Unmarshal(scan.Bytes(), &event) != nil ||
			(event.Event == "result") != (event.Result != nil) ||
			event.Event == "" && event.Status != "ERROR" {
			return reject()
		}
		if event.Event == "init" {
			if initialized || event.ID == "" {
				return reject()
			}
			initialized = true
		}
		candidate := event.ID
		if event.Result != nil && event.Result.ID != "" {
			if candidate != "" && !strings.EqualFold(candidate, event.Result.ID) {
				return reject()
			}
			candidate = event.Result.ID
		}
		if candidate != "" {
			if !conversationID.MatchString(candidate) || o.ID != "" && !strings.EqualFold(o.ID, candidate) ||
				expected != "" && !strings.EqualFold(expected, candidate) {
				return reject()
			}
			if o.ID == "" {
				o.ID = candidate
			}
			if expected != "" {
				o.ID = expected
			}
		}
		if expected != "" && o.ID == "" && (event.Event == "step_update" || event.Result != nil && event.Result.Status != "ERROR") {
			return reject()
		}
		if observe != nil {
			if err := observe(event); err != nil {
				return Outcome{Err: err}
			}
		}
		switch event.Event {
		case "step_update":
			switch event.Step.Type {
			case "user_input":
				o.Input = true
			case "tool":
				o.Progress = true
				o.Tool = true
				if event.Step.State == "ACTIVE" && event.Step.Tool != "" {
					fmt.Fprintf(progress, "  ↳ %s\n", streamLabel(event.Step.Tool))
				}
			case "agent_response":
				o.Progress = true
				if event.Step.Text != "" {
					fmt.Fprint(stdout, event.Step.Text)
					printed = true
				}
			}
		case "result":
			final = event.Result
		case "":
			if event.Status == "ERROR" {
				final = &turnResult{ID: event.ID, Status: event.Status, Error: event.Error}
			}
		}
	}
	if err := scan.Err(); err != nil {
		o.Err = err
		return o
	}
	if final == nil {
		o.Err = errors.New("CLI sonuç bildirmeden kapandı. Görev tekrarlanmadı")
		return o
	}
	if final.Status == "SUCCESS" {
		if !printed {
			fmt.Fprint(stdout, final.Response)
		}
		if !strings.HasSuffix(final.Response, "\n") {
			fmt.Fprintln(stdout)
		}
		o.Finished = true
	} else if final.Status == "ERROR" && final.Error != "" {
		o.Message = final.Error
	} else {
		o.Err = fmt.Errorf("tur durduruldu (%s)", streamLabel(final.Status))
	}
	return o
}

func streamLabel(value string) string {
	return short(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, value), 96)
}

// Some AGY builds emit the same structured answer in more than one
// response step. Collapse identical JSON values only. Conflicting, malformed or
// partially received documents must still fail downstream validation.
func singleDocument(raw string) string {
	d := json.NewDecoder(strings.NewReader(raw))
	var first json.RawMessage
	if d.Decode(&first) != nil {
		return raw
	}
	for {
		var next json.RawMessage
		err := d.Decode(&next)
		if err == io.EOF {
			return string(first)
		}
		if err != nil {
			return raw
		}
		if !bytes.Equal(first, next) {
			var x, y any
			if json.Unmarshal(first, &x) != nil || json.Unmarshal(next, &y) != nil || !reflect.DeepEqual(x, y) {
				return raw
			}
		}
	}
}

func (a *App) headless(n int, o Options) Outcome {
	return a.printTurn(n, o, os.Stdout)
}

func (a *App) printTurn(n int, o Options, out io.Writer) Outcome {
	dir, err := os.MkdirTemp(a.root, "turn-")
	if err != nil {
		return Outcome{Err: err}
	}
	defer a.trackPreviewOutput(dir)
	defer func() { _ = os.Remove(filepath.Join(dir, "_stop.json")); _ = os.Remove(dir) }()
	release, hooked := a.installHook(n)
	defer release()
	if !hooked {
		fmt.Fprintln(os.Stderr, "  Neon • Özel hooks.json korundu. Hafıza ve dosya koruma kancaları devre dışı.")
	}
	cmd := exec.Command(a.cli, o.cliArgs("{\"useG1Credits\":false}")...)
	cmd.Env = append(a.env(n), "NEON_JOB_KEY="+a.job.Key, "NEON_AGY_RUN="+dir, "NEON_AGY_EXE="+a.self, "NEON_AGY_SLOT="+strconv.Itoa(n))
	cmd.Dir = a.cwd
	if a.nightGate != nil {
		if err := a.nightGate(); err != nil {
			return Outcome{Err: err}
		}
	}
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return Outcome{Err: err}
	}
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		return Outcome{Err: err}
	}
	ctx, cancel := context.WithCancel(lifetime)
	defer cancel()
	defer trackWorker(ctx, cmd)()
	destination := out
	var finalAnswer string
	var planDraft bytes.Buffer
	structured := o.role == "plan" || o.role == "review"
	if structured {
		out = &planDraft
	}
	r := scanExpectedTurn(pipe, out, os.Stderr, o.ID, func(e turnEvent) error {
		if structured && e.Result != nil {
			finalAnswer = e.Result.Response
		}
		if e.Event == "init" && e.ID != "" {
			if o.ID != "" && !strings.EqualFold(o.ID, e.ID) {
				return errors.New("beklenmeyen konuşma kimliği")
			}
			if err := o.lease.claim(e.ID); err != nil {
				return err
			}
			if o.role == "" && a.saved(e.ID) && !o.Pending {
				_ = a.bookmark(o.bookmarkFor(e.ID, o.Model, false, Outcome{}))
			}
		}
		if e.Event == "step_update" {
			if e.Step.Type == "tool" && e.Step.State == "ACTIVE" {
				a.progress("tool", o.Model)
			} else {
				a.progress("working", o.Model)
			}
		}
		return nil
	})
	if r.Err != nil {
		cancel()
		_ = pipe.Close()
	}
	wait := cmd.Wait()
	if r.Err != nil {
		return r
	}
	if structured && r.Finished {
		finalAnswer = singleDocument(finalAnswer)
		if !json.Valid([]byte(finalAnswer)) {
			finalAnswer = planDraft.String()
		}
		fmt.Fprint(destination, singleDocument(finalAnswer))
	}
	return a.classifyResult(n, o.Model, r, wait)
}

func (a *App) classifyResult(n int, model string, r Outcome, wait error) Outcome {
	if r.Message != "" {
		confirmed := false
		if ambiguousPattern.MatchString(r.Message) && !quotaError(r.Message, false) {
			if q, e := a.quota(n, model); e == nil {
				confirmed, _ = q.exhausted()
			}
		}
		if quotaError(r.Message, confirmed) {
			r.Quota = true
		} else if transientFailure(r.Message) {
			r.Transient = true
			r.Err = errors.New(r.Message)
		} else {
			r.Err = errors.New(r.Message)
		}
	} else if wait != nil {
		r.Err = wait
	}
	return r
}
