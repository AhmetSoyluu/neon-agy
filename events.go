package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

type Event struct {
	ID    string `json:"conversation_id"`
	State string `json:"agent_state"`
	Model struct {
		ID      string
		Display string `json:"display_name"`
	}
	Mode      string `json:"cycle_mode"`
	Queue     int    `json:"pending_input_count"`
	Sandbox   struct{ Enabled bool }
	Subagents []struct{ Status string }
}

type Stop struct {
	Transient                               bool
	ID                                      string
	Model                                   string
	Idle, Error, Quota, Ambiguous, Canceled bool
	When                                    int64
}

func parseStop(r io.Reader) (Stop, error) {
	var s struct {
		ConversationID, RootConversationID, ModelName, TerminationReason, Error string
		FullyIdle                                                               bool
	}
	if err := json.NewDecoder(io.LimitReader(r, 16<<20)).Decode(&s); err != nil {
		return Stop{}, err
	}
	if !conversationID.MatchString(s.ConversationID) || (s.RootConversationID != "" && s.RootConversationID != s.ConversationID) {
		return Stop{}, errors.New("alt konuşma")
	}
	failed := s.TerminationReason == "ERROR" || s.TerminationReason == "QUOTA_EXHAUSTED"
	return Stop{Transient: failed && transientFailure(s.Error), When: time.Now().UnixNano(), Canceled: strings.Contains(strings.ToUpper(s.TerminationReason), "CANCEL"), ID: s.ConversationID, Model: s.ModelName, Idle: s.FullyIdle, Error: failed,
		Quota:     failed && (quotaError(s.Error, false) || s.TerminationReason == "QUOTA_EXHAUSTED"),
		Ambiguous: failed && (s.Error == "" || quotaError(s.Error, true))}, nil
}

func (e Event) busy() bool {
	if e.Queue != 0 || e.State == "reviewing" || e.State == "waiting_for_approval" || e.State == "awaiting_approval" || e.State == "working" || e.State == "tool_use" || e.State == "authenticating" {
		return true
	}
	for _, sub := range e.Subagents {
		if sub.Status == "running" {
			return true
		}
	}
	return false
}

// Short-lived official agy hooks. Never record a user message, full hook
// payload, token, transcript or error text in the supervisor state.
func helper(action string) {
	dir := os.Getenv("NEON_AGY_RUN")
	if dir == "" || !strings.EqualFold(filepath.Dir(dir), filepath.Join(os.Getenv("LOCALAPPDATA"), "NeonAgy")) || !strings.HasPrefix(filepath.Base(dir), "turn-") {
		return
	}
	if action == "_memory" || action == "_write" {
		projectHelper(action)
		return
	}
	var data []byte
	switch action {
	case "_stop":
		raw, _ := io.ReadAll(io.LimitReader(os.Stdin, 16<<20))
		s, err := parseStop(bytes.NewReader(raw))
		if err != nil {
			return
		}
		data, _ = json.Marshal(s)
		if s.Idle && !s.Error && !s.Canceled {
			var ev struct{ LastUserInput string }
			if json.Unmarshal(raw, &ev) == nil && ev.LastUserInput != "" {
				a := App{root: filepath.Join(os.Getenv("LOCALAPPDATA"), "NeonAgy")}
				key := os.Getenv("NEON_JOB_KEY")
				if a.hub(func(h *hubState) bool { a.job = h.Sessions[key]; return false }) == nil && key != "" && a.job.Key == key {
					a.project = a.job.MemoryDir
					a.projectEvent("remember", strings.NewReader(ev.LastUserInput))
				}
			}
		}
	case "_status":
		var e Event
		if json.NewDecoder(io.LimitReader(os.Stdin, 2<<20)).Decode(&e) != nil {
			return
		}
		data, _ = json.Marshal(e)
		fmt.Printf("Neon  /  Hesap %s/3", os.Getenv("NEON_AGY_SLOT"))
	default:
		return
	}
	_ = atomicWrite(filepath.Join(dir, action+".json"), data)
}

func readEvent[T any](dir, name string) (T, bool) {
	var v T
	b, err := os.ReadFile(filepath.Join(dir, name+".json"))
	if err != nil {
		return v, false
	}
	return v, json.Unmarshal(b, &v) == nil
}

func command(action string) string {
	return "if defined NEON_AGY_RUN \"%NEON_AGY_EXE%\" " + action
}

func liveSettings(trusted ...string) string {
	config := map[string]any{
		"useG1Credits":    false,
		"usageIndicators": []string{"quota", "reset"},
		"statusLine":      map[string]any{"type": "command", "command": command("_status"), "enabled": true, "stack_with_default": true},
	}
	if len(trusted) > 0 {
		config["trustedWorkspaces"] = trusted
	}
	data, _ := json.Marshal(config)
	return string(data)
}

// Carry an explicit CLI trust decision through one automatic handoff only.
// Never copy a parent path, another project or an entire trust list.
func (a *App) trustedHere(n int) bool {
	var cfg struct{ TrustedWorkspaces []string }
	raw, err := os.ReadFile(filepath.Join(a.data(n), "settings.json"))
	if err != nil || json.Unmarshal(raw, &cfg) != nil {
		return false
	}
	for _, p := range cfg.TrustedWorkspaces {
		if filepath.IsAbs(p) && strings.EqualFold(filepath.Clean(p), filepath.Clean(a.cwd)) {
			return true
		}
	}
	return false
}

func hookData() []byte {
	data, _ := json.MarshalIndent(map[string]any{"neon-agy-stop": map[string]any{
		"SessionStart": []any{map[string]any{"type": "command", "command": command("_memory"), "timeout": 5}},
		"PreToolUse":   []any{map[string]any{"matcher": "^(write_file|edit_file|write_to_file|replace_file_content|multi_replace_file_content)$", "hooks": []any{map[string]any{"type": "command", "command": command("_write"), "timeout": 8}}}},
		"Stop":         []any{map[string]any{"type": "command", "command": command("_stop"), "timeout": 5}},
	}}, "", "  ")
	return data
}

// A passive hook is scoped to children with NEON_AGY_RUN. Do not merge or
// overwrite user hooks. If a file exists, the per-session status line still
// works and a quota error must be confirmed with agy usage.
func (a *App) installHook(n int) (func(), bool) {
	path := filepath.Join(a.home(n), ".gemini", "config", "hooks.json")
	noop := func() {}
	edit := hookEditBase + uint32(n)
	users := hookUserBase + uint32(n)
	unlock, err := a.guard(edit)
	if err != nil {
		return noop, false
	}
	defer unlock()
	if os.MkdirAll(filepath.Dir(path), 0700) != nil {
		return noop, false
	}
	data := hookData()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err == nil {
		_, err = f.Write(data)
		closeErr := f.Close()
		if err != nil || closeErr != nil {
			return noop, false
		}
	} else {
		old, readErr := os.ReadFile(path)
		if readErr != nil || !bytes.Equal(old, data) {
			return noop, false
		}
	}
	// Every terminal using this profile holds a shared range. Removing
	// the hook requires exclusive access while new installers are blocked.
	release, err := a.rangeLock(users, 0)
	if err != nil {
		return noop, false
	}
	return func() {
		unlock, err := a.guard(edit)
		release()
		if err != nil {
			return
		}
		defer unlock()
		last, err := a.rangeLock(users, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY)
		if err != nil {
			return
		}
		defer last()
		current, err := os.ReadFile(path)
		if err == nil && bytes.Equal(current, data) {
			_ = os.Remove(path)
		}
	}, true
}
