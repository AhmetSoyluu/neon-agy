package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newWorkerCommit(t *testing.T, a *App, name string) string {
	t.Helper()
	mustApply(t, os.WriteFile(filepath.Join(a.project, name), []byte("user version\n"), 0600))
	_ = gitValue(t, a.project, "add", "--", name)
	_ = gitValue(t, a.project, "commit", "-qm", "advance head")
	return gitValue(t, a.project, "rev-parse", "HEAD")
}

func TestAdaptConservativeImpact(t *testing.T) {
	if _, e := adaptationChanges([]byte("other.ts\x00"), [][]string{{"app.ts"}, {"foo.ts"}}); e == nil {
		t.Fatal("accepted unscoped code")
	}
	for _, tc := range []struct {
		file, scope, patch string
		want               bool
	}{
		{"ui/theme.ts", "ui/index.ts", "import Theme from './Theme'", true},
		{"ui/theme.ts", "api/index.ts", "No UI imports", false},
		{"store/model.go", "store/entry.go", "func place()", true},
		{"store/model.go", "ui", "func place()", false},
		{"store/new.go", "store", "func place()", true},
	} {
		if got := affectedWorker("task", &workerStep{Patch: []byte(tc.patch)}, []string{tc.scope}, []string{tc.file}); got != tc.want {
			t.Errorf("impact %v: %t", tc, got)
		}
	}
}

func TestAdaptWorkersToNewHead(t *testing.T) {
	for _, tc := range []struct {
		file  string
		calls [3]int
		total int
	}{{"notes.md", [3]int{1, 2, 1}, 6}, {"file-1.txt", [3]int{2, 2, 1}, 7}} {
		t.Run(tc.file, func(t *testing.T) {
			a, id, s := interruptedSpecialists(t, false)
			head := newWorkerCommit(t, a, tc.file)
			s.fail = 0
			if e := a.resumeTask(id, s.run, verifyCombined); e == nil || !strings.Contains(e.Error(), "HEAD") {
				t.Fatal(e)
			}
			mustApply(t, a.adaptTask(id, s.run, verifyCombined))
			b, e := a.view()
			mustApply(t, e)
			old := b.find(id)
			if old == nil || old.Phase != "iptal" || old.WorkersPending || old.AdaptedTo == "" {
				t.Fatal(old)
			}
			item := b.find(old.AdaptedTo)
			if item == nil || item.Phase != "tamamlandı" || !item.BranchOnly || item.Branch != "neon/"+item.ID || item.StartHead != head || item.ModelCalls != tc.total {
				t.Fatal(item)
			}
			if s.calls != tc.calls || s.plans != 1 || s.reviews != 1 {
				t.Fatal("wrong work replayed", s.calls, s.plans, s.reviews)
			}
			if gitValue(t, a.project, "show", item.Branch+":file-3.txt") != "safely completed file-3.txt" || gitValue(t, a.project, "rev-parse", item.Branch+"^") != head {
				t.Fatal("missing result on new base")
			}
			if gitValue(t, a.project, "status", "--porcelain") != "" || gitValue(t, a.project, "show", "HEAD:"+tc.file) != "user version" {
				t.Fatal("changed source")
			}
			if e = a.adaptTask(id, s.run, verifyCombined); e == nil || s.calls != tc.calls {
				t.Fatal("adapted twice")
			}
		})
	}
}

func TestAdaptPreflightNoSpendingOrDestructiveReplacement(t *testing.T) {
	a, id, s := interruptedSpecialists(t, false)
	s.fail = 0
	record := a.stepFile(id)
	var p workerPlan
	mustApply(t, loadPrivate(record, &p))
	reject := func() {
		t.Helper()
		if e := a.adaptTask(id, s.run, verifyCombined); e == nil {
			t.Fatal("unexpected success")
		}
		b, e := a.view()
		mustApply(t, e)
		if s.calls != [3]int{1, 1, 1} || s.plans != 1 || s.reviews != 0 || len(b.Tasks) != 1 || !b.find(id).WorkersPending || b.find(id).ModelCalls != 4 {
			t.Fatal("changed task or used calls", s, b.Tasks)
		}
	}
	reject()
	_ = newWorkerCommit(t, a, "notes.md")
	temp := filepath.Join(a.project, "local.txt")
	mustApply(t, os.WriteFile(temp, []byte("local"), 0600))
	reject()
	mustApply(t, os.Remove(temp))
	mustApply(t, a.projectOptions([]string{"butce", "4"}))
	reject()
	mustApply(t, a.projectOptions([]string{"butce", "0"}))
	bad := p
	bad.Scopes = nil
	mustApply(t, savePrivate(record, &bad))
	reject()
	original := *p.Finished[0]
	p.Finished[0].Files = []string{"file-3.txt"}
	mustApply(t, savePrivate(record, &p))
	reject()
	p.Finished[0].Files = original.Files
	p.Finished[0].Patch = p.Finished[2].Patch
	mustApply(t, savePrivate(record, &p))
	reject()
	p.Finished[0] = &original
	mustApply(t, savePrivate(record, &p))
	_ = newWorkerCommit(t, a, "go.mod")
	reject()
}
