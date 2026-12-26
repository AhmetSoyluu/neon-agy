//go:build desktop

package main

import (
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestDashboardSettingsAndRecovery(t *testing.T) {
	a := boundTestApp(t)
	d := Dashboard{base: *a}
	enabled := true
	_, err := d.handle(Request{Action: "prefs", Seconds: 60, NoBalance: &enabled, Muted: &enabled, NoBackup: &enabled})
	mustApply(t, err)
	_, err = d.handle(Request{Action: "prefs", Seconds: 30, Value: true})
	mustApply(t, err)
	p := a.preferences()
	if !p.NoBalance || !p.Muted || !p.NoBackup || !p.Reveal || p.Refresh != 30 {
		t.Fatal(p)
	}
	if _, err := d.handle(Request{Action: "recover", Text: "../fake"}); err == nil {
		t.Fatal("invalid identifier accepted")
	}
}

func TestWindowsNoticeText(t *testing.T) {
	for _, kind := range []string{"done", "error", "switched"} {
		d, ok := notification(notice{Kind: kind, Slot: 2, Previous: 1, Key: "a1b2c3"})
		if !ok || d.Flags != 0x10 || !strings.Contains(windows.UTF16ToString(d.Info[:]), "a1b2c3") || !strings.Contains(windows.UTF16ToString(d.InfoTitle[:]), "Neon") {
			t.Fatal(kind)
		}
	}
	if _, ok := notification(notice{Kind: "bogus"}); ok {
		t.Fatal("unknown notification")
	}
}

func TestShellNotification(t *testing.T) {
	if os.Getenv("NEON_TRAY_TEST") != "1" {
		t.Skip("needs idle tray")
	}
	h := trayWindow()
	if h == 0 || sessionRunning() {
		t.Fatal("idle tray required")
	}
	host := trayHost{window: h}
	d, _ := notification(notice{Kind: "done", Key: "test", Slot: 1})
	d.InfoTitle = [64]uint16{}
	d.Info = [256]uint16{}
	title, _ := windows.UTF16FromString("Neon • Bildirim testi")
	message, _ := windows.UTF16FromString("Windows bildirim bağlantısı sınanıyor. Bu bir denemedir.")
	copy(d.InfoTitle[:], title)
	copy(d.Info[:], message)
	if !host.send(nimModify, &d) {
		t.Fatal("Explorer rejected notice")
	}
}
