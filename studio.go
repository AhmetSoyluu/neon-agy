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
)

type taskItem struct {
	Workspace                                         string
	ID, Task, Phase, Owner, Checkpoint, Base, Summary string
	Files                                             []string
	When                                              int64
}
type entry struct {
	When      int64
	ID, Label string
}
type board struct {
	Tasks                               []taskItem
	History                             []entry
	Paused, NoMemory, Blocked, AllowMCP bool
	Permission                          string
}
type automation struct {
	id, model string
	agent     swarmAgent
}

func (a *App) boardPath() string {
	return filepath.Join(a.root, "studio", projectHash(a.project)+".bin")
}
func loadPrivate(path string, v any) error {
	data, e := os.ReadFile(path)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return e
	}
	raw, e := protect(data, true)
	if e != nil || json.Unmarshal(raw, v) != nil {
		return errors.New("şifreli kayıt okunamadı")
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
	return savePrivate(a.boardPath(), b)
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
func (a *App) addTask(task string) (string, error) {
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
		if len(b.Tasks) >= 150 {
			i := slices.IndexFunc(b.Tasks, func(t taskItem) bool {
				return t.Phase == "iptal" || t.Phase == "geri alındı" || t.Phase == "başarısız" || t.Phase == "değişiklik yok" || t.Phase == "tamamlandı"
			})
			if i < 0 {
				return errors.New("görev listesi dolu")
			}
			b.Tasks = slices.Delete(b.Tasks, i, i+1)
		}
		b.Tasks = append(b.Tasks, taskItem{ID: id, Task: task, Phase: "sırada", When: time.Now().UnixMilli()})
		b.log(id, "Sıraya alındı")
		return nil
	})
}
func (a *App) workQueue(only string, agent swarmAgent, check func(string) error) error {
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
	// A mutex scoped to the project disappears even after a power loss.
	h, e := windows.CreateMutex(nil, false, winText("Local\\Neon.Queue."+projectHash(a.project)))
	if e != nil {
		if h != 0 {
			windows.CloseHandle(h)
		}
		return errors.New("bu projenin görev kuyruğu zaten çalışıyor")
	}
	defer windows.CloseHandle(h)
	ran := false
	for {
		if e = lifetime.Err(); e != nil {
			return e
		}
		var next taskItem
		e = a.alter(func(b *board) error {
			if b.Paused && ran {
				return nil
			}
			if b.Blocked || b.Paused {
				return errors.New("otomasyon kapalı veya kuyruk duraklatıldı")
			}
			for i, t := range b.Tasks {
				if only != "" && t.ID != only {
					continue
				}
				if t.Phase == "kesildi" {
					return fmt.Errorf("kesilen işi kontrol edin: neon kuyruk kurtar %s", t.ID)
				}
				if t.Phase != "sırada" {
					continue
				}
				next = t
				b.Tasks[i].Owner = worker.job.Key
				b.Tasks[i].Phase = "hazırlanıyor"
				b.log(t.ID, "Başlatıldı")
				break
			}
			return nil
		})
		if e != nil || next.ID == "" {
			return e
		}
		ran = true
		runner := *a
		runner.flow = &automation{id: next.ID, agent: agent}
		if agent != nil && a.cli != "" {
			runner.flow.model = a.selectModel(next.Task)
		}
		e = runner.swarm([]string{next.Task}, agent, check)
		phase := "tamamlandı"
		if e != nil {
			phase = "başarısız"
			if lifetime.Err() != nil {
				phase = "kesildi"
			}
			worker.alert("error", 0)
		} else {
			worker.alert("done", 0)
		}
		err := a.update(next.ID, phase, func(t *taskItem) {
			if phase == "tamamlandı" && len(t.Files) == 0 {
				t.Phase = "değişiklik yok"
			} else {
				t.Phase = phase
			}
			t.Owner = ""
		})
		if err != nil {
			return err
		}
		if e != nil || only != "" {
			return e
		}
	}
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
			fmt.Println(t.ID, t.Phase, short(t.Task, 90))
		}
		return nil
	}
	switch args[0] {
	case "ekle":
		id, e := a.addTask(strings.Join(args[1:], " "))
		if e == nil {
			fmt.Println(id)
		}
		return e
	case "iptal":
		if len(args) == 2 {
			return a.alter(func(b *board) error {
				t := b.find(args[1])
				if t == nil || (t.Phase != "sırada" && t.Phase != "kesildi") {
					return errors.New("yalnız sıradaki veya kesilen görev iptal edilebilir")
				}
				t.Phase = "iptal"
				b.log(t.ID, t.Phase)
				return nil
			})
		}
	case "dogrula":
		if len(args) == 2 || len(args) == 3 {
			workspace := ""
			if len(args) == 3 {
				workspace = args[2]
			}
			return a.recheck(args[1], workspace, modelAgent, verifyWithLog)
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
	return errors.New("neon kuyruk [ekle METİN|liste|baslat|duraklat|devam|iptal ID|kurtar ID|dogrula ID]")
}
func (a *App) runQueue(id string) error {
	stop := markSession()
	defer stop()
	_ = ensureTray()
	return a.workQueue(id, modelAgent, verifyWithLog)
}
func (a *App) projectOptions(args []string) error {
	if len(args) > 0 {
		if len(args) != 2 {
			return errors.New("neon proje izin normal|atla|genel veya neon proje hafiza|otomasyon|mcp ac|kapat")
		}
		if err := a.alter(func(b *board) error {
			if args[0] == "izin" && slices.Contains([]string{"normal", "atla", "genel"}, args[1]) {
				b.Permission = args[1]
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
	fmt.Printf("%s\nİzin %s • Otomasyon %t • Otomatik hafıza %t • MCP kuyruğu %t\n", a.project, b.Permission, !b.Blocked, !b.NoMemory, b.AllowMCP)
	return e
}
func (a *App) studioCommand(c string, args []string) error {
	switch c {
	case "auto":
		id, e := a.addTask(strings.Join(args, " "))
		if e != nil {
			return e
		}
		fmt.Println("Neon •", id)
		return a.runQueue(id)
	case "kuyruk":
		return a.queue(args)
	case "proje":
		return a.projectOptions(args)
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
		s, e := a.contextBrief()
		fmt.Print(s)
		return e
	case "model":
		fmt.Println(a.selectModel(strings.Join(args, " ")))
		return nil
	case "tahmin":
		return a.forecastCLI()
	case "guncelle":
		return a.checkVersion()
	case "telefon":
		return a.mobile(args)
	case "denetle":
		return a.inspectChanges()
	case "gorsel":
		return a.preview(args)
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

var secretLine = regexp.MustCompile("(?i)(password|parola|şifre|secret|token|api.?key|anahtar|bearer |https?://|@|[a-z0-9_+/=-]{32,})")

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
		if secretLine.MatchString(line) || len(line) > 750 || strings.ContainsAny(line, "\x1b\x00") {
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
