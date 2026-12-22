//go:build desktop

package main

import (
	"fmt"
	"golang.org/x/sys/windows"
	"runtime"
	"syscall"
	"unsafe"
)

// Windows IFileOpenDialog. Keep the COM object opaque. In particular the
// owner window is an argument to Show, never a field on the COM object.
type dialogObject struct{ table *[27]uintptr }

func (o *dialogObject) call(index int, arg uintptr) uint32 {
	hr, _, _ := syscall.SyscallN(o.table[index], uintptr(unsafe.Pointer(o)), arg)
	runtime.KeepAlive(o)
	return uint32(hr)
}
func (o *dialogObject) release() {
	syscall.SyscallN(o.table[2], uintptr(unsafe.Pointer(o)))
}
func pickFolder(owner uintptr) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ole := windows.NewLazySystemDLL("ole32.dll")
	failure := func(hr uint32) error { return fmt.Errorf("Windows klasör seçicisi açılamadı (0x%08X)", hr) }
	init, _, _ := ole.NewProc("CoInitializeEx").Call(0, 2|4)
	if int32(init) < 0 {
		return "", failure(uint32(init))
	}
	defer windows.CoUninitialize()
	clsid, _ := windows.GUIDFromString("{DC1C5A9C-E88A-4DDE-A5A1-60F82A20AEF7}")
	iid, _ := windows.GUIDFromString("{D57C7288-D4AD-4768-BE02-9D969532D960}")
	var dlg *dialogObject
	hr, _, _ := ole.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&clsid)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&dlg)))
	if int32(hr) < 0 || dlg == nil {
		return "", failure(uint32(hr))
	}
	defer dlg.release()
	const (
		show           = 3
		setOptions     = 9
		setTitle       = 17
		getResult      = 20
		getDisplayName = 5
	)
	const pickFolders = 0x20 | 0x40 | 0x800 | 0x8 // filesystem, existing path, no cwd change
	if r := dlg.call(setOptions, pickFolders); int32(r) < 0 {
		return "", failure(r)
	}
	title, _ := windows.UTF16PtrFromString("Proje klasörü seç")
	dlg.call(setTitle, uintptr(unsafe.Pointer(title)))
	runtime.KeepAlive(title)
	if r := dlg.call(show, owner); r == 0x800704C7 {
		return "", nil
	} else if int32(r) < 0 {
		return "", failure(r)
	}
	var item *dialogObject
	if r := dlg.call(getResult, uintptr(unsafe.Pointer(&item))); int32(r) < 0 || item == nil {
		return "", failure(r)
	}
	defer item.release()
	var text *uint16
	const fileSystemPath = 0x80058000
	hr, _, _ = syscall.SyscallN(item.table[getDisplayName], uintptr(unsafe.Pointer(item)), fileSystemPath, uintptr(unsafe.Pointer(&text)))
	if int32(hr) < 0 || text == nil {
		return "", failure(uint32(hr))
	}
	defer windows.CoTaskMemFree(unsafe.Pointer(text))
	return windows.UTF16PtrToString(text), nil
}
