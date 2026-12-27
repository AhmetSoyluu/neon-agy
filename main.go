package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
)

var desktopStart func()

func main() {
	args := os.Args[1:]
	fromPanel := len(args) > 0 && args[0] == "_project"
	if fromPanel {
		args = args[1:]
	}
	if desktopStart == nil && len(args) == 1 && (args[0] == "_stop" || args[0] == "_status" || args[0] == "_memory" || args[0] == "_write") {
		helper(args[0])
		return
	}
	if desktopStart == nil && len(args) == 1 && (args[0] == "cikis" || args[0] == "çıkış") {
		if err := exitNeon(); err != nil {
			fmt.Fprintln(os.Stderr, "  Neon •", err)
			os.Exit(1)
		}
		return
	}
	os.Exit(runNeon(args, fromPanel))
}

func runNeon(args []string, fromPanel bool) int {
	ctx, leave, err := joinLifetime(exitEvent)
	if err != nil {
		fmt.Fprintln(os.Stderr, "  Neon •", err)
		return 1
	}
	lifetime = ctx
	defer leave()
	if desktopStart != nil {
		desktopStart()
		return 0
	}
	err = dispatch(args)
	if ctx.Err() != nil {
		return 130
	}
	if err != nil {
		var code mediaExit
		if errors.As(err, &code) {
			return int(code)
		}
		fmt.Fprintln(os.Stderr, "\n  Neon •", err)
		if fromPanel {
			fmt.Println("  Kapatmak için Enter tuşuna basın.")
			done := make(chan struct{})
			go func() {
				_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
				close(done)
			}()
			select {
			case <-done:
			case <-ctx.Done():
			}
		}
		return 1
	}
	return 0
}

func slotArg(args []string) (int, error) {
	if len(args) != 2 {
		return 0, errors.New("bir hesap numarası girin (1, 2 veya 3)")
	}
	n, err := strconv.Atoi(args[1])
	if err != nil || n < 1 || n > slots {
		return 0, errors.New("geçersiz hesap numarası")
	}
	return n, nil
}

func dispatch(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "panel":
			return openDesktop()
		case "simge":
			return trayCommand(args[1:])
		case "kulak-goz":
			return mediaCommand(args[1:])
		case "sor", "izle", "dinle", "kare":
			return mediaCommand(args)
		case "_kg":
			return mediaWorker(args[1:])
		case "yardim", "--help", "-h", "help":
			fmt.Print(helpText)
			return nil
		case "--version":
			fmt.Println("Neon " + currentVersion + " • Windows / Antigravity CLI")
			return nil
		}
	}
	if os.Getenv("NEON_AGY_RUN") != "" {
		return errors.New("Neon içinden özyinelemeli başlatma kapalı. Ayrı bir terminalde neon çalıştırın")
	}
	a, err := openApp()
	if err != nil {
		return err
	}
	if len(args) > 0 && args[0] == "izin" {
		return a.permissionCommand(args[1:])
	}
	var command string
	if len(args) > 0 {
		command = args[0]
	}
	if command == "mcp" {
		return a.mcp(args[1:])
	}
	if command != "durum" && command != "doktor" {
		acquire := a.sessionLock
		switch command {
		case "sec", "giris", "yenile", "kur":
			acquire = a.lock
		}
		unlock, err := acquire()
		if err != nil {
			return err
		}
		defer unlock()
	}
	if err = a.load(); err != nil {
		return err
	}
	if len(args) > 0 {
		switch args[0] {
		case "doktor":
			repo := repository(a.cwd)
			a.project = repo
			if a.project == "" {
				a.project = canonical(a.cwd)
			}
			return a.doctorCommand(args[1:])
		case "durum":
			if len(args) == 1 {
				return a.status("")
			}
			if len(args) == 3 && args[1] == "--model" {
				return a.status(args[2])
			}
			return errors.New("neon durum [--model MODEL] biçimini kullanın")
		case "sec":
			n, err := slotArg(args)
			if err != nil {
				return err
			}
			email, err := a.verify(n)
			if err != nil {
				return err
			}
			a.cfg.Active = n
			if err = a.save(); err != nil {
				return err
			}
			a.record("selected", n, 0)
			fmt.Printf("  Hesap %d seçildi • %s\n", n, mask(email))
			return nil
		case "giris":
			n, err := slotArg(args)
			if err != nil {
				return err
			}
			if err := a.bind(n, false); err != nil {
				return err
			}
			if n > 1 {
				fmt.Printf("  İlk açılış ayarlarını yapmak için neon sec %d komutundan sonra neon çalıştırın.\n", n)
			}
			return nil
		case "yenile":
			n, err := slotArg(args)
			if err != nil {
				return err
			}
			return a.bind(n, true)
		case "kur":
			count := 2
			if len(args) > 1 {
				count, err = slotArg(args)
				if err != nil {
					return err
				}
			}
			return a.setup(count)
		}
	}
	if command == "yedekler" {
		a.printBackups()
		return nil
	}
	repo := repository(a.cwd)
	a.project = repo
	if a.project == "" {
		a.project = canonical(a.cwd)
	}
	switch command {
	case "sikistir":
		return a.compact(args[1:])
	case "auto", "kuyruk", "dal", "sablon", "şablon", "rapor", "gecmis", "geri", "proje", "temizle", "ozet", "model", "guncelle", "telefon", "gorsel", "denetle", "tahmin":
		ctx, stop := signal.NotifyContext(lifetime, os.Interrupt)
		defer stop()
		lifetime = ctx
		return a.studioCommand(command, args[1:])
	case "hafiza", "hafıza":
		return a.memoryCommand(args[1:])
	case "checkpoint":
		return a.checkpointCommand(args[1:])
	case "swarm":
		ctx, stop := signal.NotifyContext(lifetime, os.Interrupt)
		defer stop()
		lifetime = ctx
		return a.swarmCommand(args[1:])
	}
	var o Options
	if command == "kurtar" {
		if len(args) != 2 {
			return errors.New("neon kurtar UUID biçimini kullanın. Liste için neon yedekler")
		}
		if a.cfg.IDs == [slots]string{} {
			return errors.New("önce bir hesap bağlayın")
		}
		o, err = a.recoverOptions(args[1])
	} else {
		o, err = options(args)
	}
	if err != nil {
		return err
	}
	if a.cfg.IDs == [slots]string{} {
		return errors.New("önce neon kur komutuyla Google hesaplarınızı bağlayın")
	}
	if repo != "" && !o.noCheckpoint {
		if id, _, e := a.checkpoint(); e != nil {
			fmt.Fprintln(os.Stderr, "  Neon • Checkpoint alınamadı.", e)
		} else {
			fmt.Fprintln(os.Stderr, "  Neon • Checkpoint", id)
		}
	}
	stopIndicator := markSession()
	defer stopIndicator()
	// Monitoring is optional. A standalone CLI must still work without the panel.
	_ = ensureTray()
	if o.Print {
		ctx, stop := signal.NotifyContext(lifetime, os.Interrupt)
		defer stop()
		lifetime = ctx
		return a.execute(o, a.headless, a.inspect)
	}
	// Resolve once so a quota handoff retains the original terminal policy.
	a.applyTerminalPermissions(&o)
	c, err := startConsole()
	if err != nil {
		return err
	}
	defer c.restore()
	o.interrupt = c.interrupt
	return a.execute(o, func(n int, o Options) Outcome { return a.interactive(c, n, o) }, a.inspect)
}

const helpText = `
  NEON    /    Antigravity CLI

  neon                        Her terminalde bağımsız bir CLI oturumu aç
  neon auto [--ajan 1|2|3|otomatik] [--dal] "Görev"   Planla, uzmanlara böl, test et, düzelt ve incele
  neon kuyruk                 liste, ekle [--ajan ...] [--dal] "Görev", duzenle ID, one ID, temizle, baslat, duraklat, devam, tekrarla ID, iptal ID, kurtar ID, dogrula ID
  neon dal                    liste, uygula ID, sil ID — İzole neon/* dallarını yönet
  neon sablon                 liste, ekle AD [--ajan ...] [--dal] "Görev", kuyruk AD, calistir AD, sil AD
  neon rapor [--json|--md]    Proje görev özeti ve 7 günlük kullanım raporu
  neon doktor [--json] [--duzelt]  Kurulum, CLI kancaları, medya araçları ve disk durumunu denetle/onar
  neon temizle [--kuru|--tumu] Eski çalışma alanlarını, yamaları, önizlemeleri ve kontrol noktalarını temizle
  neon gecmis                 Projenin zaman çizelgesi ve değişiklik kimlikleri
  neon geri ID                Doğrulanmış değişiklik grubunu geri al
  neon sikistir [geri]        Son boşta olan konuşmayı yedekli sıkıştır
  neon ozet                   Oturum için kısa proje özeti
  neon proje                  İzin, hafıza, otomasyon, ajan, model, kontrol (test|siki), görsel ve devam ayarları
  neon model "Görev"          Kurulu modellerden öneri al
  neon tahmin                 Son ölçümlerden tahmini kalan süreyi gör
  neon denetle                Yerel değişiklikleri bağımsız ajana incelet
  neon gorsel [KLASÖR]        Yerel index.html sayfasını iki boyutta görüntüle
  neon telefon                Mobil erişim ve eşleştirme komutları
  neon mcp                    Claude Code ve Codex için stdio sunucusu
  neon guncelle [dogrula ZIP] GitHub sürümünü denetle veya indirilen paketin SHA-256 özetini doğrula
  neon swarm [--ajan ...] [--dal] "Görev"   Ayrı Git çalışma alanlarında planla, uygula ve sına
  neon hafiza                 Projenin notlarını, kararlarını ve görevlerini göster
  neon hafiza karar "Not"     Proje hafızasına karar yaz (ekle, gorev, bitti, sil)
  neon checkpoint             Git kontrol noktası oluştur (liste, ac KİMLİK)
  neon --bekleme              Kotalar dolunca beklemeden çık
  neon -p "İstek" --bekle     Kota yenilenince yeniden kontrol et
  neon --tekrar-yok           Geçici hatada otomatik kurtarmayı kapat
  neon --checkpoint-yok       Bu açılışta Git kontrol noktası oluşturma
  neon izin                   Terminalin kalıcı araç izni tercihini göster
  neon izin atla              Araç isteklerini tüm projelerde otomatik onayla
  neon izin normal            CLI'ın normal izin davranışına dön
  neon --onayli               Yalnızca bu oturumda normal izinleri kullan
  neon panel                  Neon Hesap Merkezi'ni aç
  neon simge                  Bildirim alanında Neon izleyicisini aç
  neon simge durum            İzleyici ve terminal durumunu göster
  neon simge kapat            Yalnızca bildirim simgesini kapat
  neon cikis                  Paneli, izleyiciyi ve Neon işlerini kapat
  neon -i "İstek"             İlk mesajı gönder ve oturumu açık tut
  neon -p "İstek"             Tek tur çalıştır ve yanıtı yaz
  neon devam                  Bu klasördeki son Neon konuşmasını aç
  neon yedekler               Yerel kota geçişi yedeklerini listele
  neon kurtar UUID            Kaydı aynı projede, otomatik mesaj göndermeden aç
  neon --conversation UUID    Belirli bir CLI konuşmasını sürdür
  neon kulak-goz              Ses ve video inceleme komutlarını göster
  neon kulak-goz kontrol      Medya araçlarını ve Gemini erişimini denetle
  neon kulak-goz claude kur   Claude Code için /kulak-goz komutunu ekle
  neon sor URL "Soru?" --sure 25 --gonder   YouTube kesitini gör ve dinle
  neon izle URL --kuru        YouTube incelemesini model çağırmadan planla
  neon dinle URL --gonder     Ses için zaman damgalı rapor hazırla
  neon kare URL 1:23          Belirtilen saniyedeki görüntüyü çıkar

  neon durum                  Gemini kotalarını ve bağlı hesapları gör
  neon durum --model claude   Diğer model grubunun kotalarını gör
  neon kur                    İlk iki hesabı bağla
  neon giris 3                Üçüncü hesabı ekle
  neon yenile 2               İkinci hesabın Google girişini yenile
  neon sec 1                  Başlangıç hesabını seç

  Seçenekler    --model   --effort   --mode   --sandbox   --agent   --add-dir
  Kısayollar    -c devam eder, Ctrl+D boş komut satırında çıkar.

  Neon oturumlarında ek AI kredi kullanımı kapalı başlar.
  Normal agy komutu bağımsız çalışır.

`
