package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/sys/windows"
)

type nightOptions struct {
	until       time.Time
	limit       int
	task        string
	dry, resume bool
}

var errNightBudget = errors.New("gece çağrı sınırı doldu")
var nightSyntax = errors.New("neon gece --bitis SS:DD [--butce 1–200] [--kuru] [--surdur | görev] ya da neon gece rapor")

func parseNight(args []string, now time.Time) (nightOptions, error) {
	o := nightOptions{limit: 24}
	seen := map[string]bool{}
	for len(args) > 0 {
		flag := args[0]
		if !strings.HasPrefix(flag, "-") {
			o.task = strings.TrimSpace(o.task + " " + flag)
			args = args[1:]
			continue
		}
		if seen[flag] {
			return o, nightSyntax
		}
		seen[flag] = true
		args = args[1:]
		switch flag {
		case "--kuru":
			o.dry = true
		case "--surdur":
			o.resume = true
		case "--bitis", "--butce":
			if len(args) == 0 {
				return o, nightSyntax
			}
			val := args[0]
			args = args[1:]
			if flag == "--butce" {
				n, err := parseCallLimit(val)
				if err != nil || n == 0 {
					return o, nightSyntax
				}
				o.limit = n
				continue
			}
			deadline, err := time.Parse("15:04", val)
			if err != nil || deadline.Format("15:04") != val || now.Format("15:04") == val {
				return o, nightSyntax
			}
			o.until = time.Date(now.Year(), now.Month(), now.Day(), deadline.Hour(), deadline.Minute(), 0, 0, now.Location())
			if o.until.Before(now) {
				o.until = o.until.AddDate(0, 0, 1)
			}
			if o.until.Format("15:04") != val {
				return o, nightSyntax
			}
		default:
			return o, nightSyntax
		}
	}
	if o.until.IsZero() || o.task != "" && o.resume {
		return o, nightSyntax
	}
	return o, nil
}

type nightMeter struct {
	limit int
	count atomic.Int32
	until time.Time
}

func (m *nightMeter) gate() error {
	if e := lifetime.Err(); e != nil {
		return e
	}
	if !time.Now().Before(m.until) {
		return context.DeadlineExceeded
	}
	return nil
}
func (m *nightMeter) take() error {
	for {
		if e := m.gate(); e != nil {
			return e
		}
		prev := m.count.Load()
		if int(prev) >= m.limit {
			return errNightBudget
		}
		if m.count.CompareAndSwap(prev, prev+1) {
			return nil
		}
	}
}

type nightReport struct {
	Start, Until, Finish time.Time
	Attempts, Limit      int
	Jobs                 []string
	Result               string
}

func (n nightReport) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Gece raporu • %s → %s • %d/%d çağrı\n", n.Start.Format("02.01 15:04"), n.Until.Format("02.01 15:04"), n.Attempts, n.Limit)
	for _, s := range n.Jobs {
		fmt.Fprintln(&b, s)
	}
	if n.Finish.IsZero() {
		fmt.Fprint(&b, "Son kayıt tamamlanmamış. Devam etmeden önce kuyruğu kontrol edin.")
	} else {
		fmt.Fprintf(&b, "%s • %s", n.Finish.Format("02.01 15:04"), n.Result)
	}
	return b.String()
}
func (a *App) nightFile() string {
	return filepath.Join(a.root, "night", projectHash(a.project)+".bin")
}
func (a *App) nightSummary() (string, error) {
	var n nightReport
	if err := loadPrivate(a.nightFile(), &n); err != nil {
		return "", err
	}
	if n.Start.IsZero() {
		return "Bu proje için henüz gece raporu yok.", nil
	}
	return n.String(), nil
}
func nightCandidates(b board, opts nightOptions) []taskItem {
	var out []taskItem
	for _, it := range b.Tasks {
		if it.Owner != "" {
			continue
		}
		if opts.resume {
			if (it.Phase == "kesildi" || it.Phase == "başarısız") && (it.WorkersPending || it.Workspace != "" || it.Phase == "kesildi" && len(it.Files) > 0) {
				out = append(out, it)
			}
		} else if it.Phase == "sırada" {
			out = append(out, it)
		}
	}
	return out
}

func matchQueuedTask(it taskItem) func(taskItem) bool {
	return func(t taskItem) bool {
		return t.ID == it.ID && t.Task == it.Task && t.BranchOnly == it.BranchOnly && t.Agents == it.Agents && t.Phase == it.Phase && t.When == it.When
	}
}

func (a *App) runNight(opts nightOptions, run func(*App, taskItem) error) (err error) {
	if repository(a.project) == "" {
		return errors.New("gece modu için bir Git projesi açın")
	}
	h, e := windows.CreateMutex(nil, false, winText("Local\\Neon.Night."+projectHash(a.project)))
	if h != 0 {
		defer windows.CloseHandle(h)
	}
	if e != nil {
		return errors.New("bu projede zaten bir gece çalışması var veya kilit alınamadı")
	}
	b, e := a.view()
	if e != nil {
		return e
	}
	if b.Blocked || b.Paused {
		return errors.New("otomasyon kapalı veya kuyruk duraklatıldı")
	}
	jobs := nightCandidates(b, opts)
	meter := nightMeter{limit: opts.limit, until: opts.until}
	if e = meter.gate(); e != nil {
		return e
	}
	if opts.dry {
		if opts.task != "" {
			jobs = []taskItem{{ID: "yeni görev"}}
		}
		fmt.Printf("Prova • %d görev • en çok %d çağrı • %s\n", len(jobs), opts.limit, opts.until.Format("02.01 15:04"))
		for _, it := range jobs {
			fmt.Println(it.ID)
		}
		return nil
	}
	if a.cfg.IDs == [slots]string{} {
		return errors.New("önce bir Google hesabı bağlayın")
	}
	if opts.task != "" {
		id, e := a.addTaskWithOptions(opts.task, 0, true)
		if e != nil {
			return e
		}
		b, e = a.view()
		if e != nil {
			return e
		}
		it := b.find(id)
		if it == nil || it.Task != opts.task {
			return errors.New("yeni görev değişti")
		}
		jobs = []taskItem{*it}
	}
	if len(jobs) == 0 {
		return errors.New("uygun görev yok. Kuyruğu kontrol edin veya bitiş saatinden sonra görev metni girin")
	}
	report := nightReport{Start: time.Now(), Until: opts.until, Limit: opts.limit}
	save := func() error { report.Attempts = int(meter.count.Load()); return savePrivate(a.nightFile(), report) }
	for _, it := range jobs {
		report.Jobs = append(report.Jobs, it.ID+" • bekliyor")
	}
	if err = save(); err != nil {
		return err
	}
	defer func() {
		report.Finish = time.Now()
		report.Result = "Tamamlandı"
		if err != nil {
			report.Result = "Durduruldu • " + short(sanitizeError(err), 220)
		}
		err = errors.Join(err, save())
		fmt.Println(report.String())
	}()
	for i, it := range jobs {
		if e = meter.gate(); e != nil {
			return e
		}
		if int(meter.count.Load()) >= opts.limit {
			return errNightBudget
		}
		w := *a
		w.nightGate = meter.gate
		w.nightReserve = meter.take
		w.nightMatch = matchQueuedTask(it)
		report.Jobs[i] = it.ID + " • başlatılıyor"
		if err = save(); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "Gece • %d/%d • %s\n", i+1, len(jobs), it.ID)
		runErr := run(&w, it)
		state, e := a.view()
		if e != nil {
			return errors.Join(e, runErr)
		}
		latest := state.find(it.ID)
		if latest == nil {
			return errors.New("görev artık bulunamadı")
		}
		report.Jobs[i] = fmt.Sprintf("%s • %s • %d dosya • görev toplamı %d çağrı", it.ID, latest.Phase, len(latest.Files), latest.ModelCalls)
		if latest.Branch != "" {
			report.Jobs[i] += " • " + latest.Branch
		}
		if e = save(); e != nil {
			return errors.Join(e, runErr)
		}
		if runErr != nil {
			return runErr
		}
	}
	return nil
}

func (a *App) nightCommand(args []string) error {
	if len(args) == 1 && args[0] == "rapor" {
		s, e := a.nightSummary()
		if e == nil {
			fmt.Println(s)
		}
		return e
	}
	opts, e := parseNight(args, time.Now())
	if e != nil {
		return e
	}
	if opts.dry {
		return a.runNight(opts, nil)
	}
	ctx, stop := signal.NotifyContext(lifetime, os.Interrupt)
	defer stop()
	var cancel context.CancelFunc
	lifetime, cancel = context.WithDeadline(ctx, opts.until)
	defer cancel()
	end := markSession()
	defer end()
	_ = ensureTray()
	return a.runNight(opts, func(w *App, job taskItem) error {
		if opts.resume {
			return w.resumeTask(job.ID, modelAgent, nil)
		}
		return w.workQueue(job.ID, modelAgent, nil)
	})
}

// Recovery is always explicit, scoped to the folder selected by the caller.
// Never resend a message on behalf of an ambiguous or already running session.
func (a *App) reopenBatch(open bool, launch func(string) error) error {
	list, e := a.sessionChoices()
	if e != nil {
		return e
	}
	var failed []error
	pending := 0
	for _, it := range list {
		if it.stateKey() == "kontrol" || it.stateKey() == "yedek" || it.stateKey() == "eksik" {
			fmt.Println(it.ID, "•", historyStates[it.stateKey()])
			continue
		}
		if it.stateKey() != "bekliyor" {
			continue
		}
		pending++
		if open {
			if e = launch(it.ID); e != nil {
				failed = append(failed, fmt.Errorf("%s: %w", it.ID, e))
				continue
			}
			fmt.Println(it.ID, "• terminal açıldı")
		} else {
			fmt.Println(it.ID, "• açılabilir")
		}
	}
	fmt.Printf("Kota bekleyen %d konuşma\n", pending)
	return errors.Join(failed...)
}
func (a *App) recoveryBatchCommand(args []string) error {
	if len(args) > 1 || len(args) == 1 && args[0] != "--ac" && args[0] != "--gorevler" {
		return errors.New("neon don [--ac|--gorevler]")
	}
	open := len(args) == 1 && args[0] == "--ac"
	if len(args) == 1 && !open {
		b, err := a.view()
		if err != nil {
			return err
		}
		jobs := nightCandidates(b, nightOptions{resume: true})
		if len(jobs) == 0 {
			return errors.New("uygun yarım görev yok")
		}
		ctx, stop := signal.NotifyContext(lifetime, os.Interrupt)
		defer stop()
		lifetime = ctx
		for _, it := range jobs {
			worker := *a
			worker.nightMatch = matchQueuedTask(it)
			if e := worker.resumeTask(it.ID, modelAgent, nil); e != nil {
				return fmt.Errorf("%s: %w", it.ID, e)
			}
		}
		return nil
	}
	if err := a.reopenBatch(open, func(id string) error { return a.openSessionChoice(id, false) }); err != nil {
		return err
	}
	if !open {
		b, e := a.view()
		if e != nil {
			return e
		}
		for _, it := range nightCandidates(b, nightOptions{resume: true}) {
			fmt.Println(it.ID, "•", it.Phase, "• neon kuyruk surdur", it.ID)
		}
		fmt.Println("Konuşmalar için neon don --ac, yarım görevler için neon don --gorevler")
	}
	return nil
}
