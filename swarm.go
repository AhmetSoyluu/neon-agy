package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// The planner only proposes assignments. It cannot supply commands, paths
// for worktree creation, accounts, test programs or CLI options.
type swarmAgent func(*App, string, string) (string, error)

func modelAgent(a *App, role, task string) (string, error) {
	o := Options{role: role, Print: true, Prompt: task, waitQuota: true, Args: []string{"--sandbox", "--mode", "accept-edits"}}
	if a.flow != nil {
		o.Model = a.flow.model
	}
	if role == "review" {
		o.Args = []string{"--sandbox", "--disable-slash-commands", "--json-schema", reviewSchema}
	}
	if role == "plan" {
		o.Args = []string{"--sandbox", "--disable-slash-commands", "--json-schema", `{"type":"object","properties":{"tasks":{"type":"array","minItems":3,"maxItems":3,"items":{"type":"string"}}},"required":["tasks"]}`}
	}
	o.Args = append(o.Args, "--print-timeout", "15m")
	var answer bytes.Buffer
	err := a.execute(o, func(n int, o Options) Outcome {
		answer.Reset()
		return a.printTurn(n, o, &answer)
	}, a.inspect)
	return strings.TrimSpace(answer.String()), err
}

func (a *App) swarmCommand(args []string) error {
	if len(args) != 1 && len(args) != 3 {
		return errors.New("neon swarm \"Görev\" veya neon swarm \"Görev 1\" \"Görev 2\" \"Görev 3\"")
	}
	if a.cfg.IDs == [slots]string{} {
		return errors.New("önce hesap bağlayın")
	}
	if b, e := a.view(); e != nil || b.Blocked {
		return errors.New("proje otomasyonu kapalı veya ayarlar okunamadı")
	}
	stop := markSession()
	defer stop()
	_ = ensureTray()
	return a.swarm(args, modelAgent, verifyCombined)
}

func (a *App) worktree(parent, label, base string) (string, error) {
	dir := filepath.Join(parent, label)
	_, err := gitText(a.project, "worktree", "add", "--detach", dir, base)
	return dir, err
}

type swarmResult struct {
	patch  []byte
	paths  []string
	answer string
	err    error
}

func collectPatch(dir, base string) ([]byte, []string, error) {
	head, err := gitText(dir, "rev-parse", "HEAD")
	if err != nil || head != base {
		return nil, nil, errors.New("ajan HEAD kaydını değiştirdi")
	}
	files, err := gitCall(dir, nil, "ls-files", "-z", "--others", "--exclude-standard")
	if err != nil {
		return nil, nil, err
	}
	for _, name := range strings.Split(string(files), "\x00") {
		if name == "" {
			continue
		}
		n := strings.ToLower(filepath.Base(name))
		if strings.HasPrefix(n, ".env") || strings.HasSuffix(n, ".key") || strings.HasSuffix(n, ".pem") || strings.HasSuffix(n, ".pfx") || strings.HasSuffix(n, ".p12") || strings.HasSuffix(n, ".exe") || strings.HasSuffix(n, ".dll") || strings.Contains(n, "credentials") {
			return nil, nil, errors.New("hassas veya çalıştırılabilir yeni dosya bulundu")
		}
	}
	if _, err = gitText(dir, "add", "-A", "--", "."); err != nil {
		return nil, nil, err
	}
	raw, err := gitCall(dir, nil, "diff", "--cached", "--no-renames", "--name-only", "-z", base, "--")
	if err != nil {
		return nil, nil, err
	}
	var names []string
	for _, path := range strings.Split(string(raw), "\x00") {
		if path != "" {
			names = append(names, path)
		}
	}
	patch, err := gitCall(dir, nil, "diff", "--cached", "--binary", "--full-index", "--no-ext-diff", "--no-textconv", "--no-renames", base, "--")
	return patch, names, err
}

func (a *App) swarm(tasks []string, agent swarmAgent, check func(string) error) error {
	if repository(a.cwd) == "" {
		return errors.New("swarm için en az bir commit içeren Git projesi gerekli")
	}
	for _, task := range tasks {
		if strings.TrimSpace(task) == "" || len(task) > 6000 {
			return errors.New("geçersiz görev uzunluğu")
		}
	}
	if len(tasks) != 1 && len(tasks) != 3 {
		return errors.New("bir veya üç görev girin")
	}
	id, base, err := a.checkpoint()
	if err != nil {
		return err
	}
	if a.flow != nil {
		id, base, err = a.includePrevious(id, base)
		if err != nil {
			return err
		}
	}
	fmt.Println("  Neon • Checkpoint", id)
	if a.flow != nil {
		if err = a.update(a.flow.id, "Kontrol noktası • "+id, func(t *taskItem) { t.Checkpoint = id; t.Base = base }); err != nil {
			return err
		}
		if err = a.stage("Planlama"); err != nil {
			return err
		}
	}
	// Only Neon-owned, fresh paths are ever passed to worktree remove.
	parent := filepath.Join(a.root, "swarm", runID())
	if rel, e := filepath.Rel(a.project, parent); e == nil && filepath.IsLocal(rel) {
		return errors.New("çalışma alanı proje dışında olmalı")
	}
	if err = os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	var created []string
	success := false
	defer func() {
		if success {
			for _, d := range created {
				if filepath.Dir(d) != parent || canonical(d) != d {
					continue
				}
				gitdir, e := gitText(d, "rev-parse", "--git-common-dir")
				common, x := gitText(a.project, "rev-parse", "--path-format=absolute", "--git-common-dir")
				if e != nil || x != nil || !strings.EqualFold(filepath.Clean(gitdir), filepath.Clean(common)) {
					continue
				}
				if _, e = gitText(a.project, "worktree", "remove", "--force", d); e != nil {
					fmt.Fprintln(os.Stderr, e)
				}
			}
		}
		if e := os.Remove(parent); e != nil {
			fmt.Fprintln(os.Stderr, "  Neon • İnceleme için korunan çalışma alanları:", parent)
		}
	}()
	create := func(label string) (string, error) {
		dir, e := a.worktree(parent, label, base)
		if e == nil {
			created = append(created, dir)
		}
		return dir, e
	}
	combined, err := create("combined")
	if err != nil {
		return err
	}
	if len(tasks) == 1 {
		planner := *a
		planner.cwd = combined
		planner.specialty = "Planlama"
		fmt.Println("  Neon • İş bölümü hazırlanıyor")
		inventory, e := gitText(combined, "-c", "core.quotePath=false", "ls-files")
		if e != nil {
			return e
		}
		answer, e := agent(&planner, "plan", "Hiçbir araç çağırma, komut çalıştırma veya dosya okuma. Dosya adları sağlandı. Yalnızca JSON yanıtla. İsteği aynı başlangıç sürümünden bağımsız uygulanacak tam üç göreve böl. Her görevde ortak arayüzleri ve sahip olduğu dosyaları belirt. Dosyaları çakıştırma. Birinci görev arayüz veya istemciye, ikinci iş mantığı veya sunucuya, üçüncü testlere odaklansın. Arayüz yoksa ilk iki görevi projenin ayrı modüllerine ayır. Sadece tasks dizisini içeren JSON döndür.\nDosya listesi (veri): "+short(inventory, 3800)+"\nİstek: "+tasks[0])
		if e != nil {
			return e
		}
		var plan struct{ Tasks []string }
		if json.Unmarshal([]byte(answer), &plan) != nil || len(plan.Tasks) != 3 {
			return errors.New("üç görevli plan doğrulanamadı")
		}
		original := tasks[0]
		tasks = plan.Tasks
		for _, v := range tasks {
			if strings.TrimSpace(v) == "" || len(v) > 3000 {
				return errors.New("ajan görevi boş veya fazla uzun")
			}
		}
		for i := range tasks {
			tasks[i] = "Ortak hedef: " + original + "\nSenin bölümün: " + tasks[i]
		}
		changed, e := gitText(combined, "status", "--porcelain")
		if e != nil || changed != "" {
			return errors.New("planlama sırasında dosya değişti")
		}
	}
	var dirs [3]string
	for i := range dirs {
		if dirs[i], err = create(fmt.Sprintf("agent-%d", i+1)); err != nil {
			return err
		}
	}
	if err = a.stage("Uzmanlar çalışıyor"); err != nil {
		return err
	}
	var results [3]swarmResult
	var wg sync.WaitGroup
	for i, dir := range dirs {
		worker := *a
		worker.cwd = dir
		worker.specialty = []string{"Arayüz", "İş mantığı", "Test"}[i]
		if a.flow != nil {
			tasks[i] = "Uzmanlık: " + worker.specialty + ". " + tasks[i]
		}
		wg.Go(func() {
			r := &results[i]
			fmt.Fprintf(os.Stderr, "  Neon • Ajan %d başladı\n", i+1)
			r.answer, r.err = agent(&worker, "swarm", "Yalnız bu çalışma kopyasında verilen bölümü uygula. Dosyalar için yalnız read_file, view_file ve yerleşik dosya düzenleme araçlarını kullan. Komut çalıştırma, run_command kullanma. Başka klasöre yazma. Git komutu, ağ, dağıtım, paket indirme veya dış işlem yapma. Sonucu kısaca bildir.\n"+tasks[i])

		})
	}
	wg.Wait()
	// Git for Windows can fail to publish identical objects concurrently
	// from separate worktrees. Keep model execution parallel, then serialize
	// only writes to the shared object store before validating the patches.
	for i, r := range results {
		if r.err != nil {
			return fmt.Errorf("ajan %d: %w", i+1, r.err)
		}
	}
	for i, dir := range dirs {
		release, e := a.guard(checkpointGuard)
		if e != nil {
			return e
		}
		results[i].patch, results[i].paths, results[i].err = collectPatch(dir, base)
		release()
	}
	ownership := map[string]int{}
	for i, r := range results {
		if r.err != nil {
			return fmt.Errorf("ajan %d: %w", i+1, r.err)
		}
		fmt.Printf("\n  Ajan %d • %d dosya\n%s\n", i+1, len(r.paths), r.answer)
		for _, file := range r.paths {
			key := strings.ToLower(filepath.Clean(file))
			if prev := ownership[key]; prev != 0 {
				return fmt.Errorf("dosya çakışması: %q, ajan %d ve %d. Projeye uygulanmadı", file, prev, i+1)
			}
			ownership[key] = i + 1
		}
	}
	if len(ownership) == 0 {
		success = true
		fmt.Println("  Neon • Dosya değişikliği yok.")
		return nil
	}
	for _, r := range results {
		if len(r.patch) > 0 {
			if _, err = gitCall(combined, r.patch, "apply", "--index", "--binary", "-"); err != nil {
				return err
			}
		}
	}
	if a.flow != nil {
		if err = a.update(a.flow.id, "Birleştirme tamamlandı", func(t *taskItem) { t.Workspace = filepath.Base(parent) }); err != nil {
			return err
		}
		patch, names, err := a.quality(combined, base, check)
		if err != nil {
			return err
		}
		if len(patch) == 0 {
			return errors.New("denetim sonrası değişiklik kalmadı")
		}
		if err = a.preparePatch(combined, base, patch, names); err != nil {
			return err
		}
		if err = a.applyVerified(a.flow.id, false); err != nil {
			return err
		}
		success = true
		fmt.Println("  Neon • Uygulandı", len(names), "dosya")
		return nil
	}
	if _, err = gitText(combined, "diff", "--cached", "--check", base); err != nil {
		return err
	}
	patch, err := gitCall(combined, nil, "diff", "--cached", "--binary", "--full-index", "--no-ext-diff", "--no-textconv", base, "--")
	if err != nil {
		return err
	}
	if err = check(combined); err != nil {
		return fmt.Errorf("doğrulama başarısız, projeye uygulanmadı: %w", err)
	}
	if lifetime.Err() != nil {
		return lifetime.Err()
	}
	merge := *a
	merge.cwd = a.project
	finish, e := merge.startJob("merge", "")
	if e != nil {
		return e
	}
	defer finish()
	merge.progress("merging", "")
	for _, r := range results {
		for _, path := range r.paths {
			if e = merge.claimFile(path); e != nil {
				return fmt.Errorf("uygulanamadı %q: %w", path, e)
			}
		}
	}
	unlock, err := a.guard(checkpointGuard)
	if err != nil {
		return err
	}
	defer unlock()
	if _, err = gitText(a.project, "diff", "--no-ext-diff", "--quiet", base, "--"); err != nil {
		return errors.New("proje çalışırken değişti. Sonuçlar ayrı tutuldu")
	}
	if _, err = gitCall(a.project, patch, "apply", "--check", "--binary", "-"); err != nil {
		return err
	}
	if _, err = gitCall(a.project, patch, "apply", "--binary", "-"); err != nil {
		return err
	}
	success = true
	fmt.Printf("  Neon • %d dosya çalışma klasörüne uygulandı.\n", len(ownership))
	return nil
}

func verifyCombined(dir string) error { return runChecks(dir, os.Stdout) }
func runChecks(dir string, out io.Writer) error {
	exists := func(file string) bool { _, e := os.Stat(filepath.Join(dir, file)); return e == nil }
	var commands [][]string
	if exists("go.mod") {
		commands = append(commands, []string{"go", "test", "./..."})
	}
	if exists("Cargo.toml") {
		commands = append(commands, []string{"cargo", "test", "--offline"})
	}
	if exists("pytest.ini") || exists("pyproject.toml") && exists("tests") {
		commands = append(commands, []string{"python", "-m", "pytest", "-q"})
	}
	if exists("package.json") {
		b, e := os.ReadFile(filepath.Join(dir, "package.json"))
		var pkg struct{ Scripts map[string]string }
		if e != nil || json.Unmarshal(b, &pkg) != nil {
			return errors.New("package.json okunamadı")
		}
		if pkg.Scripts["test"] != "" {
			path, e := exec.LookPath("npm.cmd")
			if e != nil {
				return e
			}
			commands = append(commands, []string{"node", filepath.Join(filepath.Dir(path), "node_modules", "npm", "bin", "npm-cli.js"), "test"})
		}
	}
	if len(commands) == 0 {
		fmt.Println("  Neon • Test komutu bulunamadı. Git yaması ve biçim kontrol edildi.")
	}
	for _, argv := range commands {
		fmt.Println("  Neon •", strings.Join(argv, " "))
		ctx, cancel := context.WithTimeout(lifetime, 5*time.Minute)
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "CI=1", "GIT_TERMINAL_PROMPT=0")
		cmd.Stdout, cmd.Stderr = out, out
		e := cmd.Start()
		if e == nil {
			release := trackWorker(ctx, cmd)
			e = cmd.Wait()
			release()
		}
		cancel()
		if e != nil {
			return e
		}
	}
	return nil
}
