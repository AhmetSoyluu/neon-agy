package main

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// longPathSpelling expands Windows 8.3 aliases, without following symlinks
// or directory junctions. In particular, Git reports a long temp directory
// even if the runner inherits a short one. Do not use canonical() on both
// sides of a containment check: that would accept a redirected directory.
func longPathSpelling(path string) string {
	if path == "" {
		return ""
	}
	path = filepath.Clean(path)
	if !strings.Contains(path, "~") || !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 {
		return path
	}
	// The last directories may not exist until a project is created.
	// Only components through the last possible alias need expanding.
	end := len(path)
	tilde := strings.LastIndexByte(path, '~')
	if sep := strings.IndexByte(path[tilde:], filepath.Separator); sep >= 0 {
		end = tilde + sep
	}
	if expanded := windowsSpelling(path[:end], windows.GetLongPathName); expanded != "" {
		return expanded + path[end:]
	}
	return path
}

func sameLocalPath(a, b string) bool {
	return a != "" && b != "" && strings.EqualFold(longPathSpelling(a), longPathSpelling(b))
}

// A junction may keep its logical name after EvalSymlinks on Windows.
// Check each component, including ancestors of a seemingly ordinary file.
func unredirected(path string) bool {
	if !filepath.IsAbs(path) || !strings.EqualFold(canonical(path), longPathSpelling(path)) {
		return false
	}
	for p := filepath.Clean(path); ; {
		info, err := os.Lstat(p)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return false
		}
		attr, ok := info.Sys().(*syscall.Win32FileAttributeData)
		if !ok || attr.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return false
		}
		parent := filepath.Dir(p)
		if parent == p {
			return true
		}
		p = parent
	}
}

// Older versions hashed the caller's original spelling. Use this only for
// reading an existing full short-name bookmark, never as a new key.
func shortPathSpelling(path string) string {
	return windowsSpelling(path, windows.GetShortPathName)
}

func windowsSpelling(path string, convert func(*uint16, *uint16, uint32) (uint32, error)) string {
	if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) != 2 {
		return ""
	}
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	buf := make([]uint16, windows.MAX_PATH)
	n, err := convert(ptr, &buf[0], uint32(len(buf)))
	if err == nil && n >= uint32(len(buf)) && n <= 32768 {
		buf = make([]uint16, n+1)
		n, err = convert(ptr, &buf[0], uint32(len(buf)))
	}
	if err != nil || n == 0 || n >= uint32(len(buf)) {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}
