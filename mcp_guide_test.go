package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// Tools and arguments that other parts of 6.4 add. Remove a name here once it
// exists.
var (
	plannedTools  = []string{}
	plannedFields = []string{}
)

func TestServerInstructionsReachTheClient(t *testing.T) {
	a := gitFixture(t)
	reply := talkMCP(t, a, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`)["1"]
	text := reply.Result.Instructions
	if text == "" || utf8.RuneCountInString(text) >= maxInstructions || len(text) >= maxInstructions {
		t.Fatal("missing or too long for clients that cut it", len(text))
	}
	if !reply.Result.Capabilities.Tools.ListChanged {
		t.Fatal("tool list changes are not declared")
	}
	for _, word := range []string{"neon_explore", "neon_delegate", "neon_review", "neon_research", "neon_image", "neon_media", "neon_consult", "neon_projects", "neon_status", "allow_upload", "wait_command", "background", "tests_passed", "neon proje mcp ac"} {
		if !strings.Contains(text, word) {
			t.Error("missing", word)
		}
	}
}

func TestGuidesNameOnlyExistingTools(t *testing.T) {
	for label, text := range map[string]string{"instructions": serverInstructions, "SKILL.md": string(neonSkillBody)} {
		for _, name := range regexp.MustCompile(`neon_[a-z_]*[a-z]`).FindAllString(text, -1) {
			if toolFields()[name] == nil && !slices.Contains(plannedTools, name) {
				t.Errorf("%s names %s", label, name)
			}
		}
		// An unknown argument is refused, so a wrong name costs Claude a turn.
		for _, m := range regexp.MustCompile(`\b([a-z_]+)=[a-z0-9"]`).FindAllStringSubmatch(text, -1) {
			known := slices.Contains(plannedFields, m[1])
			for _, fields := range toolFields() {
				known = known || fields[m[1]] != nil
			}
			if !known {
				t.Errorf("%s uses the argument %s", label, m[1])
			}
		}
	}
}

func TestToolTextsOfferTheBackgroundWait(t *testing.T) {
	for _, tool := range mcpTools() {
		text := tool["description"].(string)
		if strings.Contains(strings.ToLower(text), "poll neon_wait") || toolFields()[tool["name"].(string)]["request_id"] != nil && !strings.Contains(text, "wait_command") {
			t.Errorf("%s starts a job without wait_command: %s", tool["name"], text)
		}
	}
}

func TestShippedGuideIsReplacedAndEditsAreKept(t *testing.T) {
	config := t.TempDir()
	target := filepath.Join(config, "skills", "neon", "SKILL.md")
	mustApply(t, os.MkdirAll(filepath.Dir(target), 0700))
	mustApply(t, os.WriteFile(target, []byte("my own text"), 0600))
	if publishClaudeSkill(config, "", "kur", "neon", neonSkillBody) == nil {
		t.Fatal("overwrote a personal guide")
	}
	// The same check with a guide from the list of shipped ones.
	old := []byte("shipped before\n")
	known := shippedGuides
	defer func() { shippedGuides = known }()
	shippedGuides = append(slices.Clone(known), fmt.Sprintf("%x", sha256.Sum256(old)))
	mustApply(t, os.WriteFile(target, []byte("shipped before\r\n"), 0600))
	mustApply(t, publishClaudeSkill(config, "", "kur", "neon", neonSkillBody))
	if got, _ := os.ReadFile(target); string(got) != string(neonSkillBody) {
		t.Fatal("old guide kept")
	}
	for _, hash := range known {
		if !sha256HexPattern.MatchString(hash) {
			t.Error(hash)
		}
	}
}
