package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestMediaPoolAllThree(t *testing.T) {
	a := testApp(t)
	if err := a.bookmark(Bookmark{ID: testID, Model: "previous", Pending: true}); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(a.bookmarkFile())
	var visited []int
	data, err := a.mediaPool("gemini-test", func(n int, model string) Account {
		if model != "gemini-test" {
			t.Fatal(model)
		}
		return Account{slot: n}
	}, func(n int) (mediaReply, Outcome) {
		visited = append(visited, n)
		if n < 3 {
			return mediaReply{Response: "must not leak"}, a.classifyResult(n, "gemini-test", Outcome{Message: "Model quota exhausted"}, nil)
		}
		return mediaReply{Read: true, Response: "third"}, Outcome{Finished: true}
	})
	if err != nil || !slices.Equal(visited, []int{1, 2, 3}) || data.Response != "third" || data.Slot != 3 || !data.Read || a.cfg.Active != 3 {
		t.Fatal(err, data, visited, a.cfg.Active)
	}
	after, _ := os.ReadFile(a.bookmarkFile())
	if string(before) != string(after) {
		t.Fatal("media task changed project bookmark")
	}
	if err := a.load(); err != nil || a.cfg.Active != 3 {
		t.Fatal("next slice should start on 3")
	}
}
func TestMediaPoolPolicy(t *testing.T) {
	for _, c := range []struct {
		name      string
		start     int
		manual    bool
		want      []int
		ok, quota bool
	}{
		{"preflight", 1, false, []int{3}, true, false},
		{"manual", 2, true, []int{2}, false, true},
		{"full", 2, false, []int{2, 3, 1}, false, true},
		{"permission", 1, false, []int{1}, false, false},
		{"unread", 1, false, []int{1}, false, false},
		{"empty", 1, false, []int{1}, false, false},
		{"prose", 3, false, []int{3}, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := testApp(t)
			a.cfg.Active = c.start
			a.cfg.Manual = c.manual
			var seen []int
			rep, err := a.mediaPool("gemini-test", func(n int, _ string) Account {
				v := Account{slot: n}
				if c.manual && n != 2 {
					t.Fatal("manual mode touched another account")
				}
				if c.name == "preflight" {
					zero := 0.0
					if n == 1 {
						v.q.Short = &Bucket{Fraction: &zero}
					}
					if n == 2 {
						v.err = errors.New("identity changed")
					}
				}
				return v
			}, func(n int) (mediaReply, Outcome) {
				seen = append(seen, n)
				switch c.name {
				case "manual", "full":
					return mediaReply{}, Outcome{Quota: true}
				case "permission":
					return mediaReply{}, a.classifyResult(n, "gemini-test", Outcome{Message: "permission denied"}, nil)
				case "unread":
					return mediaReply{Response: "fabricated"}, Outcome{Finished: true}
				case "empty":
					return mediaReply{Read: true}, Outcome{Finished: true}
				}
				return mediaReply{Read: true, Response: "Model quota exhausted"}, Outcome{Finished: true}
			})
			if !slices.Equal(seen, c.want) || (err == nil) != c.ok || rep.Exhausted != c.quota || (!c.ok && rep.Response != "") {
				t.Fatal(seen, rep, err)
			}
		})
	}
}

func TestMediaToolEvidence(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "girdi.mp4")
	for _, c := range []struct {
		name, tool, state, path string
		ok                      bool
	}{
		{"done", "read_file", "DONE", target, true},
		{"relative", "view_file", "DONE", "girdi.mp4", true},
		{"uri", "read_file", "DONE", "file:///" + filepath.ToSlash(target), true},
		{"other-file", "read_file", "DONE", "../girdi.mp4", false},
		{"other-tool", "run_command", "DONE", target, false},
		{"started", "read_file", "ACTIVE", target, false},
		{"empty", "read_file", "DONE", "", false},
		{"unc", "read_file", "DONE", "file://invalid/share/girdi.mp4", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			step := map[string]any{"step_type": "tool", "tool_name": c.tool, "state": c.state, "tool_info": map[string]any{"parameters": map[string]string{"Path": c.path}}}
			b, _ := json.Marshal(map[string]any{"event": "step_update", "step_update": step})
			r := strings.NewReader(string(b) + "\n" + `{"event":"result","result":{"status":"SUCCESS","response":"blue","usage":{"input_tokens":9}}}`)
			var reply mediaReply
			out := scanTurn(r, io.Discard, io.Discard, func(e turnEvent) error { return reply.observe(e, target) })
			if (out.Err == nil && out.Finished && reply.Read && reply.Response == "blue" && len(reply.Usage) > 0) != c.ok {
				t.Fatal(out, reply)
			}
		})
	}
}

func TestMediaStaging(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "dilim-02.mp4")
	if err := os.WriteFile(src, []byte("media slice"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "private.md"), []byte("must stay"), 0600); err != nil {
		t.Fatal(err)
	}
	r := mediaRequest{File: src, Prompt: "Open the file dilim-02.mp4 in the current folder with your file reading tool", Seconds: 12}
	dst, err := r.stage()
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dst)
	f, _ := os.ReadDir(dst)
	if len(f) != 1 || f[0].Name() != "dilim-02.mp4" {
		t.Fatal(f)
	}
	tmp := filepath.Join(dst, f[0].Name())
	_ = os.WriteFile(tmp, []byte("changed"), 0600)
	if b, _ := os.ReadFile(src); string(b) != "media slice" {
		t.Fatal("original touched")
	}
	for _, bad := range []mediaRequest{
		{File: src, Prompt: "answer arbitrary question", Seconds: 10},
		{File: "dilim-02.mp4", Prompt: r.Prompt, Seconds: 10},
		{File: src, Prompt: r.Prompt, Seconds: 0},
		{File: filepath.Join(root, "private.md"), Prompt: r.Prompt, Seconds: 1},
	} {
		if _, e := bad.stage(); e == nil {
			t.Fatal("invalid request accepted")
		}
	}
}

func TestClaudeSkillScopeAndConflicts(t *testing.T) {
	base := t.TempDir()
	self := filepath.Join(base, "a b", "neon.exe")
	target := filepath.Join(base, "skills", "kulak-goz", "SKILL.md")
	for _, action := range []string{"kur", "kur", "durum"} {
		if err := manageClaudeSkill(base, self, action); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(target)
	if err != nil || !strings.Contains(string(got), filepath.ToSlash(self)) || strings.Contains(string(got), "@@NEON@@") || strings.Contains(string(got), "allowed-tools:") {
		t.Fatal(err)
	}
	if err := manageClaudeSkill(base, self, "kaldir"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("not removed")
	}
	if err := manageClaudeSkill(base, self, "kur"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("user edits"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"kur", "durum", "kaldir"} {
		if manageClaudeSkill(base, self, action) == nil {
			t.Fatal("should protect existing file")
		}
	}
	if text, _ := os.ReadFile(target); string(text) != "user edits" {
		t.Fatal("user skill lost")
	}
	if _, err := os.Stat(filepath.Join(base, "settings.json")); !os.IsNotExist(err) {
		t.Fatal("settings changed")
	}
}
