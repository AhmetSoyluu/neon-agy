package main

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// A panel or legacy CLI can still be holding a non-delete-sharing read handle
// while another terminal marks a quota handoff complete on Windows.
func TestBookmarkSurvivesBriefWindowsReader(t *testing.T) {
	a := boundTestApp(t)
	first, second := randomConversation(), randomConversation()
	mustApply(t, a.bookmark(Bookmark{ID: first, Pending: true}))
	f, e := os.Open(a.bookmarkFile())
	mustApply(t, e)
	retired := make(chan error, 1)
	go func() {
		time.Sleep(130 * time.Millisecond)
		retired <- f.Close()
	}()
	err := a.bookmark(Bookmark{ID: second})
	mustApply(t, <-retired)
	mustApply(t, err)
	for i, id := range []string{first, second} {
		saved, e := a.selectBookmark(id)
		if e != nil || saved.ID != id || saved.Pending != (i == 0) {
			t.Fatalf("lost bookmark %d: %+v %v", i, saved, e)
		}
	}
}

func TestAtomicWriteGivesUpOnPersistentReadLock(t *testing.T) {
	folder := t.TempDir()
	path := filepath.Join(folder, "state.json")
	mustApply(t, os.WriteFile(path, []byte("keep"), 0600))
	f, e := os.Open(path)
	mustApply(t, e)
	defer f.Close()
	start := time.Now()
	if e = atomicWrite(path, []byte("do not keep")); e == nil || time.Since(start) > 3*time.Second {
		t.Fatal("writer should return a bounded error on persistent lock", e)
	}
	raw, e := os.ReadFile(path)
	mustApply(t, e)
	entries, e := os.ReadDir(folder)
	if e != nil || string(raw) != "keep" || len(entries) != 1 {
		t.Fatal("changed old data or leaked a temporary file", e)
	}
}

func TestConcurrentReadersAndBookmarkUpdates(t *testing.T) {
	a := boundTestApp(t)
	ids := []string{randomConversation(), randomConversation(), randomConversation()}
	for _, id := range ids {
		mustApply(t, a.bookmark(Bookmark{ID: id}))
	}
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Go(func() {
			for range 70 {
				b, e := a.selectBookmark(id)
				if e != nil || b.ID != id {
					t.Errorf("torn read %v %v", b, e)
					return
				}
			}
		})
		wg.Go(func() {
			for i := range 20 {
				if e := a.bookmark(Bookmark{ID: id, Pending: i < 19}); e != nil {
					t.Errorf("lost write: %v", e)
					return
				}
			}
		})
	}
	wg.Wait()
	for _, id := range ids {
		b, e := a.selectBookmark(id)
		if e != nil || b.Pending || b.ID != id {
			t.Fatalf("invalid final state %+v %v", b, e)
		}
	}
}
