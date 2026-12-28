package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

type Event struct {
	Observed int64  `json:"observed,omitempty"`
	ID       string `json:"conversation_id"`
	State    string `json:"agent_state"`
	Model    struct {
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
		observed := time.Now().UnixNano()
		var e Event
		if json.NewDecoder(io.LimitReader(os.Stdin, 2<<20)).Decode(&e) != nil {
			return
		}
		e.Observed = observed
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
		if filepath.IsAbs(p) && sameLocalPath(p, a.cwd) {
			return true
		}
	}
	return false
}

const neonHookKey = "neon-agy-stop"

func neonHookSpec() map[string]any {
	return map[string]any{
		"SessionStart": []any{map[string]any{"type": "command", "command": command("_memory"), "timeout": 5}},
		"PreToolUse":   []any{map[string]any{"matcher": "^(write_file|edit_file|write_to_file|replace_file_content|multi_replace_file_content)$", "hooks": []any{map[string]any{"type": "command", "command": command("_write"), "timeout": 8}}}},
		"Stop":         []any{map[string]any{"type": "command", "command": command("_stop"), "timeout": 5}},
	}
}

func hookData() []byte {
	data, _ := json.MarshalIndent(map[string]any{neonHookKey: neonHookSpec()}, "", "  ")
	return data
}

// Decode object members once, preserving all original byte ranges.
// Map unmarshalling alone would silently discard duplicate user hooks.
func parseHookFields(raw []byte) (map[string]json.RawMessage, []byte, bool) {
	if !json.Valid(raw) {
		return nil, nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil || tok != json.Delim('{') {
		return nil, nil, false
	}
	doc := make(map[string]json.RawMessage)
	var stripped []byte
	for dec.More() {
		start := int(dec.InputOffset())
		key, err := dec.Token()
		name, ok := key.(string)
		if err != nil || !ok || doc[name] != nil {
			return nil, nil, false
		}
		var value json.RawMessage
		if dec.Decode(&value) != nil {
			return nil, nil, false
		}
		if name == neonHookKey {
			end := int(dec.InputOffset())
			// For a later field, start already points to its preceding
			// comma. The first field instead owns its following comma.
			if len(doc) == 0 {
				if comma := bytes.IndexByte(raw[end:], ','); comma >= 0 {
					end += comma + 1
				}
			}
			stripped = make([]byte, 0, len(raw)-(end-start))
			stripped = append(stripped, raw[:start]...)
			stripped = append(stripped, raw[end:]...)
			if !json.Valid(stripped) {
				return nil, nil, false
			}
		}
		doc[name] = value
	}
	return doc, stripped, true
}

func parseHookObject(raw []byte) (map[string]json.RawMessage, bool) {
	doc, _, ok := parseHookFields(raw)
	return doc, ok
}

func addHookField(raw, spec []byte, hasOther bool) []byte {
	pos := bytes.IndexByte(raw, '{') + 1
	result := make([]byte, 0, len(raw)+len(spec)+32)
	result = append(result, raw[:pos]...)
	result = append(result, '"')
	result = append(result, neonHookKey...)
	result = append(result, '"', ':')
	result = append(result, spec...)
	if hasOther {
		result = append(result, ',')
	}
	return append(result, raw[pos:]...)
}

// Other editors do not use the Neon lock. Check the exact bytes again
// immediately before replacing or removing a user's configuration.
func updateHookFile(path string, before, after []byte) error {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(before)) {
		return errors.New("hooks.json değişti, işlem durduruldu")
	}
	current, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, current) {
		return errors.New("hooks.json değişti, işlem durduruldu")
	}
	if after == nil {
		return os.Remove(path)
	}
	return writeTempAndRename(path, after, false)
}

func sameHookJSON(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	return reflect.DeepEqual(x, y)
}

func (a *App) hookMergedPath(n int) string {
	return filepath.Join(a.root, fmt.Sprintf("hook-merged-%d", n))
}

// Merge only the neon-agy-stop key into an existing user hooks.json object so
// user hooks stay intact while Neon memory, file locking and Stop stay active.
// If hooks.json is invalid JSON or defines a conflicting neon-agy-stop key,
// leave it untouched and fail open.
func (a *App) installHook(n int) (func(), bool) {
	path := filepath.Join(a.home(n), ".gemini", "config", "hooks.json")
	flagPath := a.hookMergedPath(n)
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
	specBytes, _ := json.Marshal(neonHookSpec())
	info, statErr := os.Lstat(path)
	if errors.Is(statErr, os.ErrNotExist) {
		// A matching key may already belong to the user. Only clean
		// files or fields we can positively identify as Neon-owned.
		if atomicWrite(flagPath, []byte("created")) != nil {
			return noop, false
		}
		data := hookData()
		f, openErr := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if openErr != nil {
			_ = os.Remove(flagPath)
			return noop, false
		}
		_, err = f.Write(data)
		closeErr := f.Close()
		if err != nil || closeErr != nil {
			_ = os.Remove(flagPath)
			return noop, false
		}
	} else if statErr == nil && info.Mode().IsRegular() && info.Size() <= 512<<10 {
		old, readErr := os.ReadFile(path)
		if readErr != nil {
			return noop, false
		}
		doc, ok := parseHookObject(old)
		if !ok {
			return noop, false
		}
		if existing, has := doc[neonHookKey]; has {
			if !sameHookJSON(existing, specBytes) {
				return noop, false
			}
		} else {
			merged := addHookField(old, specBytes, len(doc) > 0)
			if len(merged) > 512<<10 || !json.Valid(merged) || atomicWrite(flagPath, []byte("1")) != nil {
				return noop, false
			}
			if updateHookFile(path, old, merged) != nil {
				_ = os.Remove(flagPath)
				return noop, false
			}
		}
	} else {
		return noop, false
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
		flagInfo, err := os.Lstat(flagPath)
		if err != nil || !flagInfo.Mode().IsRegular() || flagInfo.Size() > 16 {
			return
		}
		flag, err := os.ReadFile(flagPath)
		if err != nil || string(flag) != "1" && string(flag) != "created" {
			return
		}
		curInfo, err := os.Lstat(path)
		if err != nil || !curInfo.Mode().IsRegular() || curInfo.Size() > 512<<10 {
			if errors.Is(err, os.ErrNotExist) {
				_ = os.Remove(flagPath)
			}
			return
		}
		current, err := os.ReadFile(path)
		if err != nil {
			return
		}
		doc, rest, ok := parseHookFields(current)
		if !ok || !sameHookJSON(doc[neonHookKey], specBytes) {
			_ = os.Remove(flagPath)
			return
		}
		if len(doc) == 1 && string(flag) == "created" {
			rest = nil
		}
		if updateHookFile(path, current, rest) == nil {
			_ = os.Remove(flagPath)
		}
	}, true
}
