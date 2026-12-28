package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const resumeMessage = "Önceki tur kota nedeniyle kesildi. Son kullanıcı isteğini ve kaydedilen ilerlemeyi kontrol ederek aynı görevde kaldığın yerden devam et. Bitmiş işlemleri tekrarlama. Sonucu belirsiz bir dış işlem veya geri alınamaz adım varsa yeniden çalıştırmadan önce kullanıcıya sor. Önceki görev görünmüyorsa tahminde bulunma, kullanıcıdan iste."

var conversationID = regexp.MustCompile("^[a-fA-F0-9]{8}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{4}-[a-fA-F0-9]{12}$")

type Options struct {
	role                                     string
	waitQuota, noWait, noCheckpoint, noRetry bool
	interrupt                                <-chan struct{}
	lease                                    *conversationLease
	sameTrustedFolder                        bool
	normalPermissions, skipPermissions       bool
	inspectOnly                              bool
	selector                                 string
	ID, Model, Prompt                        string
	Args                                     []string
	Print, Continue, Pending                 bool
}

func options(argv []string) (Options, error) {
	var o Options
	args := slices.Clone(argv)
	for len(args) > 0 {
		key := args[0]
		args = args[1:]
		switch key {
		case "--bekle":
			o.waitQuota = true
		case "--bekleme":
			o.noWait = true
		case "--checkpoint-yok":
			o.noCheckpoint = true
		case "--tekrar-yok":
			o.noRetry = true
		case "--onayli":
			o.normalPermissions = true
		case "--incele":
			if o.inspectOnly {
				return o, errors.New("tek bir --incele seçeneği kullanın")
			}
			o.inspectOnly = true
		case "devam", "-c", "--continue":
			if o.Continue {
				return o, errors.New("tek bir devam seçeneği kullanın")
			}
			o.Continue = true
			if key == "devam" && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
				if !shortConversationID.MatchString(args[0]) && !conversationID.MatchString(args[0]) {
					return o, errors.New("8 karakterlik veya tam konuşma kimliği gerekli")
				}
				o.selector = args[0]
				args = args[1:]
			}
		case "--sandbox":
			o.Args = append(o.Args, key)
		case "--disable-slash-commands":
			o.Args = append(o.Args, key)
		case "-p", "--print", "--prompt", "-i", "--prompt-interactive", "--model", "--effort", "--mode", "--agent", "--add-dir", "--conversation", "-r", "--resume":
			if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
				return o, fmt.Errorf("%s için değer gerekli", key)
			}
			v := args[0]
			args = args[1:]
			switch key {
			case "-p", "--print", "--prompt", "-i", "--prompt-interactive":
				if o.Prompt != "" {
					return o, errors.New("tek bir başlangıç mesajı verin")
				}
				o.Prompt = v
				o.Print = key != "-i" && key != "--prompt-interactive"
			case "-r", "--conversation", "--resume":
				if !conversationID.MatchString(v) {
					return o, errors.New("tam konuşma kimliği gerekli")
				}
				o.ID = v
			case "--model":
				o.Model = v
			default:
				o.Args = append(o.Args, key, v)
			}
		default:
			return o, fmt.Errorf("desteklenmeyen seçenek %q. Komutlar için neon yardim", key)
		}
	}
	if o.inspectOnly && (!o.Continue || o.Prompt != "") {
		return o, errors.New("mesaj göndermeden açmak için neon devam [KİMLİK] --incele kullanın")
	}
	if o.ID != "" && o.Continue {
		return o, errors.New("tek bir devam seçeneği kullanın")
	}
	if o.waitQuota && o.noWait {
		return o, errors.New("tek bir bekleme seçeneği kullanın")
	}
	if !o.Print && !o.noWait {
		o.waitQuota = true
	}
	return o, nil
}

func (o Options) cliArgs(settings string) []string {
	args := []string{"--no-server", "--settings", settings}
	if o.skipPermissions && !o.Print && !o.normalPermissions {
		args = append(args, skipPermissionFlag)
	}
	args = append(args, o.Args...)
	if o.Model != "" {
		args = append(args, "--model", o.Model)
	}
	if o.ID != "" {
		args = append(args, "--conversation", o.ID)
	}
	if o.Print {
		args = append(args, "--output-format", "stream-json", "-p", o.Prompt)
	} else if o.Prompt != "" {
		args = append(args, "-i", o.Prompt)
	}
	return args
}

type Bookmark struct {
	ID         string `json:"id"`
	Model      string `json:"model,omitempty"`
	Pending    bool   `json:"pending"`
	NeedsCheck bool   `json:"needs_check,omitempty"`
	Confirm    bool   `json:"confirm,omitempty"`
	Sandbox    bool   `json:"sandbox,omitempty"`
	Plan       bool   `json:"plan,omitempty"`
	NoRetry    bool   `json:"no_retry,omitempty"`
}

// Only persist explicit restrictions. Never save a skip-permissions flag,
// additional directory, tool argument or arbitrary text from the CLI.
func (o Options) bookmarkFor(id, model string, pending bool, observed Outcome) Bookmark {
	mode := observed.Mode
	if mode == "" {
		if i := slices.Index(o.Args, "--mode"); i >= 0 && i+1 < len(o.Args) {
			mode = o.Args[i+1]
		}
	}
	return Bookmark{
		ID: id, Model: model, Pending: pending, Confirm: o.normalPermissions, NoRetry: o.noRetry,
		Sandbox: observed.Sandbox || slices.Contains(o.Args, "--sandbox"), Plan: mode == "plan",
	}
}

func (a *App) bookmarkFile() string {
	return a.bookmarkAt(longPathSpelling(a.cwd))
}
func (a *App) bookmarkAt(path string) string {
	digest := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(path))))
	return filepath.Join(a.root, "sessions", fmt.Sprintf("%x.json", digest))
}
func (a *App) bookmark(b Bookmark) error {
	if !conversationID.MatchString(b.ID) {
		return errors.New("geçerli konuşma kimliği alınamadı")
	}
	path := a.bookmarkFile()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	unlock, err := a.guard(bookmarkGuard)
	if err != nil {
		return err
	}
	defer unlock()
	return a.updateSessions(b)
}

func (a *App) restore(o *Options) error {
	if o.Continue {
		saved, err := a.selectBookmark(o.selector)
		if err != nil {
			return err
		}
		o.ID = saved.ID
		if saved.Confirm {
			o.normalPermissions = true
			o.skipPermissions = false
		}
		if saved.Sandbox && !slices.Contains(o.Args, "--sandbox") {
			o.Args = append(o.Args, "--sandbox")
		}
		if saved.Plan && !slices.Contains(o.Args, "--mode") {
			o.Args = append(o.Args, "--mode", "plan")
		}
		o.noRetry = o.noRetry || saved.NoRetry
		if o.Model == "" {
			o.Model = saved.Model
		}
		if o.Prompt == "" {
			o.inspectOnly = o.inspectOnly || saved.NeedsCheck
			if saved.Pending && !o.inspectOnly {
				o.Prompt = resumeMessage
				o.Pending = true
			}
		}
	}
	if o.ID != "" && !a.saved(o.ID) {
		if a.backupTimeHere(o.ID) > 0 {
			return fmt.Errorf("konuşma dosyası eksik. Yedeği mesaj göndermeden açmak için neon kurtar %s", o.ID)
		}
		return fmt.Errorf("konuşma verisi bulunamadı (%s). Yeni bir göreve başlanmadı", o.ID)
	}
	return nil
}
func (a *App) saved(id string) bool {
	if !conversationID.MatchString(id) {
		return false
	}
	for _, ext := range []string{".db", ".pb"} {
		f, err := os.Stat(filepath.Join(a.data(1), "conversations", id+ext))
		if err == nil && f.Mode().IsRegular() && f.Size() > 0 {
			return true
		}
	}
	return false
}

type Outcome struct {
	Transient, Crash, Tool           bool
	ID, Model, Message               string
	Quota, Input, Progress, Finished bool
	Mode                             string
	Sandbox                          bool
	Err                              error
}

func (r Outcome) startedTurn() bool { return r.Input || r.Progress || r.Tool }

type runFunc func(int, Options) Outcome

func (a *App) accountPool() Pool {
	pool := Pool{start: a.cfg.Active}
	if pool.start < 1 || pool.start > slots {
		pool.start = 1
	}
	if a.cfg.Manual {
		pool.only = pool.start
	}
	return pool
}

func (a *App) selectForTurn(n int) error {
	if n == a.cfg.Active {
		return nil
	}
	unlock, err := a.guard(selectionGuard)
	if err != nil {
		return err
	}
	defer unlock()
	prev := a.cfg.Active
	a.cfg.Active = n
	if err := a.save(); err != nil {
		a.cfg.Active = prev
		return err
	}
	a.record("switched", n, prev)
	return nil
}

func (a *App) turnWriter() io.Writer {
	if a.turnLog != nil {
		return a.turnLog
	}
	return os.Stderr
}

func (a *App) execute(o Options, run runFunc, inspect func(int, string) Account) (failure error) {
	if err := a.restore(&o); err != nil {
		return err
	}
	o.lease = &conversationLease{}
	defer o.lease.close()
	if err := o.lease.claim(o.ID); err != nil {
		return err
	}
	if o.Model == "auto" {
		o.Model = a.selectModel(o.Prompt)
	}
	if o.Model == "" {
		var settings struct{ Model string }
		raw, err := os.ReadFile(filepath.Join(a.data(a.cfg.Active), "settings.json"))
		if err == nil && json.Unmarshal(raw, &settings) == nil {
			o.Model = settings.Model
		}
	}
	kind := "terminal"
	if o.Print {
		kind = "print"
	}
	if o.role != "" {
		kind = o.role
	}
	done, err := a.startJob(kind, o.Model)
	if err != nil {
		return err
	}
	defer done()
	defer func() {
		if a.flow != nil || errors.Is(failure, context.Canceled) {
			return
		}
		if failure != nil {
			a.alert("error", 0)
		} else if o.Print {
			a.alert("done", 0)
		}
	}()
	if o.inspectOnly {
		fmt.Fprintln(a.turnWriter(), "  Neon • Konuşma mesaj gönderilmeden açılacak. Devam etmeden önce son adımı kontrol edin.")
	}
	previous := 0
	pool := a.accountPool()
	for {
		if err := o.checkInterrupt(); err != nil {
			return err
		}
		n, err := a.chooseWithWait(&pool, o, inspect)
		if err != nil {
			if a.cfg.Manual {
				err = fmt.Errorf("otomatik geçiş kapalı. neon panel ile hesap seçebilirsiniz. %w", err)
			}
			if o.inspectOnly && conversationID.MatchString(o.ID) {
				return fmt.Errorf("%w. Hesap hazır olduğunda aynı klasörde neon devam %s --incele ile açın", err, o.ID[:8])
			}
			if o.Pending {
				return fmt.Errorf("%w. Kaydedildi. Aynı klasörde neon devam %s ile sürdürün", err, o.ID[:8])
			}
			return err
		}
		if err := o.checkInterrupt(); err != nil {
			return err
		}
		if err := a.activate(n, previous, &pool); err != nil {
			return err
		}
		fmt.Fprintf(a.turnWriter(), "\n  Neon • Hesap %d/3", n)
		if o.Pending {
			fmt.Fprintf(a.turnWriter(), " • %s sürdürülüyor", o.ID[:8])
		}
		fmt.Fprintln(a.turnWriter())
		previous = n
		if o.Print {
			a.progress("working", o.Model)
		} else {
			a.progress("opening", o.Model)
		}
		// A continuation might run a tool before its answer is recorded.
		// Persist the dispatch under the conversation lease, so a crash
		// cannot silently submit it a second time. A subsequent confirmed
		// quota stop re-arms the normal handoff below.
		if o.Pending && o.role == "" {
			if err := a.beginContinuation(o); err != nil {
				return err
			}
		}
		result := a.runRecoverable(n, o, run)
		if err := lifetime.Err(); err != nil {
			return err
		}
		if result.Model != "" {
			// /model may cross a quota boundary while the CLI is open.
			// The hub remembers deadlines per group. Per-turn exclusions
			// belong to the old group; keep only the circular order.
			if group(o.Model) != group(result.Model) {
				pool = a.accountPool()
				pool.start = n%slots + 1
			}
			o.Model = result.Model
		}
		if result.ID != "" {
			if !conversationID.MatchString(result.ID) {
				return errors.New("CLI geçersiz bir konuşma kimliği döndürdü")
			}
			if o.Print && o.ID != "" && result.ID != o.ID {
				return errors.New("CLI beklenen konuşmayı açamadı. Otomatik devam durduruldu")
			}
			o.ID = result.ID
		}
		if o.inspectOnly {
			// Merely viewing a pending or uncertain record must not consume
			// it, change the most recent selection, or trigger a retry.
			if !result.startedTurn() {
				if result.Err != nil {
					return result.Err
				}
				if result.Quota || !result.Finished {
					return errors.New("inceleme sona erdi. Yeni mesaj gönderilmedi")
				}
				return nil
			}
			o.inspectOnly = false
		}
		if result.Err != nil && !result.Quota {
			if o.Pending && o.role == "" && conversationID.MatchString(o.ID) {
				return fmt.Errorf("%w. Son adımı kontrol etmek için neon devam %s --incele", result.Err, o.ID[:8])
			}
			return result.Err
		}
		if result.Quota {
			a.markEmpty(n, o.Model, time.Time{})
			a.progress("switching", o.Model)
		}
		if o.ID != "" && a.saved(o.ID) {
			if err := o.lease.claim(o.ID); err != nil {
				return err
			}
			pending := result.Quota && (result.Input || result.Progress || o.Pending)
			b := o.bookmarkFor(o.ID, o.Model, pending, result)
			b.NeedsCheck = pending && result.Err != nil
			if pending && o.role == "" && !a.preferences().NoBackup {
				if e := a.backup(b, result.Sandbox || slices.Contains(o.Args, "--sandbox")); e != nil {
					fmt.Fprintln(a.turnWriter(), "  Neon • Ek yedek oluşturulamadı. CLI kaydı kullanılacak.", e)
				}
			}
			if o.role == "" {
				if err := a.bookmark(b); err != nil {
					return err
				}
			}
		}
		if result.Err != nil {
			if o.ID != "" && a.saved(o.ID) && o.role == "" {
				return fmt.Errorf("%w. Son adımı kontrol etmek için neon devam %s --incele", result.Err, o.ID[:8])
			}
			return result.Err
		}
		if !result.Quota {
			if !result.Finished {
				return errors.New("CLI turu tamamlanmadı")
			}
			return nil
		}
		a.record("empty", n, 0)
		fmt.Fprintf(a.turnWriter(), "\n  Hesap %d • Kota tükendi.\n", n)
		// The bookmark and backup are durable. A user who interrupted
		// the handoff need not wait for one more status subprocess.
		if err := o.checkInterrupt(); err != nil {
			return err
		}
		// Refresh the retry time after a long session. The model may
		// have changed since preflight via /model in the native UI.
		_, reset := inspect(n, o.Model).q.exhausted()
		a.markEmpty(n, o.Model, reset)
		pool.remember(n, reset)
		if result.Input || result.Progress || o.Pending {
			if !a.saved(o.ID) {
				return errors.New("konuşma diske kaydedilmedi. Tamamlanmış adımları tekrarlamamak için otomatik devam durdu")
			}
			o.Prompt = resumeMessage
			o.Pending = true
		} else if o.Prompt == "" {
			return errors.New("aktarıma uygun kullanıcı mesajı bulunamadı")
		} else if !a.saved(o.ID) {
			o.ID = ""
		}
		if !o.Print {
			o.sameTrustedFolder = o.sameTrustedFolder || a.trustedHere(n)
			if result.Mode != "" {
				o.Args = withoutPair(o.Args, "--mode")
				o.Args = append(o.Args, "--mode", result.Mode)
			}
			if result.Sandbox && !slices.Contains(o.Args, "--sandbox") {
				o.Args = append(o.Args, "--sandbox")
			}
		}
	}
}
func withoutPair(args []string, key string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		if args[i] == key {
			i++
			continue
		}
		out = append(out, args[i])
	}
	return out
}
