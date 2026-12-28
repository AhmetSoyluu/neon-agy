package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func writeDummyConversation(t *testing.T, a *App, id string) {
	t.Helper()
	mustApply(t, os.WriteFile(filepath.Join(a.data(1), "conversations", id+".db"), []byte("local fixture "+id), 0600))
}

func TestRecentConversationsInSameFolder(t *testing.T) {
	a := testApp(t)
	var ids []string
	for i := 1; i <= 12; i++ {
		id := fmt.Sprintf("ab%06x-bbbc-40aa-8abc-00000000000b", i)
		writeDummyConversation(t, a, id)
		ids = append(ids, id)
	}
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Go(func() {
			if e := a.bookmark(Bookmark{ID: id, Model: fmt.Sprintf("model-%d", i), Pending: i%2 == 0}); e != nil {
				t.Error(e)
			}
		})
	}
	wg.Wait()
	for i, id := range ids {
		o, e := options([]string{"devam", strings.ToUpper(id[:8]), "--onayli"})
		mustApply(t, e)
		mustApply(t, a.restore(&o))
		if o.ID != id || o.Model != fmt.Sprintf("model-%d", i) || o.Pending != (i%2 == 0) || !o.normalPermissions {
			t.Fatalf("wrong terminal restored: %d %+v", i, o)
		}
		if o.Pending != (o.Prompt == resumeMessage) {
			t.Fatalf("wrong pending prompt: %+v", o)
		}
	}
	// A second write updates one record. The normal latest bookmark remains
	// readable by older Neon clients.
	mustApply(t, a.bookmark(Bookmark{ID: ids[0], Model: "last"}))
	raw, e := os.ReadFile(a.bookmarkFile())
	mustApply(t, e)
	var legacy Bookmark
	mustApply(t, json.Unmarshal(raw, &legacy))
	if legacy.ID != ids[0] || legacy.Model != "last" || legacy.Pending {
		t.Fatalf("bad legacy bookmark %+v", legacy)
	}
	for _, id := range ids[1:] {
		if bytes.Contains(raw, []byte(id)) {
			t.Fatal("plaintext prior conversation ID")
		}
	}
	latest, e := options([]string{"devam"})
	mustApply(t, e)
	mustApply(t, a.restore(&latest))
	if latest.ID != ids[0] || latest.Pending {
		t.Fatal("latest conversation changed")
	}
	other := *a
	other.cwd = filepath.Join(a.root, "different")
	scoped, e := options([]string{"devam", ids[1]})
	mustApply(t, e)
	if other.restore(&scoped) == nil {
		t.Fatal("conversation from another project opened")
	}
}

func TestResumeSelectorAmbiguityAndMissingFiles(t *testing.T) {
	a := testApp(t)
	first := "abcdefab-0001-4aaa-8bbb-000000000001"
	second := "abcdefab-0002-4aaa-8bbb-000000000002"
	for _, id := range []string{first, second} {
		writeDummyConversation(t, a, id)
		mustApply(t, a.bookmark(Bookmark{ID: id, Model: "saved", Pending: true}))
	}
	ambiguous, e := options([]string{"devam", "abcdefab"})
	mustApply(t, e)
	if e := a.restore(&ambiguous); e == nil || !strings.Contains(e.Error(), "birden fazla") {
		t.Fatalf("ambiguous prefix accepted: %v", e)
	}
	o, e := options([]string{"devam", first, "--model", "explicit", "-i", "review only"})
	mustApply(t, e)
	mustApply(t, a.restore(&o))
	if o.ID != first || o.Pending || o.Prompt != "review only" || o.Model != "explicit" {
		t.Fatalf("lost explicit options: %+v", o)
	}
	mustApply(t, os.Remove(filepath.Join(a.data(1), "conversations", first+".db")))
	missing, e := options([]string{"devam", first})
	mustApply(t, e)
	if e = a.restore(&missing); e == nil || !strings.Contains(e.Error(), "bulunamadı") {
		t.Fatal("missing record silently opened another terminal")
	}
	for _, bad := range [][]string{{"devam", "xx"}, {"devam", "abcdef"}, {"devam", "../x000000000"}, {"devam", first, "--resume", second}, {"devam", first, "devam", second}} {
		if _, e = options(bad); e == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
}

func TestLegacyBookmarkRemainsSelectableAfterNewConversation(t *testing.T) {
	a := testApp(t)
	old := "001abcde-0034-4abc-9abc-000000000001"
	next := "002abcde-0034-4abc-9abc-000000000002"
	writeDummyConversation(t, a, old)
	writeDummyConversation(t, a, next)
	raw, e := json.Marshal(Bookmark{ID: old, Model: "prior", Pending: true})
	mustApply(t, e)
	mustApply(t, os.MkdirAll(filepath.Dir(a.bookmarkFile()), 0700))
	mustApply(t, os.WriteFile(a.bookmarkFile(), raw, 0600))
	mustApply(t, a.bookmark(Bookmark{ID: next}))
	o, e := options([]string{"devam", old[:8]})
	mustApply(t, e)
	mustApply(t, a.restore(&o))
	if !o.Pending || o.ID != old || o.Model != "prior" {
		t.Fatal("legacy session lost")
	}
}

func TestDamagedPriorDoesNotStrandNewQuotaHandoff(t *testing.T) {
	a := testApp(t)
	older, next := "abc48888-1111-4888-8888-888800000001", "abc59999-1111-4888-8888-888800000002"
	writeDummyConversation(t, a, older)
	writeDummyConversation(t, a, next)
	mustApply(t, a.bookmark(Bookmark{ID: older, Model: "old", Pending: true}))
	rec, e := a.readSessionFile()
	mustApply(t, e)
	rec.Prior = []byte("invalid sample protected bytes")
	raw, e := json.Marshal(rec)
	mustApply(t, e)
	mustApply(t, atomicWrite(a.bookmarkFile(), raw))
	last, e := a.selectBookmark(older)
	mustApply(t, e)
	if last.ID != older || !last.Pending {
		t.Fatal("intact pending bookmark unavailable")
	}
	mustApply(t, a.bookmark(Bookmark{ID: next, Model: "second", Pending: true}))
	all, e := a.sessionChoices()
	mustApply(t, e)
	if len(all) != 2 || all[0].ID != next || !all[0].Pending || all[1].ID != older || !all[1].Pending {
		t.Fatalf("valid bookmarks lost: %+v", all)
	}
	files, e := filepath.Glob(filepath.Join(a.root, "sessions", "damaged", "*.bin"))
	mustApply(t, e)
	if len(files) != 1 {
		t.Fatalf("missing archive: %d", len(files))
	}
	var copy []byte
	mustApply(t, loadPrivate(files[0], &copy))
	if !bytes.Equal(copy, raw) {
		t.Fatal("the unreadable source must be preserved verbatim")
	}
}

func TestMalformedLatestIsPreservedBeforeTheNextBookmark(t *testing.T) {
	a := testApp(t)
	file := a.bookmarkFile()
	mustApply(t, os.MkdirAll(filepath.Dir(file), 0700))
	data := []byte(`{"id":"partial`)
	mustApply(t, os.WriteFile(file, data, 0600))
	if _, e := a.selectBookmark(""); e == nil || !strings.Contains(e.Error(), "okunamadı") {
		t.Fatalf("damage must not look like a new folder: %v", e)
	}
	mustApply(t, a.bookmark(Bookmark{ID: testID, Model: "test", Pending: true}))
	got, e := a.selectBookmark("")
	mustApply(t, e)
	if got.ID != testID || !got.Pending {
		t.Fatal(got)
	}
	files, e := filepath.Glob(filepath.Join(a.root, "sessions", "damaged", "*.bin"))
	mustApply(t, e)
	if len(files) != 1 {
		t.Fatal("damaged record was not preserved")
	}
	var copy []byte
	mustApply(t, loadPrivate(files[0], &copy))
	if !bytes.Equal(copy, data) {
		t.Fatal("damaged data changed")
	}
}

func TestHistoryFiltersMatchOnlyCurrentLocalMetadata(t *testing.T) {
	root := offlineProfile(t)
	a, err := openEnvironment(true)
	mustApply(t, err)
	if a.root != longPathSpelling(root) {
		t.Fatal("wrong fixture root")
	}
	mustApply(t, os.MkdirAll(filepath.Join(a.data(1), "conversations"), 0700))
	id := func(n int) string { return fmt.Sprintf("abba1234-1234-4abc-8abc-%012d", n) }
	for n := 1; n <= 6; n++ {
		if n != 4 {
			writeDummyConversation(t, a, id(n))
		}
		item := Bookmark{ID: id(n), Model: fmt.Sprintf("gemini-sample-%d", n), Pending: n == 1 || n == 2 || n == 3 || n == 5, NeedsCheck: n == 2}
		mustApply(t, a.bookmark(item))
		if n == 3 {
			mustApply(t, a.backup(item, false))
			mustApply(t, os.Remove(filepath.Join(a.data(1), "conversations", id(n)+".db")))
		}
	}
	var lease conversationLease
	mustApply(t, lease.claim(id(5)))
	defer lease.close()
	original, err := a.sessionBytes()
	mustApply(t, err)
	for i, status := range []string{"BEKLİYOR", "kontrol", "yedek", "eksik", "açık", "HAZIR"} {
		t.Run(status, func(t *testing.T) {
			raw := localOutput(t, "oturumlar", "--json", "--durum", status, "--ara", "GEMİNİ abba1234")
			var rows []sessionChoice
			mustApply(t, json.Unmarshal(raw, &rows))
			if len(rows) != 1 || rows[0].ID != id(i+1) {
				t.Fatal("unexpected session filter result", string(raw))
			}
		})
	}
	t.Run("search", func(t *testing.T) {
		raw := localOutput(t, "oturumlar", "--ara", " 000000000002 kontrol ", "--json")
		if !strings.Contains(string(raw), id(2)) || strings.Contains(string(raw), id(1)) {
			t.Fatal("ID suffix or status unavailable")
		}
		raw = localOutput(t, "oturumlar", "--ara", "yok", "--json")
		if strings.TrimSpace(string(raw)) != "[]" {
			t.Fatal("empty result must remain a JSON array")
		}
		txt := string(localOutput(t, "oturumlar", "--durum", "acik"))
		if !strings.Contains(txt, id(5)) || strings.Contains(txt, id(1)) || !strings.Contains(txt, "Açık") {
			t.Fatal("text filter changed")
		}
	})
	for _, args := range [][]string{{"--ara"}, {"--durum", "uydurma"}, {"--ara", " "}, {"--ara", "--json"}, {"--json", "--json"}, {"--durum", "acik", "--durum", "hazir"}, {"--ara", "a", "--ara", "b"}} {
		if dispatch(append([]string{"oturumlar"}, args...)) == nil {
			t.Error("accepted invalid filter", args)
		}
	}
	if got, err := a.sessionBytes(); err != nil || !bytes.Equal(got, original) {
		t.Fatal("filtering changed active bookmark", err)
	}
}

func TestFullHistoryKeepsEveryUnfinishedHandoff(t *testing.T) {
	a := testApp(t)
	const total = recentSessionLimit + 8
	var ids [total]string
	var leases [total]conversationLease
	for i := range ids {
		id := fmt.Sprintf("c913%04x-588e-4762-8112-111122223333", i)
		ids[i] = id
		writeDummyConversation(t, a, id)
		if i%3 == 2 {
			mustApply(t, leases[i].claim(id))
			t.Cleanup(leases[i].close)
		}
		mustApply(t, a.bookmark(Bookmark{
			ID: id, Model: "gemini", Pending: i%3 == 0, NeedsCheck: i%3 == 1,
			Plan: true, Sandbox: true, Confirm: true,
		}))
	}
	list, err := a.sessionChoices()
	mustApply(t, err)
	if len(list) != total {
		t.Fatalf("unfinished conversations lost: got %d, want %d", len(list), total)
	}
	raw, err := os.ReadFile(a.bookmarkFile())
	mustApply(t, err)
	for i, id := range ids {
		row := list[total-1-i]
		if row.ID != id || row.Pending != (i%3 == 0) || row.NeedsCheck != (i%3 == 1) || row.Active != (i%3 == 2) {
			t.Fatal("changed sequence or handoff state", i)
		}
		if i != total-1 && bytes.Contains(raw, []byte(id)) {
			t.Fatal("unencrypted prior entry", i)
		}
	}

	// Even the oldest job can still claim its saved continuation exactly once.
	o := Options{Continue: true, selector: ids[0][:8], lease: &leases[0]}
	mustApply(t, a.restore(&o))
	mustApply(t, o.lease.claim(o.ID))
	t.Cleanup(o.lease.close)
	mustApply(t, a.beginContinuation(o))
	if a.beginContinuation(o) == nil {
		t.Fatal("continuation accepted twice")
	}
	saved, err := a.selectBookmark(ids[0])
	mustApply(t, err)
	if !saved.NeedsCheck || !saved.Plan || !saved.Sandbox || !saved.Confirm {
		t.Fatal("lost inspection requirement or terminal restrictions")
	}

	// Reclaim all excess rows on the next new bookmark after the owners leave.
	for i := range leases {
		leases[i].close()
	}
	mustApply(t, a.bookmark(Bookmark{ID: testID}))
	list, err = a.sessionChoices()
	mustApply(t, err)
	if len(list) != recentSessionLimit || list[0].ID != testID || list[1].ID != ids[0] {
		t.Fatalf("history not compacted in order: %d", len(list))
	}
	for i, id := range ids {
		_, e := a.selectBookmark(id)
		evicted := i%3 == 2 && i/3 < total+1-recentSessionLimit
		if (e != nil) != evicted || !a.saved(id) {
			t.Fatalf("wrong record retained or transcript removed: %d %v", i, e)
		}
	}
}
