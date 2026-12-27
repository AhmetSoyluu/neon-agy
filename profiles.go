package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

const slots = 3

type App struct {
	flow                       *automation
	planAgents                 int
	branchMode                 bool
	allowedScope               []string
	specialty                  string
	root, user, cli, self, cwd string
	cfg                        Config
	job                        LiveSession
	project                    string
}

type Config struct {
	IDs    [slots]string `json:"accounts"`
	Active int           `json:"active"`
	Names  [slots]string `json:"names,omitempty"`
	Manual bool          `json:"manual,omitempty"`
}

func openApp() (*App, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	local := os.Getenv("LOCALAPPDATA")
	if !filepath.IsAbs(local) {
		return nil, errors.New("LOCALAPPDATA bulunamadı")
	}
	app := &App{root: filepath.Join(local, "NeonAgy"), user: home}
	app.self, err = os.Executable()
	if err != nil {
		return nil, err
	}
	app.cwd, err = os.Getwd()
	if err != nil {
		return nil, err
	}
	app.cli = filepath.Join(local, "agy", "bin", "agy.exe")
	if _, err = os.Stat(app.cli); err != nil {
		app.cli, err = exec.LookPath("agy.exe")
		if err != nil || !filepath.IsAbs(app.cli) {
			return nil, errors.New("Antigravity CLI (agy.exe) bulunamadı")
		}
	}
	if err = os.MkdirAll(app.root, 0700); err != nil {
		return nil, err
	}
	return app, nil
}

func (a *App) load() error {
	a.cfg = Config{Active: 1}
	data, err := os.ReadFile(filepath.Join(a.root, "profiles.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if json.Unmarshal(data, &a.cfg) != nil || a.cfg.Active < 1 || a.cfg.Active > slots {
		return errors.New("profiles.json okunamadı. Mevcut hesaplar korunuyor")
	}
	return nil
}

func atomicWrite(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".neon-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	cerr := f.Close()
	if err != nil {
		return err
	}
	if cerr != nil {
		return cerr
	}
	return os.Rename(f.Name(), path)
}

func (a *App) save() error {
	data, err := json.MarshalIndent(a.cfg, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(filepath.Join(a.root, "profiles.json"), data)
}

// Profile edits exclude all workers. Independent CLI and media workers
// share read handles until the last one exits, including on a crash.
func (a *App) lock() (func(), error) {
	return a.profileLock(windows.GENERIC_WRITE, 0)
}

func (a *App) sessionLock() (func(), error) {
	return a.profileLock(windows.GENERIC_READ, windows.FILE_SHARE_READ)
}

func (a *App) profileLock(access, share uint32) (func(), error) {
	path, err := windows.UTF16PtrFromString(filepath.Join(a.root, "active.lock"))
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(path, access, share, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	// A dashboard probe may briefly hold a write handle.
	if share != 0 && errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		time.Sleep(20 * time.Millisecond)
		h, err = windows.CreateFile(path, access, share, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	}
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		if share != 0 {
			return nil, errors.New("hesap işlemi sürüyor. İşlem bitince tekrar deneyin")
		}
		return nil, errors.New("hesapları düzenlemek için açık Neon oturumlarını ve hesap işlemlerini tamamlayın")
	}
	if err != nil {
		return nil, err
	}
	return func() { windows.CloseHandle(h) }, nil
}

func (a *App) home(n int) string {
	if n == 1 {
		return a.user
	}
	return filepath.Join(a.root, "profiles", strconv.Itoa(n))
}
func (a *App) data(n int) string   { return filepath.Join(a.home(n), ".gemini", "antigravity-cli") }
func (a *App) config(n int) string { return filepath.Join(a.home(n), ".gemini", "config") }

// Avoid a shell command containing user paths. PowerShell reads only the two
// paths from this child's environment. Never replace or delete existing data.
func ensureJunction(target, link string) error {
	if _, err := os.Lstat(link); errors.Is(err, os.ErrNotExist) {
		exe := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
		ps := exec.Command(exe, "-NoProfile", "-NonInteractive", "-Command",
			"$ErrorActionPreference='Stop'; New-Item -ItemType Junction -Path $env:NEON_LINK -Target $env:NEON_TARGET | Out-Null")
		ps.Env = append(os.Environ(), "NEON_LINK="+link, "NEON_TARGET="+target)
		if msg, e := ps.CombinedOutput(); e != nil {
			return fmt.Errorf("oturum dizini bağlanamadı: %s (%w)", msg, e)
		}
	} else if err != nil {
		return err
	}
	dest, err := os.Stat(link)
	if err != nil {
		return err
	}
	src, err := os.Stat(target)
	if err != nil {
		return err
	}
	if !src.IsDir() || !os.SameFile(src, dest) {
		return fmt.Errorf("beklenmeyen dizin %s. Üzerine yazılmadı", link)
	}
	return nil
}

// Mirror a shared customization JSON file from profile 1 to profile n.
// Keep unrelated files untouched and never overwrite symlinks or directories.
func syncConfigFile(src, dst string) error {
	info, err := os.Lstat(src)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("beklenmeyen dosya %s", src)
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if existing, err := os.Lstat(dst); err == nil {
		if !existing.Mode().IsRegular() {
			return fmt.Errorf("beklenmeyen dosya %s. Üzerine yazılmadı", dst)
		}
		if cur, rerr := os.ReadFile(dst); rerr == nil && bytes.Equal(cur, data) {
			return nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return atomicWrite(dst, data)
}

// Share Antigravity global customizations (plugins, skills, rules, MCP/manifest
// JSON configs) from profile 1 to profile n while keeping auth, hooks.json,
// config.json, projects and server state separate.
func (a *App) shareCustomizations(n int) error {
	if err := os.MkdirAll(a.config(n), 0700); err != nil {
		return err
	}
	for _, dir := range []string{"plugins", "skills", "rules"} {
		src := filepath.Join(a.config(1), dir)
		if err := os.MkdirAll(src, 0700); err != nil {
			return err
		}
		if err := ensureJunction(src, filepath.Join(a.config(n), dir)); err != nil {
			return err
		}
	}
	for _, name := range []string{"mcp_config.json", "skills.json", "plugins.json"} {
		if err := syncConfigFile(filepath.Join(a.config(1), name), filepath.Join(a.config(n), name)); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) prepare(n int) error {
	if n < 1 || n > slots {
		return errors.New("hesap numarası 1, 2 veya 3 olmalı")
	}
	if n == 1 {
		return nil
	}
	unlock, err := a.guard(prepareBase + uint32(n))
	if err != nil {
		return err
	}
	defer unlock()
	if err := os.MkdirAll(a.data(n), 0700); err != nil {
		return err
	}
	// Share CLI conversation data and global Antigravity customizations.
	// Keep authentication, hooks.json, config.json, usage cache, logs and server state separate.
	for _, dir := range []string{"conversations", "brain", "media_cas"} {
		src := filepath.Join(a.data(1), dir)
		if err := os.MkdirAll(src, 0700); err != nil {
			return err
		}
		if err := ensureJunction(src, filepath.Join(a.data(n), dir)); err != nil {
			return err
		}
	}
	return a.shareCustomizations(n)
}

func (a *App) env(n int) []string {
	env := slices.DeleteFunc(os.Environ(), func(s string) bool {
		k, _, _ := strings.Cut(s, "=")
		switch strings.ToUpper(k) {
		case "HOME", "USERPROFILE", "AGY_ADC_AUTH", "GEMINI_API_KEY", "GOOGLE_API_KEY", "GOOGLE_GENAI_USE_VERTEXAI", "AGY_CLI_DISABLE_AUTO_UPDATE", "NEON_AGY_RUN", "NEON_JOB_KEY", "NEON_AGY_EXE", "NEON_AGY_SLOT", "AGY_CLI_FORCE_FILE_TOKEN_STORAGE", "GEMINI_HOME", "AGY_ACP_FORCE_FILE_STORAGE":
			return true
		}
		return false
	})
	home := a.home(n)
	// A separate USERPROFILE alone does not isolate the Windows keyring.
	// Only agy handles the token, using its own per-home file backend.
	if n > 1 {
		env = append(env, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1")
	}
	return append(env, "USERPROFILE="+home, "HOME="+home, "AGY_CLI_DISABLE_AUTO_UPDATE=true")
}

func (a *App) query(n int, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(lifetime, 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, a.cli, args...)
	hideConsole(cmd)
	cmd.Env = a.env(n)
	cmd.Dir = a.root
	b, err := cmd.Output()
	if exit, ok := err.(*exec.ExitError); ok {
		b = append(b, exit.Stderr...)
	}
	if ctx.Err() != nil {
		return nil, errors.New("CLI yanıt vermedi")
	}
	return b, err
}

var emailRE = regexp.MustCompile("(?i)[a-z0-9._%+~-]+@[a-z0-9.-]+[.][a-z]{2,}")
var errSignedOut = errors.New("giriş yapılmamış")

func fingerprint(email string) string {
	email = strings.ToLower(strings.TrimSpace(email))
	name, domain, _ := strings.Cut(email, "@")
	if domain == "googlemail.com" || domain == "gmail.com" {
		name, _, _ = strings.Cut(name, "+")
		email = strings.ReplaceAll(name, ".", "") + "@gmail.com"
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(email)))
}

func (a *App) identity(n int) (string, error) {
	out, err := a.query(n, "login", "--status")
	if err != nil {
		if strings.Contains(strings.ToLower(string(out)), "not signed in") {
			return "", errSignedOut
		}
		return "", fmt.Errorf("giriş durumu okunamadı (%w)", err)
	}
	email := emailRE.FindString(string(out))
	if email == "" || !strings.Contains(string(out), "Google OAuth") {
		return "", errors.New("kişisel Google OAuth girişi doğrulanamadı")
	}
	return email, nil
}

func (a *App) verify(n int) (string, error) {
	id := a.cfg.IDs[n-1]
	if id == "" {
		return "", errors.New("kurulmamış")
	}
	if err := a.prepare(n); err != nil {
		return "", err
	}
	email, err := a.identity(n)
	if err != nil {
		return "", err
	}
	if fingerprint(email) != id {
		return "", fmt.Errorf("hesap değişmiş. Kontrol etmek için neon giris %d", n)
	}
	return email, nil
}

func (a *App) checkDistinct(n int, email string) error {
	id := fingerprint(email)
	for j, other := range a.cfg.IDs {
		if j+1 != n && other == id {
			return fmt.Errorf("bu hesap zaten %d. sırada. Farklı bir Google hesabı seçin", j+1)
		}
	}
	return nil
}

func (a *App) register(n int, email string) error {
	if err := a.checkDistinct(n, email); err != nil {
		return err
	}
	if a.cfg.IDs[n-1] != fingerprint(email) {
		a.cfg.Names[n-1] = ""
	}
	a.cfg.IDs[n-1] = fingerprint(email)
	if a.cfg.Active < 1 || a.cfg.Active > slots || a.cfg.IDs[a.cfg.Active-1] == "" {
		a.cfg.Active = n
	}
	if err := a.save(); err != nil {
		return err
	}
	a.record("bound", n, 0)
	return nil
}

func mask(email string) string {
	name, domain, _ := strings.Cut(email, "@")
	if len(name) > 2 {
		name = name[:2]
	} else {
		name = "*"
	}
	return name + "•••@" + domain
}

func (a *App) bind(n int, renew bool) error {
	if err := a.prepare(n); err != nil {
		return err
	}
	email, err := a.identity(n)
	if errors.Is(err, errSignedOut) || (renew && err == nil) {
		if n > 1 && a.cfg.IDs[0] != "" {
			if _, e := a.verify(1); e != nil {
				return fmt.Errorf("önce ilk hesabı doğrulayın: %w", e)
			}
		}
		fmt.Printf("\n  Hesap %d/3  •  Tarayıcıda %d. Google AI Pro hesabınızı seçin.\n\n", n, n)
		cmd := exec.CommandContext(lifetime, a.cli, "login")
		cmd.Dir = a.root
		cmd.Env = a.env(n)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		if e := cmd.Run(); e != nil {
			return fmt.Errorf("hesap %d girişi tamamlanmadı. Tekrar deneyin: neon kur", n)
		}
		email, err = a.identity(n)
	}
	if err != nil {
		return err
	}
	if n > 1 && a.cfg.IDs[0] != "" {
		if _, e := a.verify(1); e != nil {
			return fmt.Errorf("ana hesap değişti. İşlem durdu: %w", e)
		}
	}
	if err := a.register(n, email); err != nil {
		return err
	}
	fmt.Printf("  ✓  Hesap %d    %s\n", n, mask(email))
	return nil
}

func (a *App) setup(count int) error {
	fmt.Println("\n  NEON    /    Antigravity CLI    •    Hesap kurulumu")
	fmt.Println("  Aynı kullanıcıya ait en fazla üç ayrı Google hesabı için.")
	fmt.Println("  Proje ve CLI konuşma geçmişi ortak. Girişleri Google yönetir.")
	fmt.Println("  Şifre veya doğrulama kodu bu uygulamaya girilmez.\n ")
	for n := 1; n <= count; n++ {
		if a.cfg.IDs[n-1] != "" {
			email, err := a.verify(n)
			if err == nil {
				fmt.Printf("  ✓  Hesap %d    %s\n", n, mask(email))
				continue
			}
			if !errors.Is(err, errSignedOut) {
				return err
			}
		}
		if err := a.bind(n, false); err != nil {
			return fmt.Errorf("hesap %d: %w", n, err)
		}
		// A future agy version could use a single machine-wide keyring.
		// Fail closed if logging in affected any previously bound identity.
		for prev := 1; prev < n; prev++ {
			if _, err := a.verify(prev); err != nil {
				return fmt.Errorf("hesap %d artık doğrulanamıyor: %w", prev, err)
			}
		}
	}
	fmt.Println("\n  Kurulum tamamlandı. Proje klasöründe neon komutunu çalıştırın.")
	return nil
}
