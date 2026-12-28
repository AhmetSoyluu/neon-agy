package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

type Bucket struct {
	ID       string   `json:"id"`
	Window   string   `json:"window"`
	Fraction *float64 `json:"remaining_fraction"`
	Reset    string   `json:"reset_time"`
	Disabled bool     `json:"disabled"`
}
type Quota struct{ Weekly, Short *Bucket }

func group(model string) string {
	m := strings.ToLower(model)
	if strings.Contains(m, "claude") || strings.Contains(m, "gpt") || strings.Contains(m, "opus") || strings.Contains(m, "sonnet") {
		return "3p"
	}
	return "gemini"
}

func parseUsage(data []byte, model string) (Quota, error) {
	var packet struct {
		Status   string
		Response string
		Command  struct {
			Data struct {
				Groups []struct {
					Name    string
					Buckets []Bucket
				}
			}
		}
	}
	var q Quota
	if err := json.Unmarshal(data, &packet); err != nil || packet.Status != "SUCCESS" {
		return q, errors.New("agy usage --json yanıtı tanınmadı")
	}
	for _, g := range packet.Command.Data.Groups {
		for _, b := range g.Buckets {
			if !strings.HasPrefix(b.ID, group(model)+"-") {
				continue
			}
			// Some CLI builds omit the numeric zero when serializing.
			// Accept an explicit 0% in the matching CLI usage row only.
			if b.Fraction == nil && !b.Disabled {
				var name string
				switch b.Window {
				case "weekly":
					name = "Weekly Limit Remaining"
				case "5h":
					name = "Five Hour Limit Remaining"
				}
				for _, row := range strings.Split(packet.Response, "\n") {
					fields := strings.Split(row, "\t")
					if name != "" && len(fields) >= 3 && fields[0] == g.Name && fields[1] == name && strings.TrimSpace(fields[2]) == "0%" {
						zero := 0.0
						b.Fraction = &zero
						break
					}
				}
			}
			if b.Fraction != nil && (*b.Fraction < 0 || *b.Fraction > 1) {
				return q, errors.New("geçersiz kota değeri")
			}
			switch b.Window {
			case "weekly":
				q.Weekly = &b
			case "5h":
				q.Short = &b
			}
		}
	}
	if q.Weekly == nil && q.Short == nil {
		return q, errors.New("model grubunun kotası bulunamadı")
	}
	return q, nil
}
func (a *App) quota(n int, model string) (Quota, error) {
	out, err := a.query(n, "usage", "--json")
	if errors.Is(err, context.Canceled) {
		return Quota{}, err
	}
	if err != nil {
		return Quota{}, errors.New("kota sorgulanamadı")
	}
	return parseUsage(out, model)
}

func (q Quota) exhausted() (bool, time.Time) {
	var reset time.Time
	hit := false
	for _, b := range []*Bucket{q.Short, q.Weekly} {
		if b == nil || b.Disabled || b.Fraction == nil || *b.Fraction > 0 {
			continue
		}
		hit = true
		t, e := time.Parse(time.RFC3339, b.Reset)
		// A missing reset for one exhausted limit must not discard a
		// later known lower bound from the other limit.
		if e == nil && t.After(reset) {
			reset = t
		}
	}
	return hit, reset
}

// Keep the existing whole-percentage wire format for ordinary readings,
// but never turn a positive trace into a false exhaustion signal.
func quotaPct(b *Bucket) *float64 {
	if b == nil || b.Fraction == nil || b.Disabled {
		return nil
	}
	x := *b.Fraction * 100
	if x >= 1 {
		x = math.Round(x)
	}
	return &x
}

func pct(b *Bucket) string { return displayPct(quotaPct(b)) }

func displayPct(value *float64) string {
	if value == nil {
		return "  —  "
	}
	x := *value
	if x > 0 && x < 1 {
		return " <%1 "
	}
	return fmt.Sprintf("%-5s", fmt.Sprintf("%%%.0f", x))
}
func until(t time.Time) string {
	if t.IsZero() {
		return "yenilenme saati bilinmiyor"
	}
	return t.Local().Format("02.01.2006 15:04")
}

type Account struct {
	slot          int
	name          string
	q             Quota
	err, usageErr error
}

func (a *App) inspect(n int, model string) Account {
	info := Account{slot: n}
	info.name, info.err = a.verify(n)
	if info.err == nil {
		info.q, info.usageErr = a.quota(n, model)
	}
	return info
}

// A mean only describes equally weighted plan percentages, never a token count.
func average(list []Account, short bool) *Bucket {
	var total, count float64
	for _, s := range list {
		if s.err != nil {
			continue
		}
		b := s.q.Weekly
		if short {
			b = s.q.Short
		}
		if s.usageErr != nil || b == nil || b.Disabled || b.Fraction == nil {
			return nil
		}
		total += *b.Fraction
		count++
	}
	if count == 0 {
		return nil
	}
	total /= count
	return &Bucket{Fraction: &total}
}

func (a *App) accountsForModel(model string) [slots]Account {
	var wg sync.WaitGroup
	var list [slots]Account
	for n := 1; n <= slots; n++ {
		wg.Go(func() { list[n-1] = a.inspect(n, model) })
	}
	wg.Wait()
	a.observeReadings(model, list)
	return list
}

type quotaSummary struct {
	Bound     int      `json:"bound"`
	Verified  int      `json:"verified"`
	Positive  int      `json:"positive"`
	Exhausted int      `json:"exhausted"`
	Unknown   int      `json:"unknown"`
	ShortPct  *float64 `json:"short_pct,omitempty"`
	WeeklyPct *float64 `json:"weekly_pct,omitempty"`
}

// Combine independent time windows only when every linked account was
// measured. A missing login is unknown, never zero or a smaller denominator.
func (a *App) quotaSummary(list [slots]Account) quotaSummary {
	var s quotaSummary
	bound := make([]Account, 0, slots)
	for i, id := range a.cfg.IDs {
		if id == "" {
			continue
		}
		r := list[i]
		bound = append(bound, r)
		s.Bound++
		if r.err != nil {
			continue
		}
		s.Verified++
		if r.usageErr != nil {
			continue
		}
		if empty, _ := r.q.exhausted(); empty {
			s.Exhausted++
		} else if r.q.confirmedPositive() {
			s.Positive++
		}
	}
	s.Unknown = s.Bound - s.Positive - s.Exhausted
	if s.Verified == s.Bound {
		s.ShortPct = quotaPct(average(bound, true))
		s.WeeklyPct = quotaPct(average(bound, false))
	}
	return s
}

func (a *App) statusCommand(args []string) error {
	model, asJSON, _, err := quotaArgs(args, false)
	if err != nil {
		return err
	}
	if asJSON {
		return json.NewEncoder(os.Stdout).Encode(a.quotaReport(model, a.inspect))
	}
	return a.status(model)
}

func (a *App) status(model string) error {
	list := a.accountsForModel(model)
	fmt.Printf("\n  NEON    /    Antigravity CLI    •    %s\n\n", map[string]string{"gemini": "Gemini", "3p": "Claude ve GPT"}[group(model)])
	fmt.Println("     Hesap                       5 saat   Haftalık   Durum")
	fmt.Println("  ────────────────────────────────────────────────────────────────────")
	summary := a.quotaSummary(list)
	for _, s := range list {
		mark := " "
		if a.cfg.Active == s.slot {
			mark = "›"
		}
		if s.err != nil {
			fmt.Printf("  %s  %d   %s\n", mark, s.slot, s.err)
			continue
		}
		msg := "Hazır"
		if s.usageErr != nil {
			msg = "Kota bilgisi alınamadı"
		} else if hit, t := s.q.exhausted(); hit {
			msg = "Dolu · " + until(t)
		} else if s.q.Weekly == nil || s.q.Short == nil || s.q.Weekly.Fraction == nil || s.q.Short.Fraction == nil {
			msg = "Kısmi bilgi"
		}
		fmt.Printf("  %s  %d   %-22s  %s     %s    %s\n", mark, s.slot, mask(s.name), pct(s.q.Short), pct(s.q.Weekly), msg)
	}
	if summary.Bound >= 2 {
		fmt.Println("  ────────────────────────────────────────────────────────────────────")
		fmt.Printf("         %-22s  %s     %s    %d hesap\n", "Kalan kota ortalaması", displayPct(summary.ShortPct), displayPct(summary.WeeklyPct), summary.Bound)
	}
	fmt.Printf("\n  %d/3 hesap bağlı  •  %d doğrulandı  •  › son seçilen hesap\n", summary.Bound, summary.Verified)
	if summary.Bound > 0 {
		fmt.Printf("  %d hesapta kota var  •  %d dolu  •  %d belirsiz\n", summary.Positive, summary.Exhausted, summary.Unknown)
		fmt.Println("  Yüzdeler kalan kotayı gösterir. Eksik ölçüm varsa o dönemin ortalaması gösterilmez.")
	}
	if a.cfg.IDs[0] == "" || a.cfg.IDs[1] == "" {
		fmt.Println("  İlk iki hesabı bağlamak için neon kur komutunu çalıştırın.")
	}
	if a.cfg.IDs[2] == "" {
		fmt.Println("  Üçüncü hesap hazır olduğunda neon giris 3 komutunu çalıştırın.")
	}
	fmt.Println()
	return nil
}

// Only classify an error from the CLI's final result or its Stop event.
// Never scan model prose or tool output for switching instructions.
var quotaPattern = regexp.MustCompile("(?i)(quota[_ -](?:exhausted|exceeded|depleted)|(?:exhausted|exceeded|reached|hit|out of|no more|used up)[^\\n]{0,70}quota|quota[^\\n]{0,55}(?:exhausted|exceeded|depleted|used up|reset[ s]|has been reached)|(?:weekly|five.hour|5.hour|usage|model)[ _-]limit[^\\n]{0,35}(?:reached|exceeded|exhausted)|(?:reached|hit|exceeded)[^\\n]{0,40}(?:weekly|5.hour|usage|model) limit|kota[^\\n]{0,30}(?:tükendi|doldu|aşıldı|dolu))")
var ambiguousPattern = regexp.MustCompile("(?i)\\b429\\b|resource[_ ]exhausted|rate[_ -]?limit|too many requests")
var unrelatedPattern = regexp.MustCompile("(?i)disk quota|storage quota|drive quota|project quota|quota metric|per minute|requests per day|unauthenticated|permission denied|\\b(401|403)\\b|context (length|window)|cancelled|canceled|authentication required|no capacity|overloaded")

func quotaError(message string, confirmed bool) bool {
	if unrelatedPattern.MatchString(message) {
		return false
	}
	return quotaPattern.MatchString(message) || (confirmed && ambiguousPattern.MatchString(message))
}

// A quota stop can arrive before the status endpoint includes a reset.
// The in-process scheduler and the shared hub must agree on the next probe.
const estimatedCooldown = 90 * time.Second

type Pool struct {
	start, only           int
	sharedEmpty, balanced bool
	used                  [slots]bool
	known                 [slots]bool
	reset                 [slots]time.Time
	earliest              time.Time
	reserved              [slots]int
	reserveUntil          [slots]time.Time
}

// A terminal can stay open longer than a quota window. Recheck older
// accounts only after their reset is due. Never loop on a stale past reset.
func (p *Pool) remember(n int, until time.Time) {
	now := time.Now()
	p.used[n-1] = true
	p.known[n-1] = until.After(now)
	if p.known[n-1] {
		p.reset[n-1] = until
	} else {
		p.reset[n-1] = now.Add(estimatedCooldown)
	}
}

func (p *Pool) unavailable() error {
	message := "bu tur için kullanılabilir hesap kalmadı"
	if p.reserved != [slots]int{} {
		message += ". Terminal rezervi korundu. Ayarlar için neon kota yazın"
	}
	if !p.earliest.IsZero() {
		message += ". En erken bilinen yenilenme " + until(p.earliest)
	}
	return errors.New(message)
}
func (p *Pool) note(t time.Time) {
	if !t.IsZero() && (p.earliest.IsZero() || t.Before(p.earliest)) {
		p.earliest = t
	}
}
