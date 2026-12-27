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
		minItems, maxItems := 1, slots
		if a.planAgents >= 1 && a.planAgents <= slots {
			minItems, maxItems = a.planAgents, a.planAgents
		}
		schema := fmt.Sprintf(`{"type":"object","properties":{"tasks":{"type":"array","minItems":%d,"maxItems":%d,"items":{"type":"string"}},"files":{"type":"array","minItems":%d,"maxItems":%d,"items":{"type":"array","items":{"type":"string"}}}},"required":["tasks","files"]}`, minItems, maxItems, minItems, maxItems)
		o.Args = []string{"--sandbox", "--disable-slash-commands", "--json-schema", schema}
	}
	o.Args = append(o.Args, "--print-timeout", "15m")
	var answer bytes.Buffer
	err := a.execute(o, func(n int, o Options) Outcome {
		answer.Reset()
		return a.printTurn(n, o, &answer)
	}, a.inspect)
	return strings.TrimSpace(answer.String()), err
}

func parseAgentFlag(args []string) (int, []string, error) {
	if len(args) == 0 {
		return 0, args, nil
	}
	var raw string
	var rest []string
	switch {
	case args[0] == "--ajan":
		if len(args) < 2 {
			return 0, nil, errors.New("--ajan değeri 1, 2, 3 veya otomatik olmalı")
		}
		raw = args[1]
		rest = args[2:]
	case strings.HasPrefix(args[0], "--ajan="):
		raw = strings.TrimPrefix(args[0], "--ajan=")
		rest = args[1:]
	default:
		return 0, args, nil
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "otomatik", "auto", "0":
		return 0, rest, nil
	case "1":
		return 1, rest, nil
	case "2":
		return 2, rest, nil
	case "3":
		return 3, rest, nil
	default:
		return 0, nil, errors.New("--ajan değeri 1, 2, 3 veya otomatik olmalı")
	}
}

func parseAutoFlags(args []string) (want int, branch bool, rest []string, err error) {
	rest = args
	for len(rest) > 0 {
		switch {
		case rest[0] == "--dal":
			branch = true
			rest = rest[1:]
		case rest[0] == "--ajan", strings.HasPrefix(rest[0], "--ajan="):
			var next []string
			want, next, err = parseAgentFlag(rest)
			if err != nil {
				return 0, false, nil, err
			}
			rest = next
		default:
			return want, branch, rest, nil
		}
	}
	return want, branch, rest, nil
}

func (a *App) swarmCommand(args []string) error {
	want, branch, rest, err := parseAutoFlags(args)
	if err != nil {
		return err
	}
	if len(rest) < 1 || len(rest) > slots {
		return errors.New("neon swarm [--ajan 1|2|3|otomatik] [--dal] \"Görev\" veya 1–3 ayrı görev")
	}
	if want > 0 && len(rest) > 1 {
		return errors.New("--ajan yalnızca tek görevle kullanılır")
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
	c := *a
	c.branchMode = branch
	return c.swarmWithAgents(rest, want, modelAgent, verifyCombined)
}

func (a *App) worktree(parent, label, base string) (string, error) {
	dir := filepath.Join(parent, label)
	_, err := gitText(a.project, "worktree", "add", "--detach", dir, base)
	return dir, err
}

type swarmResult struct {
	patch      []byte
	paths      []string
	answer     string
	durationMs int64
	err        error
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
	want := 0
	if a.flow != nil {
		want = a.flow.agents
	}
	return a.swarmWithAgents(tasks, want, agent, check)
}

func validatePlanScopes(taskCount int, files [][]string) ([][]string, [][]string, error) {
	if len(files) == 0 {
		return nil, nil, nil
	}
	if len(files) != taskCount {
		return nil, nil, errors.New("plan dosya kapsamı görev sayısıyla eşleşmiyor")
	}
	if taskCount == 1 {
		return nil, nil, nil
	}
	norm := make([][]string, taskCount)
	digests := make([][]string, taskCount)
	for i, group := range files {
		if len(group) < 1 || len(group) > 64 {
			return nil, nil, fmt.Errorf("planlayıcı uzman %d için 1–64 arası dosya belirtmeli", i+1)
		}
		seen := map[string]bool{}
		for _, raw := range group {
			p, err := normalizeScopePath(raw)
			if err != nil {
				return nil, nil, err
			}
			if !seen[p] {
				seen[p] = true
				norm[i] = append(norm[i], p)
				digests[i] = append(digests[i], scopeDigest(p))
			}
		}
	}
	for i := range norm {
		for j := i + 1; j < len(norm); j++ {
			for _, p1 := range norm[i] {
				for _, p2 := range norm[j] {
					if scopesOverlap(p1, p2) {
						return nil, nil, fmt.Errorf("planlayıcı çakışan dosya kapsamı verdi: %q ve %q", p1, p2)
					}
				}
			}
		}
	}
	return norm, digests, nil
}

func publishBranch(repo, combined, base, goal, branchID string) (string, error) {
	if !checkpointID.MatchString(branchID) {
		return "", errors.New("geçersiz dal kimliği")
	}
	expected, e1 := gitText(repo, "rev-parse", "--path-format=absolute", "--git-common-dir")
	common, e2 := gitText(combined, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if e1 != nil || e2 != nil || !strings.EqualFold(filepath.Clean(expected), filepath.Clean(common)) {
		return "", errors.New("çalışma alanı bu projeye ait değil")
	}
	head, err := gitText(combined, "rev-parse", "HEAD")
	if err != nil || head != base {
		return "", errors.New("ajan HEAD kaydını değiştirdi")
	}
	parentHead, err := gitText(repo, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return "", err
	}
	tree, err := gitText(combined, "write-tree")
	if err != nil {
		return "", err
	}
	commit, err := gitText(combined, "commit-tree", tree, "-p", parentHead, "-m", "Neon: "+short(goal, 120))
	if err != nil {
		return "", err
	}
	branchName := "neon/" + branchID
	if _, err = gitText(repo, "update-ref", "refs/heads/"+branchName, commit, ""); err != nil {
		return "", err
	}
	return branchName, nil
}

func (a *App) swarmWithAgents(tasks []string, want int, agent swarmAgent, check func(string) error) error {
	if repository(a.cwd) == "" {
		return errors.New("swarm için en az bir commit içeren Git projesi gerekli")
	}
	if want < 0 || want > slots {
		return errors.New("uzman sayısı 1, 2, 3 veya otomatik olmalı")
	}
	if len(tasks) < 1 || len(tasks) > slots {
		return errors.New("bir ile üç arası görev girin")
	}
	if want > 0 && len(tasks) > 1 {
		return errors.New("--ajan yalnızca tek görevle kullanılır")
	}
	tasks = append([]string(nil), tasks...)
	originalGoal := tasks[0]
	branchMode := a.branchMode || (a.flow != nil && a.flow.branch)
	for _, task := range tasks {
		if strings.TrimSpace(task) == "" || len(task) > 6000 {
			return errors.New("geçersiz görev uzunluğu")
		}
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
	var cleanScopes, scopeDigests [][]string
	if len(tasks) == 1 && want != 1 {
		if a.flow != nil {
			if err = a.stage("Planlama"); err != nil {
				return err
			}
		}
		planner := *a
		planner.cwd = combined
		planner.specialty = "Planlama"
		planner.planAgents = want
		fmt.Println("  Neon • İş bölümü hazırlanıyor")
		inventory, e := gitText(combined, "-c", "core.quotePath=false", "ls-files")
		if e != nil {
			return e
		}
		planPrompt := "Hiçbir araç çağırma, komut çalıştırma veya dosya okuma. Dosya adları sağlandı. Yalnızca JSON yanıtla. İsteği aynı başlangıç sürümünden bağımsız uygulanacak "
		if want == 0 {
			planPrompt += "1 ile 3 arası göreve böl. Küçük veya tek dosyalık işlerde 1, orta işlerde 2, arayüz/iş mantığı/test gibi bağımsız katmanlar varsa en fazla 3 görev döndür. "
		} else {
			planPrompt += fmt.Sprintf("tam %d göreve böl. ", want)
		}
		planPrompt += "Her görevde ortak arayüzleri ve sahip olduğu dosyaları belirt. Dosyaları çakıştırma. tasks dizisinin yanında her görevle aynı sırada çakışmayan göreli dosya veya klasör listelerini içeren files dizisi döndür.\nDosya listesi (veri): " + short(inventory, 3800) + "\nİstek: " + tasks[0]
		answer, e := agent(&planner, "plan", planPrompt)
		if e != nil {
			return e
		}
		var plan struct {
			Tasks []string
			Files [][]string
		}
		if json.Unmarshal([]byte(singleDocument(answer)), &plan) != nil || len(plan.Tasks) < 1 || len(plan.Tasks) > slots || (want > 0 && len(plan.Tasks) != want) {
			return errors.New("plan doğrulanamadı")
		}
		cleanScopes, scopeDigests, e = validatePlanScopes(len(plan.Tasks), plan.Files)
		if e != nil {
			return e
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
			if len(cleanScopes) == len(tasks) && len(cleanScopes[i]) > 0 {
				tasks[i] += "\nİzinli dosya kapsamın: " + strings.Join(cleanScopes[i], ", ")
			}
		}
		changed, e := gitText(combined, "status", "--porcelain")
		if e != nil || changed != "" {
			return errors.New("planlama sırasında dosya değişti")
		}
	}
	dirs := make([]string, len(tasks))
	for i := range dirs {
		if dirs[i], err = create(fmt.Sprintf("agent-%d", i+1)); err != nil {
			return err
		}
	}
	specialties := []string{"Arayüz", "İş mantığı", "Test"}
	if len(tasks) == 1 {
		specialties = []string{"Uygulama"}
	} else if len(tasks) == 2 {
		specialties = []string{"Uygulama", "Test"}
	}
	if a.flow != nil {
		if err = a.update(a.flow.id, "", func(t *taskItem) { t.Agents = len(tasks) }); err != nil {
			return err
		}
		stageLabel := "Uzman çalışıyor"
		if len(tasks) > 1 {
			stageLabel = fmt.Sprintf("%d uzman çalışıyor", len(tasks))
		}
		if err = a.stage(stageLabel); err != nil {
			return err
		}
	}
	results := make([]swarmResult, len(tasks))
	var wg sync.WaitGroup
	for i, dir := range dirs {
		worker := *a
		worker.cwd = dir
		worker.specialty = specialties[i]
		if len(scopeDigests) == len(dirs) {
			worker.allowedScope = scopeDigests[i]
		}
		if a.flow != nil {
			tasks[i] = "Uzmanlık: " + worker.specialty + ". " + tasks[i]
		}
		wg.Go(func() {
			r := &results[i]
			started := time.Now()
			fmt.Fprintf(os.Stderr, "  Neon • Ajan %d başladı\n", i+1)
			r.answer, r.err = agent(&worker, "swarm", "Yalnız bu çalışma kopyasında verilen bölümü uygula. Dosyalar için yalnız read_file, view_file ve yerleşik dosya düzenleme araçlarını kullan. Komut çalıştırma, run_command kullanma. Başka klasöre yazma. Git komutu, ağ, dağıtım, paket indirme veya dış işlem yapma. Sonucu kısaca bildir.\n"+tasks[i])
			r.durationMs = time.Since(started).Milliseconds()
		})
	}
	wg.Wait()
	// Git for Windows can fail to publish identical objects concurrently
	// from separate worktrees. Keep model execution parallel, then serialize
	// only writes to the shared object store before validating the patches.
	recordSpecialists := func() {
		if a.flow == nil {
			return
		}
		noMemory := false
		if b, e := a.view(); e == nil {
			noMemory = b.NoMemory
		}
		runs := make([]specialistRun, len(results))
		for i, r := range results {
			summary := ""
			if !noMemory && !hasSecret(r.answer) {
				summary = short(r.answer, 240)
			}
			runs[i] = specialistRun{
				Role:       specialties[i],
				Files:      append([]string(nil), r.paths...),
				Summary:    summary,
				Error:      sanitizeError(r.err),
				DurationMs: r.durationMs,
			}
		}
		_ = a.update(a.flow.id, "", func(t *taskItem) { t.Specialists = runs })
	}
	for i, r := range results {
		if r.err != nil {
			recordSpecialists()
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
	recordSpecialists()
	ownership := map[string]int{}
	for i, r := range results {
		if r.err != nil {
			return fmt.Errorf("ajan %d: %w", i+1, r.err)
		}
		if len(scopeDigests) == len(results) && len(scopeDigests[i]) > 0 {
			for _, p := range r.paths {
				if !matchesScopeDigests(p, scopeDigests[i]) {
					return fmt.Errorf("ajan %d izinli dosya kapsamı dışına çıktı: %q", i+1, p)
				}
			}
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
		if branchMode {
			branchName, err := publishBranch(a.project, combined, base, originalGoal, a.flow.id)
			if err != nil {
				return err
			}
			if err = a.update(a.flow.id, "Dal oluşturuldu • "+branchName, func(t *taskItem) { t.Branch = branchName }); err != nil {
				return err
			}
			success = true
			fmt.Println("  Neon • Dal oluşturuldu", branchName, len(names), "dosya")
			return nil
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
	if branchMode {
		branchName, err := publishBranch(a.project, combined, base, originalGoal, runID())
		if err != nil {
			return err
		}
		success = true
		fmt.Println("  Neon • Dal oluşturuldu:", branchName)
		return nil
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

type checkCmd struct {
	Dir  string
	Argv []string
}

func detectChecks(dir string) ([]checkCmd, error) {
	return detectChecksWithProfile(dir, "test", exec.LookPath)
}

func detectChecksWith(dir string, lookPath func(string) (string, error)) ([]checkCmd, error) {
	return detectChecksWithProfile(dir, "test", lookPath)
}

func nodeScriptArgv(d string, exists func(string) bool, lookPath func(string) (string, error), script string) ([]string, error) {
	runArgs := []string{"test"}
	if script != "test" {
		runArgs = []string{"run", script}
	}
	if exists("pnpm-lock.yaml") {
		if p, err := lookPath("pnpm.cmd"); err == nil {
			return append([]string{p}, runArgs...), nil
		}
	}
	if exists("yarn.lock") {
		if y, err := lookPath("yarn.cmd"); err == nil {
			return append([]string{y}, runArgs...), nil
		}
	}
	path, e := lookPath("npm.cmd")
	if e != nil {
		return nil, e
	}
	return append([]string{"node", filepath.Join(filepath.Dir(path), "node_modules", "npm", "bin", "npm-cli.js")}, runArgs...), nil
}

func detectChecksWithProfile(dir, profile string, lookPath func(string) (string, error)) ([]checkCmd, error) {
	strict := strings.EqualFold(profile, "siki") || strings.EqualFold(profile, "strict")
	var commands []checkCmd
	candidates := []string{".", "panel", "web", "frontend", "backend", "api", "client", "server"}
	rootCanon := canonical(dir)
	for _, sub := range candidates {
		d := dir
		if sub != "." {
			d = filepath.Join(dir, sub)
			info, err := os.Lstat(d)
			if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				continue
			}
			if !strings.EqualFold(canonical(d), filepath.Join(rootCanon, sub)) {
				continue
			}
		}
		exists := func(file string) bool { _, e := os.Stat(filepath.Join(d, file)); return e == nil }
		if exists("go.mod") {
			if strict {
				commands = append(commands, checkCmd{Dir: d, Argv: []string{"go", "vet", "./..."}})
			}
			commands = append(commands, checkCmd{Dir: d, Argv: []string{"go", "test", "./..."}})
		}
		if exists("Cargo.toml") {
			if strict {
				commands = append(commands, checkCmd{Dir: d, Argv: []string{"cargo", "clippy", "--offline", "--all-targets"}})
			}
			commands = append(commands, checkCmd{Dir: d, Argv: []string{"cargo", "test", "--offline"}})
		}
		if exists("pytest.ini") || (exists("pyproject.toml") && exists("tests")) {
			commands = append(commands, checkCmd{Dir: d, Argv: []string{"python", "-m", "pytest", "-q"}})
		} else if exists("setup.py") && exists("tests") {
			commands = append(commands, checkCmd{Dir: d, Argv: []string{"python", "-m", "unittest", "discover", "-s", "tests"}})
		}
		if entries, err := os.ReadDir(d); err == nil {
			for _, e := range entries {
				if e.IsDir() {
					continue
				}
				ext := strings.ToLower(filepath.Ext(e.Name()))
				if ext == ".sln" || ext == ".csproj" {
					commands = append(commands, checkCmd{Dir: d, Argv: []string{"dotnet", "test", "--nologo"}})
					break
				}
			}
		}
		if exists("package.json") {
			b, e := os.ReadFile(filepath.Join(d, "package.json"))
			var pkg struct{ Scripts map[string]string }
			if e != nil || json.Unmarshal(b, &pkg) != nil {
				return nil, errors.New("package.json okunamadı")
			}
			var wanted []string
			if strict {
				if pkg.Scripts["typecheck"] != "" {
					wanted = append(wanted, "typecheck")
				}
				if pkg.Scripts["lint"] != "" {
					wanted = append(wanted, "lint")
				}
			}
			if pkg.Scripts["test"] != "" {
				wanted = append(wanted, "test")
			}
			for _, sc := range wanted {
				argv, err := nodeScriptArgv(d, exists, lookPath, sc)
				if err != nil {
					return nil, err
				}
				commands = append(commands, checkCmd{Dir: d, Argv: argv})
			}
		}
	}
	return commands, nil
}

func verifyCombined(dir string) error { return runChecks(dir, os.Stdout) }
func runChecks(dir string, out io.Writer) error {
	return runChecksFor(dir, "test", out)
}
func runChecksFor(dir, profile string, out io.Writer) error {
	commands, err := detectChecksWithProfile(dir, profile, exec.LookPath)
	if err != nil {
		return err
	}
	if len(commands) == 0 {
		fmt.Println("  Neon • Test komutu bulunamadı. Git yaması ve biçim kontrol edildi.")
	}
	for _, chk := range commands {
		fmt.Println("  Neon •", strings.Join(chk.Argv, " "))
		ctx, cancel := context.WithTimeout(lifetime, 5*time.Minute)
		cmd := exec.CommandContext(ctx, chk.Argv[0], chk.Argv[1:]...)
		cmd.Dir = chk.Dir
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
