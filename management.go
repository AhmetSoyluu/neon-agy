package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unsafe"

	"golang.org/x/sys/windows"
)

const panelName = "Neon Panel.exe"

func hideConsole(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true} }

func openDesktop(args ...string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	path := filepath.Join(filepath.Dir(self), panelName)
	if _, err = os.Stat(path); err != nil {
		return errors.New("Neon Panel.exe bulunamadı. Programın iki dosyasını aynı klasöre koyun")
	}
	cmd := exec.Command(path, args...)
	cmd.Dir = filepath.Dir(self)
	if err = cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// The dashboard and the CLI share only compact, local, non-secret metadata.
type Activity struct {
	When           int64
	Kind           string
	Slot, Previous int
}

func (a *App) activities() []Activity {
	var entries []Activity
	b, _ := os.ReadFile(filepath.Join(a.root, "activity.json"))
	if json.Unmarshal(b, &entries) != nil {
		return []Activity{}
	}
	return entries
}
func (a *App) record(kind string, slot, previous int) {
	unlock, err := a.guard(activityGuard)
	if err != nil {
		return
	}
	entries := a.activities()
	entries = append([]Activity{{time.Now().UnixMilli(), kind, slot, previous}}, entries[:min(39, len(entries))]...)
	data, _ := json.Marshal(entries)
	_ = atomicWrite(filepath.Join(a.root, "activity.json"), data)
	unlock()
	if kind == "switched" || kind == "empty" {
		a.recordDaily(kind, 0)
	}
}

const maxRecentProjects = 12

type Preferences struct {
	Refresh                                 int
	Reveal                                  bool
	Recent                                  []string
	Pinned                                  []string `json:",omitempty"`
	NoBalance, Muted, NoBackup, PreferQuota bool
}

func (a *App) preferences() Preferences {
	prefs := Preferences{Refresh: 60, Recent: []string{}}
	data, err := os.ReadFile(filepath.Join(a.root, "panel.json"))
	if err == nil {
		if json.Unmarshal(data, &prefs) != nil || !validRefresh(prefs.Refresh) {
			return Preferences{Refresh: 60, Recent: []string{}}
		}
	}
	if len(prefs.Recent) > maxRecentProjects {
		prefs.Recent = prefs.Recent[:maxRecentProjects]
	}
	// Older panels may have saved the same local project under two Windows
	// spellings. Preserve ordering and pins, and never consult remote shares.
	recent := prefs.Recent[:0]
	for _, p := range prefs.Recent {
		p = longPathSpelling(p)
		if filepath.IsAbs(p) && len(filepath.VolumeName(p)) == 2 &&
			!slices.ContainsFunc(recent, func(r string) bool { return strings.EqualFold(r, p) }) {
			recent = append(recent, p)
		}
	}
	prefs.Recent = recent
	var pinned []string
	for _, p := range prefs.Pinned {
		p = longPathSpelling(p)
		i := slices.IndexFunc(recent, func(r string) bool { return strings.EqualFold(r, p) })
		if i >= 0 && !slices.Contains(pinned, recent[i]) {
			pinned = append(pinned, recent[i])
		}
	}
	prefs.Pinned = pinned
	return prefs
}
func validRefresh(sec int) bool { return slices.Contains([]int{0, 30, 60, 120, 300}, sec) }
func (a *App) savePrefs(p Preferences) error {
	if !validRefresh(p.Refresh) {
		return errors.New("geçersiz yenileme süresi")
	}
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return atomicWrite(filepath.Join(a.root, "panel.json"), b)
}
func (a *App) chooseProject(path string) error {
	// Reject UNC and device paths (including slash-separated forms) before
	// Stat can try to access a remote share.
	if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 || path[1] != ':' {
		return errors.New("yerel bir proje klasörü seçin")
	}
	f, err := os.Stat(path)
	if err != nil || !f.IsDir() {
		return errors.New("bu klasöre ulaşılamadı. Başka bir klasör seçin")
	}
	path = longPathSpelling(path)
	p := a.preferences()
	rest := slices.DeleteFunc(slices.Clone(p.Recent), func(s string) bool { return sameLocalPath(path, s) })
	for len(rest) >= maxRecentProjects {
		drop := -1
		for i := len(rest) - 1; i >= 0; i-- {
			if !slices.ContainsFunc(p.Pinned, func(pin string) bool { return strings.EqualFold(pin, rest[i]) }) {
				drop = i
				break
			}
		}
		if drop >= 0 {
			rest = slices.Delete(rest, drop, drop+1)
		} else {
			rest = rest[:maxRecentProjects-1]
		}
	}
	p.Recent = append([]string{path}, rest...)
	return a.savePrefs(p)
}
func (a *App) inUse() bool {
	return a.profileBlocked(windows.GENERIC_WRITE)
}

func (a *App) editing() bool {
	return a.profileBlocked(windows.GENERIC_READ)
}

func (a *App) profileBlocked(access uint32) bool {
	path, err := windows.UTF16PtrFromString(filepath.Join(a.root, "active.lock"))
	if err != nil {
		return true
	}
	h, err := windows.CreateFile(path, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return !errors.Is(err, windows.ERROR_FILE_NOT_FOUND)
	}
	windows.CloseHandle(h)
	return false
}

type PanelState struct {
	Version                        string
	Notes                          []projectNote
	Studio                         board
	StudioRoot                     string
	Release                        updateInfo
	Active                         int
	Auto, Busy, CanResume, Pending bool
	Tray, Editing                  bool
	Bound                          [slots]bool
	Names                          [slots]string
	Prefs                          Preferences
	Events                         []Activity
	Sessions                       []LiveSession
	Empty                          [slots][2]int64
	Routes                         [2]routePlan
	HubError                       bool
	Backups                        []RecoveryInfo
}

func (a *App) state() PanelState {
	s := PanelState{Version: currentVersion, Active: a.cfg.Active, Auto: !a.cfg.Manual, Busy: a.inUse(), Names: a.cfg.Names, Prefs: a.preferences(), Events: a.activities()}
	s.Release = a.lastVersion()
	if len(s.Prefs.Recent) > 0 {
		p := *a
		p.project = resolveProject(s.Prefs.Recent[0])
		s.StudioRoot = p.project
		s.Studio, _ = p.view()
		s.Notes, _ = p.readNotes()
		for i := range s.Studio.Tasks {
			t := &s.Studio.Tasks[i]
			if t.Phase != "sırada" && t.Phase != "taslak" {
				t.Task = short(t.Task, 100)
			}
			t.Summary = short(t.Summary, 250)
			t.Error = short(t.Error, 300)
			for j := range t.Specialists {
				t.Specialists[j].Summary = short(t.Specialists[j].Summary, 200)
				t.Specialists[j].Error = short(t.Specialists[j].Error, 240)
			}
			t.Owner = ""
			t.Review = nil
			t.ScreenChecks = nil
		}
	}
	s.Tray = trayResponding()
	s.Editing = a.editing()
	var hubErr error
	s.Sessions, s.Empty, hubErr = a.schedulerView(&s.Routes, s.Prefs)
	for i := range s.Sessions {
		s.Sessions[i].Scope = nil
	}
	s.HubError = hubErr != nil
	s.Backups = a.recoveryList()
	for i, id := range a.cfg.IDs {
		s.Bound[i] = id != ""
	}
	if len(s.Prefs.Recent) > 0 {
		temp := *a
		temp.cwd = s.Prefs.Recent[0]
		opts := Options{Continue: true}
		if temp.restore(&opts) == nil {
			s.CanResume = true
			s.Pending = opts.Pending
		}
	}
	return s
}

type PanelAccount struct {
	ETA              estimate
	Trend            TrendSet
	Slot             int
	Address, Problem string
	Ready            bool
	Gemini, Other    Quota
}
type Snapshot struct {
	State PanelState
	Cards [slots]PanelAccount
	Time  int64
}

func (a *App) liveAccount(n int) PanelAccount {
	item := PanelAccount{Slot: n}
	if a.cfg.IDs[n-1] == "" {
		return item
	}
	email, err := a.verify(n)
	if err != nil {
		switch {
		case errors.Is(err, errSignedOut):
			item.Problem = "Google girişi gerekli"
		case strings.Contains(err.Error(), "değişmiş"):
			item.Problem = "Oturum başka bir hesaba ait"
		default:
			item.Problem = "Oturum doğrulanamadı"
		}
		return item
	}
	item.Address = email
	item.Ready = true
	b, err := a.query(n, "usage", "--json")
	if err != nil {
		item.Problem = "Kota okunamadı"
		return item
	}
	var otherErr error
	item.Gemini, err = parseUsage(b, "gemini")
	item.Other, otherErr = parseUsage(b, "claude")
	if err != nil && otherErr != nil {
		item.Problem = "Kota bilgisi bulunamadı"
	}
	return item
}
func (a *App) snapshot() (Snapshot, error) {
	snap, err := a.snapshotUsage()
	if err != nil {
		return Snapshot{}, err
	}
	// Collect state after releasing our own shared handle. Otherwise
	// each refresh makes the panel report a phantom active terminal.
	snap.State = a.state()
	return snap, nil
}

func (a *App) snapshotUsage() (Snapshot, error) {
	var snap Snapshot
	release, err := a.sessionLock()
	if err != nil {
		return snap, err
	}
	defer release()
	if err = a.load(); err != nil {
		return snap, err
	}
	var wg sync.WaitGroup
	for n := 1; n <= slots; n++ {
		wg.Go(func() { snap.Cards[n-1] = a.liveAccount(n) })
	}
	wg.Wait()
	ids := a.cfg.IDs
	if err := a.load(); err != nil {
		return snap, err
	}
	if ids != a.cfg.IDs {
		return Snapshot{}, errors.New("hesap listesi değişti, yeniden güncelleyin")
	}
	snap.Time = time.Now().UnixMilli()
	eta, trends := a.meterWithTrends(snap.Cards, snap.Time)
	for i := range snap.Cards {
		snap.Cards[i].ETA = eta[i]
		snap.Cards[i].Trend = trends[i]
		if snap.Cards[i].Ready {
			a.recordQuota(snap.Cards[i].Slot, "gemini", snap.Cards[i].Gemini)
			a.recordQuota(snap.Cards[i].Slot, "claude", snap.Cards[i].Other)
		}
	}
	return snap, nil
}

type Request struct {
	Action, Text, Root, Kind, ID                string
	Expected                                    string
	ModelTier, CheckProfile, Name               string
	Slot, Seconds, Agents                       int
	BackupTime                                  int64
	DefaultAgents, CallLimit                    *int
	Value                                       bool
	NoBalance, Muted, NoBackup, PreferQuota     *bool
	NoMemory, Blocked                           *bool
	AllowMCP, NoVisual, ContinueOnError, Branch *bool
}

// Profile edits require all sessions to finish. A detached account stays
// signed in to its own official CLI.
func (a *App) change(req Request) error {
	unlock, err := a.lock()
	if err != nil {
		return err
	}
	defer unlock()
	if err = a.load(); err != nil {
		return err
	}
	n := req.Slot
	if req.Action == "auto" {
		n = 0
	} else {
		if n < 1 || n > slots || a.cfg.IDs[n-1] == "" {
			return errors.New("hesap bağlı değil")
		}
	}
	kind := ""
	switch req.Action {
	case "auto":
		a.cfg.Manual = !req.Value
		if req.Value {
			kind = "autoOn"
		} else {
			kind = "autoOff"
		}
	case "rename":
		label := strings.TrimSpace(req.Text)
		if len([]rune(label)) > 30 || strings.IndexFunc(label, unicode.IsControl) >= 0 {
			return errors.New("en fazla 30 karakterlik bir ad yazın")
		}
		a.cfg.Names[n-1] = label
		kind = "renamed"
	case "select":
		if _, err = a.verify(n); err != nil {
			return err
		}
		a.cfg.Active = n
		kind = "selected"
	case "remove":
		a.cfg.IDs[n-1] = ""
		a.cfg.Names[n-1] = ""
		if a.cfg.Active == n {
			a.cfg.Active = 1
			for k := 1; k < slots; k++ {
				j := (n - 1 + k) % slots
				if a.cfg.IDs[j] != "" {
					a.cfg.Active = j + 1
					break
				}
			}
		}
		kind = "removed"
	default:
		return errors.New("tanımsız işlem")
	}
	if err = a.save(); err != nil {
		return err
	}
	a.record(kind, n, 0)
	return nil
}

// Both executable names and permitted arguments are fixed here. The selected
// project directory is only ever passed as the child's working directory.
func (a *App) child(dir string, wait bool, args ...string) error {
	return a.titledChild(dir, wait, "", args...)
}
func (a *App) titledChild(dir string, wait bool, title string, args ...string) error {
	exe := filepath.Join(filepath.Dir(a.self), "neon.exe")
	if info, e := os.Stat(exe); e != nil || info.IsDir() {
		return errors.New("neon.exe bulunamadı")
	}
	application, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{exe}, args...)))
	if err != nil {
		return err
	}
	cwd, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	if title != "" {
		si.Title, err = windows.UTF16PtrFromString(title)
		if err != nil {
			return err
		}
	}
	var pi windows.ProcessInformation
	if err = windows.CreateProcess(application, line, nil, nil, false, windows.CREATE_NEW_CONSOLE, nil, cwd, &si, &pi); err != nil {
		return fmt.Errorf("terminal açılamadı (%w)", err)
	}
	windows.CloseHandle(pi.Thread)
	defer windows.CloseHandle(pi.Process)
	if !wait {
		return nil
	}
	if _, err = windows.WaitForSingleObject(pi.Process, windows.INFINITE); err != nil {
		return err
	}
	var code uint32
	if err = windows.GetExitCodeProcess(pi.Process, &code); err != nil {
		return err
	}
	if code != 0 {
		return errors.New("Google girişi tamamlanmadı. Farklı bir hesap seçip yeniden deneyin")
	}
	return nil
}
func (a *App) launchProject(resume bool) error {
	if a.editing() {
		return errors.New("hesap işlemi sürüyor")
	}
	if a.cfg.IDs == [slots]string{} {
		return errors.New("önce bir Google hesabı bağlayın")
	}
	p := a.preferences()
	if len(p.Recent) == 0 {
		return errors.New("bir proje klasörü seçin")
	}
	path := p.Recent[0]
	if err := a.chooseProject(path); err != nil {
		return err
	}
	if resume {
		if !a.state().CanResume {
			return errors.New("bu klasörde kayıtlı bir Neon oturumu bulunamadı")
		}
		return a.child(path, false, "_project", "devam")
	}
	return a.child(path, false, "_project")
}
