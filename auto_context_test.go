package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestContextualModelRecommendation(t *testing.T) {
	list := "gemini-test-low\ngemini-test-medium\ngemini-test-high"
	inventory := projectMap{Matched: true, Files: []mapEntry{
		{Path: "lib/cart.ts", UsedBy: []string{"app.ts", "checkout.ts", "receipts.ts"}},
		{Path: "service/order.go"}, {Path: "tests/cart.test.ts"}, {Path: "cart.html"},
	}}
	for _, tc := range []struct{ goal, tier, want string }{
		{"cart.ts için yazım düzelt", "auto", "high"},
		{"renk için metin", "auto", "low"},
		{"cart.ts ve order.go ile cart.html güncelle", "", "high"},
		{"cart.ts için yazım düzelt", "low", "low"},
		{"eşzamanlı erişimde veri yarışı", "", "high"},
		{"migration", "medium", "medium"},
	} {
		d := modelChoice(list, tc.goal, tc.tier, inventory)
		if !strings.HasSuffix(d.Model, tc.want) || d.Reason == "" {
			t.Errorf("%s: %+v", tc.goal, d)
		}
	}
	if d := modelChoice("gemini-special-medium", "security", "high", inventory); d.Model != "gemini-special-medium" || !strings.Contains(d.Reason, "katalog") {
		t.Fatal("fallback not explained", d)
	}
	if d := modelChoice("no models", "typo", "", inventory); d.Model != "" {
		t.Fatal(d)
	}
}

func TestContextualModelMapIgnoresPartialFilenames(t *testing.T) {
	a := mapFixture(t, map[string]string{
		"lib/cart.ts": "export const cart = 2",
		"a.ts":        "import {cart} from './lib/cart';",
		"b.ts":        "import {cart} from './lib/cart';",
		"c.ts":        "import {cart} from './lib/cart';",
	})
	goal := "lib/cart.ts içinde yazım düzelt"
	inventory, e := mapProject(a.project, goal)
	mustApply(t, e)
	if tier, _ := taskDifficulty(goal, inventory); tier != "high" {
		t.Fatal("missing mapped fan-in", inventory)
	}
	if tier, _ := taskDifficulty("cart.tsx yazım düzelt", inventory); tier != "low" {
		t.Fatal("partial filename", tier)
	}
	if tier, _ := taskDifficulty("other/cart.ts yazım düzelt", inventory); tier != "low" {
		t.Fatal("wrong folder", tier)
	}
}

func TestRelevantRecallDuringAutoAndMemoryOff(t *testing.T) {
	a := gitFixture(t)
	for _, s := range []string{"Ödeme ekranı kuruş hesabıyla çalışır", "Renk paleti sabit", "ödeme secret key=hidden"} {
		_, err := a.addNote("karar", s)
		mustApply(t, err)
	}
	mustApply(t, a.alter(func(b *board) error {
		b.Tasks = append(b.Tasks, taskItem{Task: "ödeme alanı", Phase: "tamamlandı", Summary: "kuruş yuvarlama düzeltildi"}, taskItem{Task: "ödeme yapılandır", Phase: "başarısız", Summary: "hatalı sonuç"})
		return nil
	}))
	other := *a
	other.project = t.TempDir()
	if text, err := other.relevantContext("odeme"); err != nil || text != "" {
		t.Fatal("cross-project recall", text, err)
	}
	for _, enabled := range []bool{true, false} {
		mustApply(t, a.alter(func(b *board) error { b.NoMemory = !enabled; return nil }))
		id, err := a.addTaskWithAgents("payment ekranını güncelle", 1)
		mustApply(t, err)
		err = a.workQueue(id, func(w *App, role, prompt string) (string, error) {
			if role != "swarm" || strings.Contains(prompt, "Renk paleti") || strings.Contains(prompt, "hidden") || strings.Contains(prompt, "hatalı sonuç") || strings.Contains(prompt, "kuruş hesabı") != enabled || strings.Contains(prompt, "yuvarlama") != enabled {
				return "", errors.New("unexpected memory " + prompt)
			}
			return "ready", nil
		}, verifyCombined)
		mustApply(t, err)
	}
}

func TestAutoRoleMemoryAndReviewWriteHooks(t *testing.T) {
	a := gitFixture(t)
	_, e := a.addNote("karar", "always present in interactive sessions")
	mustApply(t, e)
	for _, role := range []string{"plan", "swarm", "repair", "review"} {
		a.job.Kind = role
		if got := a.projectEvent("_memory", nil); got != (struct{}{}) {
			t.Fatal("unexpected broad injection", role, got)
		}
		if role == "review" || role == "plan" {
			decision, ok := a.projectEvent("_write", strings.NewReader("{}")).(map[string]string)
			if !ok || decision["decision"] != "deny" {
				t.Fatal("write permission", decision)
			}
		}
	}
}

func TestAutoIsolatedReviewAndFixLearning(t *testing.T) {
	a := gitFixture(t)
	_, e := a.addNote("karar", "sepet ürünleri ayrıdır")
	mustApply(t, e)
	id, e := a.addTaskWithAgents("sepet durumunu düzelt", 1)
	mustApply(t, e)
	checks := 0
	e = a.workQueue(id, func(w *App, role, prompt string) (string, error) {
		switch role {
		case "swarm", "repair":
			return "worker-only-secret", os.WriteFile(filepath.Join(w.cwd, "sepet.txt"), []byte(role+"\n"), 0600)
		case "review":
			if _, e := os.Stat(filepath.Join(w.cwd, "sepet.txt")); !os.IsNotExist(e) || repository(w.cwd) != "" || strings.Contains(prompt, "worker-only-secret") || strings.Contains(prompt, "ürünleri ayrıdır") {
				return "", errors.New("review not isolated")
			}
			if !strings.Contains(prompt, "+repair") {
				return "", errors.New("review missing actual patch")
			}
			return `{"approved":true,"report":"İndirim sonrası toplam yeniden hesaplandı"}`, nil
		}
		return "", errors.New("unexpected role")
	}, func(dir string) error {
		checks++
		if checks == 1 {
			return errors.New("short totals")
		}
		return nil
	})
	mustApply(t, e)
	_, e = a.pruneTasks()
	mustApply(t, e)
	text, e := a.relevantContext("sepet")
	mustApply(t, e)
	if !strings.Contains(text, "İndirim sonrası") || strings.Contains(text, "short totals") {
		t.Fatal("repair was lost or stored raw test output", text)
	}
	raw, e := os.ReadFile(a.memoryPath())
	mustApply(t, e)
	if bytes.Contains(raw, []byte("hesaplandı")) {
		t.Fatal("plaintext fix")
	}
}

func TestDraftTaskCannotDispatch(t *testing.T) {
	a := gitFixture(t)
	id, e := a.addTask("queued")
	mustApply(t, e)
	mustApply(t, a.update(id, "", func(t *taskItem) { t.Phase = "taslak" }))
	mustApply(t, a.editTask(id, "draft", 2))
	mustApply(t, a.workQueue("", func(*App, string, string) (string, error) { return "", errors.New("draft ran") }, nil))
	n, e := a.pruneTasks()
	mustApply(t, e)
	if n != 0 {
		t.Fatal(n)
	}
	mustApply(t, a.queue([]string{"iptal", id}))
}
