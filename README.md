<p align="center"><img src="panel/mark.png" width="90" alt="Neon"></p>

# Neon Hesap Merkezi 6.4.2

Windows’ta aynı kişiye ait en fazla üç Google hesabıyla Antigravity CLI kullanın. Panelde her hesabın kalan kotasını ve yenilenme zamanını izleyin. Otomatik geçiş açıkken Neon, kota sınırına ulaşan hesabın yerine sıradaki uygun hesapla kayıtlı konuşmayı sürdürmeyi dener. İki hesapla kullanım için üçüncü yuvayı boş bırakabilirsiniz.

**`neon`** proje klasöründe Antigravity terminalini, **`neon panel`** masaüstü uygulamasını açar. Terminali kullanırken panel kapalı kalabilir. Normal `agy` komutu ve daha önce açılmış oturumlar bağımsız çalışır.

[6.4.2](docs/6.4.2-mcp.md) testleri pytest, vitest ve pnpm ile güvenilir çalıştırır. [6.4.1](docs/6.4.1-mcp.md) kod incelemesinin onay kuralını sıkılaştırır. [Neon MCP 6.4.0 değişiklikleri](docs/6.4.0-mcp.md) hızlı kod işini, sonucu uygulama ve geri almayı, taslakları, test sonuçlarını, tam okumayı ve yeni bekleme komutunu açıklar. [6.3.5 kılavuzu](docs/6.3.5-mcp.md) gizli değer süzgecindeki eklemeleri açıklar. [6.3.4 kılavuzu](docs/6.3.4-mcp.md) XML içindeki gizli değerleri ve .NET ortam hatasını açıklar. [6.3.3 kılavuzu](docs/6.3.3-mcp.md) uzun kod görevlerini, sonuç alanlarını ve .NET denetimini açıklar. [6.3.2 kılavuzu](docs/6.3.2-mcp.md) gizli değer süzgecini anlatır. [6.3.1 kılavuzu](docs/6.3.1-mcp.md) büyük projelerde arama, kapsam ve kanıt alanları, sahne tespiti ve hata durumlarını açıklar. [6.3 temel örnekleri](docs/6.3.0-mcp.md) belge inceleme, kayıt karşılaştırma, puanlama, çoklu bekleme ve sınırlandırılmış kod devrini gösterir.

## Hızlı başlangıç

Kurulumdan sonra herhangi bir proje klasöründe `neon` yazın. Başka bir projeye geçerken Neon’u o klasörde yeniden açabilirsiniz. Aynı klasörde birden fazla terminal çalışır. Her terminalin ayrı konuşma kimliği vardır.

| Yapmak istediğiniz işlem | Komut |
|---|---|
| Hesap ekleyin veya kota kartlarını açın | `neon panel` |
| Bir sonraki terminalin hesap sırasını görün | `neon rota` |
| Giriş ve kota bilgilerini de kontrol edin | `neon rota --canli` |
| Hesapları ve ortak kota özetini alın | `neon durum --json` |
| Klasördeki kayıtlı konuşmaları bulun | `neon oturumlar` |
| Gemini ile kota bekleyenleri bulun | `neon oturumlar --ara gemini --durum bekliyor` |
| Belirli bir konuşmayı sürdürün | `neon devam KİMLİK` |
| Mesaj göndermeden son adımı görün | `neon devam KİMLİK --incele` |
| Üç terminalli geçişi hesap kotası kullanmadan sınayın | `neon prova` |

**Kota dolunca ne olur?** Her terminal kendi kota uyarısını bekler. Neon uygun hesabı seçer ve aynı klasörde kayıtlı konuşma kimliğini kullanarak devam etmeyi dener. Çalışan araçları yarıda kesmez. Henüz diske yazılmamış adımların aktarımı garanti edilemez. Hesapların hakları ayrı kalır. Ek AI kredileri Neon tarafından başlatılan oturumlarda kapalıdır.

[Kurulum](#kurulum) · [Görev merkezi](#görev-merkezi) · [Proje haritası ve tarayıcı testi](#proje-haritası-ve-tarayıcı-testi) · [Günlük kullanım](#günlük-kullanım) · [Kaynaktan derleme](#kaynaktan-derleme)

## Neon 6.0 ile gelen 20 özellik

| No | Özellik | İlk adım |
|---:|---|---|
| 1 | Hesap ve model bazında kota bitiş tahmini | [Ölçüm koşulları](docs/quota.md) |
| 2 | Etkileşimli oturumlara ayrılan kota | `neon kota rezerv 1 20` |
| 3 | Yenilenme sonrası bekleyen terminale öncelik | `neon kota oncelik ac` |
| 4 | Göreve göre model seçimi ve gerekçesi | `neon model --neden "sıralama hatası"` |
| 5 | Saat ve çağrı sınırı olan gece modu | `neon gece --bitis 09:00 --butce 24 --kuru` |
| 6 | Hata nedenine göre sınırlı düzeltme | `neon proje duzeltme 3` |
| 7 | Ayrı dizinde bağımsız kod incelemesi | [Auto görevleri](docs/auto.md) |
| 8 | Yeniden başlatma sonrası toplu kurtarma | `neon don` |
| 9 | Proje değiştiğinde uyumlu uzman sonuçlarını yeniden kullanma | `neon kuyruk uyarla ID` |
| 10 | Canlı terminal merkezi | [Panel](docs/panel.md) |
| 11 | Açık projede değişiklikleri görme | [Git farkı](docs/panel.md) |
| 12 | Günlük kota kullanım grafikleri | [Ölçülen düşüşler](docs/quota.md) |
| 13 | Sürükle bırak ile kalıcı görev sırası ve taslaklar | [Görev panosu](docs/panel.md) |
| 14 | İsimli terminal grupları | `neon grup liste` |
| 15 | GitHub issue kaydını taslak olarak alma ve sonucu inceleme | `neon github al 42` |
| 16 | Proje notları ve uygun geçmiş çözümlerle çalışma | `neon ozet --ara "ödeme"` |
| 17 | Tarayıcıda adım denetimi ve hata sonrası yeniden sınama | `neon akis --json` |
| 18 | Windows sesle yazma ile görev metni hazırlama | [Dikte ve onay](docs/panel.md) |
| 19 | Kayıtlı geçici dosyalar için süreli temizlik | `neon disk` |
| 20 | İstek üzerine doğrulanmış Windows güncellemesi | `neon guncelle kur` |

### Gece çalışması ve kurtarma

```powershell
neon gece --bitis 09:00 --butce 24 --kuru
neon gece --bitis 09:00 --butce 24
neon gece rapor
neon don
```

`--kuru` iş başlatmadan kapsamı gösterir. Komut başladığında kuyrukta olan işleri alır. Sonradan eklenenler bekler. Bir görev metni verirseniz yalnızca o görevi ayrı dalda çalıştırır. `--surdur` uygun yarım işleri seçer. Taslaklar çalışmaz. Saat yereldir. Geçmiş bir saat ertesi güne karşılık gelir. Terminali açık bırakın. Yeni çalışmanın varsayılan bütçesi 24 deneme, aralık 1–200'dür. Görev başına ayarlanan bütçe de geçerlidir. Süre dolunca Neon iptal sinyali gönderir. Yerel işlemlerin durması ve kaydın tamamlanması zaman alabilir. İlk hatada durur. Son rapor Windows kullanıcısına bağlı olarak şifrelenir.

`neon don --ac` geçerli klasörde kota bekleyen ve açık olmayan konuşmalar için terminal açar. Belirsiz kayıtları denetlemeniz için listeler. `neon don --gorevler` otomasyonda devam edilebilen işleri sırayla sürdürür ve ilk hatada durur. Bunlar model kullanabilir. Windows açılışında otomatik görev gönderilmez.

### GitHub taslağından ayrı dala

```powershell
neon github al 42
neon github goster ID
neon kuyruk duzenle ID "İncelenmiş görev metni"
neon github onayla ID
neon kuyruk baslat
neon github incele ID
```

ID yerine ilk komutun verdiği kimliği yazın. Neon yalnızca Git projesinin `origin` adresindeki herkese açık GitHub issue kaydını okur. Görev metni dışarıdan gelir. Çalıştırmadan önce talimatları inceleyin. Onaylama taslağı sıraya alır. Kuyruk başlatıldığında diğer bekleyen işler de çalışabilir. Son komut yerel görev dalındaki değişiklikleri gösterir. Bu komutlar GitHub'a yorum, PR veya commit göndermez.

### Disk ve sürüm yönetimi

`neon disk --json` dosya silmeden sonucu gösterir. `neon disk temizle` varsayılan olarak 14 günü geçmiş ve tamamlanırken kaydı tutulmuş Neon önizlemelerini ve geçici dosyalarını temizler. `neon disk sure 30` süreyi tüm projeler için 30 güne ayarlar ve panel veya etkileşimli terminal açılışında günde en fazla bir kontrol yapar. `neon disk sure 0` otomatik temizliği kapatır. Başlangıçta kapalıdır. Kaydı olmayan, değiştirilmiş veya yeni içerik eklenmiş klasörler korunur. Bu komut proje dosyalarını, Git geçmişini, sohbetleri ve hesapları temizlemez.

`neon guncelle kur` tam kurulumda son kararlı GitHub sürümünün ZIP paketini ve SHA-256 dosyasını indirir. Uygulama adlarını, Windows mimarisini, arşiv özetini ve CLI sürümünü denetler. SHA-256 paket bütünlüğünü denetler. Yayın kaynağına güvenmeniz gerekir. İndirilen PowerShell betiği çalıştırılmaz. Açık işler varsa kurulum başlamaz. Değiştirme veya son kontrol başarısız olursa önceki dosyaları geri yüklemeyi dener. Açık panel, simge ve MCP bağlantılarını yeni sürümü kullanmak için yeniden başlatın. Eski bir sürümden ilk geçişte aşağıdaki kurucuyu kullanın.

## Görev merkezi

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

### Görevi sınırlandırma ve sürdürme

`neon auto` bir görev çalıştırır. `neon kuyruk ekle` görevi sıraya koyar. `neon kuyruk baslat` sırayı çalıştırır. Planlayıcı 1–3 uzmana farklı dosya ve klasörler ayırabilir. `--ajan 1` planlamayı atlar. Uzmanlar ayrı Git çalışma kopyalarında çalışır. Neon düzenleme sırasında dosya sahipliğini, yama toplanırken de görev kapsamını denetler.

- `neon proje butce 12` her Auto görevine 12 çağrılık sınır koyar. 1–200 arası bir sayı verin. `0` varsayılan sınırsız ayardır. Planlama, uzmanlar, görsel inceleme, düzeltme, her inceleme parçası ve yeniden denemeler sayılır. Bu sayaç Neon’un başlattığı model denemelerini ölçer. Sağlayıcının kullandığı token veya kredi miktarı değişebilir.
- Sayaç görevle birlikte saklanır. Sınır dolduğunda kuyruk durur. Sınırı artırıp `neon kuyruk surdur ID` yazın. Yerel kontroller yeniden çalışır. Devam ederken daha önce kaydedilen çağrılar sayılmaya devam eder.
- `neon kuyruk duraklat` çalışan görev bittikten sonra sırayı durdurur. `neon kuyruk devam` sırayı yeniden açar. `neon proje devam ac` olağan bir hatadan sonra sıradaki göreve geçmeyi sağlar.

| Kesintiden sonra | Davranış |
|---|---|
| `neon kuyruk surdur ID` | Uyumlu planı ve tamamlanan uzmanların şifreli yamalarını yükler. Eksik işi çalıştırır. Aynı görev ve modelde değişmeyen inceleme parçalarıyla ekran görüntülerinin onaylarını kullanabilir. |
| `neon kuyruk dogrula ID` | Birleşmiş yamayı yerel kontroller ve yeni model incelemesiyle baştan denetler. Kota kullanır. |
| `neon kuyruk kurtar ID` | Önceden doğrulanan ve hâlâ uyumlu sonucu uygular veya görev dalını tamamlar. |
| `neon kuyruk tekrarla ID` | Aynı metin, uzman sayısı ve dal seçimiyle yeni bir görev ekler. |
| `neon kuyruk iptal ID` | Kesilen görevi iptal eder. Kaydedilen çalışma adımlarına artık ihtiyacınız olmadığından emin olun. |

Neon başlangıçtaki proje, Git sürümü, çalışma durumu ve görev kapsamını denetler. Uyuşmazlık varsa kaydedilen yama uygulanmaz. Bilgisayar yeniden başladığında görevler kendiliğinden çalışmaz.

### Değişiklikleri ayırma ve denetleme

`--dal` doğrulanan görev yamasını yerelde `neon/ID` dalına kaydeder. Geçici bir Git indeksi kullanarak ilgisiz, commit edilmemiş dosyaların bu dala karışmasını önler. Dalı `neon dal liste` ile görün. `neon dal uygula ID` için temiz çalışma ağacı gerekir. `neon dal sil ID` etkin olmayan bir Neon dalını siler. `neon denetle` izlenen yerel değişiklikleri inceletir. Model incelemeleri kota kullanır.

Neon proje köküyle desteklenen alt klasörlerde Go, Cargo, pytest, unittest, .NET ve paket yöneticisi testlerini arar. `neon proje kontrol siki` ek olarak uygun projede `go vet`, `cargo clippy --offline --all-targets`, `typecheck` ve `lint` kontrollerini çalıştırır. Test bulunamazsa bunu bildirir. Yama, test, görünüm ve inceleme sonuçları uygunsa uygulanır. Varsayılan iki düzeltme turunu `neon proje duzeltme 0` ile kapatabilir veya 1–5 tur seçebilirsiniz. Aynı sonucu yeniden veren düzeltme döngüsü erken durur. **Projenin testleri Windows hesabınızla çalışır. Yalnız güvendiğiniz projeleri çalıştırın.**

### Kuyruk ve şablonlar

`neon kuyruk` ile durumları, modeli, çağrı sayısını ve mevcutsa dalı görün. `duzenle` görev metnini ve uzman sayısını günceller. `one`, `sonraya`, `basa` ve `sona` bekleyen işleri sıralar. `neon kuyruk temizle` biten, başarısız veya iptal edilmiş kayıtları listeden kaldırır. Bekleyen ve kesilen kayıtları korur. `neon sablon ekle|liste|kuyruk|calistir|sil` ile proje başına en fazla 24 şifreli şablon yönetebilirsiniz.

## Proje haritası ve tarayıcı testi

`neon harita` Git’in izlediği proje dosyaları arasında yerel bağlantılar arar. Örneğin `neon harita panel/app.js --json` ile bu dosyanın bağlı olduğu kaynakları, onu kullanan dosyaları ve ilgili testleri görün. Büyük projelerde harita kısmi olabilir. Sonuçlar statik tahmindir. Harita komutu model çağırmaz. Auto planlayıcısı hedefle ilgili ad ve ilişki özetlerini modele iletebilir.

`neon akis [KLASÖR] [--json]` geçici bir Edge veya Chrome profiliyle yerel statik sayfayı açar. Masaüstü (1440×960), tablet (768×1024) ve telefon (390×844) boyutlarında boş sayfa ve yatay taşma kontrolü yapar. Sonucu ve PNG dosyalarının konumunu gösterir. Panelde **Sistem → Yerel tarayıcı testi** kullanılabilir. Bu denetim model çağırmaz.

İsteğe bağlı olarak denetlenen klasördeki `neon.akis.json` dosyasına örnek formunuzun adımlarını ekleyin. Aşağıdaki seçicileri kendi sayfanıza göre değiştirin.

```json
{
  "steps": [
    { "action": "visible", "selector": "#arama" },
    { "action": "fill", "selector": "#arama", "value": "kalem" },
    { "action": "click", "selector": "#ara" },
    { "action": "text", "selector": "#sonuc", "value": "kalem" }
  ]
}
```

Dosya UTF-8 biçiminde, en fazla 32 KiB ve 1–24 adım olmalıdır. `visible`, `hidden` ve `click` bir CSS seçicisi alır. `fill`, `select`, `value` ve `text` ayrıca bir `value` metni alır. Her seçiciyi tek bir öğeye yöneltin. Test verisi kullanın. Parola veya gerçek müşteri bilgisi girmeyin.

Auto için testi Git proje kökünde izlenen bir dosya olarak tutun. Neon görevden önceki adımları kullanır. `neon proje gorsel kapat` ekran görüntülerinin Gemini ile incelenmesini kapatır. Tanımlı yerel tarayıcı testi çalışmaya devam eder. `neon gorsel [KLASÖR]` yalnızca yerel masaüstü ve telefon görüntülerini kaydeder. Otomatik görsel inceleme açıksa Neon uygun statik sayfanın görüntülerini modele gönderir ve her dosyanın okunmasını doğrular.

## Panel ve proje araçları

- **Sistem tanı ve hızlı onarım (`neon doktor`).** `neon doktor [--json]` salt okunur olarak `agy.exe`, `git`, bağlı hesap sayısı, ortak konuşma, bağlam ve medya klasörlerinin durumu, üç yuvanın `hooks.json` durumu, tarayıcı, medya araçları, eklentiler, bildirim simgesi, disk temizlik önizlemesi ve aktif proje kuyruk durumunu raporlar. `neon doktor` eksik `agy.exe` ve okunamayan `profiles.json` sorunlarını da raporlar. `neon doktor --duzelt` için CLI ve okunabilir hesap ayarları gerekir. Bozuk JSON veya çakışan `neon-agy-stop` anahtarı onarılmadan önce aynı dizinde ayrı bir `hooks.json.*.bak` yedeği oluşturulur. Diğer kullanıcı kancaları korunur. Kullanımdaki kancalar, yinelenen anahtar içeren nesneler ve desteklenmeyen biçimler otomatik onarılmaz. Komut ayrıca standart disk temizliğini çalıştırır ve kapalıysa bildirim simgesini başlatır. **Konuşma geçişi** denetimi giriş veya kota sorgusu yapmaz. Farklı bir klasöre yönelen bağlantının üzerine yazmaz. Henüz hazırlanmamış bağlantılar için panelde hesapları yenileyip yeniden denetleyin.
- **Proje ve 7 günlük kullanım raporu (`neon rapor`).** `neon rapor [--json|--md]` aktif projenin görev dağılımını, ortalama süresini, model kullanımını ve şifreli 7 günlük sayaçlarını (tamamlanan/hatalı görev, hesap geçiş sayısı; e-posta ve prompt içermez) özetler.
- **Disk temizliği.** Önce `neon temizle --kuru` ile adayları görün. `neon temizle` eski çalışma kopyalarını, gereksiz yamaları ve önizlemeleri temizler. Normal temizlik en yeni 20 Git kontrol noktasını, `--tumu` en yeni 5 tanesini tutmayı hedefler. Devam eden ve kesilen işlere bağlı kayıtlar ayrıca korunur. Çalışma ağacında ek dosya, kullanıcı değişikliği veya beklenmeyen commit varsa Neon temizliği atlayabilir.
- **Değişiklik geçmişi.** `neon gecmis` aşamaları listeler. `neon geri ID` tamamlanmış bir Auto görevini tersine çevirir (dal modundaki görevler çalışma ağacını değiştirmediği için geri alınmaz). HEAD veya ilgili dosyalardaki içerik değiştiyse durur. Panelde aynı işlem **Geri al** düğmesiyle yapılır. Orijinal dosyalar ve yama Windows kullanıcı hesabıyla şifrelenerek saklanır. Sınırlar yama için 16 MB, özgün dosyaların toplamı için 48 MB'tır.
- **Hesap ve görevler.** Panelde `Ctrl+K` komut aramayı, `/` görev aramayı ve `N` yeni görev penceresini açar. Projeleri sabitleyebilir, görevleri süzebilir, uzman sonuçlarını ve yamayı inceleyebilirsiniz. **Proje** altında izin, varsayılan uzman sayısı, model, test düzeyi, çağrı sınırı ve MCP erişimini yönetebilirsiniz. **Hafıza** proje notlarını, **Rapor** haftalık sayaçları, **Sistem** ise yerel tanılama ve geçiş provasını açar.
- **Otomatik hafıza.** Uygun Stop olaylarında son kullanıcı metninden `Karar:`, `Tercih:`, `Çözüm:` ve `Bundan sonra` ile başlayan kısa satırlar alınır. Tamamlanan otomasyonların inceleme özetleri yeni proje bağlamına eklenir. Bu içerik modele gidebilir. Hassas bilgileri girmeyin. `neon proje hafiza kapat` otomatik kaydı ve aktarımını durdurur, elle girilen notlar korunur. `neon ozet` kısa bağlamı gösterir. `neon sikistir` CLI'ın yedekli sıkıştırmasını son boşta olan konuşmaya uygular, `neon sikistir geri` yedeği geri açar.
- **Model ve kota.** `neon model "Görev"` yerel CLI kataloğundan görev uzunluğu, anahtar kelimeler ve proje model seviyesi (`neon proje model auto|low|medium|high`) ile Gemini seviyesi önerir. Auto bu seçimi kullanır. Normal CLI için `neon --model auto -i "Görev"` yazın. `neon tahmin` ve panel, aynı kota döneminde en az beş dakika ve üç ölçümden sonra doğrusal tüketim tahmini sunar. Sıfırlanma daha yakınsa veya tüketim ölçülemiyorsa tahmin verilmez.
- **Proje izinleri ve otomasyon profili.** `neon proje izin normal|atla|genel`, `neon proje ajan 1|2|3|otomatik`, `neon proje model auto|low|medium|high`, `neon proje butce 0–200`, `neon proje kontrol test|siki`, `neon proje gorsel ac|kapat`, `neon proje devam ac|kapat`, `neon proje hafiza ac|kapat`, `neon proje otomasyon ac|kapat`, `neon proje mcp ac|kapat`, `neon proje mcp klasor ekle|sil|liste` ve `neon proje arac ekle|sil|liste` proje dosyalarının dışında şifreli saklanır. `neon --onayli` önceliklidir.
- **Güncelleme.** `neon guncelle` güncel sürümü denetler. `neon guncelle dogrula DOSYA.zip [HASH|DOSYA.sha256]` ZIP dosyasını yerel olarak doğrular. Özet belirtilmemişse ZIP’in yanındaki `.sha256` dosyasını kullanır. `neon guncelle kur` komutu veya panelde onay vermeniz indirme ve kurulumu başlatır.

### Claude Code ile Neon'a iş verme

```powershell
neon claude kur
claude mcp add --scope user neon -- neon mcp
# Erişime açacağınız klasörde bir kez çalıştırın
neon proje mcp ac
```

Claude Code'da `neon` sunucusu zaten kayıtlıysa kayıt komutunu atlayın. Yeni bir oturum açın. [Kişisel beceriyi](https://code.claude.com/docs/en/skills) açıkça `/neon` ile çağırdığınızda o tur için `claude-opus-5-6` istenir. Claude'un beceriyi kendisinin yüklediği turlarda oturum modeli korunur. Hesabınızda ilgili modele erişim gerekir. `neon claude durum` kurulumu gösterir. `neon claude kaldir` sadece Neon'a ait değişmemiş beceri dosyasını siler. Sunucu kaydı ve izinler ayrıdır. Proje erişimini kapatmak için `neon proje mcp kapat` kullanın.

- `/neon video.mp4 dosyasını Google'a gönderip dinle ve izle. Konuşma ile müziğin çakıştığı yerleri zamanlarıyla göster.`
- `/neon Sepet toplamını düzelt, testleri çalıştır ve sonucu incele. Onay vermeden birleştirme.`
- `/neon Bu iki taslağı karşılaştırmak için Neon'dan ikinci görüş al.`

Claude hedefi, kapsamı ve kabul ölçütlerini verir. Orchestrator Neon görev sayısını ve hangi işi kendisinin yapacağını seçer. Bağımsız bölümler Helium'a ayrılabilir. Üç görevde işçiler sırasıyla 1, 2 ve 3. hesabı tercih eder. Seçili manuel hesap, kullanılabilirlik, kota ve rezerv kuralları önceliklidir. Üç hesap her istekte kullanılmaz. Nihai incelemeyi Claude yapar. Kullanıcı açıkça istemedikçe dal birleştirilmez ve yayımlanmaz.

| Araç | İşlev |
|---|---|
| `neon_projects` | Parametre almadan MCP izni olan yerel proje köklerini listeler. İzinleri değiştirmez. Yolu bilinmeyen veya artık erişilemeyen kayıtlar `unresolved_count`, okunamayanlar `unreadable_count` alanında görünür. |
| `neon_capabilities` | Yerel araçları, kayıtlı hesap yuvalarını, proje izinlerini ve Git durumunu gösterir. Canlı kota için `neon_quota` kullanılır. |
| `neon_delegate` | Güvenilir projenin son commit'inden ayrı Git çalışma alanlarında kod görevi başlatır. Varsayılan olarak yalnız commit içeriğini kullanır. `include_uncommitted=true` ile dosyaların diskteki hali ve Git’in yok saymadığı yeni dosyalar geçici kopyaya alınır, yalnız yama döner. `quick=true` küçük işi tek uzmanla, planlayıcı ve model incelemesi olmadan yapar. Görev metni en çok 12.000 bayttır ve planlayıcıya, uzmanlara ve incelemeye kısaltılmadan gider. Daha uzun ayrıntıyı projedeki bir metin dosyasına yazıp görevde yolunu verin. Plan geçersizse nedeni modele bildirilir ve bütçe içinde en çok iki kez düzelttirilir. Okunamayan inceleme yanıtı da aynı şekilde yeniden istenir. `allowed_paths` teslim kapsamını sınırlar. `agents=0` otomatik, 1–3 sabit uzman sayısıdır. Git olmayan güvenilir bir klasörde `patch_only=true` seçilirse geçici metin kopyasında çalışır. Büyük klasörde gereken bölümü `paths` ile verin. Sonucu `neon_task_diff` ile okuyun. |
| `neon_apply` | Biten kod işinin yamasını çalışma dosyalarına yazar. Dosyaların tümü yazılır ya da hiçbiri yazılmaz. `dry_run=true` yalnız denetler, `undo=true` önceki içeriği geri koyar. Commit yapmaz. Başarısız işin taslağı için `allow_unverified=true` gerekir. |
| `neon_wait` | Tek `id` veya en fazla 32 `ids` için `until=any` ya da `until=all` ile en çok 180 saniye bekler. `compact=true` ile iş sürerken yalnız `id`, `phase`, `done`, `model_calls`, bekleme nedeni ve `wait_command` gelir. Rapor gönderildiğinde özet tekrarlanmaz. Çoklu beklemede raporların toplamı 24.000 karakteri geçerse sığmayanlar `read_more` ile bildirilir. Çoklu beklemede `succeeded` ve `failed` kimlik listeleri gelir. `neon bekle` hepsi başarılıysa 0, hiçbiri başarılı değilse 1, bir kısmı başarılıysa 3 koduyla çıkar. `done`, `success`, model ve hesap geçmişi, test komutları, `test_state`, doğrulanmış commit ve hata ayrı alanlardadır. `not_found` test geçişi sayılmaz. |
| `neon_revise` | Kodda düzeltme ile önceki hedef birlikte 12.000 bayta sığar, en çok 10.600 bayt hedefleyin. Önceki hedef kısaltılırsa `prior_goal_truncated_bytes` bunu bildirir. Danışma, proje inceleme, görsel ve medya işlerinde kaynakları yeniden doğrulayarak devam sorusu alır. Yerel kaynak için yeniden `allow_upload=true` gerekir. Kod işinde kayıtlı sonuçtan sürer: dal, yama veya başarısız işin taslağı. Önceki sonuç ile düzeltmeyi birlikte verir. Resim işinde `files` düzeltilmiş resimleri aynı ölçütlerle yeniden puanlatır. |
| `neon_resume` | `can_resume` doğruysa yarım kalmış işi sürdürür. İptal edilen iş ve planlamadan sonra düşen `patch_only` işi sürdürülemez, taslağı varsa `neon_revise` kullanın. Planlamada düşen kod görevini, `patch_only` dahil, planlamadan yeniden başlatır. Yarım kalan kod görevinde `can_resume` doğruysa tamamlanan işçileri veya birleştirilmiş çalışmayı kullanır. Ses ve video işlerinde doğrulanmış dilimleri yeniden kullanır. `saved_chunks` kayıtlı dilim sayısıdır. Yeniden kullanılan dilimlerde `onbellek=true` görünür. Kaynak değişirse yeniden kullanım durur. Harcanmış çağrılar korunur. `max_calls` sadece açık izinle toplam tavanı yükseltir. |
| `neon_cancel` | Sadece belirtilen devir için iptal ister. Son durumu `neon_wait` ile doğrulayın. |
| `neon_explore` | `question` ve isteğe bağlı `paths` ile proje içinde arar. `allow_upload=true` izni süzülen göreli dosya adlarını, simgeleri ve seçilen metinleri kapsar. `read_all=true` seçilen dosyaların tamamını okur. `answer_status`, `files_read_count`, `files_total`, `partially_read` ve `verified` alanlarını denetleyin. |
| `neon_research` | AGY web araması. Açılan sayfadaki alıntı ile tarihi ayrı doğrular. Tarih doğrulanamazsa `date=null` döner. Elenen iddiaların nedenleri `rejected` alanındadır. AGY sayfa metnini vermediğinde Neon herkese açık HTTPS kaynağını doğrudan doğrular. |
| `neon_consult` | Soruya `files` ile projeden veya onaylı klasörden en çok 8 UTF-8 metni, metin katmanlı PDF veya DOCX ekleyebilir. Her biri en fazla 16 MiB olan dosyaların ilk 128 KiB bölümü gönderilir. `allow_upload=true` gerekir. Gizli dosyalar ve anahtarlar reddedilir. `files_read`, `partially_read` ve `truncated_files` alanlarını kontrol edin. Uzun belge için `neon_explore` ile `read_all=true` kullanın. |
| `neon_image` | `files` sırasıyla 1–24 yerel PNG, JPEG veya WebP görselini tek `question` ile değerlendirir. Google’a anonim PNG kopyaları gönderme izni gerekir. Her görselde sıra, boyutlar, `read` ve `evidence` döner. `score_max` ile 1–100 arası bir üst sınır seçilebilir. `criteria` ile 1–12 ölçüt belirtin. `pass_score` yerelde uygulanır. `reference_index` ilk resim için 1’dir. Resimler en çok sekizerli gruplarla incelenir, her grup bir çağrıdır. |
| `neon_frame` | Projedeki veya onaylı klasördeki videodan ya da herkese açık YouTube kaynağından `seconds` anındaki kareyi yeni klasöre PNG olarak çıkarır. `seconds_list` ile 24 kareye kadar toplu çıkarım, `contact_sheet` ile zaman damgalı levha, `detect_scenes` ve isteğe bağlı `scene_threshold` ile yerel sahne tespiti sağlar. `output_dir` proje veya onaylı klasör içindedir. Alınamayan zamanlar `failed_seconds` alanındadır. `cleanup=preview` ile listeleyip `cleanup=delete` ve `cleanup_id` ile doğrulanmış çıktıları silebilirsiniz. Model çağırmaz. |
| `neon_media` | Projedeki veya onaylı klasördeki medya ya da herkese açık YouTube bağlantısı için ses ve görüntü incelemesi yapar. `kind=image` görselleri `source` ve `additional_sources` ile alır. `kind=audio` yalnız sesi dinler ve ses kaydı olan bir dosya ister. `kind=video` görüntüyü ve varsa sesi inceler. Sessiz videoda yanıtta `audio: false` yazar. Yerel dosya ancak Google'a gönderilmesine izin verildiyse `allow_upload=true` ile verilir. Yerel ve YouTube kaynakları `start_seconds` ve `duration_seconds` kabul eder. `additional_sources` ile toplam 2–4 ses veya video kaydı karşılaştırılabilir. |
| `neon_read_report` | Uzun raporu `offset=0` ile başlatın, `next_offset` ile birleştirin. `save=true` tam raporu ayrı bir dosyaya yazar. |

6.2.1 sürümünde `neon_consult` geçici dosya yollarını ve yerel kaynak bağlantılarını `document-01` gibi takma adlarla gösterir. MCP görev metinlerinde ve danışma ya da medya raporlarında sıradan HTTPS adresleri ve tek başına geçen “anahtar”, “token”, “parola” veya “şifre” gibi sözcükler kabul edilir. Girişte ve yanıtta belirgin kimlik bilgisi kalıpları engellenir. Rapor boyutu en çok 2 MiB'dır. Hata metni boyut sınırını veya eşleşen kuralı belirtir ve algılanan değeri içermez. Dosya filtresi tüm hassas içerikleri tanıyamayabilir. Göndermeden önce belgeleri kontrol edin.

Her yeni iş için benzersiz bir `request_id` (6–96 Latin harfi, rakam, nokta, alt çizgi veya tire) ve `task` verilir. `neon_image`, `neon_explore` ve `neon_research` aynı amaçla `question` kullanır. `neon_frame` doğrudan sonuç döndürür. Taşıma hatasında aynı anahtar ve aynı girdiler tekrar kullanılır. Tekilleştirme proje panosundaki kayıt durduğu sürece geçerlidir. Varsayılan üst sınır iş başına 8 Neon model denemesidir. Kod işinde 12, `quick` işte 4 olur. Başarısız denemeler, yeniden deneme, ekran ve kod incelemesi de sayılır. Proje sınırı daha düşükse o geçerlidir. Yeni düzeltme ayrı bir görevdir. Birden fazla istekte toplam bütçeyi çağıran istemci izler.

`neon_delegate` ve `neon_revise` için isteğe bağlı `test_command` alanına örneğin `python -m unittest`, `python -m pytest -q`, `go test ./...` veya `npm test` yazılabilir. Tırnak, seçenek ve `cd klasör && komut` kabul edilir, `none` test istemez. `test_timeout_seconds` komut başına süreyi belirler. Kabuk çalıştırılmaz. Komut verilmezse Neon proje yapılandırmasını ve test dosyalarını tarar. pytest eksikse unittest ile dener. `success` teslimi belirtir. `tests_passed` ve `test_state` test sonucunu gösterir. `env_error` durumunda eksik test ortamı için model onarımı harcanmaz. `not_found` testin koşmadığını, `failed_before` aynı testlerin değişiklikten önce de başarısız olduğunu, `checked` yalnız derleme veya biçim denetiminin geçtiğini belirtir.

`patch_only` Git kurulu bir bilgisayarda geçici depo kullanır. Projeye Git eklemez. Filtrelenmiş UTF-8 kaynak ve test dosyalarını kopyalar. Tek dosya 2 MiB, toplam 64 MiB ve 4096 dosya sınırı vardır. Gizli klasörler, bağlantılar, ikili dosyalar ve algılanan hassas içerikler dışarıda kalır. `files_copied`, `files_skipped` ve `skipped_by_reason` alanlarını inceleyin. Son alan atlanan dosyaları nedenine göre sayar ve her neden için en çok 10 ad verir. Korunan dosyaların adı yazılmaz, yalnız sayısı görünür. .NET derlemesinin `bin` ve `obj` çıktıları yamaya girmez. .NET derlemesi atlanan bir dosya yüzünden değişiklikten önceki kopyada da aynı hatayla duruyorsa (Neon bunu değişmemiş kopyada ikinci bir çalıştırmayla ölçer) `test_state` alanı `env_error` olur ve yama yine teslim edilir. Bu durumda testi asıl projede çalıştırın. Kopya üzerinde çalışan testler için güvenilir proje seçin. Eski bir projede zaten açık olan MCP iznini listeye kaydetmek için o dizinde `neon proje mcp dizinle` çalıştırılabilir. Bu komut izin açmaz.

Geçerli bir proje izni metin ve medya için yeterlidir. Dal oluşturmak için en az bir commit gerekir. Yerel testler proje kodu çalıştırabilir. Hedef ve ilgili kod ya da seçilen medya Google'a gönderilir. Sonuç metinlerini güvenilmeyen veri olarak değerlendirin. Okuma kanıtı zaman aralığını belgeler, yorumların doğruluğunu garanti etmez. Eksik bir dilim varsa rapor kısmi kalır. Eksik okuma veya bozuk yanıt için bütçe içinde bir kez yeniden deneme yapılır. Geçici medya kopyaları işlem bitiminde kaldırılır. Görev ve raporlar yerel şifreli proje panosunda tutulur.

Bu yerel stdio sunucusu Claude açıkken çağrılabilir. Başlayan işler ayrı Neon sürecinde en çok 45 dakika çalışır. Sıra ve kota beklemesi bu süreden sayılmaz. Bilgisayar, bağlı oturumlar, ağ ve model erişimi gerekir. Açık proje iznini kaldırmak ve Neon'dan çıkmak etkin işleri durdurabilir. Git, kişisel izinler, ücretli kredi ve Antigravity'nin kendi sohbet ayarları otomatik değiştirilmez.

### Claude Code, Codex ve telefon

```powershell
codex mcp add neon -- neon mcp
claude mcp add --scope user neon -- neon mcp
neon proje mcp ac
```

`neon mcp` bir [MCP stdio](https://modelcontextprotocol.io/specification/2025-06-18/basic/lifecycle) sunucusudur. Kullandığınız istemciye ait kayıt komutunu bir kez çalıştırın ve istemcileri yeniden açın. Son komutu yalnız erişim vereceğiniz projenin kökünde çalıştırın. `neon_projects` dışındaki araçlara `project` alanında mutlak proje yolu verin.

- `neon_status` işleri yeniden eskiye JSON satırları olarak listeler. `limit` satır sayısını sınırlar, `active` yalnız süren işleri verir.
- `neon_queue` görev (`task`), isteğe bağlı uzman sayısı (`agents`: 0–3) ve izole dal (`branch`: true/false) ile sıraya ekler. Durdurulmuş kuyruk kendiliğinden başlamaz.
- `neon_queue_edit` sıradaki bir görevin açıklamasını (`task`) ve isteğe bağlı uzman sayısını (`agents`) günceller.
- `neon_queue_move` sıradaki bir görevi yeniden sıralar (`direction`: `one`, `yukari`, `sonraya`, `asagi`, `basa`, `sona`).
- `neon_task_detail` görev ve uzman durumunu, `model_calls`, `call_limit`, `page_test` ve varsa dal bilgilerini verir.
- `neon_task_diff` verilen `id` için ikili içerikten arındırılmış unified diff döndürür. `stat_only` değişiklik sayısını, `file` tek dosyanın farkını, `save` tam yamanın yolunu ve SHA-256 değerini verir.
- `neon_branches` etkinleştirilmiş projedeki izole `neon/*` yerel dallarını listeler.
- `neon_report` e-posta ve gizli anahtar paylaşmadan proje görev özetini, 7 günlük sayaçları ve Markdown raporu döndürür.
- `neon_doctor` e-posta ve gizli anahtar paylaşmadan salt okunur yerel sistem durumunu döndürür.
- `neon_memory` proje hafızasını listeler (`action: "list"`) veya yeni karar/görev/not ekler (`action: "add"`). Gizli anahtar içeren metinler reddedilir.
- `neon_quota` ve `neon durum --json` aynı bilgileri döndürür. `accounts` hesap bazındaki kotaları, `summary` ortak özeti, `route` tahmini seçim sırasını gösterir. Kota ve giriş durumunu sorgular. Hesap ayırmaz. E-posta adreslerini ve profil kimliklerini döndürmez. Özet her zaman bağlı hesaplara göre hesaplanır. Otomatik geçiş kapalıysa seçim tek hesapla sınırlıdır.
- `neon_project_map` isteğe bağlı `goal` alanıyla proje dosyaları, tahmini bağlantılar ve ilgili testler hakkında bilgi verir. Dosya adları proje içeriğidir.
- `neon_review` Git değişikliklerini `base` ve `paths` ile inceletir. Git dışında `before_dir` ve `after_dir` veya `patch_file` için `allow_upload` gerekir. `request_id` ile arka planda çalışır. Yeni dosyaları da okur ve bulguları dosya, satır, önem ve çözümle verir. `approved: null` karar verilmediği anlamına gelir.

Erişimi `neon proje mcp kapat` ile kapatın.

`neon telefon ac` seçili hesabın [Antigravity Remote Control](https://antigravity.google/docs/remote-control) hizmetini Windows oturumu süresince açar. `neon telefon oturum` normal izinlerle seçili hesaba sabitlenmiş bir terminal başlatır. Erişimi aynı hesapta `neon telefon durum` ile denetleyin ve `neon telefon kapat` ile kapatın. `neon telefon esle` yalnız desteklenen Business hesaplarında tek seferlik kod üretir. Bu bağlantı ilgili Antigravity oturumunu kapsar. Neon paneli ağa açılmaz. Haricî uzaktan erişim hizmetini ayrı olarak kapatın.

## Kurulum

Windows 11 x64, NTFS, [Antigravity CLI](https://antigravity.google/docs/install/?tab=cli) ve [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/) gerekir. Antigravity CLI 1.6.2 ile denendi. Neon bağımsız bir yardımcı uygulamadır. Google tarafından yayımlanmamıştır.

1. [Sürümler](https://github.com/AhmetSoyluu/neon-agy/releases) sayfasından istediğiniz sürümün Windows x64 ZIP paketini ve yanındaki `.sha256` dosyasını indirin veya kaynak koddan derleyin. Mevcut Neon 5 kurulumuyla örneğin `neon guncelle dogrula .\neon-6.0.0-windows-x64.zip` komutunu kullanabilirsiniz. İlk kurulumda `Get-FileHash` sonucunu güvendiğiniz paketin özetiyle karşılaştırın.
2. Arşivi yerel bir klasöre çıkarın. Taşınabilir kullanım için iki EXE dosyasını aynı klasörde tutun ve **Neon Panel.exe** dosyasını açın.
3. Komutu her proje klasöründen kullanmak için çıkarılan klasörde PowerShell açın ve `.\install.ps1` çalıştırın. Bu betik yalnızca geçerli kullanıcı için `%USERPROFILE%\.local\bin` dizinine kurar, gerekirse kullanıcı PATH’ine bu dizini ekler ve masaüstüne kısayol koyar. `-NoPath` ve `-NoShortcut` seçenekleri ilgili adımı atlar. Güncelleme için Neon’u ve paneli kapatın. İzleyici çalışıyorsa `neon simge kapat` yazın. Yeni sürüm klasöründe `.\install.ps1 -Update` çalıştırın.
4. Yeni bir terminalde `neon panel` yazın. **Hesap ekle** ile ilk profili bağlayın. Mevcut Antigravity girişi varsa onu kullanabilirsiniz. Diğer hesapları ayrı yuvalara ekleyin. Google girişlerini sadece Google’ın kendi ekranında tamamlayın.
5. Her yeni profili bir kez etkinleştirin ve bir proje seçerek **Terminali aç** düğmesine basın. İlk açılış sorularını tamamlayın. Ürün geliştirme amaçlı veri paylaşımını kapalı tutmak için izin kutusunu boş bırakın ve `/config` içinde **Enable Telemetry** ayarını kontrol edin. `/exit` ile çıkıp tercih ettiğiniz hesabı etkinleştirin.

**Arka plandaki araçları açık tutarak güncelleme.** Terminal işlerini bitirip panel penceresini kapatın. Kurulum klasöründe `pwsh -NoProfile -File .\install.ps1 -Update -KeepServices` çalıştırın. Bu seçenek açık `neon mcp` ve `Neon Panel.exe --tray` süreçlerini korur. Mevcut süreçler yeniden başlayana kadar eski sürümü kullanır. Eski çalıştırılabilir dosyalar kilitleri kalktıktan sonraki Neon açılışında denetlenip temizlenir. Dosya değiştirme başarısız olursa kurucu önceki dosyaları geri yüklemeyi dener.

## Antigravity App içinde Neon

Masaüstü uygulamasında **Plugins → Neon → Sohbet** yolunu açın. **Otomatik geçiş** açıkken Neon, bağlı hesaplardan birinin kotası dolduğunda sıradaki uygun hesapla devam etmeyi dener. Geçerli oturumlar arasında geçerken tekrar giriş yapmanız gerekmez. **Hesapları yönet** düğmesi Windows’taki Neon Hesap Merkezi’ni açar.

Bu geçiş yalnızca Neon’a gönderilen işler için geçerlidir. Antigravity’nin ana sohbeti, giriş yaptığınız Google hesabının [kotasını](https://antigravity.google/docs/plans/) kullanır. [Eklenti](https://antigravity.google/docs/mcp-apps/) bu hesabı değiştirmez ve üç aboneliği birleştirmez.

1. Windows’ta Neon 1.4 veya üstünü `install.ps1` ile kurun. Profilleri bağlayın. Python 3.11+ ve Antigravity App 2.34+ gerekir. App 2.42.0 ile denendi.
2. Bu deponun kök dizininde PowerShell ile `.\extras\install-antigravity.ps1` çalıştırın. Antigravity App’i yeniden açın. Betik eklentiyi `%USERPROFILE%\.gemini\config\plugins\neon` altına kurar. Dizin Google uygulamaları arasında ortaktır. Neon araçlarını yalnızca masaüstü App’in panel desteğini bildiren istemcilere sunar.
3. **Sohbet** sekmesi geçici bir klasörde metin sorularını işler ve kullanılacak Gemini modelini CLI kataloğundan dinamik olarak çözer. Ana sohbetin geçmişi ve açık projeniz otomatik aktarılmaz. Aynı Neon sohbetinde takip sorusu sorabilirsiniz. Eklenti yeniden başlarsa yeni bir sohbet açın. CLI konuşma kayıtlarını Antigravity yönetir.
4. **Medya** sekmesinde bir YouTube bağlantısı veya yerel dosyanın tam yolunu girin. **Planla** model çağrısı yapmaz. **İncelemeye gönder** seçilen içeriği ve soruyu Google’a iletir. Medya araçlarının kurulumunu aşağıda bulabilirsiniz.
5. **Kuyruk** sekmesi, `neon proje mcp ac` ile izin verdiğiniz yerel Git projelerinde çalışır. Proje yolunu seçip **Durumu gör** düğmesine basın. Bekleyen görevler çalışma sırasıyla, diğer kayıtlar en yenisi üstte olacak şekilde listelenir. Önceki ve sonraki sayfalara sekizer görevle geçebilirsiniz. **Öne al** bir işi bir sıra ilerletir. Taşınan veya eklenen kart gerekirse başka sayfada açılır ve vurgulanır.
6. Kuyruğa iş eklerken uzman sayısını seçebilir, değişiklikleri ayrı bir Git dalında tutabilirsiniz. Kartlarda dal tercihi, kaydedilen uzman sayısı ve sınır koyduysanız kullanılan model çağrıları görünür. Kuyruk zaten çalışıyorsa yeni görev de işleme alınabilir. Kayıt onaylanıp liste yenilemesi kesilirse **Durumu gör** ile kontrol edin. Aynı işi tekrar eklemeniz gerekmez. `neon_kuyruk` yalnızca eklenti paneline açıktır.

Güncellemek için `.\extras\install-antigravity.ps1 -Update`, kaldırmak için `.\extras\install-antigravity.ps1 -Remove` kullanın. Klasör kullanımda ise önce Antigravity uygulamalarını kapatın. Çevrimdışı eklenti testlerini `python.exe -B extras/test_antigravity_app.py` ile çalıştırabilirsiniz.

## Claude Code ile ses ve video inceleme

Neon, [AvenoxBeyin’in Kulak ve Göz paketini](https://github.com/avenoxai/avenoxbeyin/tree/89509f59455edf99a79e6b6debb32558996ede91/extras/kulak-goz) ve YouTube bağlantıları için destek içerir. Beyin kasası gerekmez. [Claude Code kişisel becerisi](https://code.claude.com/docs/en/skills) bu bilgisayardaki proje klasörlerinden Neon’u çağırır. Gemini’ye giden medya isteklerini Neon yönetir. Claude Code kendi aboneliğini kullanmaya devam eder.

Medya isteğinde Neon, varsayılan modeli ve `--model auto` seçimini isteği alacak hesabın model listesinden belirler. Kota geçişinde yeni hesabın listesine tekrar bakar. Varsayılan dışındaki belirli bir model adı verirseniz bu seçim sabit kalır. `neon kulak-goz kontrol --json` o anda kullanılabilir bir hesabın modelini gösterir. İnceleme raporunda her dilimin kullandığı model ayrı görülebilir.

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

## Paralel çalışma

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

**Kota özetini okuma.** `neon durum --model claude --json` ile de kullanılabilir. `summary.bound` bağlı, `verified` girişi doğrulanan, `positive` kalan kotası görülen, `exhausted` en az bir kotası dolmuş ve `unknown` durumu belirlenemeyen hesap sayısıdır. `short_pct` ve `weekly_pct` eşit ağırlıklı ortalamalardır. Bir hesabın ölçümü eksikse o dönemin ortalaması verilmez. Sıfır, doğrulanmış tükenmeyi gösterir. %1’in altındaki pozitif değerler kesirli sayı olarak korunur. Örneğin `0.3` değeri %0,3 demektir.

Kota sorgusu ve kod incelemesi sürerken hesapların değiştirilmesi geçici olarak kilitlenir. Başka bir terminal açabilirsiniz. Boşta duran MCP bağlantısı hesapları kilitlemez.

**Hesap sırasını kontrol etme.** Otomatik geçiş bölümündeki numaralardan birine tıklayın veya `neon rota --model gemini` yazın. Sıra, yeni bir terminal açıldığında hangi hesapların kontrol edileceğini gösterir. `neon rota --canli --model claude --json` giriş ve kota kontrolü de yapar. Bu sırada bir hesap ayrılmaz. `--canli` olmadan rota yalnız yerel kayıtlardan hesaplanır. Eşit yükte kota tercihi açıksa en fazla 15 dakika önce ölçülen kısa ve haftalık kotaların düşük olanı ağırlık olarak kullanılır. Kota tükendiğinde o model grubunun eski ağırlığı silinir.

**Birden fazla konuşma.** `neon oturumlar` veya **Proje konuşmaları** üzerinden tam kimliği bulun. Oturum açarken kimliğin ilk sekiz karakteri de kullanılabilir. Çakışma varsa tam kimlik gerekir. Panelde kimlik, model veya durumla arayabilir, yalnızca bekleyen konuşmaları ya da yedeği bulunan eksik kayıtları gösterebilirsiniz. Kimliğe tıklayınca tamamı kopyalanır. Pano kapalıysa seçili metni `Ctrl+C` ile kopyalayın. Arama ve filtreleme yereldir. Paneldeki canlı oturumun kısa işlem numarası farklıdır. Her klasör için normal geçmiş sınırı 64 konuşmadır. Açık, kota bekleyen veya son adımı kontrol edilmesi gereken konuşmalar bu sınır dolsa da listede kalır. Yer açıldığında Neon, yeni bir konuşma kaydederken en eski tamamlanmış kayıtları listeden çıkarır. Önceki kayıtların dizini Windows kullanıcısına bağlı DPAPI ile şifrelenir. Liste sınırı CLI’ın konuşma dosyalarını silmez.

**Windows bildirimleri** görev bitişi, hesap geçişi ve hata olaylarında kısa oturum kimliğini gösterir. Bildirimler açık Neon simgesini kullanır. Windows bildirim ayarları ve Rahatsız Etmeyin modu gösterimi etkileyebilir. Ayarlardan bildirimleri kapatabilirsiniz.

## Kota geçişi yedekleri

Kota yüzünden yarım kalan bir konuşmayı başka hesaba devretmeden önce Neon, CLI kapandığında diskte bulunan konuşma kaydını, modeli ve proje yolunu yedeklemeyi dener. Görev ve kalan adımlar, CLI’ın konuşmaya kaydettiği kadarıyla korunur. Git varsa o andaki çalışma ağacından en fazla 64 değişen yol eklenir. Bu liste başka oturumların değişikliklerini de içerebilir. Kaynak dosyaların kendileri, ayrı ekler ve kaydedilmemiş işlemler geri yüklenmez.

- **Proje konuşmaları** ekranında kaydı eksik olan bir oturumun yanında **Yedek var** görünüyorsa **Geri yükle** seçeneğiyle yedek tarihini kontrol edin ve onaylayın. Başka bir klasöre ait, kullanımda olan veya mevcut bir dosyanın üzerine yazabilecek yedek bu ekranda önerilmez.
- **Oturumlar → Yedekler → Aç** ile veya ilgili proje klasöründe `neon yedekler` ardından `neon kurtar KİMLİK` ile açın. İlk 8 karakter yeterlidir. Aynı klasörde birden fazla eşleşme varsa tam kimlik gerekir. Mevcut konuşma korunur. Kayıt eksikse yedek doğrulanır ve geri konur. Kurtarma normal araç izinleriyle açılır ve kendiliğinden mesaj göndermez.
- Yedekler mevcut Windows kullanıcısına bağlı DPAPI korumasıyla `%LOCALAPPDATA%\NeonAgy\recovery` altında saklanır. Normal sınır 12 konuşmadır. Açık konuşmalar ve yeni yedek korunur. Gerekirse sınır geçici olarak aşılır. Oturumlar kapandıktan sonra sonraki yedeklemede en eski uygun kayıtlar temizlenir. Ayarlardan yeni yedeklemeyi kapatabilirsiniz.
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
| `neon devam` veya `neon -c` | Bu klasöre kaydedilen son konuşmayı açar. Güvenle sürdürülebilen kota kesintisinde devam mesajını gönderir. |
| `neon oturumlar [--ara METİN] [--durum DURUM] [--json]` | Kimlik, model ve durum içinde arar. Durumlar `acik`, `bekliyor`, `kontrol`, `yedek`, `eksik` ve `hazir`. Türkçe karakterler de kabul edilir. Konuşma metni aranmaz. |
| `neon devam KİMLİK` | Seçtiğiniz konuşmayı açar. Aynı konuşma eşzamanlı olarak iki terminalde sürdürülemez. |
| `neon devam KİMLİK --incele` | Son adımı kontrol edebilmeniz için konuşmayı ilk mesaj göndermeden açar. |
| `neon rota [--canli] [--model MODEL] [--json]` | Yeni iş için hesap sırasını ve oturum sayılarını gösterir. |
| `neon prova [--json]` | Üç yerel oturumla hesap geçişi ve yedekleme denemesi yapar. Model çağrısı yapmaz. |
| `neon --conversation KİMLİK` | Tam konuşma kimliğiyle mevcut bir yerel CLI konuşmasını açar. |
| `neon durum [--model MODEL] [--json]` | Beş saatlik ve haftalık kalan yüzdeleri, bağlı, doğrulanan, kotası dolu ve durumu belirsiz hesap sayılarını gösterir. Varsayılan grup Gemini’dir. Başka bir pencerede de çalışır. |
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

`/exit` açık terminaldeki oturumu, `neon cikis` ise tüm Neon işlerini kapatır.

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
- Tüm uygun hesapların kotası doluysa etkileşimli terminal ilk yenilenme zamanına kadar bekler. Yenilenme zamanı bilinmiyorsa yaklaşık 90 saniye sonra tekrar kontrol eder. Süre dolunca kullanılabilir kota doğrulanmalıdır. Ağ nedeniyle sonucu doğrulayamazsa 2 ve 8 saniye bekleyerek iki kez daha durum sorgusu yapabilir. `--tekrar-yok` bu ek denemeleri kapatır. `Ctrl+C` ile beklemeyi ve hesap geçişi sırasında devam eden giriş veya kota kontrolünü yalnızca o terminalde durdurabilirsiniz. Terminalde açık olan Antigravity oturumu tuşları doğrudan almaya devam eder. `neon -p` varsayılan olarak beklemez. Beklemesi için `--bekle` ekleyin.
- `neon devam KİMLİK --incele` ile açıp işlem başlatmadan kapatırsanız bekleyen iş ve son oturum seçimi korunur. Yeni bir mesaj yazdığınızda olağan kota geçişi tekrar çalışır. Eksik dosyayı yedekten kurtarınca eski işlemleri tekrar etmemek için konuşma **Kontrol gerekli** durumunda açılır.
- Neon otomatik devam mesajını göndermeden önce o denemeyi yerelde işaretler. Tam o sırada süreç kapanırsa yeni bir devam mesajı göndermez. Panelde **Kontrol gerekli** durumundaki konuşmayı **İncele** ile açıp son adımı kontrol edin. CLI yeniden belirgin bir kota hatası bildirirse olağan geçişe devam eder.
- Önceden işlemler yapılmış ve konuşma kaydı bulunamamışsa Neon ilk isteği yeniden göndermez. Bilinen geçici bağlantı hatalarında kayıtlı konuşma en fazla iki kez yeniden açılır. Çöken etkileşimli oturum mesaj gönderilmeden açılır. Kayıtsız işler, izin hataları ve kısmi araç çıktısı olan tek turluk istekler otomatik tekrarlanmaz.
- Bir dış işlemin kesin olarak yalnızca bir kez gerçekleşmesi garanti edilemez. Özellikle yayınlama, ödeme ve gönderim adımlarında sonuçları kontrol edin.
- CLI’ın ek AI kredilerini otomatik kullanması Neon oturumlarında `useG1Credits=false` ile kapalı başlar. Bir planın hakkı başka hesaba aktarılmaz. Kalan kota ortalaması eşit ağırlıklı bir yüzdedir. Prompt veya token sayısını göstermez.

## Sınırlar ve yerel veriler

Neon aynı kişinin Google hesapları ve yerel Antigravity CLI için tasarlandı. Windows hizmeti kurmaz. Panel WebView2 içinde açılır. Yerel sayfa denetimi sırasında geçici bir sunucu yalnızca bu bilgisayarın yerel adresinde (`127.0.0.1`) çalışır. Denetim bittiğinde kapanır.

- Birinci hesap mevcut Windows Antigravity oturumunu kullanır. İkinci ve üçüncü hesap için yalnızca başlatılan CLI işleminde ayrı `USERPROFILE` ve `HOME` ile `AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1` kullanılır. Ek hesapların oturum dosyalarını Antigravity, `%LOCALAPPDATA%\NeonAgy\profiles` altında yönetir. Bu dizini paylaşmayın, Git’e eklemeyin veya ortak yedeklere koymayın. CLI’dan açılan bazı araçlar da bu farklı ana dizini görebilir.
- `hub.json` açık proje yollarını, oturum durumlarını, hesap yuvalarını, geçici bildirim sırasını ve model grubu başına kota zamanlarıyla seçim ağırlıklarını tutar. Bu dosyaya istem, çıktı, erişim anahtarı veya hata metni yazılmaz. Şifreli konuşma yedekleri hassas içerik taşıyabilir. Neon veri klasörünü paylaşmayın.
- Neon oturum açma işlemini Antigravity CLI’a bırakır. Hesap eşleştirmesi için e-posta özetleri, takma adlar, seçili hesap ve proje başına konuşma kimliği, model ve devam durumu saklar. Panel tercihleri ile son proje yolları `panel.json`, hesap olaylarının zamanı, türü ve yuva numaraları `activity.json` içinde yerel olarak saklanır. CLI kendi geçmişini ve günlüklerini yönetir.
- CLI’ın `conversations`, `brain` ve `media_cas` dizinleri ile Antigravity’nin genel `plugins`, `skills` ve `rules` dizinleri NTFS bağlantılarıyla aynı yerel kayda işaret eder. `mcp_config.json`, `skills.json` ve `plugins.json` dosyaları birinci profilden diğer profillere eşitlenir. Konuşma geçmişi, ekler, MCP sunucuları ve beceriler bu Windows kullanıcısının profillerinde ortaktır. Devam edilen konuşmanın bağlamı sonraki Google hesabıyla işlenir. Bir profilde silinen konuşma diğerlerinde de silinebilir. Kimlik doğrulama, `hooks.json`, `config.json`, kota önbelleği ve günlükler ayrı kalır.
- Etkileşimli mod, CLI’ın geçici durum satırını ve `Stop` bildirimini kullanır. Özel bir `hooks.json` dosyasında yalnızca geçici Neon anahtarı eklenir. Son oturum normal kapandığında bu anahtar kaldırılır ve mevcut biçim korunur. Kullanıcının daha önce eklediği uyumlu bir anahtar kalır. Neon kancası etkinleştirilemezse geçiş için hata durumu ve sıfır kotanın birlikte doğrulanması gerekir.
- Her Google hesabının kotası ayrı kalır. Dosya depolama seçeneği ve kota bildirimleri sürüme bağlıdır. Hesap değişimi desteklenmezse veya Google yeniden giriş isterse işlem durabilir. Yalnızca kendi hesaplarınızda ve [geçerli kullanım şartlarına](https://antigravity.google/terms/) uygun kullanın. Telemetriyi kapatmak Google’ın hizmeti sağlamak ve güvenliğini korumak için yaptığı veri işlemeyi durdurmaz.

## Kaynaktan derleme

Windows x64 ve Go 1.26 veya üzeriyle proje kökünde çalıştırın. Derleme betiği ayrı bir klasöre aldığı kaynak kopyasında bağımlılıkları doğrular, simge kaynaklarını oluşturur, CLI ve masaüstü için `go vet` ve testleri çalıştırır. Paket yalnız iki EXE, kurulum betiği, bu belge ve üçüncü taraf bildirimlerini içerir. `-Package` seçeneği `dist` altında ZIP ve SHA-256 dosyalarını üretir.

```powershell
.\build.ps1 -Package
.\dist\neon.exe --version
```

Arayüz testleri ayrıca Node.js ve npm ile çalışır. Paketlenmiş uygulamanın Node.js bağımlılığı yoktur.

```powershell
npm ci --prefix panel --ignore-scripts
npm test --prefix panel
```

Tam denetim için Node.js ve Python da kurulu olmalıdır. `npm ci` adımından sonra PowerShell’de şu komutları çalıştırın.

```powershell
.\build.ps1 -Package -CheckExtras
.\tests\release_files.ps1
.\tests\distribution.ps1
.\tests\installation.ps1
```

Bu kontroller paket içeriğini, CLI ve panel sürümünü, yerel geçiş provasını ve geçici kullanıcı klasöründe kurulum ile geri yüklemeyi sınar. `NEON_LIVE_*` ve `NEON_TEST_*` değişkenleri ayarlıysa derleme başlamaz. Uzun testler yalnızca açıkça seçildiğinde çalışır.

| Değişken | Go testi | Kapsam |
|---|---|---|
| `NEON_TEST_WINDOW=5h` | `TestQuotaWindowHandoff` | Üç oturumda beş saatlik gerçek bekleme ve yerel kota benzetimi. |
| `NEON_TEST_COHORT=4h` | `TestMultiProcessHandoffAndCrash` | Ayrı Windows süreçleri, 120 tur, 10 kontrollü kapanış ve aynı kayıttan açılış. |
| `NEON_LIVE_CONTEXT=check` | `TestLiveTripleContext` | Üç hesapta oturum ve kota sorgusu. Model çağrısı yapmaz. |
| `NEON_LIVE_CONTEXT=three` veya `code` | `TestLiveTripleContext` | Gerçek hesaplarla en fazla üç model çağrısı. İlk iki geçiş için kota hatası benzetilir. `code` sürümü üç bağlantılı Go işlevini doğrular. |

Paketleme sırasında Go testleri birkaç süreçte aynı anda çalışır. Her sürece varsayılan olarak 30 dakika tanınır. Yoğun bir sistemde `.\build.ps1 -Package -CheckExtras -TestTimeoutMinutes 40` kullanabilirsiniz. Geçerli aralık 5–60 dakikadır. Bu ayar testleri veya canlı bağlantı korumalarını devre dışı bırakmaz.

Uzun testlerde örneğin `go test -run '^TestQuotaWindowHandoff$' -count=1 -timeout=5h10m .` kullanın. Ortam değişkenini testten sonra kaldırın. Gerçek model testleri hesabınızın kotasını tüketebilir.

Medya işlemcisinin çevrimdışı testlerini `python -B -m unittest discover -s extras/kulak-goz` ile çalıştırın. Olağan testler Google oturumlarına erişmez. Canlı terminal testleri ayrı bir deneme konuşması, açıkça seçilen ortam değişkenleri ve gerçek hesaplar gerektirir. `NEON_LIVE_MEDIA=1` ile çalıştırılan `TestLiveMediaRelay` üç hesaba yerel olarak üretilen kısa bir video gönderir. Normal medya çağrıları kota kullanır. Geçiş için ilk iki başarılı okumanın ardından kota hatası benzetilir.

Kurulu sürümün paralel açılışını sınamak için boşta olan bir sistemde `NEON_LIVE_PARALLEL=1` ile `go test -run '^TestLiveParallelStartup$' -count=1 -timeout 120s .` çalıştırabilirsiniz. Üç ayrı terminal açar, kimlik ve kota durumunu okur, model isteği göndermeden kendi terminallerini kapatır. İzleyici açık ve boşta iken `NEON_TRAY_TEST=1` ile `go test -tags desktop -run '^Test(ShellNotification|TrayShellIntegration)$' -count=1 .` Windows bildirimini ve simge durumunu sınar. Derlemeden önce bu değişkenleri kaldırın.

[Simge ve üretim istemi](panel/LOGO.md) · [Üçüncü taraf bildirimleri](THIRD_PARTY_NOTICES.txt)

[Antigravity hesap girişi](https://antigravity.google/docs/install/?tab=cli) · [CLI komutları](https://antigravity.google/docs/cli/reference/) · [Kota ve ek krediler](https://antigravity.google/docs/plans/) · [Kullanım şartları](https://antigravity.google/terms/)
