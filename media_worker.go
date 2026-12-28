package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const defaultMediaModel = "gemini-4-neon-high"

// Python handles FFmpeg and reporting. Only Neon selects a profile and runs
// Antigravity. Neither Python nor the Claude skill receives account data.
type mediaRequest struct {
	Model   string
	File    string
	Prompt  string
	Seconds int
}

type mediaReply struct {
	Model     string `json:"Model,omitempty"`
	Slot      int
	Read      bool
	Windows   []readWindow
	Response  string
	Usage     json.RawMessage
	Error     string
	Exhausted bool
}

// Report only completed reads on the staged file. Never expose paths or
// unrelated tool parameters to the caller.
type readWindow struct {
	StartTime     int
	EndTime       int
	ContentLayers []string
}

var geminiID = regexp.MustCompile("^gemini-[a-z0-9.-]{1,80}$")
var mediaFileName = regexp.MustCompile("^(girdi[.](mp4|m4a|mp3|wav)|dilim-[0-9]{2,4}[.]mp4|kulak[.]wav)$")

func resolveCatalogModel(catalog, requested string) (string, bool) {
	var models []string
	for _, line := range strings.Split(catalog, "\n") {
		if cols := strings.Fields(line); len(cols) > 0 && geminiID.MatchString(cols[0]) {
			models = append(models, cols[0])
		}
	}
	fallback := requested
	if fallback == "" || fallback == "auto" {
		fallback = defaultMediaModel
	}
	if len(models) == 0 {
		return fallback, false
	}
	if requested != "" && requested != "auto" && slices.Contains(models, requested) {
		return requested, true
	}
	if requested == "auto" || requested == defaultMediaModel {
		if best := chooseModel(catalog, "mimari"); geminiID.MatchString(best) && slices.Contains(models, best) {
			return best, true
		}
		return models[0], true
	}
	return requested, false
}

func (a *App) resolveMediaModel(slot int, requested string) (string, bool) {
	if slot == 0 {
		return resolveCatalogModel("", requested)
	}
	out, e := a.query(slot, "models")
	if e != nil {
		return resolveCatalogModel("", requested)
	}
	return resolveCatalogModel(string(out), requested)
}

// Pick only after the pool has verified the actual slot. Each retry starts
// from the original request, even when two accounts list different models.
// A specific model other than the built-in default remains pinned.
func (r mediaRequest) forAccount(n int, resolve func(int, string) (string, bool)) mediaRequest {
	if r.Model == "auto" || r.Model == defaultMediaModel {
		r.Model, _ = resolve(n, r.Model)
	}
	return r
}

func mediaWorker(args []string) error {
	self, err := os.Executable()
	if err != nil || !strings.EqualFold(os.Getenv("NEON_KG_EXE"), self) || len(args) != 1 {
		return errors.New("neon kulak-goz komutunu kullanın")
	}
	if os.Getenv("NEON_AGY_RUN") != "" {
		return errors.New("Neon terminalinin içinden ikinci oturum başlatılamaz")
	}
	var req mediaRequest
	dec := json.NewDecoder(io.LimitReader(os.Stdin, 96<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || (req.Model != "auto" && !geminiID.MatchString(req.Model)) {
		return errors.New("geçerli bir Gemini modeli seçin")
	}
	a, err := openApp()
	if err != nil {
		return err
	}
	if args[0] != "kontrol" && args[0] != "oku" {
		return errors.New("bilinmeyen medya komutu")
	}
	// The plugin checks identity, quota and available models using the same
	// profiles that media analysis uses. Keep edits out until the last probe.
	unlock, err := a.sessionLock()
	if err != nil {
		return err
	}
	defer unlock()
	if err = a.load(); err != nil {
		return err
	}
	if args[0] == "kontrol" {
		return a.mediaStatus(req.Model)
	}
	dir, err := req.stage()
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	stop := markSession()
	defer stop()
	_ = ensureTray()
	reply, err := a.mediaPool(req.Model, a.inspect, func(n int) (mediaReply, Outcome) {
		current := req.forAccount(n, a.resolveMediaModel)
		if current.Model != req.Model {
			a.progress("working", current.Model)
		}
		reply, result := a.analyzeMedia(n, dir, current)
		reply.Model = current.Model
		return reply, result
	})
	if err != nil {
		reply.Error = err.Error()
	}
	return json.NewEncoder(os.Stdout).Encode(reply)
}

func (a *App) mediaStatus(model string) error {
	type info struct {
		Slot          int
		Ready, Empty  bool
		Short, Weekly string
	}
	var all [slots]info
	policy, err := a.readQuotaPolicy()
	if err != nil {
		return err
	}
	ready := 0
	for i, acct := range a.accountsForModel(model) {
		s := info{Slot: i + 1, Ready: acct.err == nil, Short: strings.TrimSpace(pct(acct.q.Short)), Weekly: strings.TrimSpace(pct(acct.q.Weekly))}
		s.Empty, _ = acct.q.exhausted()
		all[i] = s
		protected, _ := blockedByReserve(policy.Reserves[i], acct)
		if s.Ready && !s.Empty && !protected && (!a.cfg.Manual || i+1 == a.cfg.Active) && (ready == 0 || i+1 == a.cfg.Active) {
			ready = i + 1
		}
	}
	resolved, found := a.resolveMediaModel(ready, model)
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"accounts": all, "active": a.cfg.Active, "automatic": !a.cfg.Manual, "ready": ready, "model": found, "resolved_model": resolved})
}

// Stage one generated slice or short input. No other slices, project files,
// previous answers or original paths are part of the model's workspace.
func (r mediaRequest) stage() (string, error) {
	name := filepath.Base(r.File)
	if !filepath.IsAbs(r.File) || !mediaFileName.MatchString(name) || r.Seconds < 1 || r.Seconds > 7200 ||
		len(r.Prompt) > 24000 || strings.ContainsRune(r.Prompt, 0) || !strings.HasPrefix(r.Prompt, "Open the file "+name+" in the current folder with your file reading tool") {
		return "", errors.New("geçersiz medya dilimi, süre veya istek")
	}
	info, err := os.Lstat(r.File)
	const limit = 95_000_000
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > limit {
		return "", errors.New("medya kopyası bulunamadı veya 95 MB sınırını aştı")
	}
	src, err := os.Open(r.File)
	if err != nil {
		return "", err
	}
	defer src.Close()
	dir, err := os.MkdirTemp("", "Neon-Medya-")
	if err != nil {
		return "", err
	}
	dst, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err == nil {
		var count int64
		count, err = io.Copy(dst, io.LimitReader(src, limit+1))
		closeErr := dst.Close()
		if err == nil {
			err = closeErr
		}
		if count != info.Size() {
			err = errors.New("dosya kopyalanırken değişti")
		}
	}
	if err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// Keep the normal Neon preference and quota policy. Every segment is a fresh
// read-only task. No conversation bookmark, resume prompt or partial answer
// is reused when a quota failure moves the segment to a different account.
func (a *App) mediaPool(model string, inspect func(int, string) Account, run func(int) (mediaReply, Outcome)) (mediaReply, error) {
	done, err := a.startJob("media", model)
	if err != nil {
		return mediaReply{}, err
	}
	defer done()
	previous := 0
	pool := a.accountPool()
	quotaSeen := false
	for attempts := 0; attempts < slots; attempts++ {
		n, err := a.nextSlot(&pool, model, inspect)
		quotaSeen = quotaSeen || pool.sharedEmpty || pool.reserved != [slots]int{}
		if err != nil {
			return mediaReply{Exhausted: quotaSeen}, err
		}
		if err = a.activate(n, previous, &pool); err != nil {
			return mediaReply{}, err
		}
		fmt.Fprintf(os.Stderr, "Neon • Kulak ve Göz • Hesap %d/3\n", n)
		previous = n
		a.progress("working", model)
		reply, result := run(n)
		if result.Err != nil {
			return mediaReply{Slot: n, Model: reply.Model}, result.Err
		}
		if result.Quota {
			quotaSeen = true
			a.markEmpty(n, model, time.Time{})
			a.record("empty", n, 0)
			continue
		}
		if !result.Finished || !reply.Read || strings.TrimSpace(reply.Response) == "" {
			return mediaReply{Slot: n, Model: reply.Model}, errors.New("modelin seçilen dosyayı okuduğu doğrulanamadı, yanıt kullanılmadı")
		}
		reply.Slot = n
		return reply, nil
	}
	return mediaReply{Exhausted: true}, errors.New("Gemini kotası bulunan hesap kalmadı")
}

func (r *mediaReply) observe(e turnEvent, file string) error {
	if e.Event == "result" && e.Result != nil && e.Result.Status == "SUCCESS" {
		r.Response = e.Result.Response
		r.Usage = e.Result.Usage
	}
	if e.Event != "step_update" || e.Step.Type != "tool" {
		return nil
	}
	var info struct {
		Parameters struct {
			Path, AbsolutePath, FilePath string
			VideoOptions                 *readWindow
		}
	}
	bad := errors.New("beklenmeyen araç veya dosya erişimi, medya yanıtı reddedildi")
	if (e.Step.Tool != "read_file" && e.Step.Tool != "view_file") || json.Unmarshal(e.Step.Info, &info) != nil {
		return bad
	}
	paths := 0
	for _, p := range []string{info.Parameters.Path, info.Parameters.AbsolutePath, info.Parameters.FilePath} {
		if p == "" {
			continue
		}
		paths++
		if strings.HasPrefix(p, "file://") {
			u, err := url.Parse(p)
			if err != nil || u.Host != "" || u.RawQuery != "" || u.Fragment != "" {
				return bad
			}
			p = strings.TrimPrefix(u.Path, "/")
		}
		if !filepath.IsAbs(p) {
			if !filepath.IsLocal(p) {
				return bad
			}
			p = filepath.Join(filepath.Dir(file), p)
		}
		if !strings.EqualFold(filepath.Clean(p), filepath.Clean(file)) {
			return bad
		}
	}
	if paths != 1 {
		return bad
	}
	if e.Step.State == "DONE" {
		r.Read = true
		if info.Parameters.VideoOptions != nil {
			r.Windows = append(r.Windows, *info.Parameters.VideoOptions)
		}
	}
	return nil
}

func (a *App) analyzeMedia(slot int, dir string, req mediaRequest) (mediaReply, Outcome) {
	ctx, cancel := context.WithTimeout(lifetime, time.Duration(req.Seconds+15)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, a.cli, "--no-server", "--settings", "{\"useG1Credits\":false}",
		"--model", req.Model, "--mode", "plan", "--sandbox", "--print-timeout", fmt.Sprintf("%ds", req.Seconds),
		"--output-format", "stream-json", "-p", req.Prompt)
	cmd.Env = a.env(slot)
	cmd.Dir = dir
	hideConsole(cmd)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return mediaReply{}, Outcome{Err: err}
	}
	if err = cmd.Start(); err != nil {
		return mediaReply{}, Outcome{Err: err}
	}
	defer trackWorker(ctx, cmd)()
	var reply mediaReply
	file := filepath.Join(dir, filepath.Base(req.File))
	result := scanTurn(pipe, io.Discard, io.Discard, func(e turnEvent) error { return reply.observe(e, file) })
	if result.Err != nil {
		cancel()
		_ = pipe.Close()
	}
	wait := cmd.Wait()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return mediaReply{}, Outcome{Err: errors.New("medya okuma süresi aşıldı")}
	}
	if result.Err != nil {
		return mediaReply{}, result
	}
	return reply, a.classifyResult(slot, req.Model, result, wait)
}
