//go:build desktop

package main

import (
	"bytes"
	"errors"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestMonitorOnlyReportsRunningSessions(t *testing.T) {
	cfg := Config{Active: 2, IDs: [3]string{"private1", "private2", ""}, Names: [3]string{"private name", "", ""}}
	for _, test := range []struct {
		working, busy bool
		expected      indicator
		text          string
	}{
		{false, false, waiting, "beklemede"},
		{false, true, waiting, "işlemi"},
		{true, true, running, "çalışıyor"},
	} {
		s := describeMonitor(cfg, test.working, test.busy, nil)
		if s.Dot != test.expected || !strings.Contains(s.Headline, test.text) || !strings.Contains(s.Detail, "Hesap 2 • 2/3") || strings.Contains(s.Detail, "private") {
			t.Fatal(s)
		}
	}
	cfg.Manual = true
	if !strings.Contains(describeMonitor(cfg, false, false, nil).Detail, "kapalı") {
		t.Fatal("manual mode hidden")
	}
	if describeMonitor(cfg, false, false, errors.New("private")).Dot != attention {
		t.Fatal("config error hidden")
	}
	if describeMonitor(Config{}, false, false, nil).Dot != attention {
		t.Fatal("missing profile hidden")
	}
}

func TestTrayExitAndHideAreSeparate(t *testing.T) {
	host := trayHost{current: monitorState{Headline: "Neon", Detail: "Test"}}
	menu := host.newMenu()
	if menu == 0 {
		t.Fatal("could not create native menu")
	}
	defer user32.NewProc("DestroyMenu").Call(menu)
	for _, entry := range []struct {
		id    uintptr
		label string
	}{{menuHide, "Yalnızca simgeyi kapat"}, {menuExit, "Neon’dan çık"}} {
		var buf [96]uint16
		n, _, _ := user32.NewProc("GetMenuStringW").Call(menu, entry.id, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
		flags, _, _ := user32.NewProc("GetMenuState").Call(menu, entry.id, 0)
		if n == 0 || windows.UTF16ToString(buf[:]) != entry.label || flags&3 != 0 {
			t.Fatalf("missing or inactive: %s", entry.label)
		}
	}
}

func TestTrayResources(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) == 8 {
		if unsafe.Sizeof(notificationData{}) != 976 || unsafe.Sizeof(windowMessage{}) != 48 || unsafe.Sizeof(windowClass{}) != 80 || unsafe.Sizeof(bitmapHeader{}) != 40 {
			t.Fatal("Win32 structure layout mismatch")
		}
	}
	img, err := png.Decode(bytes.NewReader(logo))
	mustApply(t, err)
	for _, size := range []int{16, 20, 24, 32, 48, 64} {
		var badge uint32 = 0xff4ff5a7
		out := make([]uint32, size*size)
		drawIndicator(out, img, size, badge)
		center := size * 79 / 100
		if out[center*size+center] != badge || out[0]>>24 > 16 || out[(size/2)*size+size/2]>>24 < 200 {
			t.Fatal("indicator rendering", size)
		}
	}
	icons, err := makeIcons()
	mustApply(t, err)
	defer freeIcons(icons)
	if icons[0] == 0 || icons[1] == 0 || icons[2] == 0 || icons[0] == icons[1] {
		t.Fatal("missing status icons")
	}
}

// Optional integration test for an idle running monitor. It toggles only an
// ephemeral Windows session marker. No AI request or login is performed.
func TestTrayShellIntegration(t *testing.T) {
	if os.Getenv("NEON_TRAY_TEST") != "1" {
		t.Skip("requires an idle, running Neon monitor")
	}
	if sessionRunning() {
		t.Fatal("an actual Neon terminal is running")
	}
	type identifier struct {
		Size   uint32
		Window uintptr
		ID     uint32
		GUID   windows.GUID
	}
	var id identifier
	id.Size = uint32(unsafe.Sizeof(id))
	id.Window = trayWindow()
	id.ID = 1
	if id.Window == 0 {
		t.Fatal("tray host missing")
	}
	var rect [4]int32
	hr, _, _ := windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconGetRect").Call(uintptr(unsafe.Pointer(&id)), uintptr(unsafe.Pointer(&rect)))
	if int32(hr) < 0 || rect[2] <= rect[0] || rect[3] <= rect[1] {
		t.Fatalf("Explorer did not return an icon rectangle: 0x%x %v", uint32(hr), rect)
	}
	t.Logf("Explorer reports a %dx%d icon area, result 0x%x", rect[2]-rect[0], rect[3]-rect[1], uint32(hr))
	assertDot := func(want indicator) {
		t.Helper()
		for until := time.Now().Add(7 * time.Second); time.Now().Before(until); {
			if dot, ok := trayIndicator(); ok && dot == want {
				t.Log("tray state", dot)
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		got, ok := trayIndicator()
		t.Fatalf("expected indicator %v, got %v, available %t", want, got, ok)
	}
	assertDot(waiting)
	func() {
		closeMarker := markSession()
		defer closeMarker()
		assertDot(running)
	}()
	assertDot(waiting)
}

func TestTrayQuickActionsMenu(t *testing.T) {
	a := boundTestApp(t)
	host := trayHost{app: a, current: monitorState{Headline: "Neon", Detail: "Test"}}
	menu := host.newMenu()
	if menu == 0 {
		t.Fatal("could not create native menu")
	}
	defer user32.NewProc("DestroyMenu").Call(menu)
	for _, entry := range []struct {
		id    uintptr
		label string
	}{{menuLaunch, "Terminali aç"}, {menuAuto, "Otomatik geçiş"}, {menuSlot1, "Hesap 1"}, {menuSlot2, "Hesap 2"}, {menuSlot3, "Hesap 3"}} {
		var buf [96]uint16
		n, _, _ := user32.NewProc("GetMenuStringW").Call(menu, entry.id, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
		if n == 0 || windows.UTF16ToString(buf[:]) != entry.label {
			t.Fatalf("missing quick action %d: got %q want %q", entry.id, windows.UTF16ToString(buf[:]), entry.label)
		}
	}
	launchFlags, _, _ := user32.NewProc("GetMenuState").Call(menu, menuLaunch, 0)
	if launchFlags&1 == 0 {
		t.Fatal("expected Terminali aç disabled without recent project")
	}
}
