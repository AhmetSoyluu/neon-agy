package main

import (
	"bytes"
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
//go:embed extras/kulak-goz/kulak_goz.py extras/kulak-goz/istekler/*.txt extras/kulak-goz/SKILL.md extras/kulak-goz/LICENSE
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
	// An optional private FFmpeg installation takes precedence only here.
	if local := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(local) {
		ff := filepath.Join(local, "NeonAgy", "tools", "ffmpeg", "bin")
		cmd.Env = append(cmd.Env, "NEON_KG_FFMPEG="+ff)
	}
	if err = cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() > 0 {
			return mediaExit(exit.ExitCode())
		}
	}
	return err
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
		return errors.New("mevcut /kulak-goz dosyası farklı, değişiklik yapılmadı. " + target)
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
