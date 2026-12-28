package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepairRounds(t *testing.T) {
	for _, n := range []int{0, 3} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			a := gitFixture(t)
			for _, bad := range []string{"-1", "09", "6", "a"} {
				if a.projectOptions([]string{"duzeltme", bad}) == nil {
					t.Fatal("bad limit", bad)
				}
			}
			b, e := a.view()
			mustApply(t, e)
			if b.repairLimit() != 2 {
				t.Fatal("expected v5 default")
			}
			mustApply(t, a.projectOptions([]string{"duzeltme", fmt.Sprint(n)}))
			id, e := a.addTaskWithAgents("sepet", 1)
			mustApply(t, e)
			fixes, checks := 0, 0
			e = a.workQueue(id, func(w *App, role, prompt string) (string, error) {
				switch role {
				case "review":
					return `{"approved":true,"report":"geçti"}`, nil
				case "repair":
					if !strings.Contains(prompt, "TestSepet") || strings.Contains(prompt, "private-value") || fixes > 0 && !strings.Contains(prompt, "Önceki") {
						return "", errors.New("missing safe diagnostics " + prompt)
					}
					fixes++
				case "swarm":
				default:
					return "", errors.New("unexpected role")
				}
				return "done", os.WriteFile(filepath.Join(w.cwd, "cart.txt"), []byte(fmt.Sprintln(fixes)), 0600)
			}, func(dir string) error {
				checks++
				if checks <= 3 {
					return fmt.Errorf("TestSepet %d failed\nACCESS_TOKEN=private-value", checks)
				}
				return nil
			})
			if fixes != n || checks != n+1 || n == 0 && e == nil || n > 0 && e != nil {
				t.Fatalf("limit %d fixes %d checks %d: %v", n, fixes, checks, e)
			}
			b, e = a.view()
			mustApply(t, e)
			item := b.find(id)
			if strings.Contains(item.Error, "private-value") || len(item.Repairs) != n || item.CallsByRole["repair"] != n {
				t.Fatal(item)
			}
		})
	}
}

func TestRepairUnavailableAgent(t *testing.T) {
	a := gitFixture(t)
	id, e := a.addTask("test")
	mustApply(t, e)
	a.flow = &automation{id: id}
	if e = a.repair(a.project, &taskItem{ID: id}, "Test", "failure", nil, 1); e == nil || !strings.Contains(e.Error(), "model bağlantısı") {
		t.Fatal(e)
	}
}

func TestBoundedDiagnostics(t *testing.T) {
	raw := "api-key=test\n" + strings.Repeat("a", 4600) + "\nFAIL TestSepet"
	if s := safeDiagnostic(raw); !strings.Contains(s, "FAIL TestSepet") || len(s) > 3100 || strings.Contains(s, "api-key") {
		t.Fatal("diagnostic tail lost")
	}
	if s := safeDiagnostic("access_token=private-value"); s == "" || strings.Contains(s, "private-value") {
		t.Fatal(s)
	}
}
