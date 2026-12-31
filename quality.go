package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const reviewSchema = `{"type":"object","properties":{"approved":{"type":"boolean"},"report":{"type":"string"}},"required":["approved","report"]}`

type verdict struct {
	Approved json.RawMessage
	Report   string
}

func chooseModel(list, task string) string {
	return chooseModelTier(list, task, "")
}
func chooseModelTier(list, task, tier string) string {
	return modelChoice(list, task, tier, projectMap{}).Model
}
func (a *App) selectModel(task string) string {
	return a.selectModelFor(task, "")
}
func (a *App) selectModelFor(task, tier string) string {
	advice := a.recommendModel(task, tier)
	if advice.Model == "" {
		fmt.Fprintln(os.Stderr, "  Neon • Model listesi yok, CLI varsayılanı kullanılacak.")
	}
	return advice.Model
}

func splitOversizedDiff(header, body []byte, limit int) [][]byte {
	var out [][]byte
	useHeader := len(header) > 0 && len(header) < limit/2
	budget := limit
	if useHeader {
		budget = limit - len(header)
	}
	for len(body) > 0 {
		n := min(len(body), budget)
		if n < len(body) {
			if split := bytes.LastIndexByte(body[:n], '\n'); split > budget/2 {
				n = split + 1
			} else if split >= 0 {
				n = split + 1
			} else {
				for n > 0 && !utf8.RuneStart(body[n]) {
					n--
				}
			}
		}
		if n == 0 {
			break
		}
		piece := body[:n]
		if useHeader {
			merged := make([]byte, 0, len(header)+len(piece))
			merged = append(merged, header...)
			merged = append(merged, piece...)
			piece = merged
		}
		out = append(out, piece)
		body = body[n:]
	}
	return out
}

func splitAtMarker(src []byte, marker []byte) [][]byte {
	var parts [][]byte
	for len(src) > 0 {
		idx := bytes.Index(src, marker)
		if idx < 0 {
			parts = append(parts, src)
			break
		}
		parts = append(parts, src[:idx+1])
		src = src[idx+1:]
	}
	return parts
}

func splitDiffChunks(diff []byte, limit int) [][]byte {
	if limit <= 0 || len(diff) <= limit {
		return [][]byte{diff}
	}
	files := splitAtMarker(diff, []byte("\ndiff --git "))
	var chunks [][]byte
	var current []byte
	flush := func() {
		if len(current) > 0 {
			chunks = append(chunks, current)
			current = nil
		}
	}
	for _, section := range files {
		if len(section) <= limit {
			if len(current) > 0 && len(current)+len(section) > limit {
				flush()
			}
			current = append(current, section...)
			continue
		}
		flush()
		firstHunk := bytes.Index(section, []byte("\n@@ "))
		if firstHunk >= 0 && firstHunk+1 < limit/2 {
			header := section[:firstHunk+1]
			hunks := splitAtMarker(section[firstHunk+1:], []byte("\n@@ "))
			var hunkChunk []byte
			flushHunk := func() {
				if len(hunkChunk) > 0 {
					chunks = append(chunks, hunkChunk)
					hunkChunk = nil
				}
			}
			for _, hunk := range hunks {
				if len(header)+len(hunk) > limit {
					flushHunk()
					chunks = append(chunks, splitOversizedDiff(header, hunk, limit)...)
					continue
				}
				if len(hunkChunk) == 0 {
					hunkChunk = append(hunkChunk, header...)
					hunkChunk = append(hunkChunk, hunk...)
				} else if len(hunkChunk)+len(hunk) <= limit {
					hunkChunk = append(hunkChunk, hunk...)
				} else {
					flushHunk()
					hunkChunk = append(hunkChunk, header...)
					hunkChunk = append(hunkChunk, hunk...)
				}
			}
			flushHunk()
			continue
		}
		chunks = append(chunks, splitOversizedDiff(nil, section, limit)...)
	}
	flush()
	return chunks
}

func (a *App) reviewChunk(dir, goal string, diff []byte, agent swarmAgent) (bool, string, error) {
	// Give the reviewer only the goal and the diff. Do not run it in a
	// specialist tree, where project instructions can bias the verdict.
	isolated, err := os.MkdirTemp(a.root, "review-")
	if err != nil {
		return false, "", err
	}
	defer a.trackPreviewOutput(isolated)
	defer os.RemoveAll(isolated)
	reviewer := *a
	reviewer.cwd = isolated
	reviewer.allowedScope = nil
	reviewer.specialty = "Bağımsız inceleme"
	// An unreadable reply is no verdict. Ask again within the call budget
	// before finished and tested work is given up.
	prompt := reviewPrompt(goal, diff)
	const refused = "Denetçi yamayı gerekçe yazmadan reddetti. Yamayı hedefle karşılaştırıp eksikleri giderin."
	var why error
	rejected := false
	for try := 1; try <= verdictTries; try++ {
		text := prompt
		if rejected {
			text += "\n\nÖnceki yanıtında bu yamayı reddettin ama gerekçe yazmadın. Ret gerekçesini report alanına yaz, yalnız tek bir JSON nesnesi döndür."
		} else if why != nil {
			text += "\n\nÖnceki yanıtın okunamadı: " + why.Error() + ". Kararını yeniden ver, yalnız tek bir JSON nesnesi döndür."
		}
		if why != nil {
			_ = a.stage(fmt.Sprintf("İnceleme yanıtı yeniden isteniyor %d/%d", try, verdictTries))
		}
		reply, e := reviewer.invokeAgent(agent, "review", text)
		if e != nil {
			if why != nil {
				return false, "", fmt.Errorf("%s. Yeniden istenemedi: %w", why, e)
			}
			return false, "", e
		}
		ok, report, e := parseVerdict(reply)
		if e == nil && ok && rejected {
			// Asking for the reason must not turn a "no" into a "yes".
			return false, refused, nil
		}
		if e == nil {
			return ok, report, nil
		}
		why = e
		rejected = rejected || errors.Is(e, errNoReason)
	}
	if rejected {
		return false, refused, nil
	}
	return false, "", fmt.Errorf("%w. %d deneme yapıldı", why, verdictTries)
}

func (a *App) review(dir, goal string, diff []byte, agent swarmAgent) (bool, string, error) {
	if len(diff) > 144000 {
		return false, "", errors.New("yama 144 KB inceleme sınırını aşıyor. Daha küçük görevlere bölün")
	}
	if !utf8.Valid(diff) {
		return false, "", errors.New("UTF-8 yama gerekli")
	}
	chunks := reviewChunks(goal, diff)
	if len(chunks) == 1 {
		return a.reviewChunk(dir, goal, chunks[0], agent)
	}
	var summary []string
	progress, err := a.beginReview(goal, diff, len(chunks))
	if err != nil {
		return false, "", err
	}
	for i, chunk := range chunks {
		if progress != nil && i < len(progress.Reports) {
			if progress.Reports[i] != "" {
				summary = append(summary, progress.Reports[i])
			}
			continue
		}
		chunkGoal := fmt.Sprintf("Büyük yamanın yalnız %d/%d bölümünü değerlendir. %s", i+1, len(chunks), goal)
		ok, report, e := a.reviewChunk(dir, chunkGoal, chunk, agent)
		if e != nil || !ok {
			return false, report, e
		}
		if i+1 < len(chunks) {
			if err := a.saveApproval(progress, report); err != nil {
				return false, "", err
			}
		}
		summary = append(summary, report)
	}
	return true, short(strings.Join(summary, " • "), 1200), nil
}

type taskPatchView struct {
	Patch     string
	Files     []string
	Truncated bool
	Draft     string // why the patch is not verified
}

func sanitizePatchText(raw []byte, maxBytes int) (string, bool) {
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	var b strings.Builder
	skipBinary := false
	for i, line := range lines {
		if strings.HasPrefix(line, "diff --git ") {
			skipBinary = false
		}
		if skipBinary {
			continue
		}
		if line == "GIT binary patch" {
			b.WriteString("(ikili dosya değişikliği)\n")
			skipBinary = true
			continue
		}
		for _, r := range line {
			if (r < 32 && r != '\t') || r == 127 {
				continue
			}
			b.WriteRune(r)
		}
		if i < len(lines)-1 {
			b.WriteByte('\n')
		}
	}
	cleaned := b.String()
	if maxBytes <= 0 || len(cleaned) <= maxBytes {
		return cleaned, false
	}
	cut := maxBytes
	if split := strings.LastIndexByte(cleaned[:cut], '\n'); split > maxBytes/2 {
		cut = split + 1
	} else {
		for cut > 0 && !utf8.RuneStart(cleaned[cut]) {
			cut--
		}
	}
	return cleaned[:cut], true
}

type taskPatch struct {
	raw   []byte
	files []string
	// The stored patch can also be read by file or saved. The merged work of
	// an unfinished job cannot.
	stored bool
	limit  int
	draft  string // why the patch counts as unverified
}

func (a *App) taskDiff(id string) (taskPatchView, error) {
	p, e := a.findPatch(id)
	if e != nil {
		return taskPatchView{}, e
	}
	patch, truncated := sanitizePatchText(p.raw, p.limit)
	return taskPatchView{Patch: patch, Files: p.files, Truncated: truncated, Draft: p.draft}, nil
}

func (a *App) findPatch(id string) (taskPatch, error) {
	if !checkpointID.MatchString(id) {
		return taskPatch{}, errors.New("geçersiz görev kimliği")
	}
	b, e := a.view()
	if e != nil {
		return taskPatch{}, e
	}
	t := b.find(id)
	if t == nil {
		return taskPatch{}, errors.New("görev bulunamadı")
	}
	// Show the same patch that neon_apply and neon_revise would use.
	if v, reason, e := a.jobPatch(t); e == nil {
		limit := 96000
		if reason != "" || t.Delegate != nil && t.Delegate.PatchOnly {
			limit = 144000
		}
		return taskPatch{raw: v.Patch, files: v.Files, stored: true, limit: limit, draft: reason}, nil
	}
	if checkpointID.MatchString(t.Workspace) && t.Base != "" {
		dir := filepath.Join(a.root, "swarm", t.Workspace, "combined")
		if unredirected(dir) {
			expected, e1 := gitText(a.project, "rev-parse", "--path-format=absolute", "--git-common-dir")
			common, e2 := gitText(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
			if e1 == nil && e2 == nil && sameLocalPath(expected, common) && sameLocalPath(repository(dir), dir) && !sameLocalPath(dir, a.project) {
				if raw, x := reviewInput(dir, t.Base); x == nil && len(raw) > 0 {
					return taskPatch{raw: raw, files: t.Files, limit: 96000, draft: "bu fark çalışma alanından okundu, denetimleri geçmiş kayıtlı yama değil"}, nil
				}
			}
		}
	}
	return taskPatch{}, errors.New("bu görev için kayıtlı yama bulunamadı")
}

var errNoReason = errors.New("denetçi yamayı gerekçe yazmadan reddetti")

// Find a rejection inside other text. An approval must be clean JSON, but a
// "no" must not get lost. Mixed decisions are no verdict.
func looseRejection(reply string) (string, bool) {
	report, found := "", false
	for tries := 0; tries < 200; tries++ {
		at := strings.IndexByte(reply, '{')
		if at < 0 {
			break
		}
		reply = reply[at:]
		var v map[string]json.RawMessage
		d := json.NewDecoder(strings.NewReader(reply))
		if d.Decode(&v) != nil || v["approved"] == nil {
			reply = reply[1:]
			continue
		}
		if s := string(v["approved"]); s != "false" && s != `"false"` {
			return "", false
		}
		found = true
		var text string
		if json.Unmarshal(v["report"], &text) == nil && report == "" {
			report = strings.TrimSpace(text)
		}
		reply = reply[d.InputOffset():]
	}
	return report, found
}

func parseVerdict(reply string) (bool, string, error) {
	var v verdict
	if json.Unmarshal([]byte(cleanJSON(reply)), &v) != nil || strings.TrimSpace(v.Report) == "" {
		if report, found := looseRejection(reply); found {
			if report == "" {
				return false, "", errNoReason
			}
			return false, short(report, 1200), nil
		}
		return false, "", fmt.Errorf("denetçi geçerli JSON raporu vermedi (%d bayt)", len(reply))
	}
	// Some CLI builds encode the finish tool's boolean arguments as strings.
	switch string(v.Approved) {
	case "true", `"true"`:
		return true, short(v.Report, 1200), nil
	case "false", `"false"`:
		return false, short(v.Report, 1200), nil
	default:
		return false, "", errors.New("denetçi kararı eksik veya geçersiz")
	}
}
func reviewInput(dir, base string) ([]byte, error) {
	d, e := gitCall(dir, nil, "diff", "--no-ext-diff", "--no-textconv", base, "--")
	if e != nil {
		return nil, e
	}
	if bytes.Contains(d, []byte("Binary files ")) || !utf8.Valid(d) {
		return nil, errors.New("ikili değişiklik incelenemedi")
	}
	if len(d) > 0 {
		paths, x := gitCall(dir, nil, "diff", "--no-renames", "--name-only", "-z", base, "--")
		if x != nil {
			return nil, x
		}
		for _, p := range strings.Split(string(paths), "\x00") {
			if p != "" && sensitive(p) {
				return nil, errors.New("korumalı dosya değişikliğini incelemeden çıkarın")
			}
		}
	}
	return d, e
}
func (a *App) inspectChanges() error {
	d, e := reviewInput(a.project, "HEAD")
	if e != nil {
		return e
	}
	if len(d) == 0 {
		return errors.New("izlenen değişiklik yok")
	}
	ok, report, e := a.review(a.project, "Mevcut yerel değişiklikleri denetle", d, modelAgent)
	if e != nil {
		return e
	}
	fmt.Println(report)
	if !ok {
		return errors.New("denetçi düzeltme istedi")
	}
	return nil
}

type tailLog []byte

func (l *tailLog) Write(p []byte) (int, error) {
	*l = append(*l, p...)
	if len(*l) > 3500 {
		*l = (*l)[len(*l)-3500:]
	}
	return len(p), nil
}
func verifyWithLogFor(profile string) func(string) error {
	return func(dir string) error {
		var tail tailLog
		e := runChecksFor(dir, profile, io.MultiWriter(os.Stdout, &tail))
		if e != nil {
			return fmt.Errorf("%w %s", e, string(tail))
		}
		return nil
	}
}
func verifyWithLog(dir string) error {
	return verifyWithLogFor("test")(dir)
}
func (a *App) quality(dir, base string, check func(string) error) ([]byte, []string, error) {
	b, e := a.view()
	if e != nil {
		return nil, nil, e
	}
	t := b.find(a.flow.id)
	if t == nil {
		return nil, nil, errors.New("görev kaydı yok")
	}
	// Read the user's checks from the original project, never from generated code.
	flowPlan, e := readPageFlow(a.project)
	if e != nil {
		return nil, nil, e
	}
	if e = dropModuleLinks(dir); e != nil {
		return nil, nil, e
	}
	visual := staticRoot(dir)
	seen := map[[sha256.Size]byte]int{}
	var lastIssue string
	limit := b.repairLimit()
	quick := a.delegated() && a.flow.delegation.Quick
	if quick {
		limit = min(limit, 1)
	}
	var history []string
	for round := 0; round <= limit; round++ {
		if e = a.stage(fmt.Sprintf("Doğrulama %d/%d", round+1, limit+1)); e != nil {
			return nil, nil, e
		}
		patch, names, err := collectPatch(dir, base)
		if err != nil {
			return nil, nil, err
		}
		badFormat, tidied, err := tidyFormat(dir, base)
		if err == nil && tidied {
			patch, names, err = collectPatch(dir, base)
		}
		if err != nil {
			return nil, nil, err
		}
		switch {
		case len(patch) > 16<<20:
			return nil, nil, errors.New("yama 16 MB sınırını aşıyor")
		case len(patch) == 0 && lastIssue != "":
			return nil, nil, fmt.Errorf("düzeltme değişikliği tümüyle geri aldı, teslim edilecek bir şey kalmadı. Görev ile testler çelişiyor olabilir. Son sorun: %s", short(lastIssue, 500))
		case len(patch) == 0:
			return nil, nil, errors.New("teslim edilecek değişiklik yok")
		}
		for _, p := range names {
			if flowPlan != nil && strings.EqualFold(filepath.Clean(p), pageFlowFile) {
				return nil, nil, errors.New("mevcut " + pageFlowFile + " denetimi görev içinde değiştirilemez")
			}
			if !filepath.IsLocal(p) || sensitive(p) {
				return nil, nil, errors.New("korunan dosya değiştirildi")
			}
		}
		key := sha256.Sum256(patch)
		if previous, ok := seen[key]; ok {
			_ = a.stage("Düzeltme durdu • yama tekrarlandı")
			return nil, nil, fmt.Errorf("düzeltmede ilerleme yok. %d. turdaki yama tekrarlandı. Son sorun: %s", previous, short(lastIssue, 500))
		}
		seen[key] = round + 1
		a.flow.qualityKey = reviewKey(projectHash(a.project), t.ID, t.Task, t.Workspace, t.Base, t.StartHead, a.flow.model, b.CheckProfile, b.NoVisual, flowPlan, key)
		issue, kind := "", "Biçim"
		if len(badFormat) > 0 {
			err = errors.New(strings.Join(badFormat[:min(20, len(badFormat))], "\n"))
		} else {
			kind = "Test"
			err = check(dir)
			if errors.Is(err, errCheckSetup) {
				// No repair can fix the test environment.
				return nil, nil, err
			}
		}
		if lifetime.Err() != nil {
			return nil, nil, lifetime.Err()
		}
		if err != nil {
			issue = kind + " hatası: " + err.Error()
			_ = a.stage("Test başarısız")
		} else {
			label := "Test ve biçim kontrolü tamamlandı"
			if a.delegated() {
				switch a.flow.checkState {
				case "env_error":
					label = "Biçim uygun • Test ortamı eksik"
				case "not_found":
					label = "Biçim uygun • Çalışan test yok"
				case "skipped":
					label = "Biçim uygun • Test çalıştırılmadı"
				case "checked":
					label = "Derleme ve biçim uygun • Test çalışmadı"
				case "timeout":
					label = "Biçim uygun • Test süresi doldu"
				case "failed_before":
					label = "Biçim uygun • Başarısız testler önceden de vardı"
				}
			}
			if err = a.stage(label); err != nil {
				return nil, nil, err
			}
			if flowPlan != nil {
				kind = "Tarayıcı"
				issue, err = a.verifyPageFlow(dir, flowPlan)
				if err != nil {
					return nil, nil, err
				}
			}
			if issue == "" && !quick && !b.NoVisual && (visual != "" || staticRoot(dir) != "") {
				if err = a.stage("Görsel inceleme"); err != nil {
					return nil, nil, err
				}
				kind = "Görsel"
				issue, err = a.visualCheck(dir)
				if err != nil {
					return nil, nil, err
				}
			}
			if issue == "" {
				if !quick {
					if err = a.stage("Bağımsız kod incelemesi"); err != nil {
						return nil, nil, err
					}
				}
				if a.delegated() {
					after, paths, err := collectPatch(dir, base)
					if err != nil || !bytes.Equal(after, patch) || !slices.Equal(paths, names) {
						return nil, nil, errors.New("test sırasında yama değişti, inceleme çağrısı yapılmadı")
					}
				}
				approved, report := true, ""
				// Without a reviewer the caller reads the diff, so it still
				// has to be readable text.
				d, x := reviewInput(dir, base)
				if x != nil {
					return nil, nil, x
				}
				if !quick {
					if approved, report, x = a.review(dir, t.Task, d, a.flow.agent); x != nil {
						return nil, nil, x
					}
				}
				if approved {
					if latest, err := readPageFlow(a.project); err != nil || reviewKey(latest) != reviewKey(flowPlan) {
						return nil, nil, errors.New(pageFlowFile + " doğrulama sırasında değişti. Yeniden doğrulayın")
					}
					verified, paths, x := collectPatch(dir, base)
					if x != nil || !bytes.Equal(verified, patch) || !slices.Equal(paths, names) {
						return nil, nil, errors.New("test veya inceleme sırasında yama değişti")
					}
					if b.NoMemory || hasSecret(report) {
						report = ""
					}
					if x = a.update(t.ID, "Denetim geçti", func(item *taskItem) {
						item.Summary = report
						item.Review = nil
						item.ScreenChecks = nil
						if !quick {
							item.ReviewChunks = len(reviewChunks(t.Task, d))
						}
						item.ApprovedChunks = item.ReviewChunks
					}); x != nil {
						return nil, nil, x
					}
					return patch, names, nil
				}
				kind = "İnceleme"
				issue = report
			}
		}
		issue = safeDiagnostic(issue)
		lastIssue = issue
		if round == limit {
			return nil, nil, fmt.Errorf("düzeltme sınırı %d, sorun sürüyor: %s", limit, issue)
		}
		if err = a.repair(dir, t, kind, issue, history, limit); err != nil {
			return nil, nil, err
		}
		history = append(history, fmt.Sprintf("%d. tur (%s): %s", round+1, kind, short(issue, 220)))
	}
	return nil, nil, errors.New("doğrulama kesildi")
}
func sensitive(p string) bool {
	n := strings.ToLower(filepath.Base(p))
	if strings.HasPrefix(n, ".env") || strings.Contains(n, "credentials") {
		return true
	}
	for _, ext := range []string{".key", ".pem", ".pfx", ".p12", ".exe", ".dll"} {
		if strings.HasSuffix(n, ext) {
			return true
		}
	}
	return false
}

// Persist a verified, reversible transaction before touching the real project.
type verifiedPatch struct {
	Patch      []byte
	Base, Head string
	Files      []string
	After      []string
	Before     map[string][]byte
}

func (a *App) patchFile(id string) string {
	return filepath.Join(a.root, "transactions", projectHash(a.boardProject()), id+".bin")
}
func (a *App) preparePatch(dir, base string, patch []byte, names []string) error {
	if e := a.checkAllowedFiles(names); e != nil {
		return e
	}
	if a.delegated() {
		// A cancel during the last check must still prevent the branch.
		b, e := a.view()
		if e != nil {
			return e
		}
		t := b.find(a.flow.id)
		if t == nil || t.Delegate == nil {
			return errors.New("yetkili devir kaydı yok")
		}
		if e = t.Delegate.allowed(&b); e != nil {
			return e
		}
	}
	at := "HEAD"
	if a.delegated() && a.flow.branch && a.flow.head != "" {
		at = a.flow.head
	}
	head, e := gitText(a.project, "rev-parse", "--verify", "--end-of-options", at+"^{commit}")
	if e != nil {
		return e
	}
	if a.flow.head != "" && head != a.flow.head {
		return errors.New("Git HEAD değişti, işlem durduruldu")
	}
	v := verifiedPatch{Patch: patch, Base: base, Head: head, Files: names, Before: map[string][]byte{}}
	beforeSize := 0
	for _, p := range names {
		path := filepath.Join(a.project, p)
		if a.flow.branch {
			// A branch leaves the working files alone. Nothing to restore.
		} else if st, x := os.Lstat(path); x == nil {
			if !st.Mode().IsRegular() || !unredirected(path) || st.Size() > 32<<20 {
				return errors.New("geri alma için güvenli dosya sınırı aşıldı")
			}
			raw, x := os.ReadFile(path)
			if x != nil {
				return x
			}
			beforeSize += len(raw)
			if beforeSize > 48<<20 {
				return errors.New("geri alma kaydı 48 MB sınırını aşıyor")
			}
			v.Before[p] = raw
		} else if !errors.Is(x, os.ErrNotExist) {
			return x
		}
		row, e := gitText(dir, "--literal-pathspecs", "ls-files", "--stage", "--", p)
		if e != nil {
			return e
		}
		hash := ""
		if row != "" {
			f := strings.Fields(row)
			if len(f) < 3 || !slices.Contains([]string{"100644", "100755"}, f[0]) {
				return errors.New("desteklenmeyen dosya türü")
			}
			hash = f[1]
		}
		v.After = append(v.After, hash)
	}
	if e = savePrivate(a.patchFile(a.flow.id), v); e != nil {
		return e
	}
	return a.update(a.flow.id, "Yama hazır", func(t *taskItem) { t.Files = names; t.Phase = "Uygulama"; a.dropDraft(t) })
}
func (a *App) matchesResult(v verifiedPatch) bool {
	for i, p := range v.Files {
		path := filepath.Join(a.project, p)
		st, e := os.Lstat(path)
		if v.After[i] == "" && errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil || !st.Mode().IsRegular() {
			return false
		}
		got, e := gitText(a.project, "hash-object", "--", p)
		if e != nil || got != v.After[i] {
			return false
		}
	}
	return true
}
func (a *App) applyVerified(id string, reverse bool) error {
	if !checkpointID.MatchString(id) {
		return errors.New("geçersiz görev kimliği")
	}
	var v verifiedPatch
	if e := loadPrivate(a.patchFile(id), &v); e != nil || len(v.Patch) == 0 || len(v.Files) != len(v.After) {
		return errors.New("doğrulanmış yama bulunamadı")
	}
	merge := *a
	merge.cwd = a.project
	end, e := merge.startJob("merge", "")
	if e != nil {
		return e
	}
	defer end()
	merge.progress("merging", "")
	for _, p := range v.Files {
		if e = merge.claimFile(p); e != nil {
			return e
		}
	}
	unlock, e := a.guard(checkpointGuard)
	if e != nil {
		return e
	}
	defer unlock()
	if lifetime.Err() != nil {
		return lifetime.Err()
	}
	head, e := gitText(a.project, "rev-parse", "HEAD")
	if e != nil || head != v.Head {
		return errors.New("Git HEAD değişti, işlem durduruldu")
	}
	args := []string{"apply", "--binary", "--whitespace=nowarn"}
	if reverse {
		if !a.matchesResult(v) {
			return errors.New("sonradan değiştirilen dosyalar korundu")
		}
		args = append(args, "--reverse")
	} else {
		if a.flow == nil && a.matchesResult(v) {
			return nil
		}
		if e = a.verifyBase(v.Base); e != nil {
			return errors.New("proje değişti, sonuç ayrı tutuldu")
		}
	}
	if _, e = gitCall(a.project, v.Patch, append(args, "--check", "-")...); e != nil {
		return e
	}
	_, e = gitCall(a.project, v.Patch, append(args, "-")...)
	if e == nil && reverse {
		// Git for Windows may normalize LF to CRLF on reverse apply. Restore
		// original bytes only when no other content differs.
		for p, raw := range v.Before {
			path := filepath.Join(a.project, p)
			current, x := os.ReadFile(path)
			if x != nil {
				return x
			}
			if bytes.Equal(current, raw) {
				continue
			}
			lf := func(b []byte) []byte { return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")) }
			if !bytes.Equal(lf(current), lf(raw)) {
				return errors.New("dosya içeriği farklı, otomatik satır sonu düzeltmesi durdu")
			}
			if x = writeTempAndRename(path, raw, false); x != nil {
				return x
			}
		}
	}
	return e
}
func (a *App) undo(id string) error {
	releaseQueue, lockErr := a.lockQueue()
	if lockErr != nil {
		return lockErr
	}
	defer releaseQueue()
	b, e := a.view()
	if e != nil {
		return e
	}
	t := b.find(id)
	if t == nil || t.Phase != "tamamlandı" || t.Owner != "" {
		return errors.New("tamamlanmış görev gerekli")
	}
	if t.Branch != "" || t.BranchOnly {
		return errors.New("dal modundaki görev çalışma ağacını değiştirmediği için geri alınamaz")
	}
	if e = a.applyVerified(id, true); e != nil {
		return e
	}
	return a.update(id, "Geri alındı", func(t *taskItem) { t.Phase = "geri alındı" })
}
func (a *App) restoreRun(id string) error {
	releaseQueue, lockErr := a.lockTask(id)
	if lockErr != nil {
		return lockErr
	}
	defer releaseQueue()
	b, e := a.view()
	if e != nil {
		return e
	}
	t := b.find(id)
	if t == nil || t.Phase != "kesildi" || t.Owner != "" || b.Blocked {
		return errors.New("kurtarılabilir görev yok")
	}
	if e = a.checkBatchTask(&b, *t); e != nil {
		return e
	}
	if !checkpointID.MatchString(id) {
		return errors.New("geçersiz kimlik")
	}
	if t.StartHead != "" && len(t.Files) == 0 {
		return errors.New("geçerli yama hazırlanmadı. neon kuyruk surdur komutunu kullanın")
	}
	if _, e = os.Stat(a.patchFile(id)); errors.Is(e, os.ErrNotExist) {
		return fmt.Errorf("doğrulama tamamlanmamış, otomatik tekrar yapılmadı. Çalışma alanlarını inceleyin: %s", filepath.Join(a.root, "swarm"))
	}
	// Prevent a concurrent cancellation between checking the batch
	// snapshot and publishing an already verified transaction.
	if a.nightMatch != nil {
		worker := *a
		end, err := worker.startJob("auto", "")
		if err != nil {
			return err
		}
		defer end()
		if err = a.alter(func(current *board) error {
			x := current.find(id)
			if x == nil || x.Owner != "" || x.Phase != "kesildi" {
				return errors.New("görevin durumu değişti")
			}
			if e := a.checkBatchTask(current, *x); e != nil {
				return e
			}
			x.Owner = worker.job.Key
			return nil
		}); err != nil {
			return err
		}
	}
	if e = a.deliverVerified(id, t.BranchOnly); e != nil {
		if a.nightMatch != nil {
			return errors.Join(e, a.update(id, "", func(x *taskItem) { x.Owner = "" }))
		}
		return e
	}
	return a.update(id, "Kesintiden kurtarıldı", func(t *taskItem) {
		t.Phase = "tamamlandı"
		t.Owner = ""
		t.Error = ""
		t.Finished = time.Now().UnixMilli()
	})
}

// Re-run only the quality gates on an existing merged workspace. No plan,
// original worker prompt or third-party operation is replayed.
func (a *App) recheck(id, workspace string, agent swarmAgent, check func(string) error) error {
	return a.checkMerged(id, workspace, agent, check, false)
}
func (a *App) checkMerged(id, workspace string, agent swarmAgent, check func(string) error, reuse bool) error {
	releaseQueue, lockErr := a.lockTask(id)
	if lockErr != nil {
		return lockErr
	}
	defer releaseQueue()
	b, e := a.view()
	if e != nil {
		return e
	}
	if check == nil {
		check = verifyWithLogFor(b.CheckProfile)
	}
	t := b.find(id)
	if !checkpointID.MatchString(id) || t == nil || b.Blocked || t.Owner != "" || (t.Phase != "başarısız" && t.Phase != "kesildi") {
		return errors.New("durdurulmuş bir görev gerekiyor")
	}
	if e = a.checkBatchTask(&b, *t); e != nil {
		return e
	}
	if e = budgetError(t, &b); e != nil {
		return e
	}
	if workspace == "" {
		workspace = t.Workspace
	}
	if t.WorkersPending || !checkpointID.MatchString(workspace) || workspace != t.Workspace {
		return errors.New("birleşik çalışma alanı yok")
	}
	dir := filepath.Join(a.root, "swarm", workspace, "combined")
	if !unredirected(dir) {
		return errors.New("geçersiz çalışma alanı")
	}
	expected, e := gitText(a.project, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if e != nil {
		return e
	}
	common, e := gitText(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if e != nil || !sameLocalPath(expected, common) || !sameLocalPath(repository(dir), dir) || sameLocalPath(dir, a.project) {
		return errors.New("çalışma alanı bu projeye ait değil")
	}
	head, e := gitText(dir, "rev-parse", "HEAD")
	if e != nil || head != t.Base {
		return errors.New("başlangıç sürümü değişti")
	}
	if t.StartHead != "" && !t.pinned() {
		current, x := gitText(a.project, "rev-parse", "HEAD")
		if x != nil || current != t.StartHead {
			return errors.New("Git HEAD değişti, işlem durduruldu")
		}
	}
	if !t.BranchOnly && a.verifyBase(head) != nil {
		return errors.New("ana proje değişti")
	}
	worker := *a
	signal := markSession()
	defer signal()
	if a.cli != "" {
		_ = ensureTray()
	}
	stop, e := worker.startJob("auto", "")
	if e != nil {
		return e
	}
	defer stop()
	worker.flow = &automation{id: id, agent: agent, branch: t.BranchOnly, head: t.StartHead, reuse: reuse, model: t.Model, delegation: t.Delegate}
	if e = a.alter(func(current *board) error {
		x := current.find(id)
		if x == nil || current.Blocked || x.Phase != t.Phase || x.Owner != "" {
			return errors.New("görevin durumu değişti")
		}
		if err := a.checkBatchTask(current, *x); err != nil {
			return err
		}
		x.Owner = worker.job.Key
		if x.Delegate != nil {
			if err := x.Delegate.allowed(current); err != nil {
				return err
			}
			x.Delegate.Resuming = false
		}
		x.Phase = "Yeniden denetleniyor"
		x.Error = ""
		x.Finished = 0
		x.Files = nil
		x.Summary = ""
		if !reuse {
			x.Review = nil
			x.ScreenChecks = nil
			x.ApprovedChunks = 0
			x.ReviewChunks = 0
		}
		current.log(id, x.Phase)
		return nil
	}); e != nil {
		return e
	}
	var cleanErr error
	if t.Delegate != nil {
		check = worker.delegatedChecks(b.CheckProfile)
		if t.Delegate.Checking {
			known := map[string]bool{}
			for _, name := range t.Delegate.CheckFiles {
				known[name] = true
			}
			cleanErr = removeOutput(dir, known)
		}
	} else if a.cli != "" {
		worker.flow.model = a.selectModelFor(t.Task, b.ModelTier)
		if worker.flow.model != "" {
			_ = a.update(id, "", func(x *taskItem) { x.Model = worker.flow.model })
		}
	}
	patch, names, e := []byte(nil), []string(nil), cleanErr
	if e == nil {
		patch, names, e = worker.quality(dir, head, check)
	}
	if e == nil {
		e = worker.preparePatch(dir, head, patch, names)
	}
	if e != nil {
		worker.keepDraft(dir, head, e)
	} else {
		e = worker.deliverVerified(id, t.BranchOnly)
	}
	phase := "tamamlandı"
	if e != nil {
		phase = "başarısız"
		e = stopReason(e)
	}
	err := a.update(id, phase, func(x *taskItem) {
		x.Phase = phase
		if e != nil && x.Delegate != nil && x.Delegate.Cancel {
			x.Phase = "iptal"
		}
		x.Owner = ""
		x.Finished = time.Now().UnixMilli()
		x.Error = sanitizeError(e)
	})
	if e != nil {
		worker.alert("error", 0)
		return e
	}
	if err == nil {
		a.rememberRepair(id)
	}
	worker.alert("done", 0)
	fmt.Println("  Neon • Uygulandı", len(names), "dosya")
	return err
}
