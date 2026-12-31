package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

const (
	studioGuard = checkpointGuard + 1
	meterGuard  = studioGuard + 1
	statsGuard  = meterGuard + 1
)

type specialistRun struct {
	State      string   `json:"State,omitempty"`
	Role       string   `json:"Role"`
	Files      []string `json:"Files,omitempty"`
	Summary    string   `json:"Summary,omitempty"`
	Error      string   `json:"Error,omitempty"`
	DurationMs int64    `json:"DurationMs,omitempty"`
}

type taskTemplate struct {
	Name       string `json:"Name"`
	Task       string `json:"Task"`
	Agents     int    `json:"Agents,omitempty"`
	BranchOnly bool   `json:"BranchOnly,omitempty"`
}

type taskItem struct {
	Delegate                                          *delegation       `json:",omitempty"`
	AdaptedTo                                         string            `json:",omitempty"`
	IssueRef                                          string            `json:",omitempty"`
	Repairs                                           []string          `json:",omitempty"`
	PageTest                                          *pageReport       `json:",omitempty"`
	ScreenChecks                                      map[string]string `json:",omitempty"`
	Review                                            *reviewProgress   `json:",omitempty"`
	ApprovedChunks, ReviewChunks, SavedChecks         int               `json:",omitempty"`
	ModelCalls                                        int               `json:",omitempty"`
	CallsByRole                                       map[string]int    `json:",omitempty"`
	WorkersPending                                    bool              `json:",omitempty"`
	WorkerDir                                         string            `json:",omitempty"`
	Workspace, StartHead                              string
	ID, Task, Phase, Owner, Checkpoint, Base, Summary string
	Error, Model, Branch                              string
	Agents                                            int
	BranchOnly, BranchApplied, BranchDeleted          bool `json:",omitempty"`
	Files                                             []string
	Specialists                                       []specialistRun `json:",omitempty"`
	When, Started, Finished                           int64
}
type entry struct {
	When      int64
	ID, Label string
}
type board struct {
	Format                              int      `json:",omitempty"`
	ProjectRoot                         string   `json:",omitempty"`
	InputFolders                        []string `json:",omitempty"`
	ToolFolders                         []string `json:",omitempty"`
	RepairLimit                         *int     `json:",omitempty"`
	CallLimit                           int      `json:",omitempty"`
	Tasks                               []taskItem
	History                             []entry
	Templates                           []taskTemplate `json:",omitempty"`
	Paused, NoMemory, Blocked, AllowMCP bool
	NoVisual, ContinueOnError           bool   `json:",omitempty"`
	DefaultAgents                       int    `json:",omitempty"`
	ModelTier                           string `json:",omitempty"`
	CheckProfile                        string `json:",omitempty"`
	Permission                          string
}
type automation struct {
	brief           string
	checkState      string
	delegation      *delegation
	reuse           bool
	qualityKey      string
	resume          *workerPlan
	id, model, head string
	agents          int
	branch          bool
	agent           swarmAgent
}

func sanitizeError(err error) string {
	if err == nil {
		return ""
	}
	var b strings.Builder
	for _, r := range err.Error() {
		if (r < 32 && r != '\t' && r != '\n') || r == 127 {
			continue
		}
		b.WriteRune(r)
	}
	return short(b.String(), 600)
}

func (a *App) boardPath() string {
	return filepath.Join(a.root, "studio", projectHash(a.boardProject())+".bin")
}
func loadPrivate(path string, v any) error {
	data, e := readStateFile(path)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return e
	}
	raw, e := protect(data, true)
	if e != nil || json.Unmarshal(raw, v) != nil {
		return errBadRecord
	}
	return nil
}
func savePrivate(path string, v any) error {
	raw, e := json.Marshal(v)
	if e != nil {
		return e
	}
	data, e := protect(raw, false)
	if e != nil {
		return e
	}
	if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		return e
	}
	return atomicWrite(path, data)
}
func (a *App) view() (board, error) {
	var b board
	err := loadPrivate(a.boardPath(), &b)
	if err == nil {
		err = a.restoreNewer(&b)
	}
	for i, t := range b.Tasks {
		if t.Owner != "" && !stillRunning(t.Owner) {
			b.Tasks[i].Owner = ""
			b.Tasks[i].Phase = "kesildi"
		}
	}
	return b, err
}
func (a *App) alter(fn func(*board) error) error {
	unlock, e := a.guard(studioGuard)
	if e != nil {
		return e
	}
	defer unlock()
	b, e := a.view()
	if e != nil {
		return e
	}
	if e = fn(&b); e != nil {
		return e
	}
	if b.AllowMCP {
		b.ProjectRoot = a.boardProject()
	} else {
		b.ProjectRoot = ""
	}
	return a.saveBoard(b)
}
func (b *board) log(id, label string) {
	b.History = append([]entry{{time.Now().UnixMilli(), id, label}}, b.History...)
	if len(b.History) > 160 {
		b.History = b.History[:160]
	}
}
func (b *board) find(id string) *taskItem {
	for i, t := range b.Tasks {
		if t.ID == id {
			return &b.Tasks[i]
		}
	}
	return nil
}
func (a *App) update(id, label string, fn func(*taskItem)) error {
	return a.alter(func(b *board) error {
		t := b.find(id)
		if t == nil {
			return errors.New("görev bulunamadı")
		}
		fn(t)
		t.When = time.Now().UnixMilli()
		if label != "" {
			b.log(id, label)
		}
		return nil
	})
}
func (a *App) stage(s string) error {
	if a.flow == nil {
		return nil
	}
	fmt.Fprintln(os.Stderr, "  Neon •", s)
	return a.update(a.flow.id, s, func(t *taskItem) { t.Phase = s })
}
func (b *board) makeRoom() error {
	if len(b.Tasks) < 150 {
		return nil
	}
	i := slices.IndexFunc(b.Tasks, func(t taskItem) bool {
		if t.Owner != "" || t.Delegate != nil && t.Delegate.Resuming || t.WorkersPending && t.savedWorkers() > 0 {
			return false
		}
		return t.Phase == "iptal" || t.Phase == "geri alındı" || t.Phase == "başarısız" || t.Phase == "değişiklik yok" || t.Phase == "tamamlandı"
	})
	if i < 0 {
		return errors.New("görev listesi dolu")
	}
	b.Tasks = slices.Delete(b.Tasks, i, i+1)
	return nil
}
func (a *App) addTask(task string) (string, error) {
	return a.addTaskWithOptions(task, 0, false)
}
func (a *App) addTaskWithAgents(task string, agents int) (string, error) {
	return a.addTaskWithOptions(task, agents, false)
}
func (a *App) addTaskWithOptions(task string, agents int, branchOnly bool) (string, error) {
	if agents < 0 || agents > slots {
		return "", errors.New("uzman sayısı 1, 2, 3 veya otomatik olmalı")
	}
	task = strings.TrimSpace(task)
	if task == "" || len(task) > 6000 || strings.ContainsAny(task, "\x00\x1b") {
		return "", errors.New("görev 1–6000 bayt olmalı")
	}
	if repository(a.project) == "" {
		return "", errors.New("Git projesi gerekli")
	}
	id := runID()
	return id, a.alter(func(b *board) error {
		if b.Blocked {
			return errors.New("bu projede otomasyon kapalı")
		}
		if e := b.makeRoom(); e != nil {
			return e
		}
		b.Tasks = append(b.Tasks, taskItem{ID: id, Task: task, Phase: "sırada", Agents: agents, BranchOnly: branchOnly, When: time.Now().UnixMilli()})
		b.log(id, "Sıraya alındı")
		return nil
	})
}
func (a *App) retryTask(id string) (string, error) {
	if !checkpointID.MatchString(id) {
		return "", errors.New("geçersiz görev kimliği")
	}
	newID := runID()
	return newID, a.alter(func(b *board) error {
		if b.Blocked {
			return errors.New("bu projede otomasyon kapalı")
		}
		orig := b.find(id)
		if orig == nil {
			return errors.New("görev bulunamadı")
		}
		if orig.Delegate != nil {
			return errors.New("devir görevini Neon MCP üzerinden gözden geçirin")
		}
		if orig.Phase != "başarısız" && orig.Phase != "iptal" && orig.Phase != "değişiklik yok" {
			return errors.New("yalnız başarısız, iptal edilmiş veya değişiklik olmayan görev tekrarlanabilir")
		}
		task, agents, branchOnly, suffix, issue := orig.Task, orig.Agents, orig.BranchOnly, orig.ID, orig.IssueRef
		nextPhase := "sırada"
		if issue != "" {
			if latestIssue(b, issue) != orig {
				return errors.New("bu GitHub kaydı için daha yeni görev var")
			}
			if orig.Phase == "iptal" {
				nextPhase = "taslak"
			}
		}
		if len(suffix) > 6 {
			suffix = suffix[len(suffix)-6:]
		}
		if e := b.makeRoom(); e != nil {
			return e
		}
		b.Tasks = append(b.Tasks, taskItem{ID: newID, Task: task, IssueRef: issue, Phase: nextPhase, Agents: agents, BranchOnly: branchOnly, When: time.Now().UnixMilli()})
		if nextPhase == "taslak" {
			b.log(newID, "İnceleme için taslağa alındı • "+suffix)
		} else {
			b.log(newID, "Yeniden sıraya alındı • "+suffix)
		}
		return nil
	})
}

// Serialize operations that may publish or discard results in the same
// project. Interactive conversations and other projects remain independent.
var errQueueBusy = errors.New("bu projenin görev kuyruğu zaten çalışıyor")

func (a *App) lockQueue() (func(), error) {
	names := []string{"Queue."}
	for i := range maxProjectJobs {
		names = append(names, fmt.Sprintf("Job%d.", i+1))
	}
	var held []func()
	release := func() {
		for _, free := range held {
			free()
		}
	}
	for _, name := range names {
		free, e := a.lockName(name)
		if e != nil {
			release()
			return nil, e
		}
		held = append(held, free)
	}
	return release, nil
}

// Delegated jobs write only to their own worktrees and branch, or to a
// temporary copy. Several may run side by side. Each holds one place, while
// every other operation needs all of them.
const maxProjectJobs = 3

func (a *App) lockJob() (func(), error) {
	for i := range maxProjectJobs {
		free, e := a.lockName(fmt.Sprintf("Job%d.", i+1))
		if !errors.Is(e, errQueueBusy) {
			return free, e
		}
	}
	return nil, errQueueBusy
}

// A delegated job's own process takes one place. Everything else is exclusive.
func (a *App) lockTask(id string) (func(), error) {
	if a.delegateID != "" && a.delegateID == id {
		return a.lockJob()
	}
	return a.lockQueue()
}

func (a *App) lockName(name string) (func(), error) {
	// A mutex scoped to the project disappears even after a power loss.
	h, e := windows.CreateMutex(nil, false, winText("Local\\Neon."+name+projectHash(a.project)))
	if e != nil {
		if h != 0 {
			windows.CloseHandle(h)
		}
		if errors.Is(e, windows.ERROR_ALREADY_EXISTS) {
			return nil, errQueueBusy
		}
		return nil, e
	}
	return func() { windows.CloseHandle(h) }, nil
}

// Night and recovery batches operate on a fixed snapshot. Check again at
// the point the task is claimed, including the branch publication path.
func (a *App) checkBatchTask(b *board, t taskItem) error {
	if a.nightMatch != nil {
		if b.Blocked || b.Paused {
			return errors.New("otomasyon kapalı veya kuyruk duraklatıldı")
		}
		if !a.nightMatch(t) {
			return errors.New("gece görevi sonradan değiştirildi")
		}
	}
	if a.nightGate != nil {
		return a.nightGate()
	}
	return nil
}

func (a *App) workQueue(only string, agent swarmAgent, check func(string) error) error {
	return a.processQueue(only, false, agent, check)
}
func (a *App) processQueue(only string, resume bool, agent swarmAgent, check func(string) error) error {
	return a.processQueueMode(only, resume, false, agent, check)
}
func (a *App) processQueueMode(only string, resume, adapt bool, agent swarmAgent, check func(string) error) error {
	if a.cfg.IDs == [slots]string{} {
		return errors.New("önce hesap bağlayın")
	}
	worker := *a
	worker.specialty = "Koordinatör"
	stop, e := worker.startJob("auto", "")
	if e != nil {
		return e
	}
	defer stop()
	worker.progress("working", "")
	unlock, e := a.lockTask(only)
	if e != nil {
		return e
	}
	defer unlock()
	var saved *workerPlan
	if adapt {
		only, e = a.prepareAdapted(only)
		if e != nil {
			return e
		}
		fmt.Println("  Neon • Yeni HEAD üzerinde dal görevi", only)
	}
	if resume {
		saved, e = a.loadSteps(only)
		if e != nil {
			return e
		}
	}
	ran := false
	var lastErr error
	for {
		if e = lifetime.Err(); e != nil {
			return e
		}
		var next taskItem
		var defaultAgents int
		var modelTier, checkProfile string
		var continueOnError bool
		var startedAt int64
		e = a.alter(func(b *board) error {
			if b.Paused && ran {
				return nil
			}
			if b.Blocked || b.Paused {
				return errors.New("otomasyon kapalı veya kuyruk duraklatıldı")
			}
			defaultAgents = b.DefaultAgents
			modelTier = b.ModelTier
			checkProfile = b.CheckProfile
			continueOnError = b.ContinueOnError
			for i, t := range b.Tasks {
				if only != "" && t.ID != only {
					continue
				}
				if saved == nil && t.Delegate != nil {
					if t.ID != a.delegateID || t.Phase != delegatePending || t.Owner != "" || !t.BranchOnly {
						continue
					}
					if err := t.Delegate.allowed(b); err != nil {
						return err
					}
				} else if saved != nil {
					if !saved.matches(&t) {
						return errors.New("görev durumu değişti")
					}
				} else {
					if t.Phase == "kesildi" {
						return fmt.Errorf("kesilen işi kontrol edin: neon kuyruk surdur %s", t.ID)
					}
					if t.Phase != "sırada" {
						continue
					}
				}
				if err := a.checkBatchTask(b, t); err != nil {
					return err
				}
				next = t
				startedAt = time.Now().UnixMilli()
				if t.Delegate != nil {
					if e := t.Delegate.allowed(b); e != nil {
						return e
					}
					t.Delegate.Resuming = false
				}
				b.Tasks[i].Owner = worker.job.Key
				b.Tasks[i].Phase = "hazırlanıyor"
				b.Tasks[i].Started = startedAt
				b.Tasks[i].Finished = 0
				b.Tasks[i].Error = ""
				if saved != nil {
					b.log(t.ID, "Uzman kaydından sürdürüldü")
				} else {
					b.log(t.ID, "Başlatıldı")
				}
				break
			}
			return nil
		})
		if e != nil {
			return e
		}
		if next.ID == "" {
			if saved != nil {
				return errors.New("görev artık yok")
			}
			return lastErr
		}
		ran = true
		agents := next.Agents
		if agents == 0 && next.Delegate == nil {
			agents = defaultAgents
		}
		runner := *a
		runner.flow = &automation{id: next.ID, agent: agent, agents: agents, branch: next.BranchOnly, delegation: next.Delegate}
		runner.branchMode = next.BranchOnly
		if saved != nil {
			runner.flow.resume = saved
			runner.flow.model = saved.Model
		} else if next.Delegate != nil {
			runner.flow.model = neonBoss
		} else if agent != nil && a.cli != "" {
			runner.flow.model = a.selectModelFor(next.Task, modelTier)
			if runner.flow.model != "" {
				if err := a.update(next.ID, "", func(t *taskItem) { t.Model = runner.flow.model }); err != nil {
					return err
				}
			}
		}
		taskCheck := check
		if taskCheck == nil {
			taskCheck = verifyWithLogFor(checkProfile)
			if next.Delegate != nil {
				taskCheck = runner.delegatedChecks(checkProfile)
			}
		}
		if next.Delegate != nil && next.Delegate.PatchOnly {
			e = runner.patchOnlyRun(next.Task, agent, taskCheck)
		} else {
			e = runner.swarm([]string{next.Task}, agent, taskCheck)
		}
		phase := "tamamlandı"
		if e != nil {
			phase = "başarısız"
			if lifetime.Err() != nil {
				phase = "kesildi"
				e = stopReason(e)
			}
			worker.alert("error", 0)
		} else {
			worker.alert("done", 0)
		}
		finishedAt := time.Now().UnixMilli()
		err := a.update(next.ID, phase, func(t *taskItem) {
			if phase == "tamamlandı" && len(t.Files) == 0 && t.Branch == "" {
				t.Phase = "değişiklik yok"
			} else {
				t.Phase = phase
			}
			t.Finished = finishedAt
			t.Error = sanitizeError(e)
			if t.Phase == "değişiklik yok" && t.Delegate != nil && len(t.Delegate.AllowedPaths) > 0 {
				t.Error = "allowed_paths kapsamında teslim edilebilir değişiklik üretilmedi. İstenen dosyaların izinli kapsamda olduğunu denetleyin."
			}
			if t.Delegate != nil && t.Delegate.PatchOnly {
				t.StartHead, t.Checkpoint, t.Workspace, t.WorkerDir, t.Base = "", "", "", "", ""
				t.WorkersPending = false
				t.Review = nil
			}
			if e != nil && t.Delegate != nil && t.Delegate.Cancel {
				t.Phase = "iptal"
			}
			t.Owner = ""
		})
		if err != nil {
			return err
		}
		if phase == "tamamlandı" {
			a.rememberRepair(next.ID)
			a.recordDaily("done", finishedAt-startedAt)
		} else if phase == "başarısız" {
			a.recordDaily("failed", finishedAt-startedAt)
		}
		if only != "" {
			return e
		}
		if e != nil {
			if lifetime.Err() != nil || !continueOnError || errors.Is(e, errCallLimit) {
				return e
			}
			lastErr = e
		}
	}
}
func (a *App) editTask(id, task string, agents int) error {
	if !checkpointID.MatchString(id) {
		return errors.New("geçersiz görev kimliği")
	}
	if agents < -1 || agents > slots {
		return errors.New("uzman sayısı 1, 2, 3 veya otomatik olmalı")
	}
	task = strings.TrimSpace(task)
	if task == "" || len(task) > 6000 || strings.ContainsAny(task, "\x00\x1b") {
		return errors.New("görev 1–6000 bayt olmalı")
	}
	return a.alter(func(b *board) error {
		if b.Blocked {
			return errors.New("bu projede otomasyon kapalı")
		}
		t := b.find(id)
		if t == nil || (t.Phase != "sırada" && t.Phase != "taslak") || t.Owner != "" {
			return errors.New("yalnız taslak veya sıradaki görev düzenlenebilir")
		}
		t.Task = task
		if agents >= 0 {
			t.Agents = agents
		}
		t.When = time.Now().UnixMilli()
		b.log(id, "Görev güncellendi")
		return nil
	})
}

func (a *App) moveTask(id, dir string) error {
	if !checkpointID.MatchString(id) {
		return errors.New("geçersiz görev kimliği")
	}
	dir = strings.ToLower(strings.TrimSpace(dir))
	if !slices.Contains([]string{"one", "yukari", "sonraya", "asagi", "basa", "sona"}, dir) {
		return errors.New("geçersiz sıralama yönü")
	}
	return a.alter(func(b *board) error {
		t := b.find(id)
		if t == nil || t.Phase != "sırada" || t.Owner != "" {
			return errors.New("yalnız sıradaki görev taşınabilir")
		}
		var queued []int
		pos := -1
		for i, item := range b.Tasks {
			if item.Phase == "sırada" && item.Owner == "" {
				if item.ID == id {
					pos = len(queued)
				}
				queued = append(queued, i)
			}
		}
		if pos < 0 {
			return errors.New("yalnız sıradaki görev taşınabilir")
		}
		changed := false
		switch dir {
		case "one", "yukari":
			if pos > 0 {
				b.Tasks[queued[pos]], b.Tasks[queued[pos-1]] = b.Tasks[queued[pos-1]], b.Tasks[queued[pos]]
				changed = true
			}
		case "sonraya", "asagi":
			if pos+1 < len(queued) {
				b.Tasks[queued[pos]], b.Tasks[queued[pos+1]] = b.Tasks[queued[pos+1]], b.Tasks[queued[pos]]
				changed = true
			}
		case "basa":
			for k := pos; k > 0; k-- {
				b.Tasks[queued[k]], b.Tasks[queued[k-1]] = b.Tasks[queued[k-1]], b.Tasks[queued[k]]
				changed = true
			}
		case "sona":
			for k := pos; k+1 < len(queued); k++ {
				b.Tasks[queued[k]], b.Tasks[queued[k+1]] = b.Tasks[queued[k+1]], b.Tasks[queued[k]]
				changed = true
			}
		}
		if changed {
			b.log(id, "Sıra güncellendi")
		}
		return nil
	})
}

func (a *App) pruneTasks() (int, error) {
	removed := 0
	err := a.alter(func(b *board) error {
		kept := b.Tasks[:0]
		for _, t := range b.Tasks {
			done := t.Owner == "" && (t.Delegate == nil || !t.Delegate.Resuming) && !(t.WorkersPending && t.savedWorkers() > 0) && slices.Contains([]string{"tamamlandı", "iptal", "geri alındı", "değişiklik yok", "başarısız"}, t.Phase)
			if done {
				removed++
				continue
			}
			kept = append(kept, t)
		}
		b.Tasks = kept
		if removed > 0 {
			b.log("", fmt.Sprintf("Biten görevler temizlendi (%d)", removed))
		}
		return nil
	})
	return removed, err
}

func (a *App) queue(args []string) error {
	if len(args) == 0 || len(args) == 1 && args[0] == "liste" {
		b, e := a.view()
		if e != nil {
			return e
		}
		if b.Paused {
			fmt.Println("Duraklatıldı")
		}
		for _, t := range b.Tasks {
			line := fmt.Sprintf("%s %s %s", t.ID, t.Phase, short(t.Task, 90))
			if len(t.Repairs) > 0 {
				line += " [" + strings.Join(t.Repairs, " → ") + "]"
			}
			if t.ModelCalls > 0 {
				line += fmt.Sprintf(" [%d çağrı]", t.ModelCalls)
			}
			if t.AdaptedTo != "" {
				line += " [uyarlandı " + t.AdaptedTo + "]"
			}
			if t.WorkersPending {
				line += fmt.Sprintf(" [%d/%d uzman kayıtlı]", t.savedWorkers(), t.Agents)
				if t.Owner == "" {
					line += " [neon kuyruk surdur " + t.ID + "]"
				}
			}
			if t.Model != "" {
				line += " [" + t.Model + "]"
			}
			if t.Branch != "" {
				line += " (" + t.Branch + ")"
			}
			if t.Error != "" {
				line += " — " + short(t.Error, 90)
			}
			fmt.Println(line)
		}
		return nil
	}
	switch args[0] {
	case "ekle":
		want, branch, rest, e := parseAutoFlags(args[1:])
		if e != nil {
			return e
		}
		id, e := a.addTaskWithOptions(strings.Join(rest, " "), want, branch)
		if e == nil {
			fmt.Println(id)
		}
		return e
	case "temizle":
		if len(args) == 1 {
			n, e := a.pruneTasks()
			if e == nil {
				fmt.Printf("  Neon • %d biten görev temizlendi.\n", n)
			}
			return e
		}
	case "duzenle":
		if len(args) >= 3 {
			taskID := args[1]
			hasFlag := strings.HasPrefix(args[2], "--ajan")
			want, rest, e := parseAgentFlag(args[2:])
			if e != nil {
				return e
			}
			if !hasFlag {
				want = -1
			}
			return a.editTask(taskID, strings.Join(rest, " "), want)
		}
	case "one", "yukari", "sonraya", "asagi", "basa", "sona":
		if len(args) == 2 {
			return a.moveTask(args[1], args[0])
		}
	case "tasi":
		if len(args) == 3 {
			return a.moveTask(args[1], args[2])
		}
	case "tekrarla":
		if len(args) == 2 {
			id, e := a.retryTask(args[1])
			if e == nil {
				fmt.Println(id)
			}
			return e
		}
	case "iptal":
		if len(args) == 2 {
			return a.alter(func(b *board) error {
				t := b.find(args[1])
				if t == nil || t.Owner != "" || (t.Phase != "taslak" && t.Phase != "sırada" && t.Phase != "kesildi" && !(t.Phase == "başarısız" && t.WorkersPending)) {
					return errors.New("yalnız sıradaki, yarım kalan veya kesilen görev iptal edilebilir")
				}
				t.WorkersPending = false
				t.Phase = "iptal"
				b.log(t.ID, t.Phase)
				return nil
			})
		}
	case "uyarla":
		if len(args) == 2 {
			return a.adaptTask(args[1], modelAgent, nil)
		}
	case "surdur", "sürdür":
		if len(args) == 2 {
			return a.resumeTask(args[1], modelAgent, nil)
		}
	case "dogrula":
		if len(args) == 2 || len(args) == 3 {
			workspace := ""
			if len(args) == 3 {
				workspace = args[2]
			}
			return a.recheck(args[1], workspace, modelAgent, nil)
		}
	case "kurtar":
		if len(args) == 2 {
			return a.restoreRun(args[1])
		}
	case "duraklat", "devam", "baslat":
		if len(args) != 1 {
			break
		}
		if args[0] != "baslat" {
			if err := a.alter(func(b *board) error { b.Paused = args[0] == "duraklat"; return nil }); err != nil || args[0] == "duraklat" {
				return err
			}
		}
		return a.runQueue("")
	}
	return errors.New("neon kuyruk [ekle [--ajan 1|2|3|otomatik] [--dal] METİN|duzenle ID [--ajan ...] METİN|one ID|temizle|liste|baslat|duraklat|devam|tekrarla ID|iptal ID|surdur ID|uyarla ID|kurtar ID|dogrula ID]")
}
func (a *App) runQueue(id string) error {
	stop := markSession()
	defer stop()
	_ = ensureTray()
	return a.workQueue(id, modelAgent, nil)
}

const maxTemplates = 24

func cleanTemplateName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	runes := []rune(name)
	if len(runes) < 1 || len(runes) > 48 {
		return "", errors.New("şablon adı 1–48 karakter olmalı")
	}
	for _, r := range runes {
		if r < 32 || r == 127 {
			return "", errors.New("şablon adında geçersiz karakter var")
		}
	}
	if hasSecret(name) {
		return "", errors.New("şablon adı gizli bilgi içeremez")
	}
	return name, nil
}

func (a *App) saveTemplate(name, task string, agents int, branchOnly bool) error {
	cleanName, err := cleanTemplateName(name)
	if err != nil {
		return err
	}
	if agents < 0 || agents > slots {
		return errors.New("uzman sayısı 1, 2, 3 veya otomatik olmalı")
	}
	task = strings.TrimSpace(task)
	if task == "" || len(task) > 6000 || strings.ContainsAny(task, "\x00\x1b") {
		return errors.New("görev 1–6000 bayt olmalı")
	}
	if hasSecret(task) {
		return errors.New("gizli bilgi içerebilecek görev şablonu reddedildi")
	}
	if repository(a.project) == "" {
		return errors.New("Git projesi gerekli")
	}
	return a.alter(func(b *board) error {
		tpl := taskTemplate{Name: cleanName, Task: task, Agents: agents, BranchOnly: branchOnly}
		idx := slices.IndexFunc(b.Templates, func(x taskTemplate) bool { return strings.EqualFold(x.Name, cleanName) })
		if idx >= 0 {
			b.Templates[idx] = tpl
			b.log("", "Şablon güncellendi • "+cleanName)
			return nil
		}
		if len(b.Templates) >= maxTemplates {
			return errors.New("en fazla 24 görev şablonu kaydedilebilir")
		}
		b.Templates = append(b.Templates, tpl)
		b.log("", "Şablon eklendi • "+cleanName)
		return nil
	})
}

func (a *App) deleteTemplate(name string) error {
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		return errors.New("şablon adı gerekli")
	}
	return a.alter(func(b *board) error {
		idx := slices.IndexFunc(b.Templates, func(x taskTemplate) bool { return strings.EqualFold(x.Name, cleanName) })
		if idx < 0 {
			return errors.New("şablon bulunamadı")
		}
		removed := b.Templates[idx].Name
		b.Templates = slices.Delete(b.Templates, idx, idx+1)
		b.log("", "Şablon silindi • "+removed)
		return nil
	})
}

func (a *App) queueTemplate(name string) (string, error) {
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		return "", errors.New("şablon adı gerekli")
	}
	b, err := a.view()
	if err != nil {
		return "", err
	}
	idx := slices.IndexFunc(b.Templates, func(x taskTemplate) bool { return strings.EqualFold(x.Name, cleanName) })
	if idx < 0 {
		return "", errors.New("şablon bulunamadı")
	}
	tpl := b.Templates[idx]
	return a.addTaskWithOptions(tpl.Task, tpl.Agents, tpl.BranchOnly)
}

func (a *App) templateCommand(args []string) error {
	if len(args) == 0 || (len(args) == 1 && args[0] == "liste") {
		b, err := a.view()
		if err != nil {
			return err
		}
		if len(b.Templates) == 0 {
			fmt.Println("  Neon • Kayıtlı şablon yok. neon sablon ekle AD \"Görev\"")
			return nil
		}
		for _, tpl := range b.Templates {
			var tags []string
			if tpl.Agents > 0 {
				tags = append(tags, fmt.Sprintf("%d uzman", tpl.Agents))
			}
			if tpl.BranchOnly {
				tags = append(tags, "--dal")
			}
			extra := ""
			if len(tags) > 0 {
				extra = " [" + strings.Join(tags, ", ") + "]"
			}
			fmt.Printf("%s%s • %s\n", tpl.Name, extra, short(tpl.Task, 90))
		}
		return nil
	}
	switch args[0] {
	case "ekle":
		if len(args) < 3 {
			break
		}
		want, branch, rest, err := parseAutoFlags(args[2:])
		if err != nil {
			return err
		}
		if err = a.saveTemplate(args[1], strings.Join(rest, " "), want, branch); err != nil {
			return err
		}
		fmt.Println("  Neon • Şablon kaydedildi:", strings.TrimSpace(args[1]))
		return nil
	case "sil":
		if len(args) == 2 {
			if err := a.deleteTemplate(args[1]); err != nil {
				return err
			}
			fmt.Println("  Neon • Şablon silindi:", strings.TrimSpace(args[1]))
			return nil
		}
	case "kuyruk":
		if len(args) == 2 {
			id, err := a.queueTemplate(args[1])
			if err == nil {
				fmt.Println(id)
			}
			return err
		}
	case "calistir":
		if len(args) == 2 {
			id, err := a.queueTemplate(args[1])
			if err != nil {
				return err
			}
			fmt.Println("Neon •", id)
			return a.runQueue(id)
		}
	}
	return errors.New("neon sablon [liste | ekle AD [--ajan 1|2|3|otomatik] [--dal] METİN | kuyruk AD | calistir AD | sil AD]")
}

func (a *App) projectOptions(args []string) error {
	if len(args) > 1 && args[0] == "mcp" && (args[1] == "klasor" || args[1] == "klasör") {
		return a.inputFolderCommand(args[2:])
	}
	if len(args) > 0 && (args[0] == "arac" || args[0] == "araç") {
		return a.toolFolderCommand(args[1:])
	}
	if len(args) > 0 {
		if len(args) != 2 {
			return errors.New("neon proje izin normal|atla|genel | butce 0–200 | duzeltme 0–5 | ajan 1|2|3|otomatik | model auto|low|medium|high | kontrol test|siki | arac liste|ekle|sil | hafiza|otomasyon|mcp|gorsel|devam ac|kapat")
		}
		if err := a.alter(func(b *board) error {
			switch args[0] {
			case "duzeltme", "düzeltme":
				n, e := parseCallLimit(args[1])
				if e != nil || n > maxRepairLimit {
					return fmt.Errorf("düzeltme sınırı 0–%d olmalı", maxRepairLimit)
				}
				b.RepairLimit = &n
				return nil
			case "butce", "bütçe":
				n, e := parseCallLimit(args[1])
				if e != nil {
					return e
				}
				b.CallLimit = n
				return nil
			case "izin":
				if !slices.Contains([]string{"normal", "atla", "genel"}, args[1]) {
					return errors.New("izin değeri normal, atla veya genel olmalı")
				}
				b.Permission = args[1]
				return nil
			case "ajan":
				switch strings.ToLower(args[1]) {
				case "otomatik", "auto", "0":
					b.DefaultAgents = 0
				case "1":
					b.DefaultAgents = 1
				case "2":
					b.DefaultAgents = 2
				case "3":
					b.DefaultAgents = 3
				default:
					return errors.New("ajan değeri 1, 2, 3 veya otomatik olmalı")
				}
				return nil
			case "model":
				switch strings.ToLower(args[1]) {
				case "auto", "otomatik":
					b.ModelTier = ""
				case "low", "medium", "high":
					b.ModelTier = strings.ToLower(args[1])
				default:
					return errors.New("model değeri auto, low, medium veya high olmalı")
				}
				return nil
			case "kontrol":
				switch strings.ToLower(args[1]) {
				case "test", "standart":
					b.CheckProfile = ""
				case "siki", "sıkı", "strict":
					b.CheckProfile = "siki"
				default:
					return errors.New("kontrol değeri test veya siki olmalı")
				}
				return nil
			}
			// Re-index an old path hash only. This command has no way to
			// enable MCP on a previously disabled project.
			if args[0] == "mcp" && args[1] == "dizinle" {
				if !b.AllowMCP || !unredirected(a.project) {
					return errors.New("önce mevcut bir MCP proje izni gerekli")
				}
				return nil
			}
			if args[1] != "ac" && args[1] != "kapat" {
				return errors.New("ac veya kapat seçin")
			}
			switch args[0] {
			case "hafiza":
				b.NoMemory = args[1] == "kapat"
			case "otomasyon":
				b.Blocked = args[1] == "kapat"
			case "mcp":
				b.AllowMCP = args[1] == "ac"
			case "gorsel":
				b.NoVisual = args[1] == "kapat"
			case "devam":
				b.ContinueOnError = args[1] == "ac"
			default:
				return errors.New("bilinmeyen proje ayarı")
			}
			return nil
		}); err != nil {
			return err
		}
	}
	b, e := a.view()
	if b.Permission == "" {
		b.Permission = "genel"
	}
	tier := b.ModelTier
	if tier == "" {
		tier = "auto"
	}
	agents := "otomatik"
	if b.DefaultAgents > 0 {
		agents = fmt.Sprintf("%d", b.DefaultAgents)
	}
	checkMode := "test"
	if b.CheckProfile == "siki" {
		checkMode = "siki"
	}
	budget := "sınırsız"
	if b.CallLimit > 0 {
		budget = fmt.Sprintf("%d", b.CallLimit)
	}
	fmt.Printf("%s\nİzin %s • Otomasyon %t • Otomatik hafıza %t • MCP kuyruğu %t • Ajan %s • Model %s • Kontrol %s • Görsel %t • Hatada devam %t • Görev başına çağrı %s\n", a.project, b.Permission, !b.Blocked, !b.NoMemory, b.AllowMCP, agents, tier, checkMode, !b.NoVisual, b.ContinueOnError, budget)
	fmt.Printf("Düzeltme sınırı %d\n", b.repairLimit())
	return e
}
func (a *App) studioCommand(c string, args []string) error {
	switch c {
	case "auto":
		want, branch, rest, e := parseAutoFlags(args)
		if e != nil {
			return e
		}
		id, e := a.addTaskWithOptions(strings.Join(rest, " "), want, branch)
		if e != nil {
			return e
		}
		fmt.Println("Neon •", id)
		return a.runQueue(id)
	case "kuyruk":
		return a.queue(args)
	case "dal":
		return a.branchCommand(args)
	case "sablon", "şablon":
		return a.templateCommand(args)
	case "rapor":
		return a.reportCommand(args)
	case "proje":
		return a.projectOptions(args)
	case "temizle":
		return a.cleanupCommand(args)
	case "gecmis":
		b, e := a.view()
		if e != nil {
			return e
		}
		for _, h := range b.History {
			fmt.Println(time.UnixMilli(h.When).Format("02.01 15:04"), h.ID, h.Label)
		}
		return nil
	case "geri":
		if len(args) == 1 {
			return a.undo(args[0])
		}
		return errors.New("neon geri ID")
	case "ozet":
		if len(args) > 0 {
			if len(args) < 2 || args[0] != "--ara" {
				return errors.New("neon ozet [--ara HEDEF]")
			}
			s, e := a.relevantContext(strings.Join(args[1:], " "))
			fmt.Print(s)
			return e
		}
		s, e := a.contextBrief()
		fmt.Print(s)
		return e
	case "model":
		b, _ := a.view()
		if len(args) > 0 && args[0] == "--neden" {
			advice := a.recommendModel(strings.Join(args[1:], " "), b.ModelTier)
			if advice.Model == "" {
				advice.Model = "CLI varsayılanı"
			}
			fmt.Println(advice.Model + " • " + advice.Reason)
			return nil
		}
		fmt.Println(a.selectModelFor(strings.Join(args, " "), b.ModelTier))
		return nil
	case "tahmin":
		return a.forecastCLI()
	case "guncelle":
		return a.updateCommand(args)
	case "telefon":
		return a.mobile(args)
	case "denetle":
		return a.inspectChanges()
	case "gorsel":
		return a.preview(args)
	case "harita":
		return a.mapCommand(args, os.Stdout)
	case "akis", "akış":
		return a.flowCommand(args)
	}
	return errors.New("geçersiz komut")
}
func short(v string, maxLen int) string {
	r := []rune(strings.Join(strings.Fields(v), " "))
	if len(r) > maxLen {
		return string(r[:maxLen]) + "…"
	}
	return string(r)
}

var secretLine = regexp.MustCompile(`(?i)(password|parola|şifre|passwd|secret|token|api.?key|private.?key|access.?key|anahtar|bearer\s+\S+|https?://|[a-z0-9._%+-]+@[a-z0-9.-]+\.[a-z]{2,})`)
var secretTokenRun = regexp.MustCompile(`[A-Za-z0-9_+/=-]{32,}`)

func hasSecret(s string) bool {
	if secretLine.MatchString(s) {
		return true
	}
	for _, run := range secretTokenRun.FindAllString(s, -1) {
		if strings.ContainsAny(run, "0123456789+/=") {
			return true
		}
	}
	return false
}

func (a *App) remember(text string) {
	if a.project == "" || text == "" {
		return
	}
	b, e := a.view()
	if e != nil || b.NoMemory {
		return
	}
	unlock, e := a.guard(memoryGuard)
	if e != nil {
		return
	}
	defer unlock()
	notes, e := a.readNotes()
	if e != nil {
		return
	}
	added := 0
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		lower := strings.ToLower(line)
		if !strings.HasPrefix(lower, "karar:") && !strings.HasPrefix(lower, "tercih:") && !strings.HasPrefix(lower, "çözüm:") && !strings.HasPrefix(lower, "bundan sonra ") {
			continue
		}
		if hasSecret(line) || len(line) > 750 || strings.ContainsAny(line, "\x1b\x00") {
			continue
		}
		if !slices.ContainsFunc(notes, func(n projectNote) bool { return n.Text == line }) {
			notes = append(notes, projectNote{Kind: "otomatik", Text: line})
			added++
		}
		if added >= 3 {
			break
		}
	}
	if added == 0 {
		return
	}
	for {
		data, _ := json.Marshal(notes)
		if len(data) <= 12288 {
			break
		}
		i := slices.IndexFunc(notes, func(n projectNote) bool { return n.Kind == "otomatik" })
		if i < 0 {
			return
		}
		notes = slices.Delete(notes, i, i+1)
	}
	_ = savePrivate(a.memoryPath(), notes)
}
func (a *App) contextBrief() (string, error) {
	notes, e := a.readNotes()
	if e != nil {
		return "", e
	}
	b, e := a.view()
	if e != nil {
		return "", e
	}
	// Prefer decisions and open tasks. Keep the full notes in the encrypted store.
	var chosen []projectNote
	size := 0
	for _, priority := range []bool{true, false} {
		for _, n := range slices.Backward(notes) {
			if b.NoMemory && n.Kind == "otomatik" || n.Done && len(notes) > 20 || (n.Kind == "karar" || n.Kind == "gorev") != priority || size+len(n.Text) > 5000 {
				continue
			}
			chosen = append(chosen, n)
			size += len(n.Text)
		}
	}
	result := describeNotes(a.project, chosen)
	if !b.NoMemory {
		count := 0
		for _, t := range slices.Backward(b.Tasks) {
			if t.Phase == "tamamlandı" && t.Summary != "" {
				result += "Tamamlanan iş • " + short(t.Summary, 260) + "\n"
				count++
				if count == 4 {
					break
				}
			}
		}
	}
	return result, nil
}
