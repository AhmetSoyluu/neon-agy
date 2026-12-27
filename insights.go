package main

import (
	"context"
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
	var out [slots]estimate
	release, e := a.guard(meterGuard)
	if e != nil {
		return out
	}
	defer release()
	path := filepath.Join(a.root, "meter.bin")
	r := readings{}
	if loadPrivate(path, &r) != nil {
		return out
	}
	keep := readings{}
	for i, c := range cards {
		for j, q := range []Quota{c.Gemini, c.Other} {
			for _, bucket := range []*Bucket{q.Short, q.Weekly} {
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
				value := estimateMins(rows)
				field := &out[i].Gemini
				if j == 1 {
					field = &out[i].Other
				}
				if value > 0 && (*field == 0 || value < *field) {
					*field = value
				}
			}
		}
	}
	for k, rows := range r {
		if _, ok := keep[k]; !ok && len(rows) > 0 && now-rows[len(rows)-1].At < 3600000 {
			keep[k] = rows
		}
	}
	_ = savePrivate(path, keep)
	return out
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

const currentVersion = "4.0.0"

type updateInfo struct {
	Version string
	Checked int64
	Newer   bool
}

var versionPattern = regexp.MustCompile(`(?m)^const currentVersion\s*=\s*"([0-9]+\.[0-9]+\.[0-9]+)"`)

func newer(v string) bool {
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
func (a *App) updatePath() string { return filepath.Join(a.root, "release-check.json") }
func (a *App) lastVersion() (v updateInfo) {
	b, _ := os.ReadFile(a.updatePath())
	_ = json.Unmarshal(b, &v)
	return
}
func (a *App) remoteVersion() (updateInfo, error) {
	var v updateInfo
	ctx, cancel := context.WithTimeout(lifetime, 10*time.Second)
	defer cancel()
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
	v = updateInfo{string(m[1]), time.Now().UnixMilli(), newer(string(m[1]))}
	data, _ := json.Marshal(v)
	return v, atomicWrite(a.updatePath(), data)
}
func (a *App) checkVersion() error {
	v, e := a.remoteVersion()
	if e == nil {
		fmt.Println("Yerel", currentVersion, "• GitHub", v.Version)
		if v.Newer {
			fmt.Println("Yeni sürüm var • https://github.com/AhmetSoyluu/neon-agy")
		}
	}
	return e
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
		c, e := startConsole()
		if e != nil {
			return e
		}
		defer c.restore()
		opts := Options{Args: []string{"--remote-control"}, normalPermissions: true, interrupt: c.interrupt}
		a.cfg.Manual = true
		stop := markSession()
		defer stop()
		_ = ensureTray()
		return a.execute(opts, func(n int, o Options) Outcome { return a.interactive(c, n, o) }, a.inspect)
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
