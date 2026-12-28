package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// Read status for bound profiles only. No prompt, model inference or
// reservation is made, even during an explicit live preview.
func (a *App) routeReadings(model string, inspect func(int, string) Account) [slots]Account {
	var list [slots]Account
	var wg sync.WaitGroup
	for i, id := range a.cfg.IDs {
		if id != "" {
			wg.Go(func() { list[i] = inspect(i+1, model) })
		}
	}
	wg.Wait()
	a.observeReadings(model, list)
	return list
}

func quotaArgs(args []string, allowLive bool) (string, bool, bool, error) {
	usage := errors.New("neon durum [--model MODEL] [--json]")
	if allowLive {
		usage = errors.New("neon rota [--model MODEL] [--canli] [--json]")
	}
	model, jsonOut, live := "", false, false
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--model" && model == "" && i+1 < len(args):
			i++
			model = args[i]
			if len(model) > 64 || strings.HasPrefix(model, "-") || strings.TrimSpace(model) == "" || allowLive && strings.EqualFold(model, "auto") ||
				strings.IndexFunc(model, func(r rune) bool { return r < 32 || r == 127 || allowLive && r == 32 }) >= 0 {
				return "", false, false, usage
			}
		case args[i] == "--json" && !jsonOut:
			jsonOut = true
		case allowLive && args[i] == "--canli" && !live:
			live = true
		default:
			return "", false, false, usage
		}
	}
	if model == "" {
		model = "gemini"
	}
	return model, jsonOut, live, nil
}

func (a *App) routeCommand(args []string, inspect func(int, string) Account, out io.Writer) error {
	model, jsonOut, live, err := quotaArgs(args, true)
	if err != nil {
		return err
	}
	var readings *[slots]Account
	if live {
		list := a.routeReadings(model, inspect)
		readings = &list
	}
	view, e := a.previewRoute(model, readings)
	if e != nil {
		return e
	}
	if jsonOut {
		return json.NewEncoder(out).Encode(view)
	}
	return view.printRoute(out)
}

func (r routePlan) printRoute(out io.Writer) error {
	label := "Gemini"
	if r.Group == "3p" {
		label = "Claude ve GPT"
	}
	mode := map[string]string{"manual": "yalnızca seçili hesap", "circular": "sırayla geçiş", "balanced": "dengeli dağıtım", "quota": "dengeli dağıtım, eşit yükte kalan kota"}[r.Policy]
	source := "yerel durum"
	if r.Live {
		source = "anlık kontrol"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "  %s • %s • %s\n", label, mode, source)
	switch {
	case r.Next > 0:
		order := make([]string, len(r.Order))
		for i, n := range r.Order {
			order[i] = fmt.Sprintf("Hesap %d", n)
		}
		fmt.Fprintln(&b, "  Kontrol sırası • "+strings.Join(order, " → "))
	case r.RetryAt > 0:
		what := "İlk kontrol"
		if r.Estimated {
			what = "Tahmini kontrol"
		}
		fmt.Fprintf(&b, "  %s • %s\n", what, time.UnixMilli(r.RetryAt).Local().Format("02.01 15:04:05"))
	default:
		fmt.Fprintln(&b, "  Uygun hesap bulunamadı.")
	}
	labels := map[string]string{"unbound": "bağlı değil", "manual": "otomatik geçiş kapalı", "cooldown": "beklemede", "auth": "giriş doğrulanamadı", "empty": "kota dolu", "probe": "başlatırken kontrol edilecek", "confirmed": "kota var", "unknown": "kota doğrulanamadı"}
	for _, item := range r.Slots {
		fmt.Fprintf(&b, "  Hesap %d  •  %d oturum  •  %s", item.Slot, item.Load, labels[item.State])
		if item.RetryAt > 0 {
			prefix := ""
			if item.Estimated {
				prefix = "tahmini "
			}
			fmt.Fprintf(&b, " · %s%s", prefix, time.UnixMilli(item.RetryAt).Local().Format("02.01 15:04:05"))
		} else if r.Policy == "quota" && item.Weight > 0 && item.State != "auth" && item.State != "empty" {
			fmt.Fprintf(&b, " · son seçim ağırlığı %d/100 (%s)", item.Weight, time.UnixMilli(item.MeasuredAt).Local().Format("15:04"))
		}
		if item.ReservePct > 0 {
			fmt.Fprintf(&b, " · terminal rezervi %%%d", item.ReservePct)
		}
		if f := item.Forecast; f != nil {
			window := "5 saatlik"
			if f.Window == "weekly" {
				window = "haftalık"
			}
			fmt.Fprintf(&b, " · %s limit bu hızla yaklaşık %d dk sonra dolar (%d ölçüm, %s)", window, f.Minutes, f.Samples, time.UnixMilli(f.MeasuredAt).Local().Format("15:04"))
		}
		b.WriteByte('\n')
	}
	if r.Priority {
		fmt.Fprintln(&b, "  Yenilenmede terminal önceliği açık.")
	}
	for _, j := range r.Waiting {
		label := "arka plan"
		if j.Kind == "terminal" {
			label = "terminal"
		}
		fmt.Fprintf(&b, "  Bekleyen %d · %s · kontrol %s\n", j.Position, label, time.UnixMilli(j.ReadyAt).Local().Format("02.01 15:04:05"))
	}
	fmt.Fprintln(&b, "  Önizleme hesap ayırmaz. Yük ve kota değişirse sıra yeniden hesaplanır.")
	if !r.Live {
		fmt.Fprintln(&b, "  Güncel kullanım bilgisi için --canli ekleyin.")
	}
	_, err := io.WriteString(out, b.String())
	return err
}
