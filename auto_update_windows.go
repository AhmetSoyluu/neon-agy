package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var updateDestinations = []string{"neon.exe", panelName, "Neon_THIRD_PARTY_NOTICES.txt"}

func allowedUpdateURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.User == nil && (u.Host == "github.com" || u.Host == "release-assets.githubusercontent.com" || u.Host == "objects.githubusercontent.com")
}
func updateDownload(ctx context.Context, asset string, limit int64) ([]byte, error) {
	if !allowedUpdateURL(asset) {
		return nil, errors.New("beklenmeyen indirme adresi")
	}
	client := http.Client{CheckRedirect: func(r *http.Request, prev []*http.Request) error {
		if len(prev) > 5 || !allowedUpdateURL(r.URL.String()) {
			return errors.New("güvenilmeyen yönlendirme")
		}
		return nil
	}}
	request, err := http.NewRequestWithContext(ctx, "GET", asset, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "neon-agy/"+currentVersion)
	resp, err := client.Do(request)
	if err != nil {
		return nil, errors.New("sürüm dosyası indirilemedi")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.ContentLength > limit {
		return nil, fmt.Errorf("güncelleme yanıtı geçersiz (HTTP %d)", resp.StatusCode)
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if e != nil || int64(len(b)) > limit {
		return nil, errors.New("indirme bozuk veya fazla büyük")
	}
	return b, nil
}
func verifiedUpdate(raw []byte, digest string) (map[string][]byte, error) {
	if !strings.EqualFold(fmt.Sprintf("%x", sha256.Sum256(raw)), digest) {
		return nil, errors.New("güncelleme SHA-256 eşleşmedi")
	}
	z, e := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if e != nil || len(z.File) != 5 {
		return nil, errors.New("beklenen ZIP paketi bulunamadı")
	}
	allowed := map[string]string{"neon.exe": "neon.exe", panelName: panelName, "THIRD_PARTY_NOTICES.txt": updateDestinations[2], "README.md": "", "install.ps1": ""}
	files := map[string][]byte{}
	for _, f := range z.File {
		target, ok := allowed[f.Name]
		if !ok || !f.Mode().IsRegular() || f.UncompressedSize64 == 0 || f.UncompressedSize64 > 64<<20 {
			return nil, errors.New("ZIP içerik listesi geçersiz")
		}
		delete(allowed, f.Name)
		src, err := f.Open()
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(io.LimitReader(src, 64<<20+1))
		src.Close()
		if err != nil || uint64(len(b)) != f.UncompressedSize64 {
			return nil, errors.New("paket eksik veya bozuk")
		}
		if target == "" {
			continue
		} // Never execute a downloaded installer script.
		if strings.HasSuffix(target, ".exe") {
			info, err := buildinfo.Read(bytes.NewReader(b))
			if err != nil || info.Path != "neon.local/agy" {
				return nil, errors.New("Neon uygulama kimliği doğrulanamadı")
			}
			attrs := map[string]string{}
			for _, v := range info.Settings {
				attrs[v.Key] = v.Value
			}
			if attrs["GOOS"] != "windows" || attrs["GOARCH"] != "amd64" || (target == panelName) != (attrs["-tags"] == "desktop") {
				return nil, errors.New("beklenmeyen Windows paketi")
			}
		}
		files[target] = b
	}
	return files, nil
}

func checkCLI(dir, version string) error {
	ctx, stop := context.WithTimeout(lifetime, 15*time.Second)
	defer stop()
	cmd := exec.CommandContext(ctx, filepath.Join(dir, "neon.exe"), "--version")
	cmd.Dir = dir
	hideConsole(cmd)
	b, e := cmd.Output()
	if e != nil || !bytes.HasPrefix(b, []byte("Neon "+version+" ")) {
		return errors.New("CLI sürümü doğrulanamadı. Etkin sürümü kontrol edin")
	}
	return nil
}

var replaceReleaseFile = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReplaceFileW")

func replacePayloadFile(target, newPath, backup string) error {
	dst, e := windows.UTF16PtrFromString(target)
	if e != nil {
		return e
	}
	src, e := windows.UTF16PtrFromString(newPath)
	if e != nil {
		return e
	}
	bak, e := windows.UTF16PtrFromString(backup)
	if e != nil {
		return e
	}
	r, _, e := replaceReleaseFile.Call(uintptr(unsafe.Pointer(dst)), uintptr(unsafe.Pointer(src)), uintptr(unsafe.Pointer(bak)), 0, 0, 0)
	if r == 0 {
		return e
	}
	return nil
}

func payloadDigest(path string) (string, error) {
	st, e := os.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || !unredirected(path) || st.Size() > 128<<20 {
		return "", errors.New("kurulu dosya eksik veya beklenmedik bir konumda")
	}
	b, e := os.ReadFile(path)
	if e != nil {
		return "", e
	}
	return fmt.Sprintf("%x", sha256.Sum256(b)), nil
}

func switchPayload(dir string, payload map[string][]byte, check func(string) error) (err error) {
	if !unredirected(dir) {
		return errors.New("geçersiz kurulum dizini")
	}
	lp, err := windows.UTF16PtrFromString(filepath.Join(dir, ".neon-install.lock"))
	if err != nil {
		return err
	}
	lock, err := windows.CreateFile(lp, windows.GENERIC_WRITE, 0, nil, windows.CREATE_NEW, windows.FILE_FLAG_DELETE_ON_CLOSE, 0)
	if err != nil {
		return errors.New("kurulum kilidi alınamadı")
	}
	defer windows.CloseHandle(lock)
	old := map[string]string{}
	next := map[string]string{}
	for _, name := range updateDestinations {
		if len(payload[name]) == 0 {
			return errors.New("eksik kurulum paketi")
		}
		old[name+".previous"], err = payloadDigest(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		next[name] = fmt.Sprintf("%x", sha256.Sum256(payload[name]))
	}
	id := make([]byte, 16)
	if _, err = rand.Read(id); err != nil {
		return err
	}
	stage := filepath.Join(dir, fmt.Sprintf(".neon-update-%x", id))
	if err = os.Mkdir(stage, 0700); err != nil {
		return err
	}
	var placed []string
	defer func() {
		if err != nil {
			var faults []error
			for i := len(placed) - 1; i >= 0; i-- {
				name := placed[i]
				dst, bak := filepath.Join(dir, name), filepath.Join(stage, name+".previous")
				digest, e := payloadDigest(bak)
				if e != nil || digest != old[name+".previous"] {
					faults = append(faults, fmt.Errorf("yedek doğrulanamadı: %s", name))
					continue
				}
				if _, e = os.Lstat(dst); os.IsNotExist(e) {
					e = os.Rename(bak, dst)
				} else if h, _ := payloadDigest(dst); h == next[name] {
					e = replacePayloadFile(dst, bak, filepath.Join(stage, name))
				} else {
					e = fmt.Errorf("dosya kurulum sırasında değişti: %s", name)
				}
				if e != nil {
					faults = append(faults, e)
				}
			}
			if len(faults) > 0 {
				err = errors.Join(err, fmt.Errorf("geri dönüş tamamlanamadı, yedekler korundu (%s): %w", stage, errors.Join(faults...)))
				return
			}
		}
		for _, name := range updateDestinations {
			path := filepath.Join(stage, name)
			if h, _ := payloadDigest(path); h == next[name] {
				_ = os.Remove(path)
			}
		}
		if err == nil {
			data, _ := json.Marshal(map[string]any{"version": 1, "files": old})
			if atomicWrite(filepath.Join(stage, "retired.json"), data) == nil {
				cleanRetiredStage(stage)
			}
		}
		_ = os.Remove(stage)
	}()
	for _, name := range updateDestinations {
		if err = os.WriteFile(filepath.Join(stage, name), payload[name], 0600); err != nil {
			return err
		}
	}
	for _, name := range updateDestinations {
		if h, _ := payloadDigest(filepath.Join(stage, name)); h != next[name] {
			return errors.New("yazılan paketin dosya özeti eşleşmedi")
		}
	}
	if err = check(stage); err != nil {
		return err
	}
	for _, name := range updateDestinations {
		dest, src, bak := filepath.Join(dir, name), filepath.Join(stage, name), filepath.Join(stage, name+".previous")
		if h, _ := payloadDigest(dest); h != old[name+".previous"] {
			return errors.New("kurulu sürüm işlem sırasında değişti")
		}
		if h, _ := payloadDigest(src); h != next[name] {
			return errors.New("hazırlanan sürüm işlem sırasında değişti")
		}
		if err = replacePayloadFile(dest, src, bak); err != nil {
			if _, e := os.Lstat(bak); e == nil {
				placed = append(placed, name)
			}
			return err
		}
		placed = append(placed, name)
	}
	for _, name := range placed {
		if h, _ := payloadDigest(filepath.Join(dir, name)); h != next[name] {
			return errors.New("kurulu dosya doğrulanamadı")
		}
	}
	return check(dir)
}

func (a *App) installLatest(expected ...string) (string, error) {
	dir := filepath.Join(a.user, ".local", "bin")
	if !sameLocalPath(dir, filepath.Dir(a.self)) || !unredirected(dir) {
		return "", errors.New("önce standart Neon kurulumunu tamamlayın")
	}
	v, e := a.remoteVersion()
	if e != nil {
		return "", e
	}
	v = v.normalized()
	if len(expected) > 0 && expected[0] != v.Version {
		return "", errors.New("yayın değişti. Sürümü yeniden kontrol edin")
	}
	if !v.Newer {
		return "Daha yeni kararlı sürüm yok.", nil
	}
	if v.Asset == "" || v.SHA256URL == "" {
		return "", errors.New("yayın için doğrulanabilir Windows paketi yok")
	}
	ctx, cancel := context.WithTimeout(lifetime, 90*time.Second)
	defer cancel()
	sums, e := updateDownload(ctx, v.SHA256URL, 8192)
	if e != nil {
		return "", e
	}
	digest, e := parseSHA256File(sums, "neon-"+v.Version+"-windows-x64.zip")
	if e != nil {
		return "", e
	}
	if v.Digest != "" && !strings.EqualFold(v.Digest, "sha256:"+digest) {
		return "", errors.New("GitHub SHA-256 özeti uyuşmuyor")
	}
	data, e := updateDownload(ctx, v.Asset, 128<<20)
	if e != nil {
		return "", e
	}
	payload, e := verifiedUpdate(data, digest)
	if e != nil {
		return "", e
	}
	unlock, e := a.lock()
	if e != nil {
		return "", errors.New("kurulumdan önce açık Neon işlerini tamamlayın")
	}
	defer unlock()
	for _, name := range updateDestinations {
		if _, err := payloadDigest(filepath.Join(dir, name)); err != nil {
			return "", errors.New("güncelleme için CLI, panel ve lisans dosyasını içeren tam kurulum gerekli")
		}
	}
	if e = checkCLI(dir, currentVersion); e != nil {
		return "", e
	}
	if e = switchPayload(dir, payload, func(d string) error { return checkCLI(d, v.Version) }); e != nil {
		return "", e
	}
	return "Neon " + v.Version + " kuruldu. Açık paneli, simgeyi ve MCP bağlantılarını yeniden başlatın.", nil
}
