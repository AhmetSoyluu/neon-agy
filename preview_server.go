package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type previewSize struct {
	name string
	w, h int
}

type previewServer struct {
	root   *os.Root
	host   string
	key    string
	config *pageFlow
	pages  map[string]previewSize
	proofs map[string]chan pageProof
}

// Windows can clamp a browser window to 500 CSS pixels. A fixed-size iframe
// gives the page a real mobile viewport instead of cropping a larger page.
func (s *previewServer) wrapper(w http.ResponseWriter, screen previewSize) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	policy := "default-src 'none'; frame-src 'self'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
	if s.config != nil {
		policy += "; script-src 'nonce-" + s.key + "'; connect-src 'self'"
	}
	w.Header().Set("Content-Security-Policy", policy)
	fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><style>body{margin:0;overflow:hidden}iframe{display:block;border:0}</style><iframe sandbox="allow-scripts allow-same-origin" width="%d" height="%d" src="/"></iframe>`, screen.w, screen.h)
	if s.config != nil {
		steps, _ := json.Marshal(s.config.Steps)
		fmt.Fprintf(w, `<script nonce="%s">(%s)(%s,%q)</script>`, s.key, pageRunner, steps, "/"+s.key+"/"+screen.name)
	}
}

func (s *previewServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Host != s.host {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == "POST" && s.config != nil && r.Header.Get("Origin") == "http://"+s.host {
		if ch := s.proofs[r.URL.Path]; ch != nil {
			defer r.Body.Close()
			var result pageProof
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256))
			dec.DisallowUnknownFields()
			if dec.Decode(&result) != nil || dec.Decode(&struct{}{}) != io.EOF {
				http.Error(w, "invalid", http.StatusBadRequest)
				return
			}
			select {
			case ch <- result:
				w.WriteHeader(http.StatusNoContent)
			default:
				w.WriteHeader(http.StatusConflict)
			}
			return
		}
	}
	p := strings.TrimPrefix(r.URL.Path, "/")
	if p == "" {
		p = "index.html"
	}
	if r.Method != "GET" || !filepath.IsLocal(p) || strings.Contains(p, "\\") ||
		strings.HasPrefix(p, ".") || strings.Contains(p, "/.") || sensitive(p) ||
		strings.EqualFold(filepath.Base(p), pageFlowFile) {
		http.NotFound(w, r)
		return
	}
	if screen, ok := s.pages[p]; ok {
		s.wrapper(w, screen)
		return
	}
	switch strings.ToLower(filepath.Ext(p)) {
	case ".html", ".js", ".mjs", ".css", ".jpg", ".jpeg", ".gif", ".svg", ".png", ".webp", ".avif", ".ico", ".woff", ".woff2", ".ttf", ".json":
	default:
		http.NotFound(w, r)
		return
	}
	f, err := s.root.Open(p)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Security-Policy", "default-src 'self' data:; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; frame-src 'none'; object-src 'none'; form-action 'none'; connect-src 'self'; worker-src 'none'; base-uri 'self'; frame-ancestors 'self'")
	http.ServeContent(w, r, p, info.ModTime(), f)
}

// Chromium may briefly keep its Crashpad metrics file locked after
// the main process exits. Retry only our own disposable profile, never
// a directory that has since been replaced or redirected.
func removePreviewProfile(path string, original os.FileInfo) error {
	if original == nil || !original.IsDir() || !filepath.IsAbs(path) ||
		!strings.HasPrefix(filepath.Base(path), "neon-preview-") {
		return errors.New("beklenmeyen tarayıcı profili")
	}
	var err error
	// A shutdown signal does not mean the OS has already released its
	// mapped files. If the host denies nested jobs a child can also take
	// several seconds to finish. Sleep only after a failed removal.
	until := time.Now().Add(20 * time.Second)
	for delay := 30 * time.Millisecond; ; delay = min(delay*2, time.Second) {
		current, e := os.Lstat(path)
		if errors.Is(e, os.ErrNotExist) {
			return nil
		}
		if e != nil {
			return e
		}
		if !current.IsDir() || !os.SameFile(current, original) {
			return errors.New("geçici tarayıcı klasörü değişti")
		}
		err = os.RemoveAll(path)
		if err == nil || !time.Now().Before(until) {
			return err
		}
		time.Sleep(min(delay, time.Until(until)))
	}
}

func captureViews(root, out string, cfg *pageFlow) (results []pageResult, captureErr error) {
	exe := browser()
	if exe == "" {
		return nil, errors.New("Chrome veya Edge bulunamadı")
	}
	fs, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer fs.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &previewServer{root: fs, host: listener.Addr().String(), key: rand.Text(), config: cfg,
		pages: make(map[string]previewSize), proofs: make(map[string]chan pageProof)}
	sizes := []previewSize{{"masaustu", 1440, 960}, {"mobil", 390, 844}}
	if cfg != nil {
		sizes = []previewSize{{"masaustu", 1440, 960}, {"tablet", 768, 1024}, {"mobil", 390, 844}}
	}
	for _, v := range sizes {
		s.pages["neon-"+v.name+".html"] = v
		s.proofs["/"+s.key+"/"+v.name] = make(chan pageProof, 1)
	}
	server := http.Server{ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, IdleTimeout: 10 * time.Second, Handler: s}
	go server.Serve(listener)
	defer server.Close()
	if err = os.MkdirAll(out, 0700); err != nil {
		return nil, err
	}
	profile, err := os.MkdirTemp("", "neon-preview-")
	if err != nil {
		return nil, err
	}
	// Stat through a handle so the Windows volume and file ID are
	// captured now, before the browser creates any descendants.
	dir, err := os.Open(profile)
	if err != nil {
		_ = os.Remove(profile)
		return nil, err
	}
	owner, err := dir.Stat()
	if err = errors.Join(err, dir.Close()); err != nil {
		_ = os.Remove(profile)
		return nil, err
	}
	defer func() {
		if err := removePreviewProfile(profile, owner); err != nil {
			captureErr = errors.Join(captureErr, fmt.Errorf("geçici tarayıcı profili temizlenemedi: %w", err))
		}
	}()
	// Check headless support before opening the actual page. In particular,
	// some Edge installations exit successfully without creating a PNG.
	// Never fall back after a project action could already have run.
	exe = previewBrowser(exe, profile)
	for _, v := range sizes {
		row := pageResult{Name: v.name, Width: v.w, Height: v.h}
		if err = s.capture(exe, profile, out, v); err != nil {
			return results, fmt.Errorf("%s • %w", v.name, err)
		}
		if cfg == nil {
			row.OK = true
		} else {
			select {
			case reply := <-s.proofs["/"+s.key+"/"+v.name]:
				row.applyProof(reply, len(cfg.Steps))
			default:
				return results, fmt.Errorf("%s • tarayıcıdan doğrulama yanıtı alınamadı", v.name)
			}
		}
		results = append(results, row)
	}
	return results, nil
}

func (s *previewServer) capture(exe, profile, out string, v previewSize) error {
	budget := 2200
	if s.config != nil {
		budget = 2300 + len(s.config.Steps)*1150
	}
	if err := capturePNG(exe, profile, v, budget, "http://"+s.host+"/neon-"+v.name+".html"); err != nil {
		return err
	}
	return publishCapture(filepath.Join(profile, v.name+".png"), filepath.Join(out, v.name+".png"), v)
}

func previewBrowser(exe, profile string) string {
	if !strings.EqualFold(filepath.Base(exe), "msedge.exe") {
		return exe
	}
	// Only consider a separate, machine-installed browser. An arbitrary
	// program on PATH or under a project can never become the fallback.
	for _, base := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)")} {
		chrome := filepath.Join(base, "Google", "Chrome", "Application", "chrome.exe")
		if !unredirected(chrome) {
			continue
		}
		if st, err := os.Stat(chrome); err != nil || !st.Mode().IsRegular() {
			continue
		}
		sample := previewSize{"headless-check", 640, 480}
		if err := capturePNG(exe, profile, sample, 500, "about:blank"); err != nil {
			return exe
		}
		if _, err := os.Lstat(filepath.Join(profile, sample.name+".png")); errors.Is(err, os.ErrNotExist) {
			return chrome
		}
		return exe
	}
	return exe
}

func capturePNG(exe, profile string, v previewSize, budget int, address string) error {
	// Cold Edge startup alone can take over 30s on a loaded system.
	// Keep one bounded process per screen. Never replay page actions
	// in a second browser just because startup or shutdown was slow.
	limit := 90*time.Second + time.Duration(budget)*time.Millisecond
	ctx, cancel := context.WithTimeout(lifetime, limit)
	defer cancel()
	// A disposable profile per screen prevents localStorage from leaking
	// a successful step into the next viewport's run.
	target := filepath.Join(profile, v.name+".png")
	cmd := exec.CommandContext(ctx, exe, "--headless=new", "--no-first-run", "--no-default-browser-check",
		"--disable-background-networking", "--disable-extensions", "--no-proxy-server",
		"--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1",
		"--user-data-dir="+filepath.Join(profile, v.name), "--hide-scrollbars", "--force-device-scale-factor=1",
		"--virtual-time-budget="+strconv.Itoa(budget), fmt.Sprintf("--window-size=%d,%d", v.w, v.h),
		"--screenshot="+target, address)
	hideConsole(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	release := trackPreview(ctx, cmd)
	err := cmd.Wait()
	release()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("tarayıcı %d saniyede yanıt vermedi. Adımlar tekrarlanmadı: %w", int(limit.Seconds()), ctx.Err())
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	return nil
}

// TEMP can be on a different volume from LOCALAPPDATA. Decode the entire
// image before publishing a sibling temporary file in the output folder.
// DecodeConfig alone accepts truncated images with a complete header.
func publishCapture(src, dst string, size previewSize) error {
	const limit = 12 << 20
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	closed := f.Close()
	if e := errors.Join(err, closed); e != nil {
		return e
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if len(raw) > limit || err != nil || cfg.Width != size.w || cfg.Height != size.h {
		return errors.New("geçersiz ekran görüntüsü")
	}
	if _, err = png.Decode(bytes.NewReader(raw)); err != nil {
		return errors.New("ekran görüntüsü eksik veya bozuk")
	}
	return atomicWrite(dst, raw)
}
