<p align="center"><img src="panel/mark.png" width="90" alt="Neon"></p>

# Neon Hesap Merkezi

Windows’ta aynı kişiye ait en fazla üç Google hesabıyla Antigravity CLI kullanın. Panelde her hesabın kalan kotasını ve yenilenme zamanını izleyin. Otomatik geçiş açıkken Neon, kota sınırına ulaşan hesabın yerine sıradaki uygun hesapla kayıtlı konuşmayı sürdürmeyi dener. İki hesapla kullanım için üçüncü yuvayı boş bırakabilirsiniz.

**`neon`** proje klasöründe Antigravity terminalini, **`neon panel`** masaüstü uygulamasını açar. Terminali kullanırken panel kapalı kalabilir. Normal `agy` komutu ve daha önce açılmış oturumlar bağımsız çalışır.

## Neon 4.4 görev merkezi

En az bir commit bulunan güvenilir bir Git projesinde çalıştırın.

```powershell
neon auto "Ürün aramasına kategori filtresi ve test ekle"
neon auto --ajan 1 --dal "README içindeki yazım hatasını düzelt"
neon kuyruk ekle "Arama sonuçlarının mobil görünümünü düzelt"
neon kuyruk ekle --ajan 2 --dal "Boş sonuç durumunu sına"
neon kuyruk duzenle ID "Yeni görev açıklaması"
neon kuyruk one ID
neon kuyruk temizle
neon kuyruk baslat
neon dal liste
neon dal uygula ID
neon dal sil ID
neon sablon ekle testler --ajan 2 --dal "Eksik birim testlerini tamamla"
neon sablon kuyruk testler
neon rapor --md
neon doktor --duzelt
neon temizle --kuru
```

- **Otonom çalışma, izole dal yaşam döngüsü (`--dal`, `neon dal`) ve uzman dökümü.** `auto` yalnız verdiğiniz görevi başlatır. `--ajan 1|2|3|otomatik` uzman sayısını belirler; `1` seçildiğinde planlama adımı atlanır ve tek çalışma kopyası kullanılır. `otomatik` modda planlayıcı işin kapsamına göre 1 ile 3 arası bağımsız görev çıkarır. 2–3 uzman planlandığında planlayıcı çakışmayan dosya veya klasör kapsamları belirler; Neon bu kapsamı kanca (`claimFile`) ve yama toplama aşamasında denetler (`hub.json` içinde yalnız SHA-256 özetleri tutulur). Her uzmanın rolü, süresi, dokunduğu dosyaları ve gizli bilgiden arındırılmış özeti görev kaydında saklanır. `--dal` seçeneği doğrulanan yamayı çalışma ağacınıza uygulamak yerine yerel bir `neon/<id>` dalına commit eder. `neon dal liste`, `neon dal uygula ID` (temiz çalışma ağacında ileri sarma veya yama uygulama) ve `neon dal sil ID` (yalnızca etkin olmayan `neon/*` dalları) ile dal yaşam döngüsü güvenle yönetilir. Uzmanlar ayrı Git kopyalarında çalışır ve ayrı bir ajan birleşen değişiklikleri dosya ve `@@` blok sınırlarında bölerek inceler. `neon denetle` izlenen yerel değişiklikleri de inceletebilir. Planlama, ajanlar, görsel inceleme ve düzeltmeler ayrı model çağrıları yapar.
- **Test, sıkı kalite kapısı ve düzeltme.** Proje kökü ve 1. düzey alt klasörlerde (`panel/`, `web/`, `frontend/`, `backend/`, `api/`, `client/`, `server/`) `go test`, `cargo test`, `pytest`, `python -m unittest`, `dotnet test` ve `pnpm`/`yarn`/`npm test` algılanır. `neon proje kontrol siki` etkinleştirildiğinde rastgele kabuk komutu açmadan yalnız izinli ek kontroller (`go vet ./...`, `cargo clippy --offline --all-targets`, `package.json` içinde varsa `typecheck` ve `lint`) çalıştırılır. Test komutu bulunmazsa yalnız Git ve inceleme kontrolleri yapılır. Test, görünüm veya inceleme itirazı üzerine en fazla iki düzeltme ve yeniden test yapılır. Çakışan dosyalar ve geçersiz inceleme yanıtları işlemi durdurur. Çalışma kopyası bir güvenlik sınırı değildir. Projenin testleri Windows hesabınızla çalışır.
- **Görsel doğrulama.** Yerel statik `index.html` bulunursa Edge veya Chrome ile 1440×960 ve 390×844 ekran görüntüleri alınır. Otomatik denetim iki PNG'yi Gemini'ye gönderir ve her dosya için tamamlanmış bir okuma arar. `neon proje gorsel kapat` bu adımı proje bazında devre dışı bırakır. Dinamik sunucu, uzak kaynaklar ve oturum açma gerektiren sayfalarda gerçek kullanıcı akışını doğrulamaz. `neon gorsel [KLASÖR]` yalnız yerel ekran görüntülerini kaydeder. Başlangıç klasörleri proje kökü, dist, build, public, web ve frontend'dir.
- **Kuyruk, görev şablonları (`neon sablon`) ve kesintiler.** `neon kuyruk` listeyi, seçilen modeli, varsa izole dal adını ve kısa hata özetini gösterir. `neon kuyruk duzenle ID [--ajan ...] "Metin"` sıradaki bir görevin açıklamasını ve isteğe bağlı uzman sayısını günceller. `neon kuyruk one|sonraya|basa|sona ID` sıradaki görevlerin önceliğini değiştirir. `neon kuyruk temizle` biten, başarısız veya iptal edilmiş kayıtları listeden siler (sıradaki ve kesilenler korunur). `neon sablon ekle|liste|kuyruk|calistir|sil` proje bazlı en fazla 24 tekrar kullanılabilir görev şablonunu şifreli saklar (gizli anahtar içeren metinler reddedilir). `neon kuyruk duraklat` mevcut görevden sonra durur. `neon kuyruk devam` çalışmayı sürdürür. `neon kuyruk tekrarla ID` başarısız, iptal edilmiş veya değişiklik üretmemiş bir görevi aynı metin, uzman sayısı ve dal ayarıyla yeniden sıraya ekler. Sonraki görev önceki görevlerin oluşturduğu dosyaları geçici Git dizininden görür (dal modundaki görevler hariç). İlgisiz izlenmeyen dosyalar dahil edilmez. Varsayılan olarak ilk hatada kuyruk durur (`neon proje devam ac` ile sıradaki göreve geçebilir). Açılışta sahip işlemi kalmayan işler kesildi olarak görünür. `neon kuyruk kurtar ID` yalnız doğrulanmış ve uyumlu yamayı uygular. Birleşmiş ama henüz onaylanmamış sonuçlarda `neon kuyruk dogrula ID` test ve model denetimlerini yeniden çalıştırır. Bu işlem kota kullanır. Daha erken kesintide çalışma kopyalarını inceleyip `neon kuyruk iptal ID` kullanın. Yeniden başlatmada kendiliğinden komut çalışmaz.
- **Sistem tanı ve hızlı onarım (`neon doktor`).** `neon doktor [--json]` salt okunur olarak `agy.exe`, `git`, bağlı hesap sayısı (e-posta sızdırmadan), üç yuvanın `hooks.json` durumu, tarayıcı, medya araçları, eklentiler, bildirim simgesi, disk temizlik önizlemesi ve aktif proje kuyruk durumunu raporlar. `neon doktor --duzelt` bozuk `hooks.json` dosyalarını `.bak` yedeği alıp onarır (geçerli kullanıcı kancalarını korur), standart disk temizliğini çalıştırır ve kapalıysa bildirim simgesini başlatır.
- **Proje ve 7 günlük kullanım raporu (`neon rapor`).** `neon rapor [--json|--md]` aktif projenin görev dağılımını, ortalama süresini, model kullanımını ve şifreli 7 günlük sayaçlarını (tamamlanan/hatalı görev, hesap geçiş sayısı; e-posta ve prompt içermez) özetler.
- **Disk temizliği.** `neon temizle --kuru` silinecek eski çalışma alanlarını, gereksiz yamaları, önizlemeleri ve 20'den eski kontrol noktalarını listeler. `neon temizle` temizliği uygular; çalışan oturumlar, kesilen görevler, başka projelere ait çalışma kopyaları ve geçerli HEAD için geri alınabilir yamalar korunur. `--tumu` seçeneği eski başarısız çalışma alanlarını ve 5'ten eski kontrol noktalarını da kapsar.
- **Değişiklik geçmişi.** `neon gecmis` aşamaları listeler. `neon geri ID` tamamlanmış bir Auto görevini tersine çevirir (dal modundaki görevler çalışma ağacını değiştirmediği için geri alınmaz). HEAD veya ilgili dosyalardaki içerik değiştiyse durur. Panelde aynı işlem **Geri al** düğmesiyle yapılır. Orijinal dosyalar ve yama Windows kullanıcı hesabıyla şifrelenerek saklanır. Sınırlar yama için 16 MB, özgün dosyaların toplamı için 48 MB'tır.
- **Canlı panel.** Üst çubukta ve `Ctrl+K` kısayoluyla açılan **Hızlı Komut Paleti** (ayrıca `/` ile görev arama, `N` ile yeni görev), hesap kartlarında inline SVG **kota tüketim eğrisi (sparkline)** ve saatlik hız (`%/sa`), ayarlarda **Eşit yükte kotası yüksek hesabı seç** seçeneği bulunur. En fazla 12 son proje saklanır ve **Projeyi sabitle** ile önemli projeler liste dışında kalmadan üstte tutulur. Görev merkezinde **durum filtreleri**, anlık **arama**, **Bitenleri temizle**, **Rapor** (7 günlük grafik + **Markdown kopyala**), sıradaki görevlerde **Öne al** ve **Düzenle**, dal modundaki görevlerde **Dalı uygula / Dalı sil**, **İncele** penceresinde **uzman dökümü** kartları ile `+`/`-` özetli ve **Panoya kopyala** düğmeli **Yamayı göster** diff görünümü, üst çubukta tek tıkla salt okunur **Denetle** ve alt çubukta tek tıkla onarım destekli **Sistem** (doktor) düğmesi bulunur. **Hafıza** düğmesiyle proje notları/kararları/görevleri eklenip yönetilebilir, **Proje** düğmesiyle izin, varsayılan uzman sayısı, model seviyesi, doğrulama seviyesi (`test`/`siki`), görsel doğrulama, hatada devam, otomasyon, otomatik hafıza ve MCP ayarları değiştirilebilir, **Temizle** düğmesiyle disk temizliği önizlenip uygulanabilir. Oturumlar bölümü uzmanı, hesabı ve desteklenen araçlarda son düzenlenen dosyayı gösterir. Sağ alttaki simge tamamlanma, açık onay isteği, hata, geçiş bildirimleri ve hızlı eylemleri (Terminali aç, Otomatik geçiş, Hesap seçimi) taşır. **Görev ekle** penceresinde kayıtlı **şablonlar** seçilebilir/kaydedilebilir, uzman sayısı ve `--dal` seçilebilir, `Ctrl+Enter` ile sıraya eklenebilir ve **Sesle yaz** Windows sesle yazmayı açar. Mikrofon ve dil desteği gereklidir. Çalışan kuyruk yeni işleri alabilir.
- **Otomatik hafıza.** Uygun Stop olaylarında son kullanıcı metninden `Karar:`, `Tercih:`, `Çözüm:` ve `Bundan sonra` ile başlayan kısa satırlar alınır. Tamamlanan otomasyonların inceleme özetleri yeni proje bağlamına eklenir. Bu içerik modele gidebilir. Hassas bilgileri girmeyin. `neon proje hafiza kapat` otomatik kaydı ve aktarımını durdurur, elle girilen notlar korunur. `neon ozet` kısa bağlamı gösterir. `neon sikistir` CLI'ın yedekli sıkıştırmasını son boşta olan konuşmaya uygular, `neon sikistir geri` yedeği geri açar.
- **Model ve kota.** `neon model "Görev"` yerel CLI kataloğundan görev uzunluğu, anahtar kelimeler ve proje model seviyesi (`neon proje model auto|low|medium|high`) ile Gemini seviyesi önerir. Auto bu seçimi kullanır. Normal CLI için `neon --model auto -i "Görev"` yazın. `neon tahmin` ve panel, aynı kota döneminde en az beş dakika ve üç ölçümden sonra doğrusal tüketim tahmini sunar. Sıfırlanma daha yakınsa veya tüketim ölçülemiyorsa tahmin verilmez.
- **Proje izinleri ve otomasyon profili.** `neon proje izin normal|atla|genel`, `neon proje ajan 1|2|3|otomatik`, `neon proje model auto|low|medium|high`, `neon proje kontrol test|siki`, `neon proje gorsel ac|kapat`, `neon proje devam ac|kapat`, `neon proje hafiza ac|kapat`, `neon proje otomasyon ac|kapat` ve `neon proje mcp ac|kapat` proje dosyalarının dışında şifreli saklanır. `neon --onayli` önceliklidir.
- **Güncelleme kontrolü ve SHA-256 doğrulama.** Panel açılışında son başarılı kontrolden 24 saat geçtiyse GitHub Releases (yedek olarak `main` dalı) üzerinden güncel sürüm kontrol edilir. `neon guncelle` elle denetler, `neon guncelle dogrula DOSYA.zip [HASH|DOSYA.sha256]` indirilen arşivin SHA-256 bütünlüğünü yerel olarak doğrular. Otomatik indirme ve çalıştırma yapılmaz.

### Claude Code, Codex ve telefon

```powershell
codex mcp add neon -- neon mcp
claude mcp add --scope user neon -- neon mcp
neon proje mcp ac
```

`neon mcp` [MCP stdio](https://modelcontextprotocol.io/specification/2025-06-18/basic/lifecycle) sunucusudur. İlk iki komut istemci başına bir defa yeterlidir. İstemcileri yeniden açın. Son komutu yalnız erişim vereceğiniz projenin Git kökünde çalıştırın. Tüm araçlar mutlak `project` yolu alır:

- `neon_status`: Görev kimliklerini ve aşamalarını listeler.
- `neon_queue`: Görev (`task`), isteğe bağlı uzman sayısı (`agents`: 0–3) ve izole dal (`branch`: true/false) ile sıraya ekler. Durdurulmuş kuyruk kendiliğinden başlamaz.
- `neon_queue_edit`: Sıradaki bir görevin açıklamasını (`task`) ve isteğe bağlı uzman sayısını (`agents`) günceller.
- `neon_queue_move`: Sıradaki bir görevi yeniden sıralar (`direction`: `one`, `yukari`, `sonraya`, `asagi`, `basa`, `sona`).
- `neon_task_detail`: Verilen `id` için model, dal (`branch`, `branch_applied`, `branch_deleted`), uzman sayısı, uzman dökümü (`specialists`), özet, değişen dosyalar, hata ve zaman bilgilerini döndürür.
- `neon_task_diff`: Verilen `id` için ikili içerikten arındırılmış unified diff döndürür.
- `neon_branches`: Etkinleştirilmiş projedeki izole `neon/*` yerel dallarını listeler.
- `neon_report`: E-posta ve gizli anahtar paylaşmadan proje görev özetini, 7 günlük sayaçları ve Markdown raporu döndürür.
- `neon_doctor`: E-posta ve gizli anahtar paylaşmadan salt okunur yerel sistem durumunu döndürür.
- `neon_memory`: Proje hafızasını listeler (`action: "list"`) veya yeni karar/görev/not ekler (`action: "add"`). Gizli anahtar içeren metinler reddedilir.
- `neon_quota`: E-posta adreslerini paylaşmadan kalan kota yüzdelerini, tükenme durumunu ve otomatik geçiş ayarını döndürür.
- `neon_review`: İzlenen yerel Git değişikliklerini bağımsız denetçi ajana inceletir.

Erişimi `neon proje mcp kapat` ile kapatın.

`neon telefon ac` seçili hesabın [Antigravity Remote Control](https://antigravity.google/docs/remote-control) hizmetini Windows oturumu süresince açar. `neon telefon oturum` normal izinlerle seçili hesaba sabitlenmiş bir terminal başlatır. Erişimi aynı hesapta `neon telefon durum` ile denetleyin ve `neon telefon kapat` ile kapatın. `neon telefon esle` yalnız desteklenen Business hesaplarında tek seferlik kod üretir. Bu bağlantı ilgili Antigravity oturumunu kapsar. Neon paneli ağa açılmaz. Haricî uzaktan erişim hizmetini ayrı olarak kapatın.

## Kurulum

Windows 11 x64, NTFS, [Antigravity CLI](https://antigravity.google/docs/install/?tab=cli) ve [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/) gerekir. Antigravity CLI 1.6.2 ile denendi. Neon bağımsız bir yardımcı uygulamadır. Google tarafından yayımlanmamıştır.

1. [Sürümler](https://github.com/AhmetSoyluu/neon-agy/releases) bölümünden Windows x64 ZIP paketini indirin veya kaynak koddan derleyin. İsterseniz `neon guncelle dogrula .\neon-4.4.0-windows-x64.zip` (veya `Get-FileHash`) ile paketin SHA-256 bütünlüğünü doğrulayın.
2. Arşivi yerel bir klasöre çıkarın. Taşınabilir kullanım için iki EXE dosyasını aynı klasörde tutun ve **Neon Panel.exe** dosyasını açın.
3. Komutu her proje klasöründen kullanmak için çıkarılan klasörde PowerShell açın ve `.\install.ps1` çalıştırın. Bu betik yalnızca geçerli kullanıcı için `%USERPROFILE%\.local\bin` dizinine kurar, gerekirse kullanıcı PATH’ine bu dizini ekler ve masaüstüne kısayol koyar. `-NoPath` ve `-NoShortcut` seçenekleri ilgili adımı atlar. Güncelleme için Neon’u ve paneli kapatın. İzleyici çalışıyorsa `neon simge kapat` yazın. Yeni sürüm klasöründe `.\install.ps1 -Update` çalıştırın.
4. Yeni bir terminalde `neon panel` yazın. **Hesap ekle** ile ilk profili bağlayın. Mevcut Antigravity girişi varsa onu kullanabilirsiniz. Diğer hesapları ayrı yuvalara ekleyin. Google girişlerini sadece Google’ın kendi ekranında tamamlayın.
5. Her yeni profili bir kez etkinleştirin ve bir proje seçerek **Terminali aç** düğmesine basın. İlk açılış sorularını tamamlayın. Ürün geliştirme amaçlı veri paylaşımını kapalı tutmak için izin kutusunu boş bırakın ve `/config` içinde **Enable Telemetry** ayarını kontrol edin. `/exit` ile çıkıp tercih ettiğiniz hesabı etkinleştirin.

## Antigravity App içinde Neon

Masaüstü uygulamasında **Plugins → Neon → Sohbet** yolunu açın. **Otomatik geçiş** açıkken Neon, bağlı hesaplardan birinin kotası dolduğunda sıradaki uygun hesapla devam etmeyi dener. Geçerli oturumlar arasında geçerken tekrar giriş yapmanız gerekmez. **Hesapları yönet** düğmesi Windows’taki Neon Hesap Merkezi’ni açar.

Bu geçiş yalnızca Neon’a gönderilen işler için geçerlidir. Antigravity’nin ana sohbeti, giriş yaptığınız Google hesabının [kotasını](https://antigravity.google/docs/plans/) kullanır. [Eklenti](https://antigravity.google/docs/mcp-apps/) bu hesabı değiştirmez ve üç aboneliği birleştirmez.

1. Windows’ta Neon 1.4 veya üstünü `install.ps1` ile kurun. Profilleri bağlayın. Python 3.11+ ve Antigravity App 2.34+ gerekir. App 2.42.0 ile denendi.
2. Bu deponun kök dizininde PowerShell ile `.\extras\install-antigravity.ps1` çalıştırın. Antigravity App’i yeniden açın. Betik eklentiyi `%USERPROFILE%\.gemini\config\plugins\neon` altına kurar. Dizin Google uygulamaları arasında ortaktır. Neon araçlarını yalnızca masaüstü App’in panel desteğini bildiren istemcilere sunar.
3. **Sohbet** sekmesi geçici bir klasörde metin sorularını işler ve kullanılacak Gemini modelini CLI kataloğundan dinamik olarak çözer. Ana sohbetin geçmişi ve açık projeniz otomatik aktarılmaz. Aynı Neon sohbetinde takip sorusu sorabilirsiniz. Eklenti yeniden başlarsa yeni bir sohbet açın. CLI konuşma kayıtlarını Antigravity yönetir.
4. **Medya** sekmesinde bir YouTube bağlantısı veya yerel dosyanın tam yolunu girin. **Planla** model çağrısı yapmaz. **İncelemeye gönder** seçilen içeriği ve soruyu Google’a iletir. Medya araçlarının kurulumunu aşağıda bulabilirsiniz.
5. **Kuyruk** sekmesi `neon proje mcp ac` etkinleştirilmiş yerel Git projelerinde son projeleri hatırlar, son görevlerin durumunu, uzman dökümünü ve izole dal bilgisini gösterir; uzman sayısı ve `--dal` seçerek yeni görev eklemenizi ve sıradaki görevleri **Öne al** ile taşımanızı sağlar (`neon_kuyruk` yalnız eklenti paneline açıktır).

Güncellemek için `.\extras\install-antigravity.ps1 -Update`, kaldırmak için `.\extras\install-antigravity.ps1 -Remove` kullanın. Klasör kullanımda ise önce Antigravity uygulamalarını kapatın. Çevrimdışı eklenti testlerini `python.exe -B extras/test_antigravity_app.py` ile çalıştırabilirsiniz.

## Claude Code ile ses ve video inceleme

Neon 1.4, [AvenoxBeyin’in Kulak ve Göz paketini](https://github.com/avenoxai/avenoxbeyin/tree/89509f59455edf99a79e6b6debb32558996ede91/extras/kulak-goz) ve YouTube bağlantıları için destek içerir. Beyin kasası gerekmez. [Claude Code kişisel becerisi](https://code.claude.com/docs/en/skills) bu bilgisayardaki proje klasörlerinden Neon’u çağırır. Gemini’ye giden medya isteklerini Neon yönetir. Claude Code kendi aboneliğini kullanmaya devam eder.

### İlk kurulum

Medya işlemleri için Python 3.11+, FFmpeg ve FFprobe gerekir. FFmpeg yoksa `winget install --id Gyan.FFmpeg.Essentials -e` ile kurup yeni bir terminal açın. Neon, varsa `%LOCALAPPDATA%\NeonAgy\tools\ffmpeg\bin` içindeki araçlara öncelik verir. Normal Neon oturumları için bu bağımlılıklar gerekmez.

1. `neon kulak-goz kontrol` ile araçları, profilleri ve modeli denetleyin.
2. Claude Code kuruluysa `neon kulak-goz claude kur` çalıştırın. İlk kurulumda `.\install.ps1 -ClaudeCode` da kullanılabilir. Neon’u kullanmaya devam edeceğiniz dizinden kurun.
3. Yeni bir Claude Code oturumunda `/kulak-goz "C:\Videolar\taslak.mp4" videoyu izle ve konuşmadaki tekrarları bul` yazın. Doğal dilde de isteyebilirsiniz. Özel bir kayıt gönderilecekse Google’a aktarımı onaylayın. Gerekirse Claude Code komut çalıştırma izni ister.

Kurulum yalnızca `~/.claude/skills/kulak-goz/SKILL.md` dosyasını ekler. `CLAUDE_CONFIG_DIR` tanımlıysa o konumu kullanır. Mevcut farklı bir beceri ve izin ayarları korunur. `neon kulak-goz claude durum` bağlantıyı denetler. `neon kulak-goz claude kaldir` yalnızca aynı içerikteki Neon becerisini kaldırır. Konum değiştirirken önce eski kurulumdan kaldırın.

### YouTube bağlantısını inceleme

İlk kurulumda `.\install.ps1 -YouTube -ClaudeCode` kullanın. Mevcut Neon kurulumunda komut satırını, paneli kapatmadan güncellemek için `.\install.ps1 -Update -CliOnly -YouTube -ClaudeCode` çalıştırabilirsiniz. Etkin bir Neon işleminin bitmesini bekleyin. `-YouTube`, [yt-dlp](https://github.com/yt-dlp/yt-dlp/releases/tag/2026.12.12) Windows dosyasını indirir, SHA-256 değerini doğrular ve `%LOCALAPPDATA%\NeonAgy\tools\yt-dlp` dizinine koyar. Alternatif olarak PATH üzerindeki kendi güncel `yt-dlp.exe` dosyanızı kullanabilirsiniz. Bazı bağlantılar için [Node.js](https://nodejs.org/) gerekir. `neon kulak-goz kontrol` çıktısındaki **YouTube** satırını denetleyin.

Claude Code’da yeni bir konuşmaya bağlantıyı yapıştırıp “İlk 25 saniyede ne görülüyor ve ne konuşuluyor?” diye yazın. Gerekirse isteğin başına `/kulak-goz` ekleyin. Normal terminalden de aynı işlemleri yapabilirsiniz. Örneklerdeki URL yerine bağlantıyı tırnak içinde yazın.

| Komut | İşlem |
|---|---|
| `neon sor "URL" "İlk sahnede ne oluyor?" --baslangic 0 --sure 25 --gonder --json` | İlk 25 saniyeyi dinler ve izler. |
| `neon izle "URL" --kuru --json` | YouTube’dan süreyi alır ve bölüm sayısını hesaplar. Analiz başlatmaz. |
| `neon izle "URL" --soru "Konuyu sahnelerle özetle" --gonder` | Videoyu bölüm bölüm inceleyip rapor yazar. |
| `neon dinle "URL" --baslangic 1:23 --sure 30 --soru "Ne söylüyor?" --gonder` | Yalnız sesi 1:23 ile 1:53 arasında inceler. |
| `neon kare "URL" 0:13 0:20 --json` | Seçilen zamanlardaki PNG dosyalarını kaydeder. Gemini çağrısı yapmaz. |

Normal video, `youtu.be`, Shorts ve gömülü oynatıcı bağlantıları desteklenir. Bir oynatma listesi içindeki tek video bağlantısında yalnızca o video işlenir. Bağlantıdaki `t` veya `start` başlangıç zamanını belirler. `--baslangic` bu seçimi değiştirir. `--sure` verilmezse kalan sürenin tamamı işlenir. Uzun bir `sor` isteği de otomatik olarak dilimlenir. Kare zamanları her zaman orijinal videoya göredir.

YouTube erişimi hesaplardan bağımsızdır. Neon tarayıcı çerezi kullanmaz. Giriş gerektiren, yaş kısıtlı, erişimi engellenmiş veya hâlâ canlı olan içeriklerde analiz başlamaz. Yalnızca işlemeye yetkiniz olan içerikleri kullanın. Paylaşım ve takip parametreleri silinir. Kaynak kimliği ve zamanlar yerel raporda bulunur. Model geçici bir medya kopyası ve isteği alır. YouTube isteklerinde `okundu=true` için hem ses hem görüntü kanallarında kesitin tamamını kapsayan dosya okumaları aranır. `dinle` komutunda görüntü kanalı yalnızca zaman göstergesidir. İçerik örneklendiği için kısa olaylar gözden kaçabilir.

YouTube kesitleri işlem sonunda temizlenir. `izle`, `dinle` ve uzun `sor` analizleri için küçük raporlar ve tamamlanan yanıtlar `%USERPROFILE%\kulak-goz-is\youtube-<kimlik>` altında kalır. `bulgular.md` içindeki zamanlara tıklayarak ilgili anı YouTube’da açabilirsiniz. `--is` ile farklı bir klasör seçebilirsiniz. `--yeniden` aynı adres ve sürede sonradan değişen bir içerik için önbelleği geçersiz kılar. `kare` ile istediğiniz PNG dosyaları korunur.

### Terminalden yerel dosya kullanımı

| Komut | İşlev |
|---|---|
| `neon kulak-goz istekler` | Altı hazır inceleme şablonunu gösterir. |
| `neon kulak-goz izle "taslak.mp4" --kuru` | Yerel kopyaları hazırlar ve dilim sayısını gösterir. |
| `neon kulak-goz izle "taslak.mp4" --istek izle-taslak --gonder` | Görüntü ve sesi inceleyip zaman damgalı rapor yazar. |
| `neon kulak-goz dinle "kayit.wav" --istek dinle-tekrar --gonder` | Tekrar ve yanlış başlangıç adaylarını arar. |
| `neon kulak-goz sor "kisa.mp4" "Hangi ses ne zaman duyuluyor?" --gonder --json` | Kısa bir MP4, WAV, MP3 veya M4A kopyası hakkında tek soru sorar. Doğrudan kopya sınırı 95 MB’tır. |
| `neon kulak-goz kare "taslak.mp4" 0:12 --cevre 1 --json` | Kaynaktan yerel PNG kareleri çıkarır. |
| `neon kulak-goz sinav --hizli` | İki yapay örneği Google’a göndererek ölçüm yapar. Gemini kotası kullanır. Yalnız yerel hazırlık için `--kuru` ekleyin. |

**Veri paylaşımı.** `--gonder` seçildiğinde medya kopyası, soru ve varsa tarz metni Antigravity üzerinden Google’a gider. Özel bilgileri önceden ayıklayın. Claude Code raporu veya çıkarılan kareleri okursa bunlar Claude oturumunun bağlamına girer. Bu araç canlı mikrofon, kamera veya ekran erişimi sağlamaz. Uzun kayıtların kopyaları ve `bulgular.md`, `bulgular.json` raporları varsayılan olarak `%USERPROFILE%\kulak-goz-is` altında kalır. Başka bir çıktı konumu için `--is` kullanın. CLI geçmişini Antigravity yönetir.

**Geçiş.** Neon her parçayı sırayla, ayrı bir geçici klasörde, plan ve sandbox seçenekleriyle inceler. Normal Neon oturumu açıksa önce onu kapatın. Otomatik geçiş açıkken Neon seçili hesaptan başlar, dolu hesapları atlar ve kota hatasında yalnızca o parçayı sıradaki uygun hesaba verir. Üç hesap da doluysa yenilenme sonrasında aynı komutu çalıştırın. `dinle` ve `izle` tamamlanan parçaları önbellekten kullanır. `--yeniden` tümünü tekrar işler. Projenin `neon devam` kaydı korunur.

Neon, seçili dosyaya ait okuma işlemi tamamlanmamışsa veya farklı bir araç çağrısı görürse yanıtı kullanmaz. Bu kontrol modelin her ayrıntıyı doğru algıladığını garanti etmez. Önemli bulguları kaynak kare veya dökümle doğrulayın. [Ölçüm sınırları](extras/kulak-goz/SINIRLAR.md) · [MIT lisansı](extras/kulak-goz/LICENSE)

## Panelde neler var?

- **Kota özeti** beş saatlik ve haftalık kalan yüzdelerin eşit ağırlıklı ortalamasını gösterir. Bilgi eksikse ilgili halka boş kalır. Gemini ve Claude/GPT görünümleri arasında geçiş yapabilirsiniz. Terminaldeki modeli değiştirmek için `/model` kullanın.
- **Hesaplarım** bölümünde etkin profili seçebilir, hesaba takma ad verebilir, girişi yenileyebilir veya hesabı Neon’dan çıkarabilirsiniz. Kaldırma işlemi Google oturumunu, aboneliği ve konuşmaları korur. E-posta adresleri başlangıçta maskelenir.
- **Otomatik geçiş** kapalıyken yalnızca seçilen hesap kullanılır. Çalışan bir Neon terminali varken profil değişiklikleri kilitlenir. Kotaları izlemeye devam edebilirsiniz.
- **Ayarlar** bölümünde güncelleme sıklığını elle, 30 saniye, 1, 2 veya 5 dakika olarak seçebilirsiniz. Varsayılan süre bir dakikadır. Panel kapandığında periyodik sorgular durur.
- **Son etkinlikler** son 40 hesap işlemini gösterir. **Antigravity CLI** satırından sabitleme destekli son 12 proje arasından seçim yapabilir, yeni bir terminal açabilir veya kayıtlı konuşmaya dönebilirsiniz.

## Neon 3.0 ile paralel çalışma

Normal kullanım için proje klasöründe `neon` yazın. Bağımsız üç ajanı aynı geliştirme işi üzerinde çalıştırmak için en az bir commit içeren, güvendiğiniz bir Git projesinde aşağıdaki örneklerden birini kullanın.

```powershell
neon swarm "Ürün aramasına kategori filtresi ve test ekle"
neon swarm "Arayüzü güncelle" "API filtresini yaz" "Filtre testlerini ekle"
```

Tek istek verildiğinde bir planlama turu işi üçe böler. Üç ayrı istek verildiğinde planlama atlanır. Her iki kullanımda da üç ajan eşzamanlı çalışır ve model kotası kullanır. Hesaplar otomatik geçiş ve yük dağıtımı ayarlarına göre seçilir. Her ajan ayrı bir Git çalışma kopyası kullanır. Ajanların işi dosya düzenleme modunda, `--sandbox` ile başlar. Panelde projenin altındaki ajanları ve bekleme durumlarını görebilirsiniz.

Aynı dosyaya iki ajan yazarsa, normal Neon oturumunun ayırdığı dosyaya dokunulursa, ana proje değişirse veya testler başarısız olursa sonuçlar asıl projeye uygulanmaz. İnceleme kopyalarının konumu terminalde gösterilir. Başarı durumunda birleşik yama çalışma klasörüne uygulanır. Kullanıcının dalına commit atılmaz, GitHub’a gönderim yapılmaz. Git’in izlemediği dosyalar, bağımlılık klasörleri ve yerel ortam ayarları ajanlara kopyalanmaz.

Birleştirme her zaman Git yama ve boşluk kontrollerinden geçer. Proje köküne göre Go, Cargo, npm veya pytest testleri çalıştırılabilir. Bir test komutu bulunamazsa bu durum bildirilir ve yalnızca Git kontrolleri yapılır. Testler bilgisayarınızda çalışır. Git çalışma kopyaları dosya ayrımı sağlar, işletim sistemi güvenlik sınırı sağlamaz. Sonuçları `git status` ve `git diff` ile kontrol edin.

### Proje hafızası

```powershell
neon hafiza karar "API yanıtları UTC tarih kullanır"
neon hafiza gorev "Filtre için hata durumlarını sınayacağız"
neon hafiza ekle "Testler tests dizininde"
neon hafiza
neon hafiza bitti 2
neon hafiza sil 3
```

Notlar Git köküne, Git yoksa geçerli klasöre göre ayrılır. Yerel Windows hesabıyla şifrelenerek `%LOCALAPPDATA%\NeonAgy\memory` altında saklanır. Neon yeni konuşmaya bilinen proje dosyalarının adlarını ve kaydettiğiniz notları eklemek için [Antigravity CLI’ın SessionStart kancasını](https://antigravity.google/docs/hooks/?tab=cli) kullanır. Notlar model bağlamına girebilir. Şifre, anahtar veya paylaşılmaması gereken veri eklemeyin. 4.0 görev merkezinin otomatik kayıtları yukarıda açıklanmıştır.

### Çakışma koruması ve Git kontrol noktaları

Neon, `PreToolUse` ile desteklenen dosya yazma ve düzenleme araçları için yolu oturuma ayırır. Başka bir Neon oturumu aynı yola yazmak isterse işlem reddedilir. Oturum kapanınca veya çöktüğünde kilit bırakılır. Kabuk komutları, başka uygulamalar ve özel araçlar bu kilidi kullanmaz. Kendi `hooks.json` dosyanız varsa Neon yalnız `neon-agy-stop` anahtarını birleştirir, diğer kancalarınızı korur ve son oturum kapandığında dosyayı eski hâline döndürür (geçersiz JSON veya çakışan `neon-agy-stop` varsa dosyaya dokunmaz). Kancaların çalışması CLI sürümüne ve çalışma alanı güven ayarlarına bağlıdır.

Git projelerinde terminal açılışında ve Swarm öncesinde izlenen dosyalar için yerel `refs/neon/checkpoints/` kaydı oluşturulur. Git’in izlemediği dosyalar ve kaydedilmemiş editör içeriği kapsam dışıdır. Kontrol noktası izlenen özel dosyaları da içerebilir. Normal bir oturumda bunu atlamak için `neon --checkpoint-yok` kullanın.

| Komut | İşlev |
|---|---|
| `neon checkpoint` | Anlık bir kontrol noktası alır. |
| `neon checkpoint liste` | Yerel kayıtları gösterir. |
| `neon checkpoint ac KİMLİK` | Kayıtlı sürümü ayrı bir klasörde açar ve asıl projeyi korur. |
| `neon --bekleme` | Tüm hesapların kotası bittiğinde beklemeden çıkar. |
| `neon -p "İstek" --bekle` | Tek turluk komutta kota beklemeyi açar. |
| `neon --tekrar-yok` | Geçici bağlantı ve çökme kurtarmasını kapatır. |

## Oturum merkezi ve yük dağıtımı

`neon panel` içindeki **Oturumlar** düğmesi canlı listeye götürür. Her satırda proje, oturum kimliğinin ilk altı karakteri, kullanılan hesap, model, başlangıç saati ve CLI’ın son bildirdiği durum görünür. Liste yaklaşık üç saniyede bir yerel kayıttan yenilenir. Hazır bekleyen terminaller de açık oturum sayılır. Terminal beklenmedik biçimde kapanırsa Windows oturuma ait tanıtıcıyı bırakır ve liste bir sonraki kontrolde temizlenir.

**Oturumları hesaplara dengeli dağıt** varsayılan olarak açıktır. Otomatik geçiş açıkken Neon en az açık oturuma sahip uygun hesabı seçer. Eşitlikte seçili hesaptan başlayan döngüsel sıra kullanılır. Hesap kontrolü sürerken de yer ayrılır. Bu yüzden üç uygun hesabınız varsa aynı anda açtığınız ilk üç terminal ayrı hesaplara dağılabilir. Dağıtımı kapatırsanız oturumlar seçili hesaptan başlar. Otomatik geçişi kapatmak, tüm işleri yalnızca seçili hesaba sınırlar.

**Windows bildirimleri** görev bitişi, hesap geçişi ve hata olaylarında kısa oturum kimliğini gösterir. Bildirimler açık Neon simgesini kullanır. Windows bildirim ayarları ve Rahatsız Etmeyin modu gösterimi etkileyebilir. Ayarlardan bildirimleri kapatabilirsiniz.

## Kota geçişi yedekleri

Kota yüzünden yarım kalan bir konuşmayı başka hesaba devretmeden önce Neon, CLI kapandığında diskte bulunan konuşma kaydını, modeli ve proje yolunu yedeklemeyi dener. Görev ve kalan adımlar, CLI’ın konuşmaya kaydettiği kadarıyla korunur. Git varsa o andaki çalışma ağacından en fazla 64 değişen yol eklenir. Bu liste başka oturumların değişikliklerini de içerebilir. Kaynak dosyaların kendileri, ayrı ekler ve kaydedilmemiş işlemler geri yüklenmez.

- **Oturumlar → Yedekler → Aç** ile veya ilgili proje klasöründe `neon yedekler` ardından `neon kurtar UUID` ile açın. Mevcut konuşma korunur. Kayıt eksikse yedek doğrulanır ve geri konur. Kurtarma normal araç izinleriyle açılır ve kendiliğinden mesaj göndermez.
- Yedekler yalnızca yerel Windows kullanıcı hesabına bağlı DPAPI korumasıyla `%LOCALAPPDATA%\NeonAgy\recovery` altında saklanır. En son 12 ayrı konuşma tutulur. Yeni yedekleri ayarlardan kapatabilirsiniz. Bu işlem önceki yedekleri silmez.
- 32 MiB üstündeki, yazılmakta olan veya kapanmamış veritabanı günlüğü bulunan kayıtlar için ek kopya atlanır. Neon bunu terminalde bildirir ve CLI'ın kendi geçerli kaydıyla devam etmeyi dener. Bu özellik tüm diskin ya da projenin yedeğini tutmaz.

## Saatin yanındaki Neon simgesi

`neon` ile çalışma oturumu başlattığınızda veya paneli açtığınızda bir bildirim simgesi eklenir. Windows simgeyi **^** menüsüne yerleştirebilir. Üzerine gelince açık oturum sayısını ve başlangıç hesabını, beklemede ise bağlı hesap sayısını ve otomatik geçiş durumunu görürsünüz. E-posta adresi ve proje yolu bu bilgiye dahil edilmez.

| Simgenin köşesindeki nokta | Anlamı |
|---|---|
| 🔵 Mavi | İzleyici açık, Neon terminali beklemede. |
| 🟢 Yeşil | Bir Neon CLI oturumu çalışıyor. Bu gösterge modelin o an yanıt ürettiğini belirtmez. |
| 🟠 Turuncu | Bağlı profil yok veya yerel hesap yapılandırması okunamıyor. |

Sol tık paneli açar. Sağ tıklayınca iki farklı kapatma seçeneği görürsünüz.

- **Yalnızca simgeyi kapat** izleyiciyi durdurur. Panel ve açık terminal çalışmaya devam eder.
- **Neon’dan çık** paneli, izleyiciyi, kota sorgularını ve açık Neon terminalini kapatır. Devam eden kodlama ve medya işleri de durur. Kaydedilmemiş ilerleme kaybolabilir. Google hesaplarından çıkış yapılmaz. Neon dışında açtığınız terminaller çalışmaya devam eder.

Neon’u masaüstü kısayolundan, `neon panel` veya `neon` komutuyla yeniden açtığınızda izleyici otomatik başlar. Yarım kalan işi sürdürmek için ilgili proje klasöründe `neon devam` yazın. Yalnızca panelin penceresini kapatmak simgeyi kaldırmaz. İzleyici iki saniyede bir yerel durumu kontrol eder. Panel kapalıyken izleyici Google’a kota sorgusu göndermez.

İzleyici o anki Windows kullanıcı oturumunda çalışır. Windows başlangıcına eklenmez. Tek başına açmak için `neon simge`, çalıştığını doğrulamak için `neon simge durum` kullanın. [Microsoft bildirim alanı belgeleri](https://learn.microsoft.com/windows/win32/shell/notification-area)

## Günlük kullanım

| Komut | Davranış |
|---|---|
| `neon` | Antigravity CLI’ı bu proje klasöründe açar. |
| `neon panel` | Neon Hesap Merkezi’ni açar veya ön plana getirir. |
| `neon simge` | Paneli açmadan bildirim simgesini başlatır. |
| `neon simge durum` | Simgenin yanıt verip vermediğini ve çalışma durumunu bildirir. |
| `neon simge kapat` | Yalnızca izleyiciyi kapatır. |
| `neon cikis` | Sağ tık menüsündeki **Neon’dan çık** ile aynı işlemi yapar. |
| `neon -i "Projeyi incele"` | İlk mesajı gönderir ve terminali açık tutar. |
| `neon -p "Test sonuçlarını özetle"` | Tek tur çalıştırır. Yanıtı standart çıktıya, durum mesajlarını hata akışına yazar. |
| `neon devam` veya `neon -c` | Bu klasöre kaydedilen son Neon konuşmasını açar. Kota yüzünden yarım kaldıysa devam mesajını da gönderir. |
| `neon --conversation KİMLİK` | Tam konuşma kimliğiyle mevcut bir yerel CLI konuşmasını açar. |
| `neon durum` | Gemini grubunun beş saatlik ve haftalık kalan yüzdelerini gösterir. Başka bir pencerede de çalışır. |
| `neon durum --model claude` | Claude ve GPT model grubunun kotalarını sorgular. |
| `neon sec 1` | Bir sonraki çalıştırmada ilk hesabı tercih eder. |
| `neon yenile 2` | İkinci hesap için Google girişini yeniden açar. |
| `neon kur` | İlk iki hesabın girişlerini kontrol eder ve eksikleri tamamlar. |
| `neon yardim` | Seçenekleri ve örnekleri gösterir. |

### Terminalde araç izinleri

`neon izin` geçerli Windows kullanıcısının tercihini gösterir. Yeni kurulumlarda Antigravity CLI'ın normal izinleri geçerlidir.

- `neon izin atla` sonraki tüm etkileşimli Neon oturumlarını `--dangerously-skip-permissions` ile başlatır. **Her proje klasöründe dosya değişiklikleri ve terminal komutları onay alınmadan çalışabilir.** Hesap geçişleri aynı ayarı korur.
- `neon --onayli` yalnızca o oturumda normal izinleri kullanır. `neon izin normal` kalıcı tercihi geri alır.

Tercih Windows kullanıcı profilindeki `%LOCALAPPDATA%\NeonAgy\terminal-permissions.txt` dosyasında saklanır. `neon -p`, medya araçları, Antigravity App ve doğrudan `agy` komutu bu ayarı kullanmaz.

Her yeni terminalde `neon` yazarak aynı veya farklı proje klasörlerinde bağımsız konuşmalar açabilirsiniz. Neon eşzamanlı oturum sayısına sınır koymaz. Panelde **Terminali aç** seçeneği de kullanılabilir. Aynı dosyayı iki oturumda eşzamanlı düzenlemek çakışmalara yol açabilir.

`neon devam` o klasörde en son kaydedilen konuşmayı açar. Belirli bir konuşma için `neon --conversation UUID` kullanın. Aynı konuşmayı iki terminalde eşzamanlı sürdürmeyin. `/exit` yalnızca bulunduğunuz terminaldeki oturumu, `neon cikis` ise tüm Neon işlerini kapatır.

### Üçüncü hesabı ekleme

1. Açık Neon oturumlarının her birini `/exit` ile kapatın.
2. PowerShell’de `neon giris 3` çalıştırın ve Google’ın kendi ekranında üçüncü hesabı seçin.
3. `neon durum` çıktısında üç ayrı hesabın bağlandığını doğrulayın.
4. İlk açılış ekranlarının daha sonra geçişi kesmemesi için `neon sec 3` ve ardından `neon` çalıştırın. CLI sorarsa tema ve gizlilik tercihlerini seçin.
5. `/exit` ile çıkın. İlk hesapla başlamak isterseniz `neon sec 1` çalıştırın.

Aynı Gmail adresinin noktalı veya `+` takılı biçimleri ayrı hesap olarak kabul edilmez. Oturum değişmişse Neon o hesabı atlar. Bilerek değiştirdiğiniz hesabı `neon giris 2` gibi bir komutla tekrar tanıtabilirsiniz.

## Geçiş nasıl çalışır?

Neon her çalıştırmada aday hesabın kimliğini `agy login --status`, o model grubunun kalan hakkını `agy usage --json` ile kontrol eder. Beş saatlik veya haftalık sınır dolmuşsa bu hesap ve model grubu için yenilenme zamanı diğer oturumlarla paylaşılır. Zaman bilinmiyorsa kısa bir bekleme uygulanır. Yeni işler uygun hesaba yönelir. Devam eden araçlar zorla kesilmez. Her çalışan terminal kendi kota hatasını aldığında kendi konuşmasını taşır. Dağıtım kapalıysa otomatik geçiş sırası 1 → 2 → 3 → 1 şeklindedir.

Görev sırasında kota hatası oluşursa Neon, CLI’ın konuşma kimliğini kaydeder. Etkileşimli ekranda çalışan araçların ve arka plan işlerinin bitmesini gözetir. İlk CLI’ı `/exit` ile kapatır. Sonraki hesapta aynı klasör, konuşma ve seçili modelle CLI’ı yeniden açar. Son kullanıcı isteğini kontrol ederek sürdürmesini, tamamlanmış işleri yinelememesini ve belirsiz dış işlemler için onay istemesini söyler. Bir proje için verdiğiniz klasör onayı yalnızca aynı klasördeki otomatik geçişte o oturum boyunca taşınır.

- Bir yanıtın içinde “kota doldu” yazması geçiş başlatmaz. Genel bir `429` hatasında ayrıca tükenmiş kota doğrulaması aranır.
- Tüm uygun hesapların kotası doluysa etkileşimli terminal ve Swarm ilk yenilenme zamanına kadar bekler. Zaman belli değilse kısa bir beklemeden sonra kotayı yeniden kontrol eder. Ctrl+C ile durdurabilirsiniz. `neon -p` varsayılan olarak beklemez.
- Önceden işlemler yapılmış ve konuşma kaydı bulunamamışsa Neon ilk isteği yeniden göndermez. Bilinen geçici bağlantı hatalarında kayıtlı konuşma en fazla iki kez yeniden açılır. Çöken etkileşimli oturum mesaj gönderilmeden açılır. Kayıtsız işler, izin hataları ve kısmi araç çıktısı olan tek turluk istekler otomatik tekrarlanmaz.
- Bir dış işlemin kesin olarak yalnızca bir kez gerçekleşmesi garanti edilemez. Özellikle yayınlama, ödeme ve gönderim adımlarında sonuçları kontrol edin.
- CLI’ın ek AI kredilerini otomatik kullanması Neon oturumlarında `useG1Credits=false` ile kapalı başlar. Bir planın hakkı başka hesaba aktarılmaz. Kalan kota ortalaması eşit ağırlıklı bir yüzdedir. Prompt veya token sayısını göstermez.

## Sınırlar ve yerel veriler

Bu araç tek kişinin kendi Google hesapları ve yerel Antigravity CLI için tasarlandı. Arka planda bir Windows hizmeti kurmaz. Panel yerel WebView2 içinde açılır. Neon bir web sunucusu çalıştırmaz ve başka uygulamalara model erişimi sağlamaz.

- Birinci hesap mevcut Windows Antigravity oturumunu kullanır. İkinci ve üçüncü hesap için yalnızca başlatılan CLI işleminde ayrı `USERPROFILE` ve `HOME` ile `AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1` kullanılır. Ek hesapların oturum dosyalarını Antigravity, `%LOCALAPPDATA%\NeonAgy\profiles` altında yönetir. Bu dizini paylaşmayın, Git’e eklemeyin veya ortak yedeklere koymayın. CLI’dan açılan bazı araçlar da bu farklı ana dizini görebilir.
- `hub.json` açık proje yollarını, hesap yuvalarını, oturum durumlarını, geçici bildirim sırasını ve model grubu başına kota zamanlarını tutar. Bu dosyaya istem, çıktı, erişim anahtarı veya hata metni yazılmaz. Şifreli konuşma yedekleri hassas içerik taşıyabilir. Neon veri klasörünü paylaşmayın.
- Neon oturum açma işlemini Antigravity CLI’a bırakır. Hesap eşleştirmesi için e-posta özetleri, takma adlar, seçili hesap ve proje başına konuşma kimliği, model ve devam durumu saklar. Panel tercihleri ile son proje yolları `panel.json`, hesap olaylarının zamanı, türü ve yuva numaraları `activity.json` içinde yerel olarak saklanır. CLI kendi geçmişini ve günlüklerini yönetir.
- CLI’ın `conversations`, `brain` ve `media_cas` dizinleri ile Antigravity’nin genel `plugins`, `skills` ve `rules` dizinleri NTFS bağlantılarıyla aynı yerel kayda işaret eder; `mcp_config.json`, `skills.json` ve `plugins.json` dosyaları birinci profilden diğer profillere eşitlenir. Konuşma geçmişi, ekler, MCP sunucuları ve beceriler bu Windows kullanıcısının profillerinde ortaktır. Devam edilen konuşmanın bağlamı sonraki Google hesabıyla işlenir. Bir profilde silinen konuşma diğerlerinde de silinebilir. Kimlik doğrulama, `hooks.json`, `config.json`, kota önbelleği ve günlükler ayrı kalır.
- Etkileşimli mod, CLI’ın geçici durum satırını ve `Stop` bildirimini kullanır. Özel bir `hooks.json` dosyası varsa üzerine yazılmaz. Bu durumda geçiş, hata durumu ve sıfır kotanın birlikte doğrulanabilmesine bağlıdır. Aksi halde Neon kendi geçici kancasını oluşturur ve normal çıkışta kaldırır.
- Her Google hesabının kotası ayrı kalır. Dosya depolama seçeneği ve kota bildirimleri sürüme bağlıdır. Hesap değişimi desteklenmezse veya Google yeniden giriş isterse işlem durabilir. Yalnızca kendi hesaplarınızda ve [geçerli kullanım şartlarına](https://antigravity.google/terms/) uygun kullanın. Telemetriyi kapatmak Google’ın hizmeti sağlamak ve güvenliğini korumak için yaptığı veri işlemeyi durdurmaz.

## Kaynaktan derleme

Windows x64 ve Go 1.26 veya üzeriyle proje kökünde çalıştırın. Betik bağımlılıkları doğrular, simge kaynağını oluşturur, her iki derlemede `go vet` ve testleri çalıştırır, ardından uygulamaları `dist` altına yazar. `-Package` seçeneği ayrıca ZIP ve SHA-256 dosyalarını üretir.

```powershell
.\build.ps1 -Package
.\dist\neon.exe --version
```

Arayüz testleri ayrıca Node.js ve npm ile çalışır. Paketlenmiş uygulamanın Node.js bağımlılığı yoktur.

```powershell
npm ci --prefix panel --ignore-scripts
npm test --prefix panel
```

Medya işlemcisinin çevrimdışı testlerini `python -B -m unittest discover -s extras/kulak-goz` ile çalıştırın. Olağan testler Google oturumlarına erişmez. Canlı terminal testleri ayrı bir deneme konuşması, açıkça seçilen ortam değişkenleri ve gerçek hesaplar gerektirir. `NEON_LIVE_MEDIA=1` ile çalıştırılan `TestLiveMediaRelay` üç hesaba yerel olarak üretilen kısa bir video gönderir. Normal medya çağrıları kota kullanır. Geçiş için ilk iki başarılı okumanın ardından kota hatası benzetilir.

Kurulu sürümün paralel açılışını sınamak için boşta olan bir sistemde `NEON_LIVE_PARALLEL=1` ile `go test -run '^TestLiveParallelStartup$' -count=1 -timeout 120s .` çalıştırabilirsiniz. Üç ayrı terminal açar, kimlik ve kota durumunu okur, model isteği göndermeden kendi terminallerini kapatır. İzleyici açık ve boşta iken `NEON_TRAY_TEST=1` ile `go test -tags desktop -run '^Test(ShellNotification|TrayShellIntegration)$' -count=1 .` Windows bildirimini ve simge durumunu sınar. Derlemeden önce bu değişkenleri kaldırın.

[Simge ve üretim istemi](panel/LOGO.md) · [Üçüncü taraf bildirimleri](THIRD_PARTY_NOTICES.txt)

[Antigravity hesap girişi](https://antigravity.google/docs/install/?tab=cli) · [CLI komutları](https://antigravity.google/docs/cli/reference/) · [Kota ve ek krediler](https://antigravity.google/docs/plans/) · [Kullanım şartları](https://antigravity.google/terms/)
