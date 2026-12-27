package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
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
		case "devam", "-c", "--continue":
			o.Continue = true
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
	ID      string `json:"id"`
	Model   string `json:"model,omitempty"`
	Pending bool   `json:"pending"`
}

func (a *App) bookmarkFile() string {
	digest := sha256.Sum256([]byte(strings.ToLower(filepath.Clean(a.cwd))))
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
	data, _ := json.Marshal(b)
	unlock, err := a.guard(bookmarkGuard)
	if err != nil {
		return err
	}
	defer unlock()
	return atomicWrite(path, data)
}

func (a *App) restore(o *Options) error {
	if o.Continue {
		var saved Bookmark
		b, err := os.ReadFile(a.bookmarkFile())
		if err != nil || json.Unmarshal(b, &saved) != nil || !conversationID.MatchString(saved.ID) {
			return errors.New("bu klasörde kayıtlı Neon konuşması yok. Yeni konuşma için neon, mevcut bir konuşma için neon --conversation KİMLİK")
		}
		o.ID = saved.ID
		if o.Model == "" {
			o.Model = saved.Model
		}
		if o.Prompt == "" && saved.Pending {
			o.Prompt = resumeMessage
			o.Pending = true
		}
	}
	if o.ID != "" && !a.saved(o.ID) {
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
		if a.flow != nil {
			return
		}
		if failure != nil {
			a.alert("error", 0)
		} else if o.Print {
			a.alert("done", 0)
		}
	}()
	previous := 0
	pool := a.accountPool()
	for {
		if err := lifetime.Err(); err != nil {
			return err
		}
		n, err := a.chooseWithWait(&pool, o, inspect)
		if err != nil {
			if a.cfg.Manual {
				err = fmt.Errorf("otomatik geçiş kapalı. neon panel ile hesap seçebilirsiniz. %w", err)
			}
			if o.Pending {
				return fmt.Errorf("%w. Kaydedildi. Aynı klasörde neon devam ile sürdürün", err)
			}
			return err
		}
		if err := lifetime.Err(); err != nil {
			return err
		}
		if err := a.activate(n, previous, &pool); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "\n  Neon • Hesap %d/3", n)
		if o.Pending {
			fmt.Fprintf(os.Stderr, " • %s sürdürülüyor", o.ID[:8])
		}
		fmt.Fprintln(os.Stderr)
		previous = n
		if o.Print {
			a.progress("working", o.Model)
		} else {
			a.progress("opening", o.Model)
		}
		result := a.runRecoverable(n, o, run)
		if err := lifetime.Err(); err != nil {
			return err
		}
		if result.Model != "" {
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
		if result.Err != nil {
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
			b := Bookmark{o.ID, o.Model, pending}
			if pending && o.role == "" && !a.preferences().NoBackup {
				if e := a.backup(b, result.Sandbox || slices.Contains(o.Args, "--sandbox")); e != nil {
					fmt.Fprintln(os.Stderr, "  Neon • Ek yedek oluşturulamadı. CLI kaydı kullanılacak.", e)
				}
			}
			if o.role == "" {
				if err := a.bookmark(b); err != nil {
					return err
				}
			}
		}
		if !result.Quota {
			if !result.Finished {
				return errors.New("CLI turu tamamlanmadı")
			}
			return nil
		}
		a.record("empty", n, 0)
		fmt.Fprintf(os.Stderr, "\n  Hesap %d • Kota tükendi.\n", n)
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
