package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const maxConversation = 32 << 20
const keepArchives = 12
const maxHeader = 128 << 10

type RecoveryInfo struct {
	ID, Project, Model string
	When               int64
	Changes            int
}

type checkpoint struct {
	RecoveryInfo
	Extension string
	Paths     []string
	Sandbox   bool
}

// Windows DPAPI binds each block to this Windows user. Keep the directory
// and file names inside the encrypted header, not in the archive name.
func protect(data []byte, decrypt bool) ([]byte, error) {
	if len(data) == 0 || len(data) > maxConversation+65536 {
		return nil, errors.New("geçersiz yedek boyutu")
	}
	src := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var dst windows.DataBlob
	var err error
	if decrypt {
		err = windows.CryptUnprotectData(&src, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &dst)
	} else {
		err = windows.CryptProtectData(&src, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &dst)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(dst.Data)))
	return bytes.Clone(unsafe.Slice(dst.Data, dst.Size)), nil
}

func (a *App) archiveDir() string { return filepath.Join(a.root, "recovery") }

// Only read a closed, stable conversation. SQLite journals may contain
// uncheckpointed data; never back up only the main file in that case.
func closedConversation(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxConversation {
		return nil, errors.New("konuşma dosyası uygun değil veya 32 MiB sınırını aşıyor")
	}
	h, err := windows.CreateFile(winText(path), windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(h), path)
	defer f.Close()
	if err = checkSidecars(path); err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(f, maxConversation+1))
	if err != nil || int64(len(b)) != info.Size() {
		return nil, errors.New("konuşma kaydı değişti")
	}
	return b, nil
}

func checkSidecars(path string) error {
	for _, suffix := range []string{"-wal", "-journal", "-shm"} {
		if fi, e := os.Lstat(path + suffix); !errors.Is(e, os.ErrNotExist) && (e != nil || fi.Size() > 0 || !fi.Mode().IsRegular()) {
			return errors.New("veritabanı hâlâ kullanımda")
		}
	}
	return nil
}

// Advisory file list only. Never read diffs or replay file writes.
func changedPaths(dir string) []string {
	ctx, cancel := context.WithTimeout(lifetime, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "--no-optional-locks", "-c", "core.fsmonitor=false", "status", "--porcelain=v1", "-z", "--no-renames", "--ignore-submodules=all")
	hideConsole(cmd)
	cmd.Dir = dir
	pipe, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(pipe, 65536))
	_ = pipe.Close()
	wait := cmd.Wait()
	if err != nil || (wait != nil && len(b) < 65536) {
		return nil
	}
	var paths []string
	for _, line := range bytes.Split(b, []byte{0}) {
		if len(line) > 3 && len(line) < 512 {
			paths = append(paths, string(line[3:]))
		}
		if len(paths) == 64 {
			break
		}
	}
	return paths
}

func (a *App) backup(b Bookmark, sandbox bool) error {
	if !conversationID.MatchString(b.ID) {
		return errors.New("geçersiz konuşma")
	}
	id := strings.ToLower(b.ID)
	base := filepath.Join(a.data(1), "conversations", id)
	ext := ".db"
	data, err := closedConversation(base + ext)
	if errors.Is(err, os.ErrNotExist) {
		ext = ".pb"
		data, err = closedConversation(base + ext)
	}
	if err != nil {
		return err
	}
	paths := changedPaths(a.cwd)
	cp := checkpoint{RecoveryInfo: RecoveryInfo{ID: id, Model: b.Model, Project: a.cwd, When: time.Now().UnixMilli(), Changes: len(paths)}, Paths: paths, Extension: ext, Sandbox: sandbox}
	header, err := json.Marshal(cp)
	if err != nil {
		return err
	}
	header, err = protect(header, false)
	if err != nil {
		return err
	}
	if len(header) > maxHeader {
		return errors.New("yedek üst bilgisi çok uzun")
	}
	// Bind the body to the same ID so a mismatched archive is rejected.
	body, err := protect(append([]byte(id), data...), false)
	if err != nil {
		return err
	}
	out := binary.LittleEndian.AppendUint32(nil, uint32(len(header)))
	out = append(out, header...)
	out = append(out, body...)
	unlock, err := a.guard(archiveGuard)
	if err != nil {
		return err
	}
	defer unlock()
	if err = os.MkdirAll(a.archiveDir(), 0700); err != nil {
		return err
	}
	if err = atomicWrite(filepath.Join(a.archiveDir(), id+".ncb"), out); err != nil {
		return err
	}
	for i, entry := range a.recoveryList() {
		if i >= keepArchives {
			_ = os.Remove(filepath.Join(a.archiveDir(), entry.ID+".ncb"))
		}
	}
	return nil
}

func (a *App) readBackup(id string, full bool) (checkpoint, []byte, error) {
	var cp checkpoint
	invalid := errors.New("yedek bulunamadı veya doğrulanamadı")
	if !conversationID.MatchString(id) {
		return cp, nil, invalid
	}
	id = strings.ToLower(id)
	path := filepath.Join(a.archiveDir(), id+".ncb")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxHeader+maxConversation+65540 {
		return cp, nil, invalid
	}
	f, err := os.Open(path)
	if err != nil {
		return cp, nil, err
	}
	defer f.Close()
	var size uint32
	if binary.Read(f, binary.LittleEndian, &size) != nil || size == 0 || size > maxHeader || int64(size)+4 >= info.Size() {
		return cp, nil, invalid
	}
	header := make([]byte, size)
	if _, err := io.ReadFull(f, header); err != nil {
		return cp, nil, invalid
	}
	raw, err := protect(header, true)
	if err != nil || json.Unmarshal(raw, &cp) != nil || cp.ID != id || (cp.Extension != ".db" && cp.Extension != ".pb") || !filepath.IsAbs(cp.Project) {
		return cp, nil, invalid
	}
	if !full {
		return cp, nil, nil
	}
	enc, err := io.ReadAll(io.LimitReader(f, maxConversation+65537))
	if err != nil {
		return cp, nil, err
	}
	plain, err := protect(enc, true)
	if err != nil || len(plain) <= len(id) || string(plain[:len(id)]) != id || len(plain)-len(id) > maxConversation {
		return cp, nil, invalid
	}
	return cp, plain[len(id):], nil
}

func (a *App) recoveryList() []RecoveryInfo {
	entries, _ := os.ReadDir(a.archiveDir())
	var out []RecoveryInfo
	for _, f := range entries {
		if id, ok := strings.CutSuffix(f.Name(), ".ncb"); ok {
			if cp, _, e := a.readBackup(id, false); e == nil {
				out = append(out, cp.RecoveryInfo)
			}
		}
	}
	slices.SortFunc(out, func(a, b RecoveryInfo) int { return int(b.When - a.When) })
	return out
}

func (a *App) printBackups() {
	all := a.recoveryList()
	if len(all) == 0 {
		fmt.Println("  Henüz kota geçişi yedeği yok.")
	}
	for _, x := range all {
		fmt.Printf("  %s  %s  %q  •  %d dosya\n", x.ID, time.UnixMilli(x.When).Format("02.01.2006 15:04"), x.Project, x.Changes)
	}
}

func (a *App) launchRecovery(id string) error {
	cp, _, err := a.readBackup(id, false)
	if err != nil {
		return err
	}
	if a.editing() {
		return errors.New("hesap işlemi sürüyor")
	}
	return a.child(cp.Project, false, "_project", "kurtar", cp.ID)
}

// A newer original wins. Never overwrite, roll back or automatically
// resubmit a prompt. Publish a missing file atomically, without replacement.
func (a *App) recoverOptions(id string) (Options, error) {
	cp, data, err := a.readBackup(id, true)
	if err != nil {
		return Options{}, err
	}
	if !strings.EqualFold(filepath.Clean(a.cwd), filepath.Clean(cp.Project)) {
		return Options{}, fmt.Errorf("bu yedeği %q klasöründe açın", cp.Project)
	}
	var lease conversationLease
	if err := lease.claim(id); err != nil {
		return Options{}, err
	}
	defer lease.close()
	if !a.saved(id) {
		dir := filepath.Join(a.data(1), "conversations")
		if err := os.MkdirAll(dir, 0700); err != nil {
			return Options{}, err
		}
		target := filepath.Join(dir, cp.ID+cp.Extension)
		for _, ext := range []string{".db", ".pb"} {
			path := filepath.Join(dir, cp.ID+ext)
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				return Options{}, errors.New("mevcut konuşma dosyası korunuyor")
			}
			if err := checkSidecars(path); err != nil {
				return Options{}, err
			}
		}
		tmp, e := os.CreateTemp(dir, ".neon-recover-*")
		if e != nil {
			return Options{}, e
		}
		defer os.Remove(tmp.Name())
		_, writeErr := tmp.Write(data)
		closeErr := tmp.Close()
		if e = errors.Join(writeErr, closeErr); e != nil {
			return Options{}, e
		}
		if e = windows.MoveFile(winText(tmp.Name()), winText(target)); e != nil {
			return Options{}, e
		}
	}
	o := Options{ID: cp.ID, Model: cp.Model, normalPermissions: true}
	if cp.Sandbox {
		o.Args = []string{"--sandbox"}
	}
	fmt.Fprintln(os.Stderr, "  Neon • Konuşma açılıyor. Devam etmeden önce son adımları kontrol edin.")
	for _, path := range cp.Paths {
		fmt.Fprintf(os.Stderr, "    Git • %q\n", path)
	}
	return o, nil
}
