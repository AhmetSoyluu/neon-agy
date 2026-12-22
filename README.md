<p align="center"><img src="panel/mark.png" width="90" alt="Neon"></p>

# Neon Hesap Merkezi

Windows’ta aynı kişiye ait en fazla üç Google hesabıyla Antigravity CLI kullanın. Panelde her hesabın kalan kotasını ve yenilenme zamanını izleyin. Otomatik geçiş açıkken Neon, kota sınırına ulaşan hesabın yerine sıradaki uygun hesapla kayıtlı konuşmayı sürdürmeyi dener. İki hesapla kullanım için üçüncü yuvayı boş bırakabilirsiniz.

**`neon`** proje klasöründe Antigravity terminalini, **`neon panel`** masaüstü uygulamasını açar. Terminali kullanırken panel kapalı kalabilir. Normal `agy` komutu ve daha önce açılmış oturumlar bağımsız çalışır.

## Kurulum

Windows 11 x64, NTFS, [Antigravity CLI](https://antigravity.google/docs/install/?tab=cli) ve [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/) gerekir. Antigravity CLI 1.6.2 ile denendi. Neon bağımsız bir yardımcı uygulamadır. Google tarafından yayımlanmamıştır.

1. [Sürümler](https://github.com/AhmetSoyluu/neon-agy/releases) bölümünden Windows x64 ZIP paketini indirin. İsterseniz `Get-FileHash .\neon-1.2.0-windows-x64.zip` sonucunu sürümdeki SHA-256 değeriyle karşılaştırın.
2. Arşivi yerel bir klasöre çıkarın. Taşınabilir kullanım için iki EXE dosyasını aynı klasörde tutun ve **Neon Panel.exe** dosyasını açın.
3. Komutu her proje klasöründen kullanmak için çıkarılan klasörde PowerShell açın ve `.\install.ps1` çalıştırın. Bu betik yalnızca geçerli kullanıcı için `%USERPROFILE%\.local\bin` dizinine kurar, gerekirse kullanıcı PATH’ine bu dizini ekler ve masaüstüne kısayol koyar. `-NoPath` ve `-NoShortcut` seçenekleri ilgili adımı atlar. Güncelleme için Neon’u ve paneli kapatın. İzleyici çalışıyorsa `neon simge kapat` yazın. Yeni sürüm klasöründe `.\install.ps1 -Update` çalıştırın.
4. Yeni bir terminalde `neon panel` yazın. **Hesap ekle** ile ilk profili bağlayın. Mevcut Antigravity girişi varsa onu kullanabilirsiniz. Diğer hesapları ayrı yuvalara ekleyin. Google girişlerini sadece Google’ın kendi ekranında tamamlayın.
5. Her yeni profili bir kez etkinleştirin ve bir proje seçerek **Terminali aç** düğmesine basın. İlk açılış sorularını tamamlayın. Ürün geliştirme amaçlı veri paylaşımını kapalı tutmak için izin kutusunu boş bırakın ve `/config` içinde **Enable Telemetry** ayarını kontrol edin. `/exit` ile çıkıp tercih ettiğiniz hesabı etkinleştirin.

## Panelde neler var?

- **Kota özeti** beş saatlik ve haftalık kalan yüzdelerin eşit ağırlıklı ortalamasını gösterir. Bilgi eksikse ilgili halka boş kalır. Gemini ve Claude/GPT görünümleri arasında geçiş yapabilirsiniz. Terminaldeki modeli değiştirmek için `/model` kullanın.
- **Hesaplarım** bölümünde etkin profili seçebilir, hesaba takma ad verebilir, girişi yenileyebilir veya hesabı Neon’dan çıkarabilirsiniz. Kaldırma işlemi Google oturumunu, aboneliği ve konuşmaları korur. E-posta adresleri başlangıçta maskelenir.
- **Otomatik geçiş** kapalıyken yalnızca seçilen hesap kullanılır. Çalışan bir Neon terminali varken profil değişiklikleri kilitlenir. Kotaları izlemeye devam edebilirsiniz.
- **Ayarlar** bölümünde güncelleme sıklığını elle, 30 saniye, 1, 2 veya 5 dakika olarak seçebilirsiniz. Varsayılan süre bir dakikadır. Panel kapandığında periyodik sorgular durur.
- **Son etkinlikler** son 40 hesap işlemini gösterir. **Antigravity CLI** satırından son beş proje arasından seçim yapabilir, yeni bir terminal açabilir veya kayıtlı konuşmaya dönebilirsiniz.

## Saatin yanındaki Neon simgesi

`neon` ile çalışma oturumu başlattığınızda veya paneli açtığınızda bir bildirim simgesi eklenir. Windows simgeyi **^** menüsüne yerleştirebilir. Üzerine gelince etkin hesap numarasını, bağlı hesap sayısını ve otomatik geçiş durumunu görürsünüz. E-posta adresi ve proje yolu bu bilgiye dahil edilmez.

| Simgenin köşesindeki nokta | Anlamı |
|---|---|
| 🔵 Mavi | İzleyici açık, Neon terminali beklemede. |
| 🟢 Yeşil | Bir Neon CLI oturumu çalışıyor. Bu gösterge modelin o an yanıt ürettiğini belirtmez. |
| 🟠 Turuncu | Bağlı profil yok veya yerel hesap yapılandırması okunamıyor. |

Sol tık paneli açar. Sağ tık menüsünden kotaları panelde yenileyebilir veya izleyiciyi kapatabilirsiniz. Paneli kapatmak simgeyi kaldırmaz. Simgeyi kapatmak açık terminali etkilemez. İzleyici iki saniyede bir yerel durumu kontrol eder. Panel kapalıyken izlemenin kendisi Google’a kota sorgusu göndermez.

İzleyici o anki Windows kullanıcı oturumunda çalışır. Windows başlangıcına eklenmez. Tek başına açmak için `neon simge`, çalıştığını doğrulamak için `neon simge durum` kullanın. [Microsoft bildirim alanı belgeleri](https://learn.microsoft.com/windows/win32/shell/notification-area)

## Günlük kullanım

| Komut | Davranış |
|---|---|
| `neon` | Antigravity CLI’ı bu proje klasöründe açar. |
| `neon panel` | Neon Hesap Merkezi’ni açar veya ön plana getirir. |
| `neon simge` | Paneli açmadan bildirim simgesini başlatır. |
| `neon simge durum` | Simgenin yanıt verip vermediğini ve çalışma durumunu bildirir. |
| `neon simge kapat` | Yalnızca izleyiciyi kapatır. |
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

CLI ekranından çıkmak için `/exit` yazın. Neon açıkken başka bir Neon çalışma oturumu başlatılamaz. Aynı konuşmayı başka bir uygulamada eşzamanlı çalıştırmayın.

### Üçüncü hesabı ekleme

1. Açık Neon oturumunu `/exit` ile kapatın.
2. PowerShell’de `neon giris 3` çalıştırın ve Google’ın kendi ekranında üçüncü hesabı seçin.
3. `neon durum` çıktısında üç ayrı hesabın bağlandığını doğrulayın.
4. İlk açılış ekranlarının daha sonra geçişi kesmemesi için `neon sec 3` ve ardından `neon` çalıştırın. CLI sorarsa tema ve gizlilik tercihlerini seçin.
5. `/exit` ile çıkın. İlk hesapla başlamak isterseniz `neon sec 1` çalıştırın.

Aynı Gmail adresinin noktalı veya `+` takılı biçimleri ayrı hesap olarak kabul edilmez. Oturum değişmişse Neon o hesabı atlar. Bilerek değiştirdiğiniz hesabı `neon giris 2` gibi bir komutla tekrar tanıtabilirsiniz.

## Geçiş nasıl çalışır?

Neon her çalıştırmada son seçilen hesabın kimliğini `agy login --status`, o model grubunun kalan hakkını `agy usage --json` ile kontrol eder. Beş saatlik veya haftalık sınır dolmuşsa sıradaki bağlı hesaba geçer. Sıra 1 → 2 → 3 → 1 biçimindedir. Uzun bir oturum sırasında yenilenme zamanı gelen hesap tekrar kontrol edilebilir.

Görev sırasında kota hatası oluşursa Neon, CLI’ın konuşma kimliğini kaydeder. Etkileşimli ekranda çalışan araçların ve arka plan işlerinin bitmesini gözetir. İlk CLI’ı `/exit` ile kapatır. Sonraki hesapta aynı klasör, konuşma ve seçili modelle CLI’ı yeniden açar. Son kullanıcı isteğini kontrol ederek sürdürmesini, tamamlanmış işleri yinelememesini ve belirsiz dış işlemler için onay istemesini söyler. Bir proje için verdiğiniz klasör onayı yalnızca aynı klasördeki otomatik geçişte o oturum boyunca taşınır.

- Bir yanıtın içinde “kota doldu” yazması geçiş başlatmaz. Genel bir `429` hatasında ayrıca tükenmiş kota doğrulaması aranır.
- Bütün bağlı hesaplar doluysa uygulama durur. Bildirilen bir yenilenme zamanı varsa gösterir. Kota yenilendiğinde aynı klasörde `neon devam` çalıştırın.
- Önceden işlemler yapılmış ve konuşma kaydı bulunamamışsa Neon ilk isteği yeniden göndermez. Bağlantı kopması veya izin reddi gibi hatalarda otomatik tekrar yapmaz.
- Bir dış işlemin kesin olarak yalnızca bir kez gerçekleşmesi garanti edilemez. Özellikle yayınlama, ödeme ve gönderim adımlarında sonuçları kontrol edin.
- CLI’ın ek AI kredilerini otomatik kullanması Neon oturumlarında `useG1Credits=false` ile kapalı başlar. Bir planın hakkı başka hesaba aktarılmaz. Kalan kota ortalaması eşit ağırlıklı bir yüzdedir. Prompt veya token sayısını göstermez.

## Sınırlar ve yerel veriler

Bu araç tek kişinin kendi Google hesapları ve yerel Antigravity CLI için tasarlandı. Arka planda bir Windows hizmeti kurmaz. Panel yerel WebView2 içinde açılır. Neon bir web sunucusu çalıştırmaz ve başka uygulamalara model erişimi sağlamaz.

- Birinci hesap mevcut Windows Antigravity oturumunu kullanır. İkinci ve üçüncü hesap için yalnızca başlatılan CLI işleminde ayrı `USERPROFILE` ve `HOME` ile `AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1` kullanılır. Ek hesapların oturum dosyalarını Antigravity, `%LOCALAPPDATA%\NeonAgy\profiles` altında yönetir. Bu dizini paylaşmayın, Git’e eklemeyin veya ortak yedeklere koymayın. CLI’dan açılan bazı araçlar da bu farklı ana dizini görebilir.
- Neon oturum açma işlemini Antigravity CLI’a bırakır. Hesap eşleştirmesi için e-posta özetleri, takma adlar, seçili hesap ve proje başına konuşma kimliği, model ve devam durumu saklar. Panel tercihleri ile son proje yolları `panel.json`, hesap olaylarının zamanı, türü ve yuva numaraları `activity.json` içinde yerel olarak saklanır. CLI kendi geçmişini ve günlüklerini yönetir.
- CLI’ın `conversations`, `brain` ve `media_cas` dizinleri NTFS bağlantılarıyla aynı yerel kayda işaret eder. Konuşma geçmişi ve ekler bu Windows kullanıcısının profillerinde ortaktır. Devam edilen konuşmanın bağlamı sonraki Google hesabıyla işlenir. Bir profilde silinen konuşma diğerlerinde de silinebilir.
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

Olağan testler Google oturumlarına erişmez. Canlı terminal testleri ayrı bir deneme konuşması, açıkça seçilen ortam değişkenleri ve gerçek hesaplar gerektirir. Bu testlerde kota sinyali kontrollü olarak üretilir. Gerçek hesap kotasını tüketmek gerekmez.

[Simge ve üretim istemi](panel/LOGO.md) · [Üçüncü taraf bildirimleri](THIRD_PARTY_NOTICES.txt)

[Antigravity hesap girişi](https://antigravity.google/docs/install/?tab=cli) · [CLI komutları](https://antigravity.google/docs/cli/reference/) · [Kota ve ek krediler](https://antigravity.google/docs/plans/) · [Kullanım şartları](https://antigravity.google/terms/)
