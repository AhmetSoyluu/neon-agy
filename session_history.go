package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// Keep the legacy latest bookmark readable by 4.x. Only IDs, model names,
// pending flags and times go into the DPAPI-protected prior selection list.
type recentSession struct {
	Bookmark
	Updated int64 `json:"updated,omitempty"`
}

type sessionFile struct {
	recentSession
	Prior []byte `json:"prior,omitempty"`
}

const recentSessionLimit = 64

var shortConversationID = regexp.MustCompile("^[0-9a-fA-F]{8}$")

func (a *App) sessionBytes() ([]byte, error) {
	file := a.bookmarkFile()
	raw, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		// Import only an older spelling of this exact folder, never another
		// project's record. The next write atomically publishes the long key.
		for _, alias := range []string{a.cwd, shortPathSpelling(a.cwd)} {
			if alias == "" || a.bookmarkAt(alias) == file || !sameLocalPath(alias, a.cwd) {
				continue
			}
			raw, err = os.ReadFile(a.bookmarkAt(alias))
			if !errors.Is(err, os.ErrNotExist) {
				break
			}
		}
	}
	return raw, err
}

func (a *App) readSessionFile() (sessionFile, error) {
	// Release as soon as the bytes are copied. Multiple readers may coexist,
	// while a writer never races a Windows handle lacking FILE_SHARE_DELETE.
	unlock, err := a.rangeLock(bookmarkGuard, 0)
	if err != nil {
		return sessionFile{}, err
	}
	raw, err := a.sessionBytes()
	unlock()
	if err != nil {
		return sessionFile{}, err
	}
	return decodeBookmark(raw)
}

func decodeBookmark(raw []byte) (sessionFile, error) {
	var rec sessionFile
	if json.Unmarshal(raw, &rec) != nil || !conversationID.MatchString(rec.ID) {
		return sessionFile{}, errors.New("oturum kaydı okunamadı")
	}
	return rec, nil
}

func (f sessionFile) sessions() ([]recentSession, error) {
	var prior []recentSession
	if len(f.Prior) != 0 {
		raw, err := protect(f.Prior, true)
		if err != nil || json.Unmarshal(raw, &prior) != nil {
			return nil, errors.New("şifreli oturum listesi okunamadı")
		}
	}
	out := []recentSession{f.recentSession}
	seen := map[string]bool{strings.ToLower(f.ID): true}
	for _, entry := range prior {
		key := strings.ToLower(entry.ID)
		if !conversationID.MatchString(key) || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, entry)
	}
	return out, nil
}

// Reserve one row for the newest bookmark. Oldest completed conversations
// leave first. In-flight, waiting and uncertain turns must remain selectable
// even if they fill the list: beginContinuation rechecks the exact ID.
func trimSessionHistory(entries []recentSession) []recentSession {
	excess := len(entries) + 1 - recentSessionLimit
	if excess <= 0 {
		return entries
	}
	for i := len(entries) - 1; i >= 0 && excess > 0; i-- {
		s := &entries[i]
		if s.Pending || s.NeedsCheck || conversationBusy(s.ID) {
			continue
		}
		s.ID = ""
		excess--
	}
	return slices.DeleteFunc(entries, func(s recentSession) bool { return s.ID == "" })
}

// Caller holds bookmarkGuard through the read-modify-write.
func (a *App) updateSessions(b Bookmark) error {
	current := sessionFile{recentSession: recentSession{Bookmark: b, Updated: time.Now().UnixMilli()}}
	source, err := a.sessionBytes()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		prev, decodeErr := decodeBookmark(source)
		saveDamaged := func() error {
			// A malformed older entry should not prevent a healthy new
			// conversation from being saved. Preserve the original first.
			file := filepath.Join(a.root, "sessions", "damaged", filepath.Base(a.bookmarkFile())+"-"+runID()+".bin")
			if e := savePrivate(file, source); e != nil {
				return fmt.Errorf("bozuk oturum kaydı korunamadı: %w", e)
			}
			return nil
		}
		if decodeErr != nil {
			if err := saveDamaged(); err != nil {
				return err
			}
		} else if strings.EqualFold(prev.ID, b.ID) {
			current.Prior = prev.Prior
		} else {
			entries, err := prev.sessions()
			if err != nil {
				if e := saveDamaged(); e != nil {
					return e
				}
				entries = []recentSession{prev.recentSession}
			}
			entries = slices.DeleteFunc(entries, func(s recentSession) bool { return strings.EqualFold(s.ID, b.ID) })
			entries = trimSessionHistory(entries)
			raw, err := json.Marshal(entries)
			if err != nil {
				return err
			}
			current.Prior, err = protect(raw, false)
			if err != nil {
				return err
			}
		}
	}
	raw, err := json.Marshal(current)
	if err != nil {
		return err
	}
	return atomicWrite(a.bookmarkFile(), raw)
}

func (a *App) selectBookmark(selector string) (Bookmark, error) {
	current, err := a.readSessionFile()
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return Bookmark{}, err
		}
		return Bookmark{}, errors.New("bu klasörde kayıtlı Neon konuşması yok. Yeni konuşma için neon, mevcut bir konuşma için neon --conversation KİMLİK")
	}
	if selector == "" || strings.EqualFold(selector, current.ID) {
		return current.Bookmark, nil
	}
	if !shortConversationID.MatchString(selector) && !conversationID.MatchString(selector) {
		return Bookmark{}, errors.New("8 karakterlik veya tam konuşma kimliği gerekli")
	}
	entries, err := current.sessions()
	if err != nil {
		return Bookmark{}, err
	}
	var result Bookmark
	for _, entry := range entries {
		if strings.HasPrefix(strings.ToLower(entry.ID), strings.ToLower(selector)) {
			if result.ID != "" {
				return Bookmark{}, errors.New("birden fazla konuşma eşleşiyor. neon oturumlar ile tam kimliği seçin")
			}
			result = entry.Bookmark
		}
	}
	if result.ID == "" {
		return Bookmark{}, errors.New("bu klasörde eşleşen konuşma bulunamadı")
	}
	return result, nil
}

// Re-read the exact record after acquiring its cross-process lease. The
// default bookmark may have changed while preflight was in progress.
func (a *App) beginContinuation(o Options) error {
	if o.lease == nil || !strings.EqualFold(o.lease.id, o.ID) || !conversationID.MatchString(o.ID) {
		return errors.New("devam mesajı için konuşma kilidi eksik")
	}
	saved, err := a.selectBookmark(o.ID)
	if err != nil {
		return err
	}
	if !saved.Pending || saved.NeedsCheck || !strings.EqualFold(saved.ID, o.ID) || o.Prompt != resumeMessage {
		return fmt.Errorf("devam kaydı değişti. Son adımı neon devam %s --incele ile kontrol edin", o.ID[:8])
	}
	if err := o.checkInterrupt(); err != nil {
		return err
	}
	b := o.bookmarkFor(o.ID, o.Model, true, Outcome{})
	b.NeedsCheck = true
	b.Confirm = b.Confirm || saved.Confirm
	b.NoRetry = b.NoRetry || saved.NoRetry
	b.Sandbox = b.Sandbox || saved.Sandbox
	b.Plan = b.Plan || saved.Plan
	if err := a.bookmark(b); err != nil {
		return fmt.Errorf("devam kaydedilemedi, mesaj gönderilmedi: %w", err)
	}
	if err := o.checkInterrupt(); err != nil {
		return errors.Join(err, a.bookmark(saved))
	}
	return nil
}

type sessionChoice struct {
	ID, Model                              string
	Updated                                int64
	Pending, Active, Available, NeedsCheck bool
	BackupTime                             int64 `json:",omitempty"`
}

func conversationBusy(id string) bool {
	if !conversationID.MatchString(id) {
		return true
	}
	h, e := windows.OpenMutex(windows.SYNCHRONIZE, false, conversationName(id))
	if e != nil {
		return !errors.Is(e, windows.ERROR_FILE_NOT_FOUND)
	}
	windows.CloseHandle(h)
	return true
}

func (a *App) sessionChoices() ([]sessionChoice, error) {
	f, err := a.readSessionFile()
	if errors.Is(err, os.ErrNotExist) {
		return []sessionChoice{}, nil
	}
	if err != nil {
		return nil, err
	}
	list, err := f.sessions()
	if err != nil {
		return nil, err
	}
	out := make([]sessionChoice, 0, len(list))
	for _, s := range list {
		model := strings.Map(func(r rune) rune {
			if r < 32 || r == 127 {
				return -1
			}
			return r
		}, s.Model)
		row := sessionChoice{
			ID: s.ID, Model: short(model, 100), Updated: s.Updated,
			Pending: s.Pending && !s.NeedsCheck, NeedsCheck: s.NeedsCheck,
			Active: conversationBusy(s.ID), Available: a.saved(s.ID),
		}
		if !row.Available && !row.Active {
			row.BackupTime = a.backupTimeHere(s.ID)
		}
		out = append(out, row)
	}
	return out, nil
}

var historyStates = map[string]string{
	"acik": "Açık", "yedek": "Yedek var", "eksik": "Dosya eksik",
	"kontrol": "Kontrol gerekli", "bekliyor": "Kota bekliyor", "hazir": "Hazır",
}

// A missing or still-open record must not appear as immediately resumable,
// even if the last durable turn was awaiting quota.
func (s sessionChoice) stateKey() string {
	switch {
	case s.Active:
		return "acik"
	case !s.Available && s.BackupTime > 0:
		return "yedek"
	case !s.Available:
		return "eksik"
	case s.NeedsCheck:
		return "kontrol"
	case s.Pending:
		return "bekliyor"
	default:
		return "hazir"
	}
}

func (a *App) historyCommand(args []string) error {
	usage := errors.New("neon oturumlar [--ara METİN] [--durum acik|bekliyor|kontrol|yedek|eksik|hazir] [--json]")
	var terms []string
	var state string
	asJSON := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--json" && !asJSON {
			asJSON = true
			continue
		}
		if i+1 >= len(args) {
			return usage
		}
		i++
		value := strings.TrimSpace(args[i])
		if value == "" || len(value) > 512 || strings.HasPrefix(value, "-") {
			return usage
		}
		switch {
		case arg == "--ara" && len(terms) == 0:
			terms = strings.Fields(foldSearch(value))
		case arg == "--durum" && state == "":
			state = foldSearch(value)
			if _, ok := historyStates[state]; !ok {
				return usage
			}
		default:
			return usage
		}
	}
	list, err := a.sessionChoices()
	if err != nil {
		return err
	}
	// Never read content or send a new prompt for a search.
	list = slices.DeleteFunc(list, func(row sessionChoice) bool {
		key := row.stateKey()
		if state != "" && state != key {
			return true
		}
		if len(terms) == 0 {
			return false
		}
		haystack := foldSearch(row.ID + " " + row.Model + " " + historyStates[key])
		for _, word := range terms {
			if !strings.Contains(haystack, word) {
				return true
			}
		}
		return false
	})
	if asJSON {
		return json.NewEncoder(os.Stdout).Encode(list)
	}
	if len(list) == 0 {
		if len(terms) > 0 || state != "" {
			fmt.Println("  Eşleşen konuşma yok.")
		} else {
			fmt.Println("  Bu klasörde kayıtlı konuşma yok.")
		}
		return nil
	}
	fmt.Println("  Konuşma                               Durum            Son kayıt      Model")
	for _, row := range list {
		when := "—"
		if row.Updated > 0 {
			when = time.UnixMilli(row.Updated).Local().Format("02.01 15:04")
		}
		fmt.Printf("  %s  %-15s  %-13s  %s\n", row.ID, historyStates[row.stateKey()], when, row.Model)
	}
	fmt.Println("  Açmak için neon devam KİMLİK, yedek için neon kurtar KİMLİK kullanın.")
	fmt.Println("  Mesaj göndermeden açmak için neon devam KİMLİK --incele yazın.")
	fmt.Println("  Kimliğin ilk 8 karakterini veya tamamını yazabilirsiniz.")
	return nil
}

func (a *App) selectedHistory(root string) (*App, error) {
	recent := a.preferences().Recent
	if len(recent) == 0 || root == "" || !sameLocalPath(recent[0], root) {
		return nil, errors.New("proje klasörünü yeniden seçin")
	}
	copy := *a
	copy.cwd = recent[0]
	return &copy, nil
}

func (a *App) openSessionChoice(id string, inspect bool) error {
	if !conversationID.MatchString(id) {
		return errors.New("geçersiz konuşma kimliği")
	}
	if a.editing() || a.cfg.IDs == [slots]string{} {
		return errors.New("Google hesap bağlantısını kontrol edin")
	}
	opts := Options{Continue: true, selector: id, inspectOnly: inspect}
	if err := a.restore(&opts); err != nil {
		return err
	}
	if conversationBusy(opts.ID) {
		return errors.New("bu konuşma başka bir terminalde açık")
	}
	args := []string{"_project", "devam", opts.ID}
	if opts.inspectOnly {
		args = append(args, "--incele")
	}
	return a.child(a.cwd, false, args...)
}
