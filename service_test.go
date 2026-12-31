package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var testID = fmt.Sprintf("11111111-bbbb-4aaa-8eee-%012x", os.Getpid()) // its lock is shared by all processes
const otherID = "22222222-aaaa-4111-9999-222222222222"

func testApp(t *testing.T) *App {
	t.Helper()
	root := t.TempDir()
	a := &App{root: root, user: filepath.Join(root, "windows"), cwd: filepath.Join(root, "proje dizini"), cfg: Config{Active: 1}}
	dir := filepath.Join(a.data(1), "conversations")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, testID+".db"), []byte("dummy"), 0600); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestQuota(t *testing.T) {
	raw := []byte(`{"status":"SUCCESS","command":{"data":{"groups":[{"name":"Gemini Models","buckets":[{"id":"gemini-5h","window":"5h","remaining_fraction":0,"reset_time":"2030-02-17T01:20:00Z"},{"id":"gemini-weekly","window":"weekly","remaining_fraction":0,"reset_time":"2030-02-19T05:30:00Z"}]},{"name":"Claude and GPT models","buckets":[{"id":"3p-5h","window":"5h","remaining_fraction":0.00001},{"id":"3p-weekly","window":"weekly","remaining_fraction":1}]}]}}}`)
	q, err := parseUsage(raw, "gemini-4-neon-high")
	if err != nil {
		t.Fatal(err)
	}
	if hit, reset := q.exhausted(); !hit || reset.Day() != 19 {
		t.Fatal(hit, reset)
	}
	q, err = parseUsage(raw, "Claude Sonnet 5.5 (High)")
	if err != nil {
		t.Fatal(err)
	}
	if hit, _ := q.exhausted(); hit {
		t.Fatal("wrong group or fraction rounded to zero")
	}
	if !strings.Contains(pct(q.Short), "<") {
		t.Error("low quota rendered as zero")
	}
	if _, err = parseUsage([]byte("{}"), ""); err == nil {
		t.Error("invalid usage accepted")
	}
	if hit, _ := (Quota{Short: &Bucket{}}).exhausted(); hit {
		t.Error("unknown quota is not empty")
	}
}
func TestClassify(t *testing.T) {
	for _, msg := range []string{"MODEL_QUOTA_EXHAUSTED", "Quota exceeded for this model", "You have exhausted your capacity on this model. Your quota will reset in 3h", "Weekly limit reached", "Your usage limit has been reached", "You have reached your quota", "Kotanız tükendi"} {
		if !quotaError(msg, false) {
			t.Error(msg)
		}
	}
	for _, msg := range []string{"429 too many requests", "RESOURCE_EXHAUSTED", "Rate limit"} {
		if quotaError(msg, false) || !quotaError(msg, true) {
			t.Error(msg)
		}
	}
	for _, msg := range []string{"context length exceeded", "disk quota exceeded", "403 Quota exceeded", "overloaded", "network error", "requests per minute quota exceeded", "401: authentication required", "canceled", "Quota snapshot refreshed"} {
		if quotaError(msg, true) {
			t.Error(msg)
		}
	}
}
func TestSeparateAccounts(t *testing.T) {
	a := testApp(t)
	if err := a.register(1, "fixture.example.invalid.neon.001@gmail.com"); err != nil {
		t.Fatal(err)
	}
	if err := a.register(2, "fixtureEXAMPLEinvalidneon001+another@googlemail.com"); err == nil {
		t.Error("duplicate accepted")
	}
	if err := a.register(2, "second@example.invalid"); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(a.root, "profiles.json"))
	if bytes.Contains(raw, []byte("@")) {
		t.Error("identity in config")
	}
	t.Setenv("GEMINI_API_KEY", "ignore")
	t.Setenv("AGY_CLI_FORCE_FILE_TOKEN_STORAGE", "1")
	for n := 1; n <= slots; n++ {
		env := a.env(n)
		if !slices.Contains(env, "USERPROFILE="+a.home(n)) || !slices.Contains(env, "HOME="+a.home(n)) {
			t.Error("home")
		}
		if slices.Contains(env, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1") != (n > 1) {
			t.Error("wrong storage", n)
		}
		if slices.Contains(env, "GEMINI_API_KEY=ignore") {
			t.Error("would change billing")
		}
	}
}
func TestStopHandler(t *testing.T) {
	input := fmt.Sprintf(`{"conversationId":%q,"terminationReason":"ERROR","error":"quota exhausted","fullyIdle":true,"modelName":"model","lastUserInput":"do not save this text"}`, testID)
	stop, err := parseStop(strings.NewReader(input))
	if err != nil || !stop.Idle || !stop.Quota || !stop.Error || stop.ID != testID {
		t.Fatal(stop, err)
	}
	data, _ := json.Marshal(stop)
	if strings.Contains(string(data), "do not save") {
		t.Fatal("prompt leaked")
	}
	e := Event{ID: testID, State: "idle"}
	if !shouldSwitch(e, stop, true, false) {
		t.Fatal("idle quota failed")
	}
	for _, state := range []string{"tool_use", "reviewing", "working", "authenticating"} {
		e.State = state
		if shouldSwitch(e, stop, true, true) {
			t.Error(state)
		}
	}
	e.State = "error"
	if shouldSwitch(e, Stop{}, false, false) || !shouldSwitch(e, Stop{}, false, true) {
		t.Error("fallback")
	}
	e.Queue = 1
	if shouldSwitch(e, stop, true, true) {
		t.Error("approval or queued prompt")
	}
	e.Queue = 0
	stop.Idle = false
	if shouldSwitch(e, stop, true, true) {
		t.Error("background job")
	}
	stop.Idle = true
	stop.ID = otherID
	if shouldSwitch(e, stop, true, true) {
		t.Error("unrelated ID")
	}
	input = strings.Replace(input, "ERROR", "USER_CANCELED", 1)
	if cancel, _ := parseStop(strings.NewReader(input)); cancel.Quota {
		t.Error("cancel")
	}
	input = strings.Replace(input, "{", fmt.Sprintf(`{"rootConversationId":%q,`, otherID), 1)
	if _, err = parseStop(strings.NewReader(input)); err == nil {
		t.Error("child agent")
	}
}
func TestHookDoesNotReplaceUserFiles(t *testing.T) {
	a := testApp(t)
	cleanup, ok := a.installHook(1)
	if !ok {
		t.Fatal("fresh hook")
	}
	p := filepath.Join(a.home(1), ".gemini", "config", "hooks.json")
	if err := os.WriteFile(p, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	cleanup()
	if b, err := os.ReadFile(p); err != nil || string(b) != "{}" {
		t.Fatal("mid-session replacement modified")
	}

	// Pre-existing empty object survives parallel sessions and restores to {}.
	c1, ok := a.installHook(1)
	if !ok {
		t.Fatal("merge into empty object failed")
	}
	c2, ok := a.installHook(1)
	if !ok {
		t.Fatal("second session hook join failed")
	}
	if b, err := os.ReadFile(p); err != nil || !strings.Contains(string(b), neonHookKey) {
		t.Fatal("missing neon hook key after merge:", string(b), err)
	}
	c1()
	if b, err := os.ReadFile(p); err != nil || !strings.Contains(string(b), neonHookKey) {
		t.Fatal("removed hook while second session active")
	}
	c2()
	if b, err := os.ReadFile(p); err != nil || strings.TrimSpace(string(b)) != "{}" {
		t.Fatalf("did not restore pre-existing {}: %q (%v)", string(b), err)
	}

	// Pre-existing user hook stays intact while Neon hook is active and after last exit.
	userDoc := `{"user-lint":{"PostToolUse":[{"command":"lint"}]}}`
	if err := os.WriteFile(p, []byte(userDoc), 0600); err != nil {
		t.Fatal(err)
	}
	c1, ok = a.installHook(1)
	if !ok {
		t.Fatal("merge alongside user hook failed")
	}
	b, err := os.ReadFile(p)
	if err != nil || !strings.Contains(string(b), "user-lint") || !strings.Contains(string(b), neonHookKey) {
		t.Fatal("user hook lost during merge:", string(b), err)
	}
	c1()
	b, err = os.ReadFile(p)
	if err != nil || !sameHookJSON(b, []byte(userDoc)) {
		t.Fatalf("user hook not restored: %s (%v)", string(b), err)
	}

	// Malformed JSON and conflicting neon-agy-stop fail open untouched.
	for _, bad := range []string{"{bad", `{"neon-agy-stop":{"Stop":[]}}`} {
		if err := os.WriteFile(p, []byte(bad), 0600); err != nil {
			t.Fatal(err)
		}
		if _, ok = a.installHook(1); ok {
			t.Fatalf("accepted bad/conflicting hooks.json: %s", bad)
		}
		if got, err := os.ReadFile(p); err != nil || string(got) != bad {
			t.Fatalf("modified bad/conflicting hooks.json: %q (%v)", string(got), err)
		}
	}
}

func TestStream(t *testing.T) {
	base := fmt.Sprintf(`{"event":"init","conversation_id":%q}
{"event":"step_update","step_update":{"step_type":"user_input","state":"DONE"}}
{"event":"step_update","step_update":{"step_type":"tool","state":"ACTIVE","tool_name":"read_file","tool_info":{"output":"429 quota exceeded"}}}
`, testID)
	var out, progress bytes.Buffer
	resp := `{"event":"step_update","step_update":{"step_type":"agent_response","state":"ACTIVE","text_delta":"quota exceeded"}}
{"event":"result","result":{"status":"SUCCESS","response":"quota exceeded"}}`
	r := readTurn(strings.NewReader(base+resp), &out, &progress)
	if !r.Finished || !r.Input || r.Quota || r.ID != testID || r.Err != nil || out.String() != "quota exceeded\n" {
		t.Fatal(r, out.String())
	}
	r = readTurn(strings.NewReader(base+`{"event":"result","result":{"status":"ERROR","error":"QUOTA_EXHAUSTED"}}`), &out, &progress)
	if r.Err != nil || !r.Progress || !quotaError(r.Message, false) {
		t.Error(r)
	}
	for _, broken := range []string{base, base + "nope", base + `{"event":"result","result":{"status":"USER_CANCELED"}}`} {
		if r := readTurn(strings.NewReader(broken), &out, &progress); r.Err == nil {
			t.Error("missing failure", r)
		}
	}
}

func available(n int, model string) Account { return Account{slot: n} }
func TestThreeAccountsOneConversation(t *testing.T) {
	a := testApp(t)
	var tried []int
	err := a.execute(Options{Print: true, Model: "neon", Prompt: "original"}, func(n int, o Options) Outcome {
		tried = append(tried, n)
		if n > 1 && (o.ID != testID || o.Prompt != resumeMessage || !o.Pending || o.Model != "neon") {
			t.Fatal("bad transfer", o)
		}
		return Outcome{ID: testID, Input: true, Quota: n < 3, Finished: n == 3}
	}, available)
	if err != nil || !slices.Equal(tried, []int{1, 2, 3}) || a.cfg.Active != 3 {
		t.Fatal(tried, err)
	}
	o := Options{Continue: true}
	if err = a.restore(&o); err != nil || o.ID != testID || o.Pending || o.Prompt != "" {
		t.Fatal("bookmark", o, err)
	}
}
func TestTwoAccountsWithoutThird(t *testing.T) {
	a := testApp(t)
	a.cfg.Active = 2
	var tried []int
	err := a.execute(Options{}, func(n int, o Options) Outcome {
		tried = append(tried, n)
		if n == 1 && (!o.Pending || o.ID != testID || !slices.Contains(o.Args, "--sandbox") || !slices.Contains(o.Args, "plan")) {
			t.Fatal(o)
		}
		return Outcome{ID: testID, Quota: n == 2, Input: true, Mode: "plan", Sandbox: true, Finished: n == 1}
	}, func(n int, model string) Account {
		if n == 3 {
			return Account{err: errSignedOut}
		}
		return available(n, model)
	})
	if err != nil || !slices.Equal(tried, []int{2, 1}) {
		t.Fatal(err, tried)
	}
}
func TestAllExhaustedThenResume(t *testing.T) {
	a := testApp(t)
	calls := 0
	err := a.execute(Options{Prompt: "private original"}, func(n int, o Options) Outcome {
		calls++
		return Outcome{ID: testID, Quota: true, Progress: true}
	}, available)
	if err == nil || calls != 3 {
		t.Fatal(err, calls)
	}
	o := Options{Continue: true}
	if err = a.restore(&o); err != nil || o.ID != testID || o.Prompt != resumeMessage {
		t.Error(err, o)
	}
	b, _ := os.ReadFile(a.bookmarkFile())
	if strings.Contains(string(b), "private original") {
		t.Fatal("prompt stored")
	}
	a.cwd = filepath.Join(a.root, "other")
	if err = a.restore(&Options{Continue: true}); err == nil {
		t.Fatal("cross-project resume")
	}
}
func TestNoDuplicateSideEffects(t *testing.T) {
	for _, r := range []Outcome{{Err: errors.New("network")}, {Quota: true, Progress: true}, {Quota: true, Input: true, ID: otherID}, {Quota: true, ID: "../../file"}} {
		a := testApp(t)
		calls := 0
		err := a.execute(Options{Print: true, Prompt: "send"}, func(int, Options) Outcome {
			calls++
			return r
		}, available)
		if err == nil || calls != 1 {
			t.Fatal(err, calls)
		}
	}
}
func TestPreflight(t *testing.T) {
	a := testApp(t)
	zero := 0.0
	err := a.execute(Options{Print: true, Prompt: "request"}, func(n int, o Options) Outcome {
		if n != 2 || o.Prompt != "request" {
			t.Fatal(n, o)
		}
		return Outcome{Finished: true}
	}, func(n int, model string) Account {
		if n == 1 {
			return Account{q: Quota{Weekly: &Bucket{Fraction: &zero, Reset: time.Now().Add(time.Hour).Format(time.RFC3339)}}}
		}
		return available(n, model)
	})
	if err != nil {
		t.Fatal(err)
	}
}
func TestCLIFlags(t *testing.T) {
	for _, bad := range [][]string{{"--model"}, {"--conversation", "invalid"}, {"-p", "a", "-i", "b"}, {"--dangerously-skip-permissions"}, {"--settings", "{}"}, {"--server"}, {"--remote-agent"}} {
		if _, err := options(bad); err == nil {
			t.Error("bad flags accepted", bad)
		}
	}
	o, err := options([]string{"--mode", "plan", "-p", "Merhaba dünya", "--effort", "high"})
	if err != nil || !o.Print || o.Prompt != "Merhaba dünya" {
		t.Error(o, err)
	}
	if !slices.Contains(o.cliArgs(liveSettings()), "--no-server") || !strings.Contains(liveSettings(), `"useG1Credits":false`) {
		t.Error("unsafe settings")
	}
}
func TestSingleInstance(t *testing.T) {
	a := testApp(t)
	unlock, err := a.lock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.lock(); err == nil {
		t.Error("lock not enforced")
	}
	unlock()
	unlock, err = a.lock()
	if err != nil {
		t.Fatal(err)
	}
	unlock()
}

func TestRecheckAfterRefresh(t *testing.T) {
	a := testApp(t)
	done, err := a.startJob("terminal", "")
	mustApply(t, err)
	defer done()
	p := Pool{start: 2}
	reset := time.Now().Add(3 * time.Hour)
	for n := 1; n <= 3; n++ {
		p.remember(n, reset)
	}
	var seen []int
	read := func(n int, _ string) Account { seen = append(seen, n); return Account{} }
	if n, err := a.nextSlot(&p, "", read); n != 0 || err == nil || len(seen) > 0 {
		t.Fatal("retried before reset")
	}
	p.reset[0] = time.Now().Add(-time.Minute)
	if n, err := a.nextSlot(&p, "", read); n != 1 || err != nil || !slices.Equal(seen, []int{1}) {
		t.Fatal("refresh", n, err, seen)
	}
}

func TestMissingFractionAndAverage(t *testing.T) {
	data := []byte(`{"status":"SUCCESS","response":"Gemini Models\tWeekly Limit Remaining\t0%\t2030-02-17T01:20:00Z\n","command":{"data":{"groups":[{"name":"Gemini Models","buckets":[{"id":"gemini-weekly","window":"weekly"}]}]}}}`)
	q, err := parseUsage(data, "")
	if err != nil {
		t.Fatal(err)
	}
	if hit, _ := q.exhausted(); !hit {
		t.Fatal("explicit zero missed")
	}
	one := 1.0
	list := []Account{{q: q}, {q: Quota{Weekly: &Bucket{Fraction: &one}}}, {err: errSignedOut}}
	if avg := average(list, false); avg == nil || *avg.Fraction != 0.5 {
		t.Fatal("incorrect average")
	}
	if avg := average(list, true); avg != nil {
		t.Fatal("missing data must be unknown")
	}
}

func TestExactWorkspaceOnly(t *testing.T) {
	a := testApp(t)
	path := filepath.Join(a.data(1), "settings.json")
	if a.trustedHere(1) {
		t.Fatal("implicit trust")
	}
	raw, _ := json.Marshal(map[string]any{"trustedWorkspaces": []string{a.cwd}, "model": "Claude Sonnet 5.5 (Medium)"})
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if !a.trustedHere(1) {
		t.Fatal("explicit choice lost")
	}
	a.cwd = filepath.Join(a.cwd, "child")
	if a.trustedHere(1) {
		t.Fatal("trust extended to a different directory")
	}
	err := a.execute(Options{}, func(n int, o Options) Outcome {
		if group(o.Model) != "3p" {
			t.Error("saved model not preserved")
		}
		return Outcome{Finished: true}
	}, available)
	if err != nil {
		t.Fatal(err)
	}
}

func TestQuotaBeforePrompt(t *testing.T) {
	a := testApp(t)
	var calls int
	err := a.execute(Options{Print: true, Prompt: "first message"}, func(n int, o Options) Outcome {
		calls++
		if n == 1 {
			return Outcome{Quota: true}
		}
		if o.Prompt != "first message" || o.Pending {
			t.Fatal("new prompt lost")
		}
		return Outcome{Finished: true}
	}, available)
	if err != nil || calls != 2 {
		t.Fatal(err, calls)
	}
}

func TestShareCustomizations(t *testing.T) {
	a := testApp(t)
	cfg1 := a.config(1)
	for rel, content := range map[string]string{
		filepath.Join("plugins", "blender", "plugin.json"): `{"name":"blender"}`,
		filepath.Join("skills", "demo", "SKILL.md"):        "---\nname: demo\ndescription: demo\n---\n",
		filepath.Join("rules", "style.md"):                 "rules",
		"mcp_config.json":                                  `{"mcpServers":{"chrome-devtools":{"command":"node"}}}`,
		"skills.json":                                      `{"entries":[]}`,
		"plugins.json":                                     `{"entries":[]}`,
		"hooks.json":                                       `{"profile":1}`,
		"config.json":                                      `{"profile":1}`,
	} {
		p := filepath.Join(cfg1, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg2 := a.config(2)
	if err := os.MkdirAll(cfg2, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg2, "hooks.json"), []byte(`{"profile":2}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg2, "config.json"), []byte(`{"profile":2}`), 0600); err != nil {
		t.Fatal(err)
	}

	for _, n := range []int{2, 3} {
		if err := a.prepare(n); err != nil {
			t.Fatalf("prepare(%d): %v", n, err)
		}
		for _, rel := range []string{
			filepath.Join("plugins", "blender", "plugin.json"),
			filepath.Join("skills", "demo", "SKILL.md"),
			filepath.Join("rules", "style.md"),
			"mcp_config.json",
			"skills.json",
			"plugins.json",
		} {
			if _, err := os.Stat(filepath.Join(a.config(n), rel)); err != nil {
				t.Errorf("slot %d missing shared %s: %v", n, rel, err)
			}
		}
	}

	// Junctions stay live without re-running prepare.
	liveSkill := filepath.Join(cfg1, "skills", "live", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(liveSkill), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(liveSkill, []byte("live"), 0600); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(cfg2, "skills", "live", "SKILL.md")); err != nil || string(raw) != "live" {
		t.Fatalf("junction not live: %q %v", raw, err)
	}

	// Updating mcp_config.json in profile 1 updates profile 2 on prepare.
	updatedMCP := `{"mcpServers":{"chrome-devtools":{"command":"node","args":["--updated"]}}}`
	if err := os.WriteFile(filepath.Join(cfg1, "mcp_config.json"), []byte(updatedMCP), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.prepare(2); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(cfg2, "mcp_config.json")); err != nil || string(raw) != updatedMCP {
		t.Fatalf("mcp_config not synced: %q %v", raw, err)
	}

	// Per-profile hooks.json and config.json remain untouched.
	for _, name := range []string{"hooks.json", "config.json"} {
		if raw, err := os.ReadFile(filepath.Join(cfg2, name)); err != nil || string(raw) != `{"profile":2}` {
			t.Fatalf("%s overwritten: %q %v", name, raw, err)
		}
	}

	// An unexpected non-junction directory is never overwritten.
	b := testApp(t)
	unexpected := filepath.Join(b.config(2), "skills")
	if err := os.MkdirAll(unexpected, 0700); err != nil {
		t.Fatal(err)
	}
	if err := b.prepare(2); err == nil {
		t.Fatal("accepted unexpected non-junction skills directory")
	}
}
