package main

import (
	"errors"
	"fmt"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Both indicators are scoped to the current Windows logon session. Their
// handles are reclaimed by Windows even if a terminal is closed abruptly.
const (
	trayClass   = "Neon.Agy.TrayWindow.1"
	trayMutex   = "Local\\Neon.Agy.Tray.1"
	workMutex   = "Local\\Neon.Agy.Work.1"
	refreshName = "Local\\Neon.Agy.Refresh.1"
	trayPing    = 0x8000 + 72
)

var user32 = windows.NewLazySystemDLL("user32.dll")

func winText(s string) *uint16 {
	p, err := windows.UTF16PtrFromString(s)
	if err != nil {
		return nil
	}
	return p
}

func markSession() func() {
	h, _ := windows.CreateMutex(nil, false, winText(workMutex))
	return func() {
		if h != 0 {
			windows.CloseHandle(h)
		}
	}
}
func sessionRunning() bool {
	h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, winText(workMutex))
	if err != nil {
		return false
	}
	windows.CloseHandle(h)
	return true
}

func trayWindow() uintptr {
	name := winText(trayClass)
	h, _, _ := user32.NewProc("FindWindowW").Call(uintptr(unsafe.Pointer(name)), 0)
	return h
}

func ensureTray() error {
	if err := lifetime.Err(); err != nil {
		return err
	}
	if trayWindow() != 0 {
		return nil
	}
	return openDesktop("--tray")
}
func stopTray() error {
	h := trayWindow()
	if h == 0 {
		return nil
	}
	// WM_CLOSE addresses only the private hidden window. The terminal, panel
	// and all Antigravity tasks keep their own lifetime.
	ok, _, err := user32.NewProc("PostMessageW").Call(h, 0x10, 0, 0)
	if ok == 0 {
		return fmt.Errorf("izleyici kapatılamadı: %w", err)
	}
	return nil
}

func trayIndicator() (indicator, bool) {
	h := trayWindow()
	if h == 0 {
		return 0, false
	}
	var value uintptr
	ok, _, _ := user32.NewProc("SendMessageTimeoutW").Call(h, trayPing, 0, 0, 2, 750, uintptr(unsafe.Pointer(&value)))
	if ok == 0 || value < 1 || value > 3 {
		return 0, false
	}
	return indicator(value - 1), true
}

func trayResponding() bool { _, ok := trayIndicator(); return ok }

func trayCommand(args []string) error {
	if len(args) == 1 && args[0] == "durum" {
		a, err := openApp()
		if err != nil {
			return err
		}
		if trayResponding() {
			fmt.Println("  Bildirim simgesi açık")
		} else {
			fmt.Println("  Bildirim simgesi kapalı veya yanıt vermiyor")
		}
		s := a.monitor()
		fmt.Println("  " + s.Headline + " • " + s.Detail)
		return nil
	}
	var err error
	want := true
	switch {
	case len(args) == 0:
		err = ensureTray()
	case len(args) == 1 && args[0] == "kapat":
		want = false
		err = stopTray()
	default:
		return errors.New("neon simge [durum|kapat] biçimini kullanın")
	}
	if err != nil {
		return err
	}
	for limit := time.Now().Add(8 * time.Second); time.Now().Before(limit); {
		if want && trayResponding() {
			fmt.Println("  Neon bildirim simgesi açık")
			return nil
		}
		if !want && trayWindow() == 0 {
			fmt.Println("  Neon bildirim simgesi kapatıldı")
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("Windows bildirim alanı yanıt vermedi")
}

type indicator int

const (
	waiting indicator = iota
	running
	attention
)

type monitorState struct {
	Dot              indicator
	Headline, Detail string
}

func describeMonitor(cfg Config, working, busy bool, readErr error) monitorState {
	if readErr != nil {
		return monitorState{attention, "Hesap durumu okunamadı", "Paneli kontrol edin"}
	}
	count := 0
	for _, id := range cfg.IDs {
		if id != "" {
			count++
		}
	}
	if count == 0 || cfg.Active < 1 || cfg.Active > slots || cfg.IDs[cfg.Active-1] == "" {
		return monitorState{attention, "Hesap bağlantısı gerekli", "Hesap Merkezi’ni açın"}
	}
	auto := "açık"
	if cfg.Manual {
		auto = "kapalı"
	}
	s := monitorState{waiting, "Terminal beklemede", fmt.Sprintf("Hesap %d • %d/3 bağlı • Otomatik geçiş %s", cfg.Active, count, auto)}
	if working {
		s.Dot = running
		s.Headline = "CLI oturumu çalışıyor"
	} else if busy {
		s.Headline = "Hesap işlemi sürüyor"
	}
	return s
}
func (a *App) monitor() monitorState {
	err := a.load()
	s := describeMonitor(a.cfg, sessionRunning(), a.inUse(), err)
	if s.Dot == running {
		if list, _, e := a.liveView(); e == nil && len(list) > 0 {
			s.Headline = fmt.Sprintf("%d oturum çalışıyor", len(list))
			s.Detail = fmt.Sprintf("Başlangıç hesabı %d • Ayrıntılar Hesap Merkezi’nde", a.cfg.Active)
			waitingCount := 0
			var earliest LiveSession
			for _, job := range list {
				if job.Phase != "waiting" && job.Phase != "rechecking" {
					continue
				}
				waitingCount++
				if job.WaitUntil > 0 && (earliest.WaitUntil == 0 || job.WaitUntil < earliest.WaitUntil) {
					earliest = job
				}
			}
			if waitingCount != 0 {
				s.Headline = fmt.Sprintf("%d oturum kota bekliyor", waitingCount)
				if waitingCount < len(list) {
					s.Headline = fmt.Sprintf("%d/%d oturum kota bekliyor", waitingCount, len(list))
				}
				if earliest.WaitUntil > 0 {
					label := "Sonraki kontrol"
					if earliest.WaitEstimated {
						label = "Tahmini kontrol"
					}
					s.Detail = label + " • " + time.UnixMilli(earliest.WaitUntil).Local().Format("02.01 15:04:05")
				}
			}
		}
	}
	return s
}
