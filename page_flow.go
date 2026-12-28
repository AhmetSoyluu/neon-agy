package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

const pageFlowFile = "neon.akis.json"

//go:embed page_runner.js
var pageRunner string

type pageStep struct {
	Action   string  `json:"action"`
	Selector string  `json:"selector"`
	Value    *string `json:"value,omitempty"`
}

type pageFlow struct {
	Steps []pageStep `json:"steps"`
}

// readPageFlow reads data only. Steps can't specify scripts, URLs, commands,
// account data, browser profiles or arbitrary files. Absence enables a simple
// three-viewport layout check for the explicit CLI command.
func readPageFlow(dir string) (*pageFlow, error) {
	path := filepath.Join(dir, pageFlowFile)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	bad := func(reason string) (*pageFlow, error) {
		return nil, errors.New(pageFlowFile + " • " + reason)
	}
	const limit = 32 << 10
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit ||
		!strings.EqualFold(canonical(path), filepath.Join(canonical(dir), pageFlowFile)) {
		return bad("en fazla 32 KB yerel bir JSON dosyası bekleniyor")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return bad("klasör açılamadı")
	}
	defer root.Close()
	file, err := root.Open(pageFlowFile)
	if err != nil {
		return bad("okunamadı")
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || len(data) > limit || !utf8.Valid(data) {
		return bad("UTF-8 biçiminde ve en fazla 32 KB olmalı")
	}
	var cfg pageFlow
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&cfg) != nil || dec.Decode(&struct{}{}) != io.EOF || len(cfg.Steps) < 1 || len(cfg.Steps) > 24 {
		return bad("steps dizisinde 1–24 adım girin. Yalnız action, selector ve gerektiğinde value kullanın")
	}
	for i, step := range cfg.Steps {
		ok := false
		switch step.Action {
		case "visible", "hidden", "click", "focus", "focused", "check", "uncheck", "checked", "unchecked", "enabled", "disabled":
			ok = step.Value == nil
		case "fill", "select", "value", "text":
			ok = step.Value != nil && len(*step.Value) <= 512 && !hasSecret(*step.Value) &&
				(step.Action != "text" || strings.TrimSpace(*step.Value) != "")
		}
		if !ok || strings.TrimSpace(step.Selector) == "" || len(step.Selector) > 240 ||
			strings.ContainsAny(step.Selector, "\r\n\x00") || hasSecret(step.Selector) {
			return bad(fmt.Sprintf("%d. adım geçersiz veya hassas veri içeriyor", i+1))
		}
	}
	return &cfg, nil
}

type pageResult struct {
	Name       string `json:"name"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	OK         bool   `json:"ok"`
	Completed  int    `json:"completed"`
	FailedStep int    `json:"failedStep,omitempty"`
	Action     string `json:"action,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

type pageReport struct {
	OK         bool         `json:"ok"`
	Steps      int          `json:"steps"`
	Screens    []pageResult `json:"screens"`
	Output     string       `json:"output,omitempty"`
	DurationMs int64        `json:"durationMs"`
}

type pageProof struct {
	Completed int    `json:"completed"`
	Code      string `json:"code"`
}

// Never copy arbitrary page content, input values or selector strings into
// reports, repair prompts or logs. Only the first failed step is reported.
var pageIssues = map[string]string{
	"blank":       "görünür içerik yok",
	"overflow":    "yatay taşma var",
	"selector":    "geçersiz seçici",
	"many":        "birden fazla öğe eşleşti",
	"missing":     "öğe görünür değil",
	"shown":       "öğe gizlenmedi",
	"readonly":    "öğe düzenlenemez",
	"protected":   "bu alan veya bağlantı desteklenmiyor",
	"blocked":     "öğeye tıklanamıyor",
	"option":      "seçenek bulunamadı",
	"wrong_text":  "beklenen metin görünmedi",
	"wrong_value": "alan değeri beklenenle eşleşmedi",
	"wrong_state": "etkinlik durumu beklenenle eşleşmedi",
	"wrong_check": "onay kutusu beklenen durumda değil",
	"wrong_focus": "klavye odağı öğeye geçmedi",
	"navigation":  "sayfaya erişilemiyor",
}

func (r *pageResult) applyProof(proof pageProof, steps int) {
	if proof.Completed < 0 || proof.Completed > steps {
		r.Reason = "geçersiz tarayıcı yanıtı"
		return
	}
	r.Completed = proof.Completed
	if proof.Code == "ok" && r.Completed == steps {
		r.OK = true
		return
	}
	r.Reason = pageIssues[proof.Code]
	if r.Reason == "" {
		r.Reason = "tarayıcı doğrulamayı tamamlamadı"
	}
	if r.Completed < steps {
		r.FailedStep = r.Completed + 1
	}
}

func (row pageResult) detail() string {
	name := fmt.Sprintf("%s %d×%d", row.Name, row.Width, row.Height)
	if row.OK {
		return fmt.Sprintf("%s • Geçti (%d adım)", name, row.Completed)
	}
	if row.FailedStep > 0 {
		if row.Action != "" {
			return fmt.Sprintf("%s • %d. adım (%s) • %s", name, row.FailedStep, row.Action, row.Reason)
		}
		return fmt.Sprintf("%s • %d. adımda %s", name, row.FailedStep, row.Reason)
	}
	return name + " • " + row.Reason
}

func (r pageReport) issue() string {
	var failed []string
	for _, row := range r.Screens {
		if !row.OK {
			failed = append(failed, row.detail())
		}
	}
	return strings.Join(failed, ". ")
}

func checkPageFlow(root, out string, cfg *pageFlow) (pageReport, error) {
	started := time.Now()
	if cfg == nil {
		cfg = &pageFlow{Steps: []pageStep{}}
	}
	rows, err := captureViews(root, out, cfg)
	for i, row := range rows {
		if row.FailedStep > 0 && row.FailedStep <= len(cfg.Steps) {
			rows[i].Action = cfg.Steps[row.FailedStep-1].Action
		}
	}
	return pageReport{
		OK:    err == nil && len(rows) == 3 && rows[0].OK && rows[1].OK && rows[2].OK,
		Steps: len(cfg.Steps), Screens: rows, Output: out,
		DurationMs: time.Since(started).Milliseconds(),
	}, err
}

func (a *App) flowPreview(dir string) (pageReport, error) {
	cfg, err := readPageFlow(dir)
	if err != nil {
		return pageReport{}, err
	}
	root := staticRoot(dir)
	if root == "" {
		return pageReport{}, errors.New("statik index.html bulunamadı")
	}
	out := filepath.Join(a.root, "previews", runID())
	defer a.trackPreviewOutput(out)
	return checkPageFlow(root, out, cfg)
}

func (a *App) flowCommand(args []string) error {
	jsonOutput := false
	var folder string
	for _, s := range args {
		switch {
		case s == "--json" && !jsonOutput:
			jsonOutput = true
		case folder == "" && !strings.HasPrefix(s, "-") && filepath.IsLocal(s):
			folder = s
		default:
			return errors.New("neon akis [KLASÖR] [--json]")
		}
	}
	dir := canonical(filepath.Join(a.cwd, folder))
	rel, err := filepath.Rel(canonical(a.project), dir)
	if err != nil || !filepath.IsLocal(rel) {
		return errors.New("proje içi klasör girin")
	}
	report, err := a.flowPreview(dir)
	if err != nil {
		return err
	}
	if jsonOutput {
		if err := json.NewEncoder(os.Stdout).Encode(report); err != nil {
			return err
		}
	} else {
		fmt.Println("  Neon • Yerel tarayıcı testi • 0 model çağrısı")
		for _, row := range report.Screens {
			fmt.Println(" ", row.detail())
		}
		fmt.Println("  Görüntüler •", report.Output)
	}
	if !report.OK {
		return errors.New("yerel tarayıcı testi başarısız")
	}
	return nil
}

func (a *App) verifyPageFlow(dir string, config *pageFlow) (string, error) {
	if err := a.stage("Yerel tarayıcı testi"); err != nil {
		return "", err
	}
	root := staticRoot(dir)
	if root == "" {
		return "Yerel tarayıcı testi için statik index.html bulunamadı", nil
	}
	out, err := os.MkdirTemp(a.root, "preview-")
	if err != nil {
		return "", err
	}
	defer a.trackPreviewOutput(out)
	defer os.RemoveAll(out)
	report, err := checkPageFlow(root, out, config)
	if err != nil {
		return "", err
	}
	report.Output = ""
	label := "Yerel tarayıcı testi geçti"
	if !report.OK {
		label = "Yerel tarayıcı testi başarısız"
	}
	if err = a.update(a.flow.id, label, func(item *taskItem) { item.PageTest = &report }); err != nil {
		return "", err
	}
	if !report.OK {
		return label + ". " + report.issue(), nil
	}
	return "", nil
}
