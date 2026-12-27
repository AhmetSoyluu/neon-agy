package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type doctorCheck struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Status string `json:"status"` // "ok", "warn", "error", "info"
	Detail string `json:"detail"`
	Fix    string `json:"fix,omitempty"` // "", "hooks", "disk", "tray"
}

type doctorReport struct {
	Version string        `json:"version"`
	Ready   bool          `json:"ready"`
	Checks  []doctorCheck `json:"checks"`
}

type doctorFixResult struct {
	Actions []string     `json:"actions"`
	Report  doctorReport `json:"report"`
}

func inspectHookFile(path string, spec []byte) (status, detail string) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "ok", "hazır"
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 512<<10 {
		return "warn", "özel veya büyük dosya"
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "warn", "okunamadı"
	}
	doc, ok := parseHookObject(raw)
	if !ok {
		return "warn", "geçersiz JSON (Neon kancası devre dışı)"
	}
	if existing, has := doc[neonHookKey]; has {
		if sameHookJSON(existing, spec) {
			return "ok", "Neon kancası etkin"
		}
		return "warn", "çakışan neon-agy-stop anahtarı"
	}
	return "ok", "kullanıcı kancalarıyla uyumlu"
}

func findOptionalTool(privatePath string, names ...string) bool {
	if privatePath != "" {
		if st, err := os.Stat(privatePath); err == nil && st.Mode().IsRegular() {
			return true
		}
	}
	for _, name := range names {
		if p, err := exec.LookPath(name); err == nil && filepath.IsAbs(p) {
			return true
		}
	}
	return false
}

// Read-only health check with zero network requests and no emails or secrets.
func (a *App) diagnose() doctorReport {
	var checks []doctorCheck
	add := func(id, label, status, detail, fix string) {
		checks = append(checks, doctorCheck{ID: id, Label: label, Status: status, Detail: detail, Fix: fix})
	}

	// 1. CLI
	cliOK := false
	if a.cli != "" {
		if st, err := os.Stat(a.cli); err == nil && st.Mode().IsRegular() {
			cliOK = true
		}
	}
	if !cliOK {
		if p, err := exec.LookPath("agy.exe"); err == nil && filepath.IsAbs(p) {
			cliOK = true
		}
	}
	if cliOK {
		add("cli", "Antigravity CLI", "ok", "bulundu", "")
	} else {
		add("cli", "Antigravity CLI", "error", "agy.exe bulunamadı", "")
	}

	// 2. Git
	if p, err := exec.LookPath("git"); err == nil && filepath.IsAbs(p) {
		add("git", "Git", "ok", "bulundu", "")
	} else {
		add("git", "Git", "warn", "git bulunamadı (Auto, Swarm ve kontrol noktaları çalışmaz)", "")
	}

	// 3. Accounts (never expose email addresses or IDs)
	bound := 0
	for _, id := range a.cfg.IDs {
		if id != "" {
			bound++
		}
	}
	mode := "otomatik geçiş açık"
	if a.cfg.Manual {
		mode = "elle seçim"
	}
	switch {
	case bound == 0:
		add("accounts", "Hesaplar", "error", "Bağlı hesap yok (neon kur)", "")
	case bound == 1:
		add("accounts", "Hesaplar", "warn", fmt.Sprintf("1/3 bağlı • etkin Hesap %d • %s • geçiş için en az 2 hesap önerilir", a.cfg.Active, mode), "")
	default:
		add("accounts", "Hesaplar", "ok", fmt.Sprintf("%d/3 bağlı • etkin Hesap %d • %s", bound, a.cfg.Active, mode), "")
	}

	// 4. hooks.json health across all 3 slots
	spec, _ := json.Marshal(neonHookSpec())
	hookStatus := "ok"
	hookFix := ""
	var hookParts []string
	for n := 1; n <= slots; n++ {
		p := filepath.Join(a.home(n), ".gemini", "config", "hooks.json")
		st, detail := inspectHookFile(p, spec)
		if st == "warn" {
			hookStatus = "warn"
			hookFix = "hooks"
		}
		hookParts = append(hookParts, fmt.Sprintf("H%d: %s", n, detail))
	}
	add("hooks", "CLI kancaları", hookStatus, strings.Join(hookParts, " · "), hookFix)

	// 5. Browser for visual verification
	if browser() != "" {
		add("browser", "Görsel doğrulama tarayıcısı", "ok", "Edge/Chrome hazır", "")
	} else {
		add("browser", "Görsel doğrulama tarayıcısı", "info", "Edge veya Chrome bulunamadı (isteğe bağlı)", "")
	}

	// 6. Media tools
	local := os.Getenv("LOCALAPPDATA")
	ffmpegPriv, ytdlpPriv := "", ""
	if filepath.IsAbs(local) {
		tools := filepath.Join(local, "NeonAgy", "tools")
		ffmpegPriv = filepath.Join(tools, "ffmpeg", "bin", "ffmpeg.exe")
		ytdlpPriv = filepath.Join(tools, "yt-dlp", "yt-dlp.exe")
	}
	var missing []string
	if !findOptionalTool("", "python.exe", "py.exe") {
		missing = append(missing, "Python")
	}
	if !findOptionalTool(ffmpegPriv, "ffmpeg.exe", "ffmpeg") {
		missing = append(missing, "FFmpeg")
	}
	if !findOptionalTool(ytdlpPriv, "yt-dlp.exe", "yt-dlp") {
		missing = append(missing, "yt-dlp")
	}
	if len(missing) == 0 {
		add("media", "Medya araçları", "ok", "Python, FFmpeg ve yt-dlp hazır", "")
	} else {
		add("media", "Medya araçları", "info", "Eksik isteğe bağlı araçlar: "+strings.Join(missing, ", "), "")
	}

	// 7. Integrations (Antigravity App plugin & Claude Code skill)
	var intParts []string
	pluginOK := false
	pluginPath := filepath.Join(a.user, ".gemini", "config", "plugins", "neon", "plugin.json")
	if raw, err := os.ReadFile(pluginPath); err == nil {
		var meta struct {
			Version string `json:"version"`
		}
		if json.Unmarshal(raw, &meta) == nil && meta.Version != "" {
			pluginOK = true
			intParts = append(intParts, "App eklentisi v"+meta.Version)
		}
	}
	if !pluginOK {
		intParts = append(intParts, "App eklentisi kurulu değil")
	}
	claudeBase := os.Getenv("CLAUDE_CONFIG_DIR")
	if claudeBase == "" && a.user != "" {
		claudeBase = filepath.Join(a.user, ".claude")
	}
	skillOK := false
	if filepath.IsAbs(claudeBase) {
		skillPath := filepath.Join(claudeBase, "skills", "kulak-goz", "SKILL.md")
		if st, err := os.Lstat(skillPath); err == nil && st.Mode().IsRegular() {
			skillOK = true
		}
	}
	if skillOK {
		intParts = append(intParts, "Claude becerisi kurulu")
	} else {
		intParts = append(intParts, "Claude becerisi kurulu değil")
	}
	intStatus := "info"
	if pluginOK && skillOK {
		intStatus = "ok"
	}
	add("integrations", "Eklentiler", intStatus, strings.Join(intParts, " · "), "")

	// 8. Tray monitor
	if trayResponding() {
		add("tray", "Bildirim simgesi", "ok", "açık", "")
	} else {
		add("tray", "Bildirim simgesi", "info", "kapalı", "tray")
	}

	// 9. Disk cleanup preview
	rep, cleanErr := a.cleanup(true, false)
	if cleanErr != nil {
		add("disk", "Disk kullanımı", "warn", "taranamadı", "")
	} else if rep.Total() == 0 {
		add("disk", "Disk kullanımı", "ok", "Temiz", "")
	} else {
		add("disk", "Disk kullanımı", "info", rep.Summary(), "disk")
	}

	// 10. Active Git project status
	if a.project != "" && repository(a.project) != "" {
		b, err := a.view()
		if err != nil {
			add("project", "Aktif proje", "warn", "proje kaydı okunamadı", "")
		} else {
			queued, interrupted := 0, 0
			for _, t := range b.Tasks {
				switch t.Phase {
				case "sırada":
					queued++
				case "kesildi":
					interrupted++
				}
			}
			status := "ok"
			if interrupted > 0 {
				status = "warn"
			}
			autoLabel := "açık"
			if b.Blocked {
				autoLabel = "kapalı"
			}
			mcpLabel := "kapalı"
			if b.AllowMCP {
				mcpLabel = "açık"
			}
			add("project", "Aktif proje", status, fmt.Sprintf("Otomasyon %s · MCP %s · %d sırada · %d kesildi", autoLabel, mcpLabel, queued, interrupted), "")
		}
	}

	ready := true
	for _, c := range checks {
		if c.Status == "error" {
			ready = false
			break
		}
	}
	return doctorReport{Version: currentVersion, Ready: ready, Checks: checks}
}

// Safely repair corrupt or conflicting Neon hook entries without losing user hooks.
// Invalid JSON files are backed up to hooks.json.<timestamp>.bak before clearing.
func (a *App) repairHooks() (int, error) {
	spec, _ := json.Marshal(neonHookSpec())
	repaired := 0
	for n := 1; n <= slots; n++ {
		unlock, err := a.guard(hookEditBase + uint32(n))
		if err != nil {
			return repaired, err
		}
		p := filepath.Join(a.home(n), ".gemini", "config", "hooks.json")
		flagPath := a.hookMergedPath(n)
		info, statErr := os.Lstat(p)
		if errors.Is(statErr, os.ErrNotExist) {
			if os.Remove(flagPath) == nil {
				repaired++
			}
			unlock()
			continue
		}
		if statErr != nil || !info.Mode().IsRegular() || info.Size() > 512<<10 {
			unlock()
			continue
		}
		raw, readErr := os.ReadFile(p)
		if readErr != nil {
			unlock()
			continue
		}
		doc, ok := parseHookObject(raw)
		if !ok {
			bak := fmt.Sprintf("%s.%s.bak", p, time.Now().Format("20060102-150405"))
			if atomicWrite(bak, raw) == nil && os.Remove(p) == nil {
				_ = os.Remove(flagPath)
				repaired++
			}
			unlock()
			continue
		}
		if existing, has := doc[neonHookKey]; has && !sameHookJSON(existing, spec) {
			delete(doc, neonHookKey)
			_ = os.Remove(flagPath)
			if len(doc) == 0 {
				if os.Remove(p) == nil {
					repaired++
				}
			} else if merged, mErr := json.MarshalIndent(doc, "", "  "); mErr == nil && atomicWrite(p, merged) == nil {
				repaired++
			}
		}
		unlock()
	}
	return repaired, nil
}

func (a *App) doctorFix(target string) (doctorFixResult, error) {
	t := strings.ToLower(strings.TrimSpace(target))
	if t == "" {
		t = "all"
	}
	if t != "all" && t != "hooks" && t != "disk" && t != "tray" {
		return doctorFixResult{}, errors.New("geçersiz onarım hedefi")
	}
	var actions []string
	if t == "all" || t == "hooks" {
		n, err := a.repairHooks()
		if err != nil {
			return doctorFixResult{}, err
		}
		if n > 0 {
			actions = append(actions, fmt.Sprintf("CLI kancaları onarıldı (%d hesap)", n))
		}
	}
	if t == "all" || t == "disk" {
		rep, err := a.cleanup(false, false)
		if err != nil {
			return doctorFixResult{}, err
		}
		if rep.Total() > 0 {
			actions = append(actions, "Disk temizlendi: "+rep.Summary())
		}
	}
	if t == "tray" {
		if err := ensureTray(); err != nil {
			return doctorFixResult{}, err
		}
		actions = append(actions, "Bildirim simgesi başlatıldı")
	} else if t == "all" && !trayResponding() && a.self != "" {
		if _, err := os.Stat(filepath.Join(filepath.Dir(a.self), panelName)); err == nil {
			if ensureTray() == nil {
				actions = append(actions, "Bildirim simgesi başlatıldı")
			}
		}
	}
	return doctorFixResult{Actions: actions, Report: a.diagnose()}, nil
}

func (a *App) doctorCommand(args []string) error {
	asJSON, doFix := false, false
	for _, arg := range args {
		switch arg {
		case "--json":
			asJSON = true
		case "--duzelt":
			doFix = true
		default:
			return errors.New("neon doktor [--json] [--duzelt]")
		}
	}
	var actions []string
	var rep doctorReport
	if doFix {
		res, err := a.doctorFix("all")
		if err != nil {
			return err
		}
		actions = res.Actions
		rep = res.Report
	} else {
		rep = a.diagnose()
	}
	if asJSON {
		var payload any = rep
		if doFix {
			payload = doctorFixResult{Actions: actions, Report: rep}
		}
		data, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(data))
		return nil
	}
	fmt.Printf("\n  NEON %s  /  Sistem durumu\n\n", rep.Version)
	if doFix {
		if len(actions) == 0 {
			fmt.Println("  Onarılacak sorun bulunmadı.")
		} else {
			for _, act := range actions {
				fmt.Println("  + ", act)
			}
		}
		fmt.Println()
	}
	mark := map[string]string{"ok": "✓", "warn": "!", "error": "✗", "info": "·"}
	for _, c := range rep.Checks {
		m := mark[c.Status]
		if m == "" {
			m = "·"
		}
		fmt.Printf("  %s  %-30s  %s\n", m, c.Label, c.Detail)
	}
	fmt.Println()
	return nil
}
