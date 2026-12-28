package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestQualityStopsOnUnchangedOrReturningPatch(t *testing.T) {
	for _, tc := range []struct {
		name    string
		repairs []string
		checks  int
		review  bool
	}{
		{"unchanged-review", []string{"a"}, 1, true},
		{"unchanged-test", []string{"a"}, 1, false},
		{"repeated-after-change", []string{"b", "a"}, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := gitFixture(t)
			id, e := a.addTaskWithAgents("preserve quota on stalled fixes", 1)
			mustApply(t, e)
			checks, review, repairs := 0, 0, 0
			e = a.workQueue(id, func(w *App, role, task string) (string, error) {
				value := "a"
				switch role {
				case "review":
					review++
					return `{"approved":false,"report":"add missing assertion"}`, nil
				case "repair":
					repairs++
					if repairs > len(tc.repairs) {
						return "", errors.New("unnecessary model call")
					}
					value = tc.repairs[repairs-1]
				case "swarm":
				default:
					return "", errors.New("unexpected role: " + role)
				}
				return "done", os.WriteFile(filepath.Join(w.cwd, "result.txt"), []byte(value+"\n"), 0600)
			}, func(string) error {
				checks++
				if !tc.review {
					return errors.New("expected test failure")
				}
				return nil
			})
			wantReview := 0
			if tc.review {
				wantReview = tc.checks
			}
			if e == nil || !strings.Contains(e.Error(), "ilerleme") || checks != tc.checks || review != wantReview || repairs != len(tc.repairs) {
				t.Fatalf("stalled work repeated: checks %d reviews %d repairs %d: %v", checks, review, repairs, e)
			}
			if gitValue(t, a.project, "status", "--porcelain") != "" {
				t.Fatal("applied stalled patch")
			}
			b, e := a.view()
			mustApply(t, e)
			item := b.find(id)
			if item.Phase != "başarısız" || item.Workspace == "" || !strings.Contains(item.Error, "ilerleme") {
				t.Fatalf("missing recovery detail: %+v", item)
			}
		})
	}
}
