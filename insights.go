package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type sample struct {
	At       int64
	Fraction float64
	Reset    string
}
type readings map[string][]sample
type estimate struct{ Gemini, Other int }
type QuotaTrend struct {
	Points []int   `json:"Points,omitempty"`
	Rate   float64 `json:"Rate,omitempty"`
}
type TrendSet struct {
	Gemini, Other QuotaTrend
}

func buildTrend(rows []sample) QuotaTrend {
	if len(rows) < 2 {
		return QuotaTrend{}
	}
	const maxPoints = 24
	var pts []int
	if len(rows) <= maxPoints {
		pts = make([]int, len(rows))
		for i, s := range rows {
			pts[i] = max(0, min(100, int(math.Round(s.Fraction*100))))
		}
	} else {
		pts = make([]int, maxPoints)
		for i := range maxPoints {
			idx := i * (len(rows) - 1) / (maxPoints - 1)
			pts[i] = max(0, min(100, int(math.Round(rows[idx].Fraction*100))))
		}
	}
	var rate float64
	if len(rows) >= 3 {
		first, last := rows[0], rows[len(rows)-1]
		dt := float64(last.At-first.At) / 60000
		used := first.Fraction - last.Fraction
		if dt >= 5 && used >= 0.005 {
			rate = math.Round((used/(dt/60.0))*1000) / 10
		}
	}
	return QuotaTrend{Points: pts, Rate: rate}
}

func estimateMins(rows []sample) int {
	if len(rows) < 3 {
		return 0
	}
	first, last := rows[0], rows[len(rows)-1]
	dt := float64(last.At-first.At) / 60000
	used := first.Fraction - last.Fraction
	if dt < 5 || used < 0.005 || last.Fraction <= 0 {
		return 0
	}
	mins := dt * last.Fraction / used
	if reset, e := time.Parse(time.RFC3339, last.Reset); e == nil && reset.Sub(time.UnixMilli(last.At)).Minutes() <= mins {
		return 0
	}
	return max(1, int(math.Ceil(mins)))
}
func (a *App) meter(cards [slots]PanelAccount, now int64) [slots]estimate {
	out, _ := a.meterWithTrends(cards, now)
	return out
}
func (a *App) meterWithTrends(cards [slots]PanelAccount, now int64) ([slots]estimate, [slots]TrendSet) {
	var out [slots]estimate
	var trends [slots]TrendSet
	release, e := a.guard(meterGuard)
	if e != nil {
		return out, trends
	}
	defer release()
	path := filepath.Join(a.root, "meter.bin")
	r := readings{}
	if loadPrivate(path, &r) != nil {
		return out, trends
	}
	keep := readings{}
	for i, c := range cards {
		for j, q := range []Quota{c.Gemini, c.Other} {
			var shortRows, weeklyRows []sample
			for bi, bucket := range []*Bucket{q.Short, q.Weekly} {
				if !c.Ready || bucket == nil || bucket.Fraction == nil || bucket.Disabled || a.cfg.IDs[i] == "" {
					continue
				}
				key := a.cfg.IDs[i] + "/" + bucket.ID
				rows := r[key]
				if len(rows) > 0 {
					prev := rows[len(rows)-1]
					if prev.Reset != bucket.Reset || prev.Fraction < *bucket.Fraction || now-prev.At > 3600000 || now < prev.At {
						rows = nil
					}
				}
				if len(rows) == 0 || now-rows[len(rows)-1].At >= 30000 {
					rows = append(rows, sample{now, *bucket.Fraction, bucket.Reset})
				}
				rows = rows[max(0, len(rows)-120):]
				keep[key] = rows
				if bi == 0 {
					shortRows = rows
				} else {
					weeklyRows = rows
				}
				value := estimateMins(rows)
				field := &out[i].Gemini
				if j == 1 {
					field = &out[i].Other
				}
				if value > 0 && (*field == 0 || value < *field) {
					*field = value
				}
			}
			chosen := shortRows
			if len(chosen) < 2 {
				chosen = weeklyRows
			}
			if j == 0 {
				trends[i].Gemini = buildTrend(chosen)
			} else {
				trends[i].Other = buildTrend(chosen)
			}
		}
	}
	for k, rows := range r {
		if _, ok := keep[k]; !ok && len(rows) > 0 && now-rows[len(rows)-1].At < 3600000 {
			keep[k] = rows
		}
	}
	_ = savePrivate(path, keep)
	return out, trends
}
func (a *App) forecastCLI() error {
	snap, e := a.snapshot()
	if e != nil {
		return e
	}
	for i, c := range snap.Cards {
		if c.Ready {
			fmt.Printf("Hesap %d • Gemini %s • Claude/GPT %s\n", i+1, durationLabel(c.ETA.Gemini), durationLabel(c.ETA.Other))
		}
	}
	return nil
}
func durationLabel(n int) string {
	if n < 1 {
		return "tahmin yok"
	}
	return fmt.Sprintf("yaklaşık %d dk", n)
}

const currentVersion = "5.0.0"

type updateInfo struct {
	Version   string
	Checked   int64
	Newer     bool
	URL       string `json:",omitempty"`
	Asset     string `json:",omitempty"`
	SHA256URL string `json:",omitempty"`
}

var versionPattern = regexp.MustCompile(`(?m)^const currentVersion\s*=\s*"([0-9]+\.[0-9]+\.[0-9]+)"`)
var semverExact = regexp.MustCompile(`^(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})\.(0|[1-9][0-9]{0,8})$`)
var sha256HexPattern = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

func newer(v string) bool {
	if !semverExact.MatchString(v) {
		return false
	}
	candidate := strings.Split(v, ".")
	if len(candidate) != 3 {
		return false
	}
	for i, s := range strings.Split(currentVersion, ".") {
		x, e := strconv.Atoi(candidate[i])
		y, _ := strconv.Atoi(s)
		if e != nil {
			return false
		}
		if x != y {
			return x > y
		}
	}
	return false
}

const releasePage = "https://github.com/AhmetSoyluu/neon-agy/releases"

// Treat the release page and the Windows x64 archive/checksum as a single
// versioned set. Do not select a different platform or a cross-version pair.
func (v updateInfo) normalized() updateInfo {
	if !semverExact.MatchString(v.Version) {
		return updateInfo{}
	}
	v.Newer = newer(v.Version)
	if v.URL != releasePage && v.URL != releasePage+"/tag/v"+v.Version && v.URL != releasePage+"/tag/"+v.Version {
		v.URL = ""
	}
	name := "neon-" + v.Version + "-windows-x64.zip"
	allowed := releasePage + "/download/"
	if (v.Asset != allowed+"v"+v.Version+"/"+name && v.Asset != allowed+v.Version+"/"+name) || v.SHA256URL != v.Asset+".sha256" {
		v.Asset, v.SHA256URL = "", ""
	}
	return v
}

func parseReleaseJSON(raw []byte, now int64) (updateInfo, bool) {
	var rel struct {
		TagName           string `json:"tag_name"`
		HTMLURL           string `json:"html_url"`
		Draft, Prerelease bool
		Assets            []struct {
			Name               string `json:"name"`
			BrowserDownloadURL string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if json.Unmarshal(raw, &rel) != nil || rel.Draft || rel.Prerelease {
		return updateInfo{}, false
	}
	ver := strings.TrimPrefix(rel.TagName, "v")
	if !semverExact.MatchString(ver) {
		return updateInfo{}, false
	}
	info := updateInfo{Version: ver, Checked: now, URL: rel.HTMLURL}
	name := "neon-" + ver + "-windows-x64.zip"
	base := releasePage + "/download/" + rel.TagName + "/"
	for _, asset := range rel.Assets {
		if asset.BrowserDownloadURL != base+asset.Name {
			continue
		}
		switch asset.Name {
		case name:
			info.Asset = asset.BrowserDownloadURL
		case name + ".sha256":
			info.SHA256URL = asset.BrowserDownloadURL
		}
	}
	return info.normalized(), true
}

func parseSHA256File(raw []byte, filename string) (string, error) {
	text := strings.TrimSpace(strings.TrimPrefix(string(raw), "\ufeff"))
	if sha256HexPattern.MatchString(text) {
		return strings.ToLower(text), nil
	}
	base := filepath.Base(filename)
	var matched string
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		if len(line) < 66 || (line[64] != ' ' && line[64] != '\t') || !sha256HexPattern.MatchString(line[:64]) {
			continue
		}
		name := strings.TrimPrefix(strings.TrimSpace(line[64:]), "*")
		name = strings.TrimPrefix(strings.TrimPrefix(name, "./"), ".\\")
		if !strings.EqualFold(name, base) {
			continue
		}
		hash := strings.ToLower(line[:64])
		if matched != "" && matched != hash {
			return "", errors.New("aynı dosya için çelişen SHA-256 özetleri")
		}
		matched = hash
	}
	if matched == "" {
		return "", errors.New("bu dosya adı için geçerli SHA-256 özeti bulunamadı")
	}
	return matched, nil
}

func readChecksumFile(file string) ([]byte, error) {
	const maxSize = 1 << 20
	st, err := os.Lstat(file)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > maxSize {
		return nil, errors.New("özet dosyası en çok 1 MiB olabilir")
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	if len(data) > maxSize {
		return nil, errors.New("özet dosyası çok büyük")
	}
	return data, err
}

func verifyFileSHA256(filePath, expectedHex string) (string, bool, error) {
	expected := strings.ToLower(strings.TrimSpace(expectedHex))
	if !sha256HexPattern.MatchString(expected) {
		return "", false, errors.New("geçersiz SHA-256 özeti (64 onaltılık karakter gerekli)")
	}
	info, err := os.Lstat(filePath)
	if err != nil || !info.Mode().IsRegular() {
		return "", false, errors.New("doğrulanacak dosya bulunamadı")
	}
	f, err := os.Open(filePath)
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", false, err
	}
	actual := hex.EncodeToString(h.Sum(nil))
	return actual, subtle.ConstantTimeCompare([]byte(actual), []byte(expected)) == 1, nil
}

func (a *App) updatePath() string { return filepath.Join(a.root, "release-check.json") }
func (a *App) lastVersion() (v updateInfo) {
	b, _ := os.ReadFile(a.updatePath())
	if json.Unmarshal(b, &v) != nil {
		return updateInfo{}
	}
	return v.normalized()
}
func (a *App) remoteVersion() (updateInfo, error) {
	var v updateInfo
	ctx, cancel := context.WithTimeout(lifetime, 10*time.Second)
	defer cancel()
	if req, e := http.NewRequestWithContext(ctx, "GET", "https://api.github.com/repos/AhmetSoyluu/neon-agy/releases/latest", nil); e == nil {
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("User-Agent", "neon-agy/"+currentVersion)
		if resp, e := http.DefaultClient.Do(req); e == nil {
			b, rErr := io.ReadAll(io.LimitReader(resp.Body, 128<<10))
			resp.Body.Close()
			if rErr == nil && resp.StatusCode == 200 {
				if parsed, ok := parseReleaseJSON(b, time.Now().UnixMilli()); ok {
					data, _ := json.Marshal(parsed)
					return parsed, atomicWrite(a.updatePath(), data)
				}
			}
		}
	}
	req, e := http.NewRequestWithContext(ctx, "GET", "https://raw.githubusercontent.com/AhmetSoyluu/neon-agy/main/insights.go", nil)
	if e != nil {
		return v, e
	}
	resp, e := http.DefaultClient.Do(req)
	if e != nil {
		return v, e
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return v, fmt.Errorf("GitHub sürümü okunamadı (%d)", resp.StatusCode)
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, 128<<10))
	if e != nil {
		return v, e
	}
	m := versionPattern.FindSubmatch(b)
	if m == nil {
		return v, errors.New("sürüm doğrulanamadı")
	}
	v = updateInfo{Version: string(m[1]), Checked: time.Now().UnixMilli(), Newer: newer(string(m[1])), URL: "https://github.com/AhmetSoyluu/neon-agy/releases"}
	data, _ := json.Marshal(v)
	return v, atomicWrite(a.updatePath(), data)
}
func (a *App) checkVersion() error {
	v, e := a.remoteVersion()
	if e == nil {
		fmt.Println("Yerel", currentVersion, "• GitHub", v.Version)
		if v.Newer {
			link := v.URL
			if link == "" {
				link = "https://github.com/AhmetSoyluu/neon-agy/releases"
			}
			fmt.Println("Yeni sürüm var •", link)
		}
	}
	return e
}
func (a *App) updateCommand(args []string) error {
	if len(args) == 0 {
		return a.checkVersion()
	}
	if args[0] == "dogrula" && (len(args) == 2 || len(args) == 3) {
		target := args[1]
		var expected string
		if len(args) == 3 && sha256HexPattern.MatchString(strings.TrimSpace(args[2])) {
			expected = strings.TrimSpace(args[2])
		} else {
			shaPath := target + ".sha256"
			if len(args) == 3 {
				shaPath = args[2]
			}
			raw, err := readChecksumFile(shaPath)
			if err != nil {
				return fmt.Errorf("SHA-256 dosyası okunamadı (%s): %w", shaPath, err)
			}
			expected, err = parseSHA256File(raw, target)
			if err != nil {
				return err
			}
		}
		actual, ok, err := verifyFileSHA256(target, expected)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("SHA-256 uyuşmuyor! Beklenen: %s • Hesaplanan: %s", strings.ToLower(expected), actual)
		}
		fmt.Printf("  ✓ SHA-256 doğrulandı • %s\n", actual)
		return nil
	}
	return errors.New("neon guncelle [dogrula DOSYA.zip [HASH|DOSYA.sha256]]")
}
func (a *App) mobile(args []string) error {
	if len(args) == 0 {
		fmt.Println("neon telefon ac | durum | kapat | esle | oturum • Seçili hesabın Antigravity Remote Control bağlantısı")
		return nil
	}
	if len(args) != 1 {
		return errors.New("tek bir telefon komutu girin")
	}
	n := a.cfg.Active
	if _, e := a.verify(n); e != nil {
		return e
	}
	if args[0] == "oturum" {
		opts := Options{Args: []string{"--remote-control"}, normalPermissions: true}
		a.cfg.Manual = true
		stop := markSession()
		defer stop()
		_ = ensureTray()
		return a.runTerminal(opts)
	}
	command, ok := map[string][]string{"ac": {"start", "--session"}, "kapat": {"stop"}, "durum": {"status"}, "esle": {"pair"}}[args[0]]
	if !ok {
		return errors.New("geçersiz telefon komutu")
	}
	cmd := exec.CommandContext(lifetime, a.cli, append([]string{"remote-control"}, command...)...)
	cmd.Env = a.env(n)
	cmd.Dir = a.cwd
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
func (a *App) compact(args []string) error {
	o := Options{Continue: true}
	if e := a.restore(&o); e != nil {
		return e
	}
	if o.Pending {
		return errors.New("kota geçişi bekleyen konuşma sıkıştırılamaz")
	}
	var lease conversationLease
	if e := lease.claim(o.ID); e != nil {
		return e
	}
	defer lease.close()
	flags := []string{"conversations", "compact", "--yes"}
	if len(args) == 1 && args[0] == "geri" {
		flags = append(flags, "--undo")
	} else if len(args) != 0 {
		return errors.New("neon sikistir [geri]")
	}
	cmd := exec.CommandContext(lifetime, a.cli, append(flags, o.ID)...)
	cmd.Env = a.env(a.cfg.Active)
	cmd.Dir = a.cwd
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}
