package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// Independent byte ranges keep slow profile initialization off the path
// for bookmarks, quota switches and hook installation. No model call is
// made while holding an exclusive range.
const (
	activityGuard = iota
	selectionGuard
	bookmarkGuard
	prepareBase
	hookEditBase = prepareBase + slots
	hookUserBase = hookEditBase + slots
)

func (a *App) guard(offset uint32) (func(), error) {
	return a.rangeLock(offset, windows.LOCKFILE_EXCLUSIVE_LOCK)
}

func (a *App) rangeLock(offset, flags uint32) (func(), error) {
	f, err := os.OpenFile(filepath.Join(a.root, "coordination.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	h := windows.Handle(f.Fd())
	at := windows.Overlapped{Offset: offset}
	if err := windows.LockFileEx(h, flags, 0, 1, 0, &at); err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		_ = windows.UnlockFileEx(h, 0, 1, 0, &at)
		f.Close()
	}, nil
}

// A folder can host any number of conversations. Only a particular
// conversation being resumed needs a single owner across quota handoffs.
type conversationLease struct {
	id     string
	handle windows.Handle
}

func conversationName(id string) *uint16 {
	return winText(`Local\Neon.Agy.Conversation.` + strings.ToLower(id))
}

func (l *conversationLease) close() {
	if l.handle != 0 {
		windows.CloseHandle(l.handle)
		*l = conversationLease{}
	}
}

func (l *conversationLease) claim(id string) error {
	if l == nil || id == "" || strings.EqualFold(l.id, id) {
		return nil
	}
	if !conversationID.MatchString(id) {
		return errors.New("geçersiz konuşma kimliği")
	}
	h, err := windows.CreateMutex(nil, false, conversationName(id))
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		windows.CloseHandle(h)
		return errors.New("bu konuşma başka bir terminalde açık. Yeni bir konuşma için neon yazın")
	}
	if err != nil {
		return err
	}
	l.close()
	l.id, l.handle = id, h
	return nil
}
