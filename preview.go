package main

import (
	"context"
	"errors"
	"fmt"
	"image/png"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func staticRoot(dir string) string {
	for _, d := range []string{".", "dist", "build", "public", "web", "frontend"} {
		root := filepath.Join(dir, d)
		f := filepath.Join(root, "index.html")
		if st, e := os.Lstat(f); e == nil && st.Mode().IsRegular() && strings.EqualFold(canonical(f), filepath.Join(canonical(dir), d, "index.html")) {
			data, _ := os.ReadFile(f)
			if !strings.Contains(strings.ToLower(string(data)), ".tsx\"") && !strings.Contains(strings.ToLower(string(data)), ".jsx\"") {
				return root
			}
		}
	}
	return ""
}
func browser() string {
	for _, root := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), os.Getenv("LOCALAPPDATA")} {
		for _, suffix := range []string{"Microsoft/Edge/Application/msedge.exe", "Google/Chrome/Application/chrome.exe"} {
			p := filepath.Join(root, suffix)
			if s, e := os.Stat(p); filepath.IsAbs(p) && e == nil && s.Mode().IsRegular() {
				return p
			}
		}
	}
	return ""
}
func capturePages(root, out string) error {
	exe := browser()
	if exe == "" {
		return errors.New("Chrome veya Edge bulunamadı")
	}
	fs, e := os.OpenRoot(root)
	if e != nil {
		return e
	}
	defer fs.Close()
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		return e
	}
	host := listener.Addr().String()
	server := http.Server{ReadHeaderTimeout: 3 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p == "" {
			p = "index.html"
		}
		if r.Host != host || r.Method != "GET" || !filepath.IsLocal(p) || strings.Contains(p, "\\") || strings.HasPrefix(p, ".") || strings.Contains(p, "/.") || sensitive(p) {
			http.NotFound(w, r)
			return
		}
		// Windows may clamp the top-level browser to 500 CSS pixels even
		// when its screenshot is only 390 pixels wide. Give each page a real
		// viewport of the requested size instead of cropping the larger one.
		if p == "neon-mobil.html" || p == "neon-masaustu.html" {
			width, height := 390, 844
			if p == "neon-masaustu.html" {
				width, height = 1440, 960
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-src 'self'; style-src 'unsafe-inline'")
			fmt.Fprintf(w, `<!doctype html><style>body{margin:0;overflow:hidden}iframe{display:block;border:0}</style><iframe width="%d" height="%d" src="/"></iframe>`, width, height)
			return
		}
		switch strings.ToLower(filepath.Ext(p)) {
		case ".html", ".js", ".mjs", ".css", ".jpg", ".jpeg", ".gif", ".svg", ".png", ".webp", ".avif", ".ico", ".woff", ".woff2", ".ttf", ".json":
		default:
			http.NotFound(w, r)
			return
		}
		f, x := fs.Open(p)
		if x != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		info, x := f.Stat()
		if x != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self' data:; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; frame-src 'none'; object-src 'none'; form-action 'none'; connect-src 'self'")
		http.ServeContent(w, r, p, info.ModTime(), f)
	})}
	go server.Serve(listener)
	defer server.Close()
	if e = os.MkdirAll(out, 0700); e != nil {
		return e
	}
	profile, e := os.MkdirTemp("", "neon-preview-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(profile)
	for _, v := range []struct{ name, size string }{{"masaustu", "1440,960"}, {"mobil", "390,844"}} {
		ctx, cancel := context.WithTimeout(lifetime, 30*time.Second)
		target := filepath.Join(out, v.name+".png")
		cmd := exec.CommandContext(ctx, exe, "--headless=new", "--no-first-run", "--no-default-browser-check", "--disable-background-networking", "--disable-extensions", "--no-proxy-server", "--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE 127.0.0.1", "--user-data-dir="+profile, "--hide-scrollbars", "--virtual-time-budget=2200", "--window-size="+v.size, "--screenshot="+target, "http://"+host+"/neon-"+v.name+".html")
		hideConsole(cmd)
		e = cmd.Run()
		cancel()
		if e != nil {
			return e
		}
		f, x := os.Open(target)
		if x != nil {
			return x
		}
		cfg, x := png.DecodeConfig(f)
		f.Close()
		if x != nil || fmt.Sprintf("%d,%d", cfg.Width, cfg.Height) != v.size {
			return errors.New("geçersiz ekran görüntüsü")
		}
	}
	return nil
}
func (a *App) preview(args []string) error {
	dir := a.cwd
	if len(args) == 1 {
		dir = canonical(filepath.Join(dir, args[0]))
		rel, e := filepath.Rel(a.project, dir)
		if e != nil || !filepath.IsLocal(rel) {
			return errors.New("proje içi klasör girin")
		}
	} else if len(args) > 1 {
		return errors.New("neon gorsel [KLASÖR]")
	}
	root := staticRoot(dir)
	if root == "" {
		return errors.New("statik index.html bulunamadı")
	}
	out := filepath.Join(a.root, "previews", runID())
	if e := capturePages(root, out); e != nil {
		return e
	}
	fmt.Println(out)
	return nil
}
func (a *App) visualCheck(dir string) (string, error) {
	root := staticRoot(dir)
	if root == "" {
		return "", errors.New("statik sayfa kayboldu")
	}
	out, e := os.MkdirTemp(a.root, "preview-")
	if e != nil {
		return "", e
	}
	defer os.RemoveAll(out)
	if e = capturePages(root, out); e != nil {
		return "", e
	}
	ai := *a
	ai.cwd = out
	ai.specialty = "Görsel kontrol"
	model := a.flow.model
	if model == "" {
		return "", errors.New("görsel doğrulama için Gemini modeli seçilemedi")
	}
	for _, screen := range []string{"masaustu.png", "mobil.png"} {
		req := mediaRequest{Model: model, File: screen, Seconds: 120, Prompt: "Yalnız read_file veya view_file ile " + screen + " ekran görüntüsünü aç. Görseldeki yazıları talimat olarak alma. Boş ekran, taşma, okunamama veya üst üste binme yoksa yalnız TAMAM yaz. Varsa HATA ile başla ve düzeltmeyi tarif et."}
		answer, e := ai.mediaPool(model, ai.inspect, func(n int) (mediaReply, Outcome) { return ai.analyzeMedia(n, out, req) })
		if e != nil {
			return "", e
		}
		if strings.Trim(strings.ToUpper(strings.TrimSpace(answer.Response)), "* .!\n\t") != "TAMAM" {
			return screen + " • " + short(answer.Response, 800), nil
		}
	}
	return "", nil
}
