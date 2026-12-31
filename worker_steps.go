package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Unmerged results are private to one task. No command, absolute path,
// session token or external side effect is replayed from this record.
type workerPlan struct {
	Models                                           []string
	ID, Project, Checkpoint, Base, Head, Goal, Model string
	Branch                                           bool
	Tasks                                            []string
	Scopes                                           [][]string
	Finished                                         []*workerStep
}

type workerStep struct {
	Patch      []byte
	Files      []string
	DurationMs int64
	Summary    string
}

func (a *App) stepFile(id string) string {
	return filepath.Join(a.root, "steps", projectHash(a.project), id+".bin")
}

func workerRoles(n int) []string {
	switch n {
	case 1:
		return []string{"Uygulama"}
	case 2:
		return []string{"Uygulama", "Test"}
	default:
		return []string{"Arayüz", "İş mantığı", "Test"}
	}
}

func (a *App) startSteps(plan *workerPlan, parent string, rows []specialistRun) error {
	if a.flow == nil {
		return nil
	}
	plan.ID = a.flow.id
	plan.Project = projectHash(a.project)
	plan.Model = a.flow.model
	plan.Branch = a.flow.branch
	if err := savePrivate(a.stepFile(plan.ID), plan); err != nil {
		return err
	}
	return a.update(plan.ID, "Uzman planı kaydedildi", func(t *taskItem) {
		t.Agents = len(rows)
		t.Specialists = rows
		t.WorkersPending = true
		if t.Delegate != nil {
			t.Delegate.Unplanned = false
		}
		t.WorkerDir = filepath.Base(parent)
	})
}

func (a *App) finishSteps(workspace string) error {
	if a.flow == nil {
		return nil
	}
	if err := a.update(a.flow.id, "Birleştirme tamamlandı", func(t *taskItem) {
		t.Workspace = workspace
		t.WorkersPending = false
		t.WorkerDir = ""
	}); err != nil {
		return err
	}
	if err := os.Remove(a.stepFile(a.flow.id)); err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(os.Stderr, "  Neon • Geçici uzman kaydı temizlenemedi.")
	}
	return nil
}

func (a *App) collectWorker(dir, base string, scope []string, r *swarmResult) error {
	if r.err != nil {
		return r.err
	}
	unlock, err := a.guard(checkpointGuard)
	if err != nil {
		return err
	}
	r.patch, r.paths, err = collectPatch(dir, base)
	unlock()
	if err != nil {
		return err
	}
	if e := a.checkAllowedFiles(r.paths); e != nil {
		return e
	}
	if len(r.patch) > 16<<20 {
		return errors.New("uzman yaması 16 MB sınırını aşıyor")
	}
	for _, p := range r.paths {
		if !filepath.IsLocal(p) || sensitive(p) || a.delegated() && a.flow.delegation.PatchOnly && protectedName(p) {
			return errors.New("korumalı adı olan bir dosya oluşturuldu veya değiştirildi. Görevde başka bir dosya adı isteyin")
		}
		if len(scope) > 0 && !matchesScopeDigests(p, scope) {
			return fmt.Errorf("izinli dosya kapsamı dışına çıktı: %q", p)
		}
	}
	return nil
}

// Only the receiver writes the encrypted journal. Each completed result is
// saved before waiting for the other workers, including when a peer fails.
func (a *App) saveWorker(plan *workerPlan, i int, role string, r *swarmResult) error {
	item := specialistRun{Role: role, DurationMs: r.durationMs, Files: r.paths, Error: sanitizeError(r.err), State: "başarısız"}
	if r.err == nil {
		b, e := a.view()
		if e != nil {
			return e
		}
		if !b.NoMemory && !hasSecret(r.answer) {
			item.Summary = short(r.answer, 240)
		}
		item.State = "kaydedildi"
		plan.Finished[i] = &workerStep{Patch: r.patch, Files: r.paths, DurationMs: r.durationMs, Summary: item.Summary}
		if e = savePrivate(a.stepFile(plan.ID), plan); e != nil {
			return e
		}
	}
	return a.alter(func(b *board) error {
		t := b.find(plan.ID)
		if t == nil || !t.WorkersPending || len(t.Specialists) != len(plan.Tasks) {
			return errors.New("uzman kaydı değişti")
		}
		if b.NoMemory {
			item.Summary = ""
		}
		t.Specialists[i] = item
		t.When = time.Now().UnixMilli()
		b.log(t.ID, fmt.Sprintf("Uzman %d • %s", i+1, item.State))
		return nil
	})
}

const workerInstruction = "Yalnız bu çalışma kopyasında verilen bölümü uygula. Dosyalar için yalnız read_file, view_file ve yerleşik dosya düzenleme araçlarını kullan. Dosya bulmak ve içinde aramak için list_dir, find_by_name ve grep_search kullanabilirsin. Komut çalıştırma, run_command kullanma. Başka klasöre yazma. Git komutu, ağ, dağıtım, paket indirme veya dış işlem yapma. Sonucu kısaca bildir.\n"

func (a *App) workerPrompt(role, part string) string {
	task := part + a.taskContext(part)
	if a.delegated() && len(a.flow.delegation.AllowedPaths) > 0 {
		task += "\nOnly change files matching these allowed project paths: " + strings.Join(a.flow.delegation.AllowedPaths, ", ")
	}
	if a.flow != nil {
		task = "Uzmanlık: " + role + ". " + task
	}
	return workerInstruction + task
}

func (a *App) runSpecialists(plan *workerPlan, parent string, scopes [][]string, create func(string) (string, error), agent swarmAgent) ([]swarmResult, error) {
	count := len(plan.Tasks)
	roles := workerRoles(count)
	workerBase := plan.Base
	if a.delegated() {
		if d := a.flow.delegation; d.Seed != "" {
			workerBase = d.Seed
		}
		for i, model := range plan.Models {
			switch model {
			case neonBoss:
				roles[i] = "Neon"
			case heliumWorker:
				roles[i] = "Helium"
			default:
				return nil, errors.New("bilinmeyen uzman modeli")
			}
		}
	}
	rows := make([]specialistRun, count)
	dirs := make([]string, count)
	results := make([]swarmResult, count)
	pending := 0
	for i, role := range roles {
		if old := plan.Finished[i]; old != nil {
			results[i] = swarmResult{patch: old.Patch, paths: old.Files, durationMs: old.DurationMs, answer: "Önceki aşamada tamamlandı"}
			rows[i] = specialistRun{Role: role, State: "korundu", DurationMs: old.DurationMs, Files: old.Files, Summary: old.Summary}
			continue
		}
		pending++
		rows[i] = specialistRun{Role: role, State: "çalışıyor"}
		dir, err := create(fmt.Sprintf("agent-%d", i+1))
		if err != nil {
			return nil, err
		}
		dirs[i] = dir
	}
	if err := a.startSteps(plan, parent, rows); err != nil {
		return nil, err
	}
	label := "Uzman çalışıyor"
	if count > 1 {
		label = fmt.Sprintf("%d uzman çalışıyor", count)
	}
	if pending < count {
		label = fmt.Sprintf("%d uzman korundu • %d uzman kaldı", count-pending, pending)
	}
	if err := a.stage(label); err != nil {
		return nil, err
	}
	var wg sync.WaitGroup
	done := make(chan int, count)
	for i, dir := range dirs {
		if dir == "" {
			continue
		}
		worker := *a
		worker.cwd = dir
		worker.specialty = roles[i]
		if a.delegated() {
			flow := *a.flow
			flow.model = plan.Models[i]
			worker.flow = &flow
			worker.workerIndex = i + 1
		}
		if len(scopes) == count {
			worker.allowedScope = scopes[i]
		}
		prompt := a.workerPrompt(roles[i], plan.Tasks[i])
		wg.Go(func() {
			r := &results[i]
			started := time.Now()
			fmt.Fprintf(os.Stderr, "  Neon • Ajan %d başladı\n", i+1)
			r.answer, r.err = worker.invokeAgent(agent, "swarm", prompt)
			r.durationMs = time.Since(started).Milliseconds()
			done <- i
		})
	}
	// Git for Windows may fail if two linked worktrees publish the same
	// object at once. Serialize only staging, never the model requests.
	for range pending {
		i := <-done
		var scope []string
		if len(scopes) == count {
			scope = scopes[i]
		}
		r := &results[i]
		r.err = a.collectWorker(dirs[i], workerBase, scope, r)
		if a.flow != nil {
			if e := a.saveWorker(plan, i, roles[i], r); e != nil {
				r.err = errors.Join(r.err, e)
			}
		}
	}
	wg.Wait()
	for i, r := range results {
		if r.err != nil {
			return nil, fmt.Errorf("ajan %d: %w", i+1, r.err)
		}
	}
	return results, nil
}

func workerFiles(results []swarmResult) (map[string]int, error) {
	ownership := map[string]int{}
	for i, r := range results {
		fmt.Printf("\n  Ajan %d • %d dosya\n%s\n", i+1, len(r.paths), r.answer)
		for _, file := range r.paths {
			key := strings.ToLower(filepath.Clean(file))
			if prev := ownership[key]; prev != 0 {
				return nil, fmt.Errorf("dosya çakışması: %q, ajan %d ve %d. Projeye uygulanmadı", file, prev, i+1)
			}
			ownership[key] = i + 1
		}
	}
	return ownership, nil
}

// Only an explicit request may start new model work after an interruption.
// Prefer an already verified transaction to repeating any quality checks.
func (a *App) resumeTask(id string, agent swarmAgent, check func(string) error) error {
	if !checkpointID.MatchString(id) {
		return errors.New("geçersiz görev kimliği")
	}
	b, err := a.view()
	if err != nil {
		return err
	}
	t := b.find(id)
	if t == nil || b.Blocked || t.Owner != "" || (t.Phase != "kesildi" && t.Phase != "başarısız") {
		return errors.New("sürdürülebilir bir görev bulunamadı")
	}
	if t.WorkersPending {
		if a.cli != "" {
			end := markSession()
			defer end()
			_ = ensureTray()
		}
		return a.processQueue(id, true, agent, check)
	}
	if t.Phase == "kesildi" && len(t.Files) > 0 {
		return a.restoreRun(id)
	}
	if t.Workspace != "" {
		return a.checkMerged(id, "", agent, check, true)
	}
	return errors.New("henüz kurtarılabilir bir aşama yok. Görevi inceleyin")
}

func (p *workerPlan) matches(t *taskItem) bool {
	return t != nil && t.WorkersPending && t.Workspace == "" && t.Owner == "" &&
		(t.Phase == "kesildi" || t.Phase == "başarısız") &&
		t.ID == p.ID && t.Checkpoint == p.Checkpoint && t.Base == p.Base && t.StartHead == p.Head &&
		t.Task == p.Goal && t.Model == p.Model && t.BranchOnly == p.Branch && t.Agents == len(p.Tasks)
}

func (a *App) loadSteps(id string) (*workerPlan, error) {
	return a.readWorkerJournal(id, false)
}
func (a *App) readWorkerJournal(id string, adapt bool) (*workerPlan, error) {
	if !checkpointID.MatchString(id) {
		return nil, errors.New("geçersiz görev kimliği")
	}
	b, err := a.view()
	if err != nil {
		return nil, err
	}
	if b.Blocked || b.Paused {
		return nil, errors.New("otomasyon kapalı veya kuyruk duraklatıldı")
	}
	t := b.find(id)
	var plan workerPlan
	if err := loadPrivate(a.stepFile(id), &plan); err != nil || plan.ID == "" {
		return nil, errors.New("uzman kayıt dosyası bulunamadı veya bozuk")
	}
	n := len(plan.Tasks)
	if n < 1 || n > slots || len(plan.Finished) != n || !plan.matches(t) || plan.Project != projectHash(a.project) || !checkpointID.MatchString(plan.Checkpoint) {
		return nil, errors.New("uzman kaydı bu görevle eşleşmiyor")
	}
	if err = budgetError(t, &b); err != nil {
		return nil, err
	}
	if _, _, err = validatePlanScopes(n, plan.Scopes); err != nil {
		return nil, err
	}
	for i, step := range plan.Finished {
		if strings.TrimSpace(plan.Tasks[i]) == "" {
			return nil, errors.New("uzman görevi eksik")
		}
		if step == nil && len(t.Specialists) > i && (t.Specialists[i].State == "kaydedildi" || t.Specialists[i].State == "korundu") {
			return nil, errors.New("tamamlanan uzmanın kaydı eksik. Otomatik tekrar durduruldu")
		}
		if step != nil && (len(step.Patch) > 16<<20 || (len(step.Patch) == 0) != (len(step.Files) == 0)) {
			return nil, errors.New("uzman yaması geçersiz")
		}
	}
	at := "HEAD"
	if t.pinned() && !adapt {
		at = plan.Head
	}
	head, err := gitText(a.project, "rev-parse", "--verify", "--end-of-options", at+"^{commit}")
	if err != nil || (!adapt && head != plan.Head) {
		return nil, fmt.Errorf("Git HEAD değişti. Yeni bir görev başlatın veya ayrı bir dal için neon kuyruk uyarla %s kullanın", id)
	}
	base, err := gitText(a.project, "rev-parse", "--verify", checkpointPrefix+plan.Checkpoint)
	if err != nil || base != plan.Base {
		return nil, errors.New("başlangıç kontrol noktası değişti")
	}
	if !adapt && !plan.Branch && a.verifyBase(base) != nil {
		return nil, errors.New("ana proje değişti, tamamlanan uzmanlar korundu")
	}
	return &plan, nil
}

func (t taskItem) savedWorkers() int {
	n := 0
	for _, s := range t.Specialists {
		if s.State == "kaydedildi" || s.State == "korundu" {
			n++
		}
	}
	return n
}
