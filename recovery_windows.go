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
	Plan      bool
	NoRetry   bool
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
	cp := checkpoint{
		RecoveryInfo: RecoveryInfo{ID: id, Model: b.Model, Project: a.cwd, When: time.Now().UnixMilli(), Changes: len(paths)},
		Paths:        paths, Extension: ext, Sandbox: sandbox || b.Sandbox, Plan: b.Plan, NoRetry: b.NoRetry,
	}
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
	// Oldest eligible first. A terminal can wait for hours while other
	// conversations rotate. Its last protected copy must survive that wait.
	// Exceed the limit only while every remaining archive is protected.
	entries := a.recoveryList()
	excess := len(entries) - keepArchives
	for i := len(entries) - 1; i >= 0 && excess > 0; i-- {
		candidate := entries[i].ID
		if candidate == id || conversationBusy(candidate) {
			continue
		}
		if os.Remove(filepath.Join(a.archiveDir(), candidate+".ncb")) == nil {
			excess--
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

// A recovery hint is local to the selected folder. Read only the small
// protected header here. The explicit recovery verifies the full body.
func (a *App) backupTimeHere(id string) int64 {
	if !conversationID.MatchString(id) || conversationBusy(id) {
		return 0
	}
	cp, _, err := a.readBackup(id, false)
	if err != nil || !sameLocalPath(a.cwd, cp.Project) || missingTarget(filepath.Join(a.data(1), "conversations"), cp.ID) != nil {
		return 0
	}
	return cp.When
}

func missingTarget(dir, id string) error {
	for _, ext := range []string{".db", ".pb"} {
		path := filepath.Join(dir, id+ext)
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			return errors.New("mevcut konuşma dosyası korunuyor")
		}
		if err := checkSidecars(path); err != nil {
			return err
		}
	}
	return nil
}

// Include unarchived bookmarks when checking a short selector. An ID
// copied from the project list must never open a different conversation.
func (a *App) recoveryID(id string) (string, error) {
	if !shortConversationID.MatchString(id) {
		return id, nil
	}
	prefix := strings.ToLower(id)
	var match string
	ambiguous := errors.New("birden fazla konuşma eşleşiyor. neon yedekler ile tam kimliği seçin")
	for _, entry := range a.recoveryList() {
		if strings.HasPrefix(entry.ID, prefix) && sameLocalPath(a.cwd, entry.Project) {
			if match != "" && match != entry.ID {
				return "", ambiguous
			}
			match = entry.ID
		}
	}
	if match == "" {
		return "", errors.New("bu klasörde eşleşen yedek bulunamadı")
	}
	history, err := a.readSessionFile()
	if err == nil {
		entries, err := history.sessions()
		if err != nil {
			return "", err
		}
		for _, entry := range entries {
			key := strings.ToLower(entry.ID)
			if strings.HasPrefix(key, prefix) && key != match {
				return "", ambiguous
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return match, nil
}

func (a *App) launchRecovery(id string) error {
	cp, _, err := a.readBackup(id, false)
	if err != nil {
		return err
	}
	if a.editing() || a.cfg.IDs == [slots]string{} {
		return errors.New("Google hesap bağlantısını kontrol edin")
	}
	if conversationBusy(cp.ID) {
		return errors.New("bu konuşma başka bir terminalde açık")
	}
	return a.child(cp.Project, false, "_project", "kurtar", cp.ID)
}

// A newer original wins. Never overwrite, roll back or automatically
// resubmit a prompt. Publish a missing file atomically, without replacement.
func (a *App) recoverOptions(id string) (Options, error) {
	id, err := a.recoveryID(id)
	if err != nil {
		return Options{}, err
	}
	cp, data, err := a.readBackup(id, true)
	if err != nil {
		return Options{}, err
	}
	if !sameLocalPath(a.cwd, cp.Project) {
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
		if err := missingTarget(dir, cp.ID); err != nil {
			return Options{}, err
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
		// Record the need for review before publishing an older copy. If
		// the process stops after MoveFile, the next open must not submit
		// a newer pending prompt against the restored, older conversation.
		marker := Bookmark{ID: cp.ID, Model: cp.Model, Confirm: true, NeedsCheck: true,
			Plan: cp.Plan, Sandbox: cp.Sandbox, NoRetry: cp.NoRetry}
		if err := missingTarget(dir, cp.ID); err != nil {
			return Options{}, err
		}
		if err := a.bookmark(marker); err != nil {
			return Options{}, fmt.Errorf("inceleme kaydı oluşturulamadı: %w", err)
		}
		if e = windows.MoveFile(winText(tmp.Name()), winText(target)); e != nil {
			return Options{}, e
		}
	}
	o := Options{ID: cp.ID, Model: cp.Model, normalPermissions: true, noRetry: cp.NoRetry, inspectOnly: true}
	if cp.Sandbox {
		o.Args = []string{"--sandbox"}
	}
	if cp.Plan {
		o.Args = append(o.Args, "--mode", "plan")
	}
	fmt.Fprintln(os.Stderr, "  Neon • Konuşma açılıyor. Devam etmeden önce son adımları kontrol edin.")
	for _, path := range cp.Paths {
		fmt.Fprintf(os.Stderr, "    Git • %q\n", path)
	}
	return o, nil
}
