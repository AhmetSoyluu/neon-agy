package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const skipPermissionFlag = "--dangerously-skip-permissions"

// This is a per-Windows-user preference, independent of synced Google
// profiles, project settings and the shared Antigravity App configuration.
func (a *App) permissionPath() string {
	return filepath.Join(a.root, "terminal-permissions.txt")
}

func (a *App) skipTerminalPermissions() bool {
	path := a.permissionPath()
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != int64(len(skipPermissionFlag)+1) {
		return false
	}
	data, err := os.ReadFile(path)
	return err == nil && string(data) == skipPermissionFlag+"\n"
}

func (a *App) applyTerminalPermissions(o *Options) {
	skip := a.skipTerminalPermissions()
	if a.project != "" {
		b, e := a.view()
		if e != nil || b.Permission == "normal" {
			skip = false
		} else if b.Permission == "atla" {
			skip = true
		}
	}
	o.skipPermissions = !o.Print && !o.normalPermissions && skip
}

func (a *App) permissionCommand(args []string) error {
	if len(args) != 0 {
		if len(args) != 1 || (args[0] != "atla" && args[0] != "normal") {
			return errors.New("neon izin [atla|normal] biçimini kullanın")
		}
		value := "normal"
		if args[0] == "atla" {
			value = skipPermissionFlag
		}
		if err := atomicWrite(a.permissionPath(), []byte(value+"\n")); err != nil {
			return err
		}
	}
	if a.skipTerminalPermissions() {
		fmt.Println("  Yeni Neon terminallerinde araç istekleri otomatik onaylanır (" + skipPermissionFlag + ").")
		fmt.Println("  Tüm projelerde dosya değişiklikleri ve komutlar onaysız çalışabilir. Geri almak için neon izin normal yazın.")
	} else {
		fmt.Println("  Yeni Neon terminallerinde CLI'ın normal araç izinleri kullanılır.")
	}
	return nil
}
