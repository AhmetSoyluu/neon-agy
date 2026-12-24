package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strconv"
)

var desktopStart func()

func main() {
	if desktopStart != nil {
		desktopStart()
		return
	}
	args := os.Args[1:]
	fromPanel := len(args) > 0 && args[0] == "_project"
	if fromPanel {
		args = args[1:]
	}
	if len(args) == 1 && (args[0] == "_stop" || args[0] == "_status") {
		helper(args[0])
		return
	}
	err := dispatch(args)
	if err != nil {
		var code mediaExit
		if errors.As(err, &code) {
			os.Exit(int(code))
		}
		fmt.Fprintln(os.Stderr, "\n  Neon •", err)
		if fromPanel {
			fmt.Println("  Kapatmak için Enter tuşuna basın.")
			_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
		}
	}
	if err != nil {
		os.Exit(1)
	}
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
			fmt.Println("Neon 1.5.1 • Windows / Antigravity CLI")
			return nil
		}
	}
	if os.Getenv("NEON_AGY_RUN") != "" {
		return errors.New("bir Neon oturumunun içinde ikinci bir oturum başlatılamaz")
	}
	a, err := openApp()
	if err != nil {
		return err
	}
	if len(args) > 0 && args[0] == "izin" {
		return a.permissionCommand(args[1:])
	}
	if len(args) == 0 || args[0] != "durum" {
		unlock, err := a.lock()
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
	o, err := options(args)
	if err != nil {
		return err
	}
	if a.cfg.IDs == [slots]string{} {
		return errors.New("önce neon kur komutuyla Google hesaplarınızı bağlayın")
	}
	stopIndicator := markSession()
	defer stopIndicator()
	// Monitoring is optional. A standalone CLI must still work without the panel.
	_ = ensureTray()
	if o.Print {
		return a.execute(o, a.headless, a.inspect)
	}
	// Resolve once so a quota handoff retains the original terminal policy.
	a.applyTerminalPermissions(&o)
	c, err := startConsole()
	if err != nil {
		return err
	}
	defer c.restore()
	return a.execute(o, func(n int, o Options) Outcome { return a.interactive(c, n, o) }, a.inspect)
}

const helpText = `
  NEON    /    Antigravity CLI

  neon                        Etkileşimli Antigravity CLI oturumu
  neon izin                   Terminalin kalıcı araç izni tercihini göster
  neon izin atla              Araç isteklerini tüm projelerde otomatik onayla
  neon izin normal            CLI'ın normal izin davranışına dön
  neon --onayli               Yalnızca bu oturumda normal izinleri kullan
  neon panel                  Neon Hesap Merkezi'ni aç
  neon simge                  Bildirim alanında Neon izleyicisini aç
  neon simge durum            İzleyici ve terminal durumunu göster
  neon simge kapat            Yalnızca bildirim simgesini kapat
  neon -i "İstek"             İlk mesajı gönder ve oturumu açık tut
  neon -p "İstek"             Tek tur çalıştır ve yanıtı yaz
  neon devam                  Bu klasördeki son Neon konuşmasını aç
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
