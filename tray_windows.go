//go:build desktop

package main

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The tray owns a hidden, top-level Win32 window and no WebView. A top-level
// window receives Explorer's TaskbarCreated broadcast after an Explorer restart.
const (
	trayCallback  = 0x8000 + 71
	menuHide      = 3
	menuExit      = 4
	menuLaunch    = 5
	menuAuto      = 6
	menuSlot1     = 11
	menuSlot2     = 12
	menuSlot3     = 13
	wmTimer       = 0x0113
	wmClose       = 0x0010
	wmDestroy     = 0x0002
	wmEndSession  = 0x0016
	wmContextMenu = 0x007b
	ninSelect     = 0x0400
	ninKeySelect  = 0x0401
	nimAdd        = 0
	nimModify     = 1
	nimDelete     = 2
	nimSetVersion = 4
	nifMessage    = 0x1
	nifIcon       = 0x2
	nifTip        = 0x4
	nifShowTip    = 0x80
)

var notifyIcon = windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconW")

type windowClass struct {
	Size, Style                      uint32
	Proc                             uintptr
	ClassExtra, WindowExtra          int32
	Module, Icon, Cursor, Background uintptr
	Menu, Name                       *uint16
	SmallIcon                        uintptr
}
type winPoint struct{ X, Y int32 }
type windowMessage struct {
	Window         uintptr
	Message        uint32
	WParam, LParam uintptr
	Time           uint32
	Point          winPoint
	Private        uint32
}

// NOTIFYICONDATAW, including the Vista balloon icon tail.
type notificationData struct {
	Size                uint32
	Window              uintptr
	ID, Flags, Callback uint32
	Icon                uintptr
	Tip                 [128]uint16
	State, StateMask    uint32
	Info                [256]uint16
	Version             uint32
	InfoTitle           [64]uint16
	InfoFlags           uint32
	GUID                windows.GUID
	BalloonIcon         uintptr
}

type trayHost struct {
	app                          *App
	window, taskbarCreated       uintptr
	registered, version4, inMenu bool
	current                      monitorState
	icons                        [3]uintptr
}

func (t *trayHost) send(op uintptr, d *notificationData) bool {
	d.Size = uint32(unsafe.Sizeof(*d))
	d.Window = t.window
	d.ID = 1
	ok, _, _ := notifyIcon.Call(op, uintptr(unsafe.Pointer(d)))
	return ok != 0
}
func (t *trayHost) sync() {
	state := t.app.monitor()
	if t.registered {
		if n, ok := t.app.takeNotice(); ok {
			t.balloon(n)
		}
	}
	if t.registered && t.current == state {
		return
	}
	d := notificationData{Flags: nifMessage | nifIcon | nifTip | nifShowTip, Callback: trayCallback, Icon: t.icons[state.Dot]}
	tip, _ := windows.UTF16FromString("Neon • " + state.Headline + "\n" + state.Detail)
	copy(d.Tip[:len(d.Tip)-1], tip)
	if t.registered {
		t.registered = t.send(nimModify, &d)
	}
	if !t.registered {
		// Retry on the next tick if Explorer has not finished loading.
		t.registered = t.send(nimAdd, &d)
		t.version4 = t.registered && t.send(nimSetVersion, &notificationData{Version: 4})
	}
	t.current = state
}
func notification(n notice) (notificationData, bool) {
	title, body := "", ""
	info := uint32(1)
	switch n.Kind {
	case "review":
		title = "Onay bekleniyor"
		body = "Devam etmek için Neon terminalini kontrol et."
		info = 2
	case "done":
		title = "Görev tamamlandı"
		body = "Yanıt terminalde hazır."
	case "error":
		title = "Oturumu kontrol et"
		body = "İşlem tamamlanamadı. Ayrıntılar terminalde."
		info = 2
	case "switched":
		title = "Hesap değişti"
		body = fmt.Sprintf("Hesap %d → Hesap %d. Konuşma sürdürülüyor.", n.Previous, n.Slot)
	default:
		return notificationData{}, false
	}
	d := notificationData{Flags: 0x10, InfoFlags: info | 0x80}
	h, _ := windows.UTF16FromString("Neon • " + title)
	label := "Oturum " + n.Key
	if n.Slot > 0 {
		label += fmt.Sprintf(" • Hesap %d", n.Slot)
	}
	text, _ := windows.UTF16FromString(label + "\n" + body)
	copy(d.InfoTitle[:len(d.InfoTitle)-1], h)
	copy(d.Info[:len(d.Info)-1], text)
	return d, true
}
func (t *trayHost) balloon(n notice) bool {
	d, ok := notification(n)
	return ok && t.send(nimModify, &d)
}

func (t *trayHost) open(refresh bool) {
	var err error
	if refresh {
		err = openDesktop("--refresh")
	} else {
		err = openDesktop()
	}
	if err != nil {
		windows.MessageBox(0, winText(err.Error()), winText(desktopTitle), windows.MB_ICONERROR)
	}
}
func addMenuEntry(menu uintptr, flags, id uintptr, label string) {
	text := winText(label)
	user32.NewProc("AppendMenuW").Call(menu, flags, id, uintptr(unsafe.Pointer(text)))
}

func (t *trayHost) newMenu() uintptr {
	menu, _, _ := user32.NewProc("CreatePopupMenu").Call()
	if menu == 0 {
		return 0
	}
	addMenuEntry(menu, 1, 0, "Neon • "+t.current.Headline)
	addMenuEntry(menu, 1, 0, t.current.Detail)
	addMenuEntry(menu, 0x800, 0, "")
	addMenuEntry(menu, 0, 1, "Hesap Merkezi’ni aç")
	addMenuEntry(menu, 0, 2, "Kotaları yenile")
	if t.app != nil {
		a := *t.app
		if a.load() == nil {
			busy := a.inUse()
			editing := a.editing()
			prefs := a.preferences()
			bound := 0
			for _, id := range a.cfg.IDs {
				if id != "" {
					bound++
				}
			}
			addMenuEntry(menu, 0x800, 0, "")
			launchFlags := uintptr(0)
			if editing || bound == 0 || len(prefs.Recent) == 0 {
				launchFlags = 1
			}
			addMenuEntry(menu, launchFlags, menuLaunch, "Terminali aç")
			autoFlags := uintptr(0)
			if !a.cfg.Manual {
				autoFlags |= 0x8
			}
			if busy {
				autoFlags |= 1
			}
			addMenuEntry(menu, autoFlags, menuAuto, "Otomatik geçiş")
			for n := 1; n <= slots; n++ {
				if a.cfg.IDs[n-1] == "" {
					continue
				}
				flags := uintptr(0)
				if a.cfg.Active == n {
					flags |= 0x8
				}
				if busy {
					flags |= 1
				}
				addMenuEntry(menu, flags, uintptr(menuSlot1+n-1), fmt.Sprintf("Hesap %d", n))
			}
		}
	}
	addMenuEntry(menu, 0x800, 0, "")
	addMenuEntry(menu, 0, menuHide, "Yalnızca simgeyi kapat")
	addMenuEntry(menu, 0x800, 0, "")
	addMenuEntry(menu, 0, menuExit, "Neon’dan çık")
	user32.NewProc("SetMenuDefaultItem").Call(menu, 1, 0)
	return menu
}

func (t *trayHost) menu() {
	if t.inMenu {
		return
	}
	t.inMenu = true
	defer func() { t.inMenu = false }()
	t.sync()
	menu := t.newMenu()
	if menu == 0 {
		return
	}
	defer user32.NewProc("DestroyMenu").Call(menu)
	var pt winPoint
	user32.NewProc("GetCursorPos").Call(uintptr(unsafe.Pointer(&pt)))
	user32.NewProc("SetForegroundWindow").Call(t.window)
	// TPM_RETURNCMD | TPM_NONOTIFY | TPM_RIGHTBUTTON | TPM_RIGHTALIGN
	command, _, _ := user32.NewProc("TrackPopupMenu").Call(menu, 0x18a, uintptr(pt.X), uintptr(pt.Y), 0, t.window, 0)
	user32.NewProc("PostMessageW").Call(t.window, 0, 0, 0)
	showErr := func(err error) {
		if err != nil {
			windows.MessageBox(windows.HWND(t.window), winText(err.Error()), winText(desktopTitle), windows.MB_ICONERROR)
		}
	}
	switch command {
	case 1:
		t.open(false)
	case 2:
		t.open(true)
	case menuLaunch:
		if t.app != nil {
			a := *t.app
			if err := a.load(); err != nil {
				showErr(err)
			} else {
				showErr(a.launchProject(false))
			}
		}
	case menuAuto:
		if t.app != nil {
			a := *t.app
			if err := a.load(); err != nil {
				showErr(err)
			} else if err = a.change(Request{Action: "auto", Value: a.cfg.Manual}); err != nil {
				showErr(err)
			} else {
				t.sync()
				signalRefresh()
			}
		}
	case menuSlot1, menuSlot2, menuSlot3:
		if t.app != nil {
			a := *t.app
			slot := int(command-menuSlot1) + 1
			if err := a.load(); err != nil {
				showErr(err)
			} else if err = a.change(Request{Action: "select", Slot: slot}); err != nil {
				showErr(err)
			} else {
				t.sync()
				signalRefresh()
			}
		}
	case menuHide:
		user32.NewProc("PostMessageW").Call(t.window, wmClose, 0, 0)
	case menuExit:
		showErr(signalExit(exitEvent))
	}
}
func (t *trayHost) proc(hwnd, msg, wp, lp uintptr) uintptr {
	switch msg {
	case trayPing:
		if t.registered {
			return 1 + uintptr(t.current.Dot)
		}
		return 0
	case wmTimer:
		if wp == 1 {
			t.sync()
		}
		return 0
	case trayCallback:
		event := lp & 0xffff
		if t.version4 {
			switch event {
			case ninSelect, ninKeySelect:
				t.open(false)
			case wmContextMenu:
				t.menu()
			}
		} else {
			switch event {
			case 0x0202:
				t.open(false)
			case 0x0205:
				t.menu()
			}
		}
		return 0
	case wmEndSession:
		if wp == 0 {
			return 0
		}
		fallthrough
	case wmClose:
		user32.NewProc("DestroyWindow").Call(hwnd)
		return 0
	case wmDestroy:
		user32.NewProc("KillTimer").Call(hwnd, 1)
		if t.registered {
			t.send(nimDelete, &notificationData{})
			t.registered = false
		}
		user32.NewProc("PostQuitMessage").Call(0)
		return 0
	}
	if msg != 0 && msg == t.taskbarCreated {
		t.registered = false
		t.sync()
		return 0
	}
	r, _, _ := user32.NewProc("DefWindowProcW").Call(hwnd, msg, wp, lp)
	return r
}

func runTray(a *App) error {
	// Keep the message pump on the thread that registered the window class.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	h, err := windows.CreateMutex(nil, false, winText(trayMutex))
	if h != 0 {
		defer windows.CloseHandle(h)
	}
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return nil
	}
	if err != nil {
		return err
	}
	var module windows.Handle
	if err = windows.GetModuleHandleEx(0, nil, &module); err != nil {
		return err
	}
	t := &trayHost{app: a}
	t.taskbarCreated, _, _ = user32.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(winText("TaskbarCreated"))))
	t.icons, err = makeIcons()
	if err != nil {
		return err
	}
	defer freeIcons(t.icons)
	class := windowClass{Module: uintptr(module), Name: winText(trayClass), Proc: windows.NewCallback(t.proc)}
	class.Size = uint32(unsafe.Sizeof(class))
	atom, _, e := user32.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&class)))
	if atom == 0 {
		return fmt.Errorf("bildirim penceresi kaydedilemedi: %w", e)
	}
	defer user32.NewProc("UnregisterClassW").Call(atom, uintptr(module))
	hwnd, _, e := user32.NewProc("CreateWindowExW").Call(0x80, atom, uintptr(unsafe.Pointer(winText("Neon İzleyici"))), 0x80000000, 0, 0, 0, 0, 0, 0, uintptr(module), 0)
	if hwnd == 0 {
		return fmt.Errorf("bildirim penceresi oluşturulamadı: %w", e)
	}
	t.window = hwnd
	stopExit := context.AfterFunc(lifetime, func() {
		user32.NewProc("PostMessageW").Call(hwnd, wmClose, 0, 0)
	})
	defer stopExit()
	timer, _, e := user32.NewProc("SetTimer").Call(hwnd, 1, 2000, 0)
	if timer == 0 {
		user32.NewProc("DestroyWindow").Call(hwnd)
		return e
	}
	t.sync()
	var m windowMessage
	get := user32.NewProc("GetMessageW")
	dispatch := user32.NewProc("DispatchMessageW")
	for {
		r, _, e := get.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) < 0 {
			return fmt.Errorf("bildirim döngüsü durdu: %w", e)
		}
		if r == 0 {
			return nil
		}
		dispatch.Call(uintptr(unsafe.Pointer(&m)))
	}
}

// An auto-reset event only requests an ordinary panel refresh. No account
// information, user input or command payload is sent between processes.
func signalRefresh() {
	h, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, winText(refreshName))
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	_ = windows.SetEvent(h)
}
func listenRefresh(fn func()) func() {
	h, err := windows.CreateEvent(nil, 0, 0, winText(refreshName))
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return func() {}
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			r, err := windows.WaitForSingleObject(h, windows.INFINITE)
			if err != nil || r != windows.WAIT_OBJECT_0 {
				return
			}
			select {
			case <-stop:
				return
			default:
				fn()
			}
		}
	}()
	return func() { close(stop); _ = windows.SetEvent(h); <-done; windows.CloseHandle(h) }
}
