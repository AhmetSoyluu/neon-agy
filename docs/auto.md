# Neon 6 ile Auto görevleri

## Model seçimi ve proje hafızası

```powershell
neon proje model auto
neon model --neden "cart.ts içinde toplamları düzelt"
neon ozet --ara "ödeme yuvarlama"
neon auto --dal "cart.ts içinde ödeme toplamını düzelt"
```

Model önerisi için Neon yerel CLI model listesini sorgular. Kısa yazım ve renk düzenlemeleri düşük, olağan geliştirmeler orta, mimari, güvenlik ve eşzamanlılık gibi riskli işler yüksek düzeyi kullanır. Görevde dosya adı geçiyorsa sınırlı proje haritasında en az üç başka kaynak tarafından kullanılan bir hedef veya üç kaynak dosyası yüksek düzeye çıkabilir. Harita yaklaşık sonuç verir. `neon proje model low|medium|high` tercihi önceliklidir. Tercih katalogda yoksa Neon sırasıyla orta, yüksek ve düşük düzeyi arar. Katalog okunamazsa CLI varsayılanını kullanır.

Planlayıcı, uzmanlar ve düzeltme ajanı yalnız etkin projenin şifreli notlarından ve teslim edilmiş görev özetlerinden hedefle ortak sözcükleri olan en fazla altı kaydı alır. Türkçe arama bazı İngilizce karşılıkları da eşleştirir. Eşit puanda kararlar önceliklidir. Hassas veri filtresine takılan metinler, kapanmış notlar, başarısız görevler ve henüz uygulanmamış dal sonuçları elenir. Hatırlanan içerikler model istemine veri olarak eklenir. Sır içeren bilgileri notlara yazmayın.

Ana çalışma alanına uygulanmış ve düzeltme turu geçirmiş bir görevden sonra Neon en fazla üç uygun dosya adıyla onaylı denetçi özetini yerel bir çözüm notuna kaydeder. Görev listesi temizlense de bu not kalır. Notlar proje hafızasının boyut sınırına tabidir. `neon proje hafiza kapat` otomatik hatırlamayı ve çözüm notu yazılmasını kapatır.

## Hata düzeltme ve bağımsız inceleme

```powershell
neon proje duzeltme 3
neon proje butce 10
neon kuyruk liste
```

Düzeltme sınırı doğrulama çalıştırması başına 0–5 turdur. Varsayılan iki turdur. Sıfır, ilk sorunda otomatik düzeltmeyi durdurur. Görev çağrı bütçesi ayrı uygulanır ve devam ederken sıfırlanmaz.

Her turda Neon yama biçimini, proje testlerini, varsa tarayıcı akışını, etkinse görsel kontrolü ve kod incelemesini sırayla yürütür. İlk başarısız adımın kısa teşhisi ve önceki turların hata özetleri düzeltme ajanına iletilir. Hassas görünen günlük satırları elenir. Değişmeyen veya önceki turlardan biriyle aynı olan yamada süreç durur. Kuyruk listesi son beş düzeltmenin türlerini gösterir.

Kod denetçisi her parça için boş bir geçici dizinde yeni bir oturum açar. Girdi olarak hedef ve yama verilir. Uzman yanıtları ve Neon proje notları bu oturuma eklenmez. Yazma kancası düzenlemeleri reddeder. Bağımsızlık ayrı bir çalışma bağlamı sağlar, aynı Gemini modeli veya hesap kullanılabilir. Denetimden sonra Neon yamanın değişmediğini kontrol eder.

## Git HEAD değiştiğinde uzmanları koruma

```powershell
neon kuyruk surdur GOREV_ID
neon kuyruk uyarla GOREV_ID
```

İlk komut aynı başlangıç sürümünde çalışır. İkinci komutu, uzmanlar tamamlanmadan iş kesilmiş ve üzerine yeni commit gelmişse kullanın. Açık dosya kapsamları olan çok uzmanlı bir plan, temiz bir başlangıç commit’i, onun devamı olan güncel HEAD ve temiz çalışma alanı gerekir.

Neon değişen dosyalarla kapsamı kesişen veya değişmiş dosyadan doğrudan söz eden uzmanları yeniden çalıştırır. Kapsam dışı kaynak, bilinen ortak yapılandırma değişiklikleri, bozuk kayıt, boş kalan kurtarma planı veya tükenmiş çağrı bütçesi varsa yeni model çağrısı yapmadan durur. Korunacak her yamayı geçici bir Git indeksine uygulayıp dosya listesini, kapsamını ve yamanın birebir aynı kaldığını doğrular.

Yeni görev eski çağrı sayısını devralır. Eski kaydın yanında yeni kimlik görünür. Proje testleri ve kod incelemesi tekrar çalışır. Kapsam incelemesi dolaylı bağımlılıkların tümünü kanıtlayamadığı için sonuç yalnız `neon/YENI_GOREV_ID` dalında oluşturulur. Ana çalışma alanına uygulamadan önce dalı inceleyin.

## Tarayıcı akışı

Statik `index.html` uygulaması için proje köküne `neon.akis.json` ekleyin. Aşağıdaki örnek onay kutusunun ödeme düğmesini etkinleştirdiği ve tıklamanın yerel sonuç metnini gösterdiği bir sayfayı sınar.

```json
{
  "steps": [
    {"action": "disabled", "selector": "#pay"},
    {"action": "focus", "selector": "#address"},
    {"action": "focused", "selector": "#address"},
    {"action": "fill", "selector": "#address", "value": "Örnek sokak"},
    {"action": "unchecked", "selector": "#accept"},
    {"action": "check", "selector": "#accept"},
    {"action": "checked", "selector": "#accept"},
    {"action": "enabled", "selector": "#pay"},
    {"action": "uncheck", "selector": "#accept"},
    {"action": "disabled", "selector": "#pay"},
    {"action": "check", "selector": "#accept"},
    {"action": "click", "selector": "#pay"},
    {"action": "text", "selector": "#done", "value": "Onaylandı"}
  ]
}
```

`neon akis --json` üç ekran boyutunda yerel tarayıcıyı çalıştırır ve model çağrısı kullanmaz. Akış 1–24 adımdan oluşur. `fill`, `select`, `value` ve `text` için değer gerekir. `visible`, `hidden`, `click`, `focus`, `focused`, `check`, `uncheck`, `checked`, `unchecked`, `enabled` ve `disabled` yalnız seçici alır. `check` ile `uncheck` yerel HTML onay kutularında çalışır. İstenen durum zaten varsa kutuyu tekrar değiştirmez.

Auto kullanırken kayıtlı akış, görsel inceleme kapalıyken de çalışır. Hata raporu yalnız ekranı, adım numarasını, işlem adını ve sabit tanıyı taşır. Düzeltmeden sonra akış baştan çalışır. Akışta daima yapay test değerleri kullanın. Dış bağlantılar ve gerçek hesap girişi bu akışın kapsamı dışındadır.
