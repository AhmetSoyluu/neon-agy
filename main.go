package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"slices"
	"strconv"
)

var desktopStart func()

func main() {
	args := os.Args[1:]
	if desktopStart == nil && len(args) == 1 && args[0] == "_pdf_text" {
		os.Exit(pdfTextWorker())
	}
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
	if desktopStart != nil || len(args) == 0 || args[0] == "mcp" || args[0] == "panel" || args[0] == "devam" || args[0] == "auto" {
		cleanPreviousInstall()
	}
	if desktopStart != nil {
		desktopStart()
		return 0
	}
	err = dispatch(args)
	if ctx.Err() != nil {
		return 130
	}
	if errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, "  Neon • İşlem durduruldu. Kayıtları görmek için neon oturumlar yazın.")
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

// Keep the offline list explicit. A new command needs the CLI until
// we verify that none of its modes can invoke agy or change a profile.
func worksOffline(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "doktor":
		return !slices.Contains(args[1:], "--duzelt")
	case "rota":
		return !slices.Contains(args[1:], "--canli")
	case "gece":
		return len(args) == 2 && args[1] == "rapor" || slices.Contains(args[1:], "--kuru")
	case "don", "dön":
		return len(args) == 1
	case "grup":
		return len(args) < 2 || args[1] != "ac"
	case "bekle", "github", "kota", "disk", "guncelle", "temizle":
		return true
	case "oturumlar", "yedekler", "rapor", "gorsel", "akis", "akış", "harita":
		return true
	}
	return false
}

func dispatch(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "prova":
			return rehearsalCommand(args[1:])
		case "panel":
			return openDesktop()
		case "simge":
			return trayCommand(args[1:])
		case "claude":
			return neonSkill(args[1:])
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
	// Local checksum verification also works before the first login or install.
	if len(args) > 1 && args[0] == "guncelle" && args[1] == "dogrula" {
		return (&App{}).updateCommand(args[1:])
	}
	a, err := openEnvironment(worksOffline(args))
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
	if command == "guncelle" && len(args) == 2 && args[1] == "kur" {
		msg, e := a.installLatest()
		if e == nil {
			fmt.Println(msg)
		}
		return e
	}
	if command == "bekle" {
		return a.waitCommand(args[1:])
	}
	if command == "mcp" {
		return a.mcp(args[1:])
	}
	if command != "doktor" {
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
	if command == "doktor" {
		a.project = repository(a.cwd)
		if a.project == "" {
			a.project = canonical(a.cwd)
		}
		return a.doctorCommand(args[1:])
	}
	if err = a.load(); err != nil {
		return err
	}
	if len(args) > 0 {
		switch args[0] {
		case "rota":
			return a.routeCommand(args[1:], a.inspect, os.Stdout)
		case "durum":
			return a.statusCommand(args[1:])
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
	if command == "" {
		_ = a.sweepIfDue()
	}
	if command == "oturumlar" {
		return a.historyCommand(args[1:])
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
	case "disk":
		return a.diskCommand(args[1:])
	case "_delegate":
		if len(args) != 2 {
			return errors.New("görev kimliği gerekli")
		}
		return a.delegateWorker(args[1])
	case "kota":
		return a.quotaPolicyCommand(args[1:], os.Stdout)
	case "gece":
		return a.nightCommand(args[1:])
	case "don", "dön":
		return a.recoveryBatchCommand(args[1:])
	case "github":
		return a.gitHubCommand(args[1:])
	case "grup":
		return a.groupCommand(args[1:])
	case "sikistir":
		return a.compact(args[1:])
	case "auto", "kuyruk", "dal", "sablon", "şablon", "rapor", "gecmis", "geri", "proje", "temizle", "ozet", "model", "guncelle", "telefon", "gorsel", "akis", "akış", "harita", "denetle", "tahmin":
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
			return errors.New("neon kurtar KİMLİK biçimini kullanın. Liste için neon yedekler")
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
	return a.runTerminal(o)
}

const helpText = `
  NEON    /    Antigravity CLI

  neon                        Her terminalde bağımsız bir CLI oturumu aç
  neon bekle PROJE KİMLİK...  İşler bitince kısa JSON döndür (kod 0 tümü, 3 bir kısmı, 1 hiçbiri başarılı)
  neon bekle PROJE --biri KİMLİK...  İlk biten işte dön
  neon gece --bitis 09:00 [--butce 24] [--kuru] [--surdur | "Görev"]
  neon gece rapor             Son gece çalışmasının şifreli proje raporu
  neon don [--ac|--gorevler]   Bekleyen konuşmaları veya yarım işleri seçerek sürdür
  neon kota [--json]          Hesap rezervi ve yenilenme önceliği
  neon kota rezerv HESAP YÜZDE | neon kota oncelik ac|kapat
  neon grup liste | kaydet AD ETİKET=KLASÖR ... | ac AD | sil AD
  neon github al NUMARA | goster ID | onayla ID | incele ID
  neon proje duzeltme 0–5     Testten sonra düzeltme turu sınırı
  neon kuyruk uyarla ID       Değişen Git tabanına göre yarım işi değerlendir
  neon auto [--ajan 1|2|3|otomatik] [--dal] "Görev"   Planla, uzmanlara böl, test et, düzelt ve incele
  neon kuyruk                 liste, ekle [--ajan ...] [--dal] "Görev", duzenle ID, one ID, temizle, baslat, duraklat, devam, tekrarla ID, iptal ID, surdur ID, kurtar ID, dogrula ID
  neon dal                    liste, uygula ID, sil ID — İzole neon/* dallarını yönet
  neon sablon                 liste, ekle AD [--ajan ...] [--dal] "Görev", kuyruk AD, calistir AD, sil AD
  neon prova [--json]         Üç terminalde çevrimdışı kota geçişini ve yedekleri sına
  neon oturumlar [--ara METİN] [--durum DURUM] [--json]   Bu klasördeki konuşmaları listele
  Durumlar                    acik, bekliyor, kontrol, yedek, eksik, hazir
  neon devam [KİMLİK] --incele  Devam mesajı göndermeden son adımı kontrol et
  neon rapor [--json|--md]    Proje görev özeti ve 7 günlük kullanım raporu
  neon doktor [--json] [--duzelt]  Kurulum, CLI kancaları, medya araçları ve disk durumunu denetle/onar
  neon temizle [--kuru|--tumu] Eski çalışma alanlarını, yamaları, önizlemeleri ve kontrol noktalarını temizle
  neon gecmis                 Projenin zaman çizelgesi ve değişiklik kimlikleri
  neon geri ID                Doğrulanmış değişiklik grubunu geri al
  neon sikistir [geri]        Son boşta olan konuşmayı yedekli sıkıştır
  neon ozet [--ara HEDEF]     Oturum için kısa proje özeti
  neon proje                  İzin, hafıza, otomasyon, ajan, model, kontrol, görsel ve devam ayarları
  neon proje butce 0–200      Auto için görev başına çağrı sınırı. 0 sınırsızdır
  neon proje mcp klasor ekle  Proje dışındaki bir klasörü MCP girdilerine aç (sil, liste)
  neon proje arac ekle        Test aracının klasörünü ekle (sil, liste)
  neon model [--neden] "Görev" Kurulu modellerden öneri al
  neon tahmin                 Son ölçümlerden tahmini kalan süreyi gör
  neon denetle                Yerel değişiklikleri bağımsız ajana incelet
  neon harita [HEDEF] [--json] İlgili dosyaları, bağlantıları ve testleri yerelde bul
  neon akis [KLASÖR] [--json]  Yerel sayfayı üç boyutta ve varsa neon.akis.json adımlarıyla sına
  neon gorsel [KLASÖR]        Yerel index.html sayfasını iki boyutta görüntüle
  neon telefon                Mobil erişim ve eşleştirme komutları
  neon mcp                    Claude Code ve Codex için stdio sunucusu
  neon claude kur             Claude Code için /neon becerisi (kur, durum, kaldir)
  neon disk [--json | temizle | sure GÜN] Önizlemeler ve geçici dosyalar, 0 = otomatik kapalı
  neon guncelle [kur | dogrula ZIP] GitHub sürümünü denetle, kur veya ZIP özetini doğrula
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
  neon kurtar KİMLİK          Yedeği aynı projede mesaj göndermeden aç (8 karakter veya UUID)
  neon --conversation UUID    Belirli bir CLI konuşmasını sürdür
  neon kulak-goz              Ses ve video inceleme komutlarını göster
  neon kulak-goz kontrol      Medya araçlarını ve Gemini erişimini denetle
  neon kulak-goz claude kur   Claude Code için /kulak-goz komutunu ekle
  neon sor URL "Soru?" --sure 25 --gonder   YouTube kesitini gör ve dinle
  neon izle URL --kuru        YouTube incelemesini model çağırmadan planla
  neon dinle URL --gonder     Ses için zaman damgalı rapor hazırla
  neon kare URL 1:23          Belirtilen saniyedeki görüntüyü çıkar

  neon rota [--model MODEL] [--canli] [--json]  Hesap sırasını ve oturum yükünü gör
  neon durum [--model MODEL] [--json]  Kalan kotaları, ortalamayı ve bağlı hesapları gör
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
