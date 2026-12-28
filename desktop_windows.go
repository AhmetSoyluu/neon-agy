//go:build desktop

package main

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	webview "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
)

const desktopTitle = "Neon Hesap Merkezi"

//go:embed panel/index.html
var markup string

//go:embed panel/style.css
var styles string

//go:embed panel/app.js
var script string

//go:embed panel/mark.png
var logo []byte

func init() {
	runtime.LockOSThread()
	desktopStart = func() {
		if err := runDesktop(); err != nil {
			message, _ := windows.UTF16PtrFromString(err.Error())
			title, _ := windows.UTF16PtrFromString(desktopTitle)
			windows.MessageBox(0, message, title, windows.MB_ICONERROR)
		}
	}
}

type Dashboard struct {
	base     App
	hwnd     uintptr
	edit     sync.Mutex
	refresh  sync.Mutex
	review   sync.Mutex
	proving  sync.Mutex
	pages    sync.Mutex
	mapping  sync.Mutex
	diffing  sync.Mutex
	reviewer swarmAgent
}

func (a *App) selectedProject(root string) (string, error) {
	recent := a.preferences().Recent
	if len(recent) != 0 && root != "" {
		if current := resolveProject(recent[0]); strings.EqualFold(current, root) {
			return current, nil
		}
	}
	return "", errors.New("proje klasörünü yeniden seçin")
}

func (d *Dashboard) handle(r Request) (any, error) {
	// The rehearsal deliberately operates without loading a user account.
	if r.Action == "rehearse" {
		if !d.proving.TryLock() {
			return nil, errors.New("bir geçiş provası zaten çalışıyor")
		}
		defer d.proving.Unlock()
		return rehearse()
	}
	a := d.base
	if r.Action == "studioReview" {
		release, err := a.sessionLock()
		if err != nil {
			return nil, err
		}
		defer release()
	}
	// Resolve only local 8.3 aliases, never a symlink or a remote share.
	if strings.Contains(r.Root, "~") {
		r.Root = longPathSpelling(r.Root)
	}
	if err := a.load(); err != nil {
		return nil, err
	}
	if r.Action == "state" {
		return a.state(), nil
	}
	if r.Action == "usageHistory" {
		return a.quotaHistory(), nil
	}
	if r.Action == "retentionDays" {
		return a.retentionDays()
	}
	if r.Action == "nightReport" {
		root, err := a.selectedProject(r.Root)
		if err != nil {
			return nil, err
		}
		a.cwd, a.project = root, root
		return a.nightSummary()
	}
	if r.Action == "liveDiff" {
		if !d.diffing.TryLock() {
			return nil, errors.New("değişiklikler okunuyor")
		}
		defer d.diffing.Unlock()
		root, err := a.selectedProject(r.Root)
		if err != nil || !unredirected(root) || !sameLocalPath(repository(root), root) {
			return nil, errors.New("Git projesini yeniden seçin")
		}
		return localDiff(root, r.Text)
	}
	if r.Action == "terminalGroups" {
		root, err := a.selectedProject(r.Root)
		if err != nil {
			return nil, err
		}
		a.cwd, a.project = root, root
		return a.terminalGroups()
	}
	if r.Action == "refresh" {
		if !d.refresh.TryLock() {
			return nil, errors.New("kotalar şu anda güncelleniyor")
		}
		defer d.refresh.Unlock()
		return a.snapshot()
	}
	if r.Action == "sessionList" {
		c, e := a.selectedHistory(r.Root)
		if e != nil {
			return nil, e
		}
		return c.sessionChoices()
	}
	if r.Action == "projectMap" {
		if !d.mapping.TryLock() {
			return nil, errors.New("proje haritası hazırlanıyor")
		}
		defer d.mapping.Unlock()
		root, err := a.selectedProject(r.Root)
		if err != nil {
			return nil, err
		}
		return projectMapQuery(root, r.Text)
	}
	if r.Action == "pageFlow" {
		if !d.pages.TryLock() {
			return nil, errors.New("yerel tarayıcı testi sürüyor")
		}
		defer d.pages.Unlock()
		root, e := a.selectedProject(r.Root)
		if e != nil {
			return nil, e
		}
		return a.flowPreview(root)
	}
	if r.Action == "studioDoctor" {
		if recent := a.preferences().Recent; len(recent) > 0 && r.Root != "" && strings.EqualFold(resolveProject(recent[0]), r.Root) {
			a.cwd = r.Root
			a.project = r.Root
		}
		return a.diagnose(), nil
	}
	if r.Action == "studioReport" {
		if recent := a.preferences().Recent; len(recent) > 0 && r.Root != "" && strings.EqualFold(resolveProject(recent[0]), r.Root) {
			a.cwd = r.Root
			a.project = r.Root
		}
		return a.buildReport(time.Now())
	}
	if r.Action == "studioCleanPreview" {
		recent := a.preferences().Recent
		if len(recent) == 0 || r.Root == "" || !strings.EqualFold(repository(recent[0]), r.Root) {
			return nil, errors.New("Git projesini yeniden seçin")
		}
		a.cwd = r.Root
		a.project = r.Root
		return a.cleanup(true, r.Value)
	}
	if r.Action == "studioPatch" {
		recent := a.preferences().Recent
		if len(recent) == 0 || r.Root == "" || !strings.EqualFold(repository(recent[0]), r.Root) {
			return nil, errors.New("Git projesini yeniden seçin")
		}
		a.cwd = r.Root
		a.project = r.Root
		return a.taskDiff(r.Text)
	}
	if r.Action == "studioReview" {
		if !d.review.TryLock() {
			return nil, errors.New("kod incelemesi şu anda çalışıyor")
		}
		defer d.review.Unlock()
		recent := a.preferences().Recent
		if len(recent) == 0 || r.Root == "" || !strings.EqualFold(repository(recent[0]), r.Root) {
			return nil, errors.New("Git projesini yeniden seçin")
		}
		a.cwd = r.Root
		a.project = r.Root
		b, e := a.view()
		if e != nil || b.Blocked {
			return nil, errors.New("bu projede otomasyon kapalı")
		}
		if a.cfg.IDs == [slots]string{} {
			return nil, errors.New("önce bir Google hesabı bağlayın")
		}
		diff, e := reviewInput(a.project, "HEAD")
		if e != nil {
			return nil, e
		}
		if len(diff) == 0 {
			return nil, errors.New("izlenen yerel değişiklik yok")
		}
		agent := d.reviewer
		if agent == nil {
			agent = modelAgent
		}
		if d.reviewer == nil && a.cli != "" {
			a.flow = &automation{model: a.selectModel("Mevcut yerel değişiklikleri denetle"), agent: agent}
		}
		ok, report, e := a.review(a.project, "Mevcut yerel değişiklikleri denetle", diff, agent)
		if e != nil {
			return nil, e
		}
		return map[string]any{"Approved": ok, "Report": report}, nil
	}
	if !d.edit.TryLock() {
		return nil, errors.New("önceki işlemin tamamlanmasını bekleyin")
	}
	defer d.edit.Unlock()
	var err error
	switch r.Action {
	case "diskReport":
		return a.diskReport(r.Seconds, r.Value)
	case "setRetention":
		err = a.setRetention(r.Seconds)
	case "installLatest":
		v := a.lastVersion()
		if !r.Value || !v.Newer || v.Asset == "" || v.Version != r.Text {
			return nil, errors.New("önce güncellemeleri denetleyin ve sürümü onaylayın")
		}
		return a.installLatest(r.Text)
	case "quotaReserve":
		err = a.setQuotaReserve(r.Slot, r.Seconds)
	case "quotaPriority":
		err = a.setQuotaPriority(r.Value)
	case "groupStart", "groupSave", "groupRemove":
		root, e := a.selectedProject(r.Root)
		if e != nil {
			return nil, e
		}
		a.cwd, a.project = root, root
		switch r.Action {
		case "groupStart":
			err = a.openTerminalGroup(r.Name)
		case "groupSave":
			err = a.saveGroupJSON(r.Name, r.Text)
		case "groupRemove":
			err = a.saveGroup(terminalGroup{Name: r.Name}, true)
		}
	case "boardDrop", "saveDraft", "nightStart":
		root, e := a.selectedProject(r.Root)
		if e != nil || !unredirected(root) || !sameLocalPath(root, repository(root)) {
			return nil, errors.New("Git projesini yeniden seçin")
		}
		a.cwd, a.project = root, root
		switch r.Action {
		case "boardDrop":
			var reviewed *taskItem
			if r.Kind == "taslak" && r.Text == "sırada" {
				reviewed = &taskItem{Task: r.Expected, Agents: r.Agents, BranchOnly: r.Branch != nil && *r.Branch}
			}
			err = a.dropReviewedTask(r.ID, r.Kind, r.Text, r.Name, reviewed)
		case "saveDraft":
			err = a.addDraft(r.Text, r.Agents, r.Branch != nil && *r.Branch)
		case "nightStart":
			clock, valid := time.Parse("15:04", r.Text)
			if valid != nil || clock.Format("15:04") != r.Text || r.Seconds < 1 || r.Seconds > 200 {
				return nil, errors.New("saat SS:DD biçiminde ve bütçe 1–200 olmalı")
			}
			board, e := a.view()
			if e != nil || board.Paused || board.Blocked || !slices.ContainsFunc(board.Tasks, func(t taskItem) bool { return t.Phase == "sırada" && t.Owner == "" }) {
				return nil, errors.New("başlatılabilir kuyruk yok")
			}
			err = a.child(root, false, "_project", "gece", "--bitis", r.Text, "--butce", strconv.Itoa(r.Seconds))
		}
	case "resumeAll":
		c, e := a.selectedHistory(r.Root)
		if e != nil {
			return nil, e
		}
		err = c.child(c.cwd, false, "_project", "don", "--ac")
	case "studioDoctorFix":
		if recent := a.preferences().Recent; len(recent) > 0 && r.Root != "" && strings.EqualFold(resolveProject(recent[0]), r.Root) {
			a.cwd = r.Root
			a.project = r.Root
		}
		res, e := a.doctorFix(r.Text)
		if e != nil {
			return nil, e
		}
		_ = a.load()
		return map[string]any{"Actions": res.Actions, "Report": res.Report, "State": a.state()}, nil
	case "studioAdd", "studioUndo", "studioRun", "studioPause", "studioCancel", "studioRestore", "studioRecheck", "studioResume", "studioUnpause", "studioRetry", "studioClean", "studioEdit", "studioMove", "studioPrune", "studioBranchApply", "studioBranchDelete", "studioTemplateSave", "studioTemplateDelete":
		recent := a.preferences().Recent
		if len(recent) == 0 || r.Root == "" || !strings.EqualFold(repository(recent[0]), r.Root) {
			return nil, errors.New("Git projesini yeniden seçin")
		}
		a.cwd = r.Root
		a.project = r.Root
		switch r.Action {
		case "studioAdd":
			if r.Agents < 0 || r.Agents > slots {
				return nil, errors.New("uzman sayısı 1, 2, 3 veya otomatik olmalı")
			}
			branch := r.Branch != nil && *r.Branch
			_, err = a.addTaskWithOptions(r.Text, r.Agents, branch)
		case "studioPrune":
			_, err = a.pruneTasks()
		case "studioBranchApply":
			_, err = a.applyBranch(r.Text)
		case "studioBranchDelete":
			_, err = a.deleteBranch(r.Text)
		case "studioTemplateSave":
			if r.Agents < 0 || r.Agents > slots {
				return nil, errors.New("uzman sayısı 1, 2, 3 veya otomatik olmalı")
			}
			branch := r.Branch != nil && *r.Branch
			err = a.saveTemplate(r.Name, r.Text, r.Agents, branch)
		case "studioTemplateDelete":
			err = a.deleteTemplate(r.Name)
		case "studioEdit":
			if r.Agents < 0 || r.Agents > slots {
				return nil, errors.New("uzman sayısı 1, 2, 3 veya otomatik olmalı")
			}
			err = a.editTask(r.ID, r.Text, r.Agents)
		case "studioMove":
			err = a.moveTask(r.ID, r.Text)
		case "studioRetry":
			_, err = a.retryTask(r.Text)
		case "studioClean":
			_, err = a.cleanup(false, r.Value)
		case "studioUndo":
			err = a.undo(r.Text)
		case "studioCancel":
			err = a.queue([]string{"iptal", r.Text})
		case "studioRestore":
			err = a.restoreRun(r.Text)
		case "studioUnpause":
			err = a.alter(func(b *board) error { b.Paused = false; return nil })
		case "studioResume":
			if !checkpointID.MatchString(r.Text) {
				return nil, errors.New("geçersiz görev")
			}
			b, e := a.view()
			if e != nil {
				return nil, e
			}
			if b.Paused || b.Blocked {
				return nil, errors.New("otomasyon kapalı veya kuyruk duraklatıldı")
			}
			t := b.find(r.Text)
			if t == nil || (!t.WorkersPending && (t.Workspace == "" || len(t.Files) > 0)) || t.Owner != "" || (t.Phase != "başarısız" && t.Phase != "kesildi") {
				return nil, errors.New("yarım kalan bir uzman görevi gerekli")
			}
			err = a.child(a.cwd, false, "_project", "kuyruk", "surdur", r.Text)
		case "studioRecheck":
			if !checkpointID.MatchString(r.Text) {
				return nil, errors.New("geçersiz görev")
			}
			err = a.child(a.cwd, false, "_project", "kuyruk", "dogrula", r.Text)
		case "studioRun":
			err = a.child(a.cwd, false, "_project", "kuyruk", "devam")
		case "studioPause":
			err = a.queue([]string{"duraklat"})
		}
	case "projectSettings", "memoryAdd", "memoryDone", "memoryDelete":
		recent := a.preferences().Recent
		if len(recent) == 0 || r.Root == "" || !strings.EqualFold(resolveProject(recent[0]), r.Root) {
			return nil, errors.New("projeyi yeniden seçin")
		}
		a.cwd = r.Root
		a.project = r.Root
		switch r.Action {
		case "projectSettings":
			if !slices.Contains([]string{"", "genel", "normal", "atla"}, r.Text) {
				return nil, errors.New("geçersiz izin ayarı")
			}
			if r.CallLimit != nil && (*r.CallLimit < 0 || *r.CallLimit > maxCallLimit) {
				return nil, errors.New("çağrı sınırı 0–200 olmalı")
			}
			if r.DefaultAgents != nil && (*r.DefaultAgents < 0 || *r.DefaultAgents > slots) {
				return nil, errors.New("uzman sayısı 1, 2, 3 veya otomatik olmalı")
			}
			if !slices.Contains([]string{"", "auto", "low", "medium", "high"}, r.ModelTier) {
				return nil, errors.New("geçersiz model seviyesi")
			}
			if !slices.Contains([]string{"", "test", "siki"}, r.CheckProfile) {
				return nil, errors.New("geçersiz doğrulama seviyesi")
			}
			if r.AllowMCP != nil && *r.AllowMCP && repository(a.project) == "" {
				return nil, errors.New("MCP erişimi için Git projesi gerekli")
			}
			err = a.alter(func(b *board) error {
				if r.Text != "" {
					b.Permission = r.Text
				}
				if r.CallLimit != nil {
					b.CallLimit = *r.CallLimit
				}
				if r.DefaultAgents != nil {
					b.DefaultAgents = *r.DefaultAgents
				}
				if r.ModelTier != "" {
					if r.ModelTier == "auto" {
						b.ModelTier = ""
					} else {
						b.ModelTier = r.ModelTier
					}
				}
				if r.CheckProfile != "" {
					if r.CheckProfile == "test" {
						b.CheckProfile = ""
					} else {
						b.CheckProfile = r.CheckProfile
					}
				}
				if r.NoMemory != nil {
					b.NoMemory = *r.NoMemory
				}
				if r.Blocked != nil {
					b.Blocked = *r.Blocked
				}
				if r.AllowMCP != nil {
					b.AllowMCP = *r.AllowMCP
				}
				if r.NoVisual != nil {
					b.NoVisual = *r.NoVisual
				}
				if r.ContinueOnError != nil {
					b.ContinueOnError = *r.ContinueOnError
				}
				return nil
			})
		case "memoryAdd":
			_, err = a.addNote(r.Kind, r.Text)
		case "memoryDone":
			_, err = a.completeNote(r.Slot)
		case "memoryDelete":
			_, err = a.deleteNote(r.Slot)
		}
	case "dictate":
		// Only a click in the focused panel can request the OS voice typing UI.
		active, _, _ := user32.NewProc("GetForegroundWindow").Call()
		if active == 0 || active != d.hwnd {
			return nil, errors.New("önce Neon penceresini etkinleştirin")
		}
		type keyInput struct {
			Kind, Padding    uint32
			Key, Scan        uint16
			Flags, Time, Pad uint32
			Extra, Reserved  uintptr
		}
		keys := [4]keyInput{{Kind: 1, Key: 0x5B}, {Kind: 1, Key: 0x48}, {Kind: 1, Key: 0x48, Flags: 2}, {Kind: 1, Key: 0x5B, Flags: 2}}
		count, _, _ := user32.NewProc("SendInput").Call(4, uintptr(unsafe.Pointer(&keys[0])), unsafe.Sizeof(keys[0]))
		if count != 4 {
			return nil, errors.New("Windows sesle yazma açılamadı. Windows + H tuşlarını kullanın")
		}
		return true, nil
	case "versionCheck":
		_, err = a.remoteVersion()
	case "tray":
		if r.Value {
			err = ensureTray()
		} else {
			err = stopTray()
		}
	case "prefs":
		prefs := a.preferences()
		prefs.Refresh = r.Seconds
		prefs.Reveal = r.Value
		if r.NoBalance != nil {
			prefs.NoBalance = *r.NoBalance
		}
		if r.Muted != nil {
			prefs.Muted = *r.Muted
		}
		if r.NoBackup != nil {
			prefs.NoBackup = *r.NoBackup
		}
		if r.PreferQuota != nil {
			prefs.PreferQuota = *r.PreferQuota
		}
		err = a.savePrefs(prefs)
	case "pick":
		path, e := pickFolder(d.hwnd)
		if e != nil {
			return nil, e
		}
		if path != "" {
			err = a.chooseProject(path)
		}
	case "recent", "forget", "pin":
		prefs := a.preferences()
		if r.Slot < 0 || r.Slot >= len(prefs.Recent) {
			return nil, errors.New("klasör listesi değişti")
		}
		target := prefs.Recent[r.Slot]
		switch r.Action {
		case "recent":
			err = a.chooseProject(target)
		case "forget":
			prefs.Recent = append(prefs.Recent[:r.Slot], prefs.Recent[r.Slot+1:]...)
			prefs.Pinned = slices.DeleteFunc(prefs.Pinned, func(p string) bool { return strings.EqualFold(p, target) })
			err = a.savePrefs(prefs)
		case "pin":
			idx := slices.IndexFunc(prefs.Pinned, func(p string) bool { return strings.EqualFold(p, target) })
			if idx >= 0 {
				prefs.Pinned = slices.Delete(prefs.Pinned, idx, idx+1)
			} else {
				prefs.Pinned = append(prefs.Pinned, target)
			}
			err = a.savePrefs(prefs)
		}
	case "sessionOpen":
		c, e := a.selectedHistory(r.Root)
		if e != nil {
			return nil, e
		}
		err = c.openSessionChoice(r.Text, r.Value)
	case "recover":
		if r.Root != "" || r.BackupTime != 0 {
			c, e := a.selectedHistory(r.Root)
			if e != nil {
				return nil, e
			}
			if !conversationID.MatchString(r.Text) || r.BackupTime <= 0 || c.backupTimeHere(r.Text) != r.BackupTime {
				return nil, errors.New("yedek veya konuşma değişti. Proje konuşmalarını yeniden açın")
			}
			if _, e = c.selectBookmark(r.Text); e != nil {
				return nil, e
			}
		}
		err = a.launchRecovery(r.Text)
	case "launch":
		err = a.launchProject(r.Value)
	case "select", "rename", "auto", "remove":
		err = a.change(r)
	case "connect", "renew":
		if r.Slot < 1 || r.Slot > slots {
			return nil, errors.New("geçersiz hesap")
		}
		if a.inUse() {
			return nil, errors.New("önce açık Neon terminalinden çıkın")
		}
		if r.Action == "connect" && a.cfg.IDs[r.Slot-1] != "" {
			return nil, errors.New("bu yuva dolu")
		}
		action := "giris"
		if r.Action == "renew" {
			action = "yenile"
		}
		err = a.child(a.root, true, action, strconv.Itoa(r.Slot))
	default:
		return nil, errors.New("tanımsız panel işlemi")
	}
	if err != nil {
		return nil, err
	}
	if err = a.load(); err != nil {
		return nil, err
	}
	return a.state(), nil
}

func windowMetrics() (uint, uint, uint) {
	dll := windows.NewLazySystemDLL("user32.dll")
	width, _, _ := dll.NewProc("GetSystemMetrics").Call(0)
	height, _, _ := dll.NewProc("GetSystemMetrics").Call(1)
	dpi, _, _ := dll.NewProc("GetDpiForSystem").Call()
	if dpi < 96 {
		dpi = 96
	}
	return uint(min(width*94/100, 1160*dpi/96)), uint(min(height*90/100, 828*dpi/96)), uint(dpi)
}

func panelHTML(key string) string {
	js := strings.ReplaceAll(script, "__CAPABILITY__", key)
	return strings.NewReplacer("__STYLE__", styles, "__JS__", js, "__KEY__", key, "__LOGO__", base64.StdEncoding.EncodeToString(logo)).Replace(markup)
}
func runDesktop() error {
	a, err := openApp()
	if err != nil {
		return err
	}
	if len(os.Args) == 2 && os.Args[1] == "--tray" {
		return runTray(a)
	}
	_ = ensureTray()
	mutexName, _ := windows.UTF16PtrFromString("Local\\Neon.Agy.Desktop.1")
	mutex, e := windows.CreateMutex(nil, false, mutexName)
	if mutex != 0 {
		defer windows.CloseHandle(mutex)
	}
	if errors.Is(e, windows.ERROR_ALREADY_EXISTS) {
		title, _ := windows.UTF16PtrFromString(desktopTitle)
		dll := windows.NewLazySystemDLL("user32.dll")
		hwnd, _, _ := dll.NewProc("FindWindowW").Call(0, uintptr(unsafe.Pointer(title)))
		if hwnd != 0 {
			dll.NewProc("ShowWindow").Call(hwnd, 9)
			dll.NewProc("SetForegroundWindow").Call(hwnd)
			if len(os.Args) == 2 && os.Args[1] == "--refresh" {
				signalRefresh()
			}
			return nil
		}
		return errors.New("Neon paneli zaten açılıyor")
	}
	if e != nil {
		return e
	}
	// WebView2 is a local renderer. There is no HTTP server, external site,
	// remote debugging port, third-party script or URL-based control API.
	_ = os.Unsetenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS")
	w, h, dpi := windowMetrics()
	v := webview.NewWithOptions(webview.WebViewOptions{
		DataPath: filepath.Join(a.root, "view"), AutoFocus: true,
		WindowOptions: webview.WindowOptions{Title: desktopTitle, Width: w, Height: h, IconId: 1, Center: true},
	})
	if v == nil {
		return errors.New("Windows WebView2 başlatılamadı")
	}
	defer v.Destroy()
	// Destroy posts WM_CLOSE to this panel's own message pump.
	stopExit := context.AfterFunc(lifetime, v.Destroy)
	defer stopExit()
	v.SetSize(int(min(w, 760*dpi/96)), int(min(h, 615*dpi/96)), webview.HintMin)
	d := Dashboard{base: *a, hwnd: uintptr(v.Window())}
	go func() { _ = a.sweepIfDue() }()
	if time.Since(time.UnixMilli(a.lastVersion().Checked)) > 24*time.Hour {
		go func() { _, _ = a.remoteVersion() }()
	}
	on := uint32(1)
	dwm := windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
	dwm.Call(d.hwnd, 20, uintptr(unsafe.Pointer(&on)), 4)
	caption := uint32(0x0017100c)
	dwm.Call(d.hwnd, 35, uintptr(unsafe.Pointer(&caption)), 4)
	token := make([]byte, 24)
	if _, err := rand.Read(token); err != nil {
		return err
	}
	key := hex.EncodeToString(token)
	var requests sync.WaitGroup
	err = v.Bind("neonPost", func(capability string, id int, r Request) bool {
		if key != capability || id < 1 || lifetime.Err() != nil {
			return false
		}
		requests.Go(func() {
			value, err := d.handle(r)
			if lifetime.Err() != nil {
				return
			}
			reply := map[string]any{"id": id, "data": value}
			if err != nil {
				reply["error"] = err.Error()
			}
			data, _ := json.Marshal(reply)
			v.Dispatch(func() { v.Eval("window.neonAnswer && window.neonAnswer(" + string(data) + ")") })
		})
		return true
	})
	if err != nil {
		return fmt.Errorf("panel bağlantısı kurulamadı (%w)", err)
	}
	v.SetHtml(panelHTML(key))
	stopListen := listenRefresh(func() {
		v.Dispatch(func() { v.Eval("window.neonRefresh && window.neonRefresh()") })
	})
	defer stopListen()
	v.Run()
	if lifetime.Err() != nil {
		done := make(chan struct{})
		go func() { requests.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	}
	return nil
}
