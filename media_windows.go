package main

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// The same executable works from any working directory. Python runs isolated
// from the project, including its sitecustomize, Python modules and PATH ".".
//
//go:embed extras/kulak-goz/kulak_goz.py extras/kulak-goz/youtube_kaynak.py extras/kulak-goz/istekler/*.txt extras/kulak-goz/SKILL.md extras/kulak-goz/LICENSE
var mediaFiles embed.FS

const mediaDir = "extras/kulak-goz"

type mediaExit int

func (e mediaExit) Error() string { return fmt.Sprintf("Kulak ve Göz çıkış kodu %d", e) }

func mediaCommand(args []string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if len(args) > 0 && args[0] == "claude" {
		base := os.Getenv("CLAUDE_CONFIG_DIR")
		if base == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			base = filepath.Join(home, ".claude")
		}
		if !filepath.IsAbs(base) {
			return errors.New("CLAUDE_CONFIG_DIR tam yol olmalı")
		}
		if len(args) != 2 {
			return errors.New("neon kulak-goz claude kur | durum | kaldir")
		}
		return manageClaudeSkill(base, self, args[1])
	}
	if len(args) == 0 {
		fmt.Println("  Claude Code bağlantısı için neon kulak-goz claude kur | durum | kaldir")
		args = []string{"--help"}
	}
	python, err := exec.LookPath("python.exe")
	prefix := []string{}
	if err != nil {
		python, err = exec.LookPath("py.exe")
		prefix = append(prefix, "-3")
	}
	if err != nil || !filepath.IsAbs(python) {
		return errors.New("Kulak ve Göz için Python 3.11 veya üstü gerekli")
	}
	dir, err := os.MkdirTemp("", "Neon-KG-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	src, err := fs.Sub(mediaFiles, mediaDir)
	if err != nil {
		return err
	}
	if err = os.CopyFS(dir, src); err != nil {
		return err
	}
	prefix = append(prefix, "-I", "-B", "-X", "utf8", "-u", filepath.Join(dir, "kulak_goz.py"))
	cmd := exec.Command(python, append(prefix, args...)...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), "NEON_KG_EXE="+self)
	// Private media tools take precedence only here, without changing PATH.
	if local := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(local) {
		tools := filepath.Join(local, "NeonAgy", "tools")
		cmd.Env = append(cmd.Env, "NEON_KG_FFMPEG="+filepath.Join(tools, "ffmpeg", "bin"),
			"NEON_KG_YTDLP="+filepath.Join(tools, "yt-dlp", "yt-dlp.exe"))
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	defer trackWorker(lifetime, cmd)()
	if err = cmd.Wait(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() > 0 {
			return mediaExit(exit.ExitCode())
		}
	}
	return err
}

// Recognize only the exact, unmodified 1.3.0 template already pointing here.
func legacySkill(old []byte, exe string) bool {
	name := filepath.ToSlash(exe)
	if !bytes.Contains(old, []byte(name)) {
		return false
	}
	template := bytes.ReplaceAll(old, []byte(name), []byte("@@NEON@@"))
	return fmt.Sprintf("%x", sha256.Sum256(template)) == "c0424adc71ab4b4516e0d7b9a64e08e34fc2621f4eba3f54c5b96ad79d0ac63f"
}

func compatibleSkill(old, body []byte, exe string) bool {
	_, block, start := strings.Cut(string(body), "<!-- neon-youtube -->")
	block, _, end := strings.Cut(block, "<!-- /neon-youtube -->")
	custom := strings.ReplaceAll(string(old), "\r\n", "\n")
	return start && end && len(block) > 0 && strings.HasPrefix(custom, "---\nname: kulak-goz\n") &&
		strings.Contains(custom, "'"+filepath.ToSlash(exe)+"' kulak-goz") &&
		strings.Contains(custom, block) && !strings.Contains(custom, "Bağlantı verilirse yerel dosya iste.")
}

func updateLegacySkill(dir, target string, old, body []byte) error {
	f, err := os.CreateTemp(dir, ".neon-skill-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(body)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if check, err := os.ReadFile(target); err != nil || !bytes.Equal(check, old) {
		return errors.New("Claude becerisi işlem sırasında değişti, güncelleme durduruldu")
	}
	return os.Rename(f.Name(), target)
}

// Publish a single personal skill. Never replace a user's edits, settings,
// hooks, permissions or a skill from another package with the same name.
func manageClaudeSkill(config, exe, action string) error {
	data, err := mediaFiles.ReadFile(mediaDir + "/SKILL.md")
	if err != nil {
		return err
	}
	if strings.ContainsAny(exe, "'\r\n\x60") {
		return errors.New("Neon kurulum yolu tek tırnak veya satır sonu içeremez")
	}
	body := []byte(strings.ReplaceAll(string(data), "@@NEON@@", filepath.ToSlash(exe)))
	dir := filepath.Join(config, "skills", "kulak-goz")
	target := filepath.Join(dir, "SKILL.md")
	for _, p := range []string{filepath.Dir(dir), dir, target} {
		fi, e := os.Lstat(p)
		if e != nil && !os.IsNotExist(e) {
			return e
		}
		if e == nil && (fi.Mode()&os.ModeSymlink != 0 || (p == target && !fi.Mode().IsRegular())) {
			return errors.New("Claude skill yolu bağlantı veya özel dosya, korunuyor")
		}
	}
	old, err := os.ReadFile(target)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	exists := err == nil
	if exists && !bytes.Equal(old, body) {
		switch {
		case action == "kur" && legacySkill(old, exe):
			if err := updateLegacySkill(dir, target, old, body); err != nil {
				return err
			}
		case (action == "durum" || action == "kur") && compatibleSkill(old, body, exe):
			fmt.Println("Claude Code /kulak-goz kurulu. YouTube desteği ve özel talimatlar korunuyor.")
			return nil
		case action == "durum" && legacySkill(old, exe):
			return errors.New("Claude Code becerisini güncellemek için neon kulak-goz claude kur çalıştırın")
		default:
			return errors.New("mevcut /kulak-goz dosyası farklı, değişiklik yapılmadı. " + target)
		}
	}
	switch action {
	case "kur":
		if !exists {
			if err = os.MkdirAll(dir, 0700); err != nil {
				return err
			}
			f, e := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if e != nil {
				return e
			}
			_, e = f.Write(body)
			closeErr := f.Close()
			if e != nil {
				return e
			}
			if closeErr != nil {
				return closeErr
			}
		}
		fmt.Println("Claude Code için /kulak-goz kuruldu. Yeni bir oturum açın.")
	case "durum":
		if !exists {
			return errors.New("Claude Code bağlantısı kurulu değil. neon kulak-goz claude kur")
		}
		fmt.Println("Claude Code /kulak-goz kurulu.")
	case "kaldir":
		if exists {
			if err = os.Remove(target); err != nil {
				return err
			}
			_ = os.Remove(dir) // Only if empty.
		}
		fmt.Println("Neon /kulak-goz bağlantısı kaldırıldı.")
	default:
		return errors.New("neon kulak-goz claude kur | durum | kaldir")
	}
	return nil
}
