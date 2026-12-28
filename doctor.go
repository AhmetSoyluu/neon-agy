package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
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

func inspectHookFile(path string, spec []byte) (status, detail string, canRepair bool) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "ok", "hazır", false
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 512<<10 {
		return "warn", "özel veya büyük dosya", false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "warn", "okunamadı", false
	}
	doc, ok := parseHookObject(raw)
	if !ok {
		if json.Valid(raw) {
			return "warn", "desteklenmeyen veya yinelenen anahtarlar var. Dosya korundu", false
		}
		return "warn", "geçersiz JSON (Neon kancası devre dışı)", true
	}
	if existing, has := doc[neonHookKey]; has {
		if sameHookJSON(existing, spec) {
			return "ok", "Neon kancası etkin", false
		}
		return "warn", "çakışan neon-agy-stop anahtarı", true
	}
	return "ok", "kullanıcı kancalarıyla uyumlu", false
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
// Diagnose without prepare(), account queries or opening conversation
// contents. The first profile is always the storage anchor, even if the
// user has disconnected its account and uses only slots two and three.
func (a *App) handoffCheck() doctorCheck {
	row := doctorCheck{ID: "handoff", Label: "Konuşma geçişi", Status: "info"}
	seen := make(map[string]int)
	for i, id := range a.cfg.IDs {
		if id == "" {
			continue
		}
		if other, ok := seen[id]; ok {
			row.Status = "error"
			row.Detail = fmt.Sprintf("Hesap %d ve Hesap %d aynı kayda bağlı. Hesap bağlantılarını kontrol edin.", other, i+1)
			return row
		}
		seen[id] = i + 1
	}
	if len(seen) < 2 {
		row.Detail = "Hesaplar arası geçiş için en az iki farklı hesap bağlayın."
		return row
	}
	var missing, conflicting []string
	for n := 2; n <= slots; n++ {
		if a.cfg.IDs[n-1] == "" {
			continue
		}
		for _, folder := range sharedCLIData {
			label := fmt.Sprintf("Hesap %d · %s", n, folder.label)
			source, srcErr := os.Stat(filepath.Join(a.data(1), folder.name))
			dst := filepath.Join(a.data(n), folder.name)
			target, dstErr := os.Stat(dst)
			if srcErr == nil && dstErr == nil && source.IsDir() && target.IsDir() && os.SameFile(source, target) {
				continue
			}
			// Distinguish a missing junction that prepare can create from
			// a broken junction or a separate data folder it must preserve.
			if _, e := os.Lstat(dst); errors.Is(e, os.ErrNotExist) &&
				(errors.Is(srcErr, os.ErrNotExist) || srcErr == nil && source.IsDir()) {
				missing = append(missing, label)
			} else {
				conflicting = append(conflicting, label)
			}
		}
	}
	switch {
	case len(conflicting) > 0:
		row.Status = "error"
		row.Detail = strings.Join(conflicting, ", ") + " için ortak klasör doğrulanamadı. Mevcut dosyalar korundu."
	case len(missing) > 0:
		row.Status = "warn"
		row.Detail = strings.Join(missing, ", ") + " bağlantısı eksik. Hesapları yenileyin ve yeniden kontrol edin."
	default:
		row.Status = "ok"
		row.Detail = fmt.Sprintf("%d hesap aynı konuşma, bağlam ve medya klasörlerini kullanıyor.", len(seen))
	}
	return row
}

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

	checks = append(checks, a.handoffCheck())

	// 4. hooks.json health across all 3 slots
	spec, _ := json.Marshal(neonHookSpec())
	hookStatus := "ok"
	hookFix := ""
	var hookParts []string
	for n := 1; n <= slots; n++ {
		p := filepath.Join(a.home(n), ".gemini", "config", "hooks.json")
		st, detail, canRepair := inspectHookFile(p, spec)
		if st == "warn" {
			hookStatus = "warn"
		}
		if canRepair {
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

// Back up the exact original before changing either malformed JSON or a
// conflicting key. Temp-file creation is exclusive even within one second.
func backupHooks(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), "hooks.json.*.bak")
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	if err := errors.Join(writeErr, syncErr, f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return err
	}
	return nil
}

func (a *App) repairHook(n int, spec []byte) (bool, error) {
	unlock, err := a.guard(hookEditBase + uint32(n))
	if err != nil {
		return false, err
	}
	defer unlock()
	path := filepath.Join(a.config(n), "hooks.json")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 512<<10 {
		return false, errors.New("hooks.json güvenle düzenlenemiyor")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	doc, rest, valid := parseHookFields(raw)
	if valid {
		value, found := doc[neonHookKey]
		if !found || sameHookJSON(value, spec) {
			return false, nil
		}
		if len(doc) == 1 {
			rest = nil
		}
	} else if json.Valid(raw) {
		// Valid JSON with repeated keys or a different root format
		// belongs to the user. Never treat it as a corrupt file.
		return false, errors.New("hooks.json yapısı belirsiz, dosya değiştirilmedi")
	}
	last, err := a.rangeLock(hookUserBase+uint32(n), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY)
	if err != nil {
		return false, errors.New("kancalar kullanımda. Oturumlar kapandığında yeniden deneyin")
	}
	defer last()
	if err := backupHooks(path, raw); err != nil {
		return false, fmt.Errorf("yedek alınamadı: %w", err)
	}
	if err := updateHookFile(path, raw, rest); err != nil {
		return false, err
	}
	_ = os.Remove(a.hookMergedPath(n))
	return true, nil
}

func (a *App) repairHooks() (int, error) {
	spec, _ := json.Marshal(neonHookSpec())
	count := 0
	for n := 1; n <= slots; n++ {
		// A profile with a manual-only warning must not block a safe
		// fix for another. repairHook checks again under the edit lock.
		if _, _, repairable := inspectHookFile(filepath.Join(a.config(n), "hooks.json"), spec); !repairable {
			continue
		}
		changed, err := a.repairHook(n, spec)
		if err != nil {
			return count, fmt.Errorf("Hesap %d • %w", n, err)
		}
		if changed {
			count++
		}
	}
	return count, nil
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
	profileErr := a.load()
	if doFix {
		if profileErr != nil {
			return profileErr
		}
		res, err := a.doctorFix("all")
		if err != nil {
			return err
		}
		actions = res.Actions
		rep = res.Report
	} else {
		// Never infer account status from partially decoded settings.
		if profileErr != nil {
			a.cfg = Config{Active: 1}
		}
		rep = a.diagnose()
		if profileErr != nil {
			rep.Ready = false
			for i := range rep.Checks {
				check := &rep.Checks[i]
				switch check.ID {
				case "accounts":
					check.Status, check.Detail = "error", "profiles.json okunamadı. Hesap ayarları değiştirilmedi"
				case "handoff":
					check.Status, check.Detail = "info", "Hesap ayarları okunamadığı için geçiş denetlenemedi"
				}
				check.Fix = ""
			}
		}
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
