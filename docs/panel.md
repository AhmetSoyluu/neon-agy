# Neon 6 Hesap Merkezi

`neon panel` ile açın. Terminal satırından bir proje seçin. Çalışma alanı araçları bu satırın hemen altındadır. **Ctrl+K** ile kod farkını, grupları, sesli görevi, gece modunu ve kullanım grafiklerini arayabilirsiniz.

## Canlı merkez ve kod farkı

**Canlı merkez** açık terminalleri ve arka plan işlerini proje, hesap, model, aşama ve süreyle gösterir. Projeye tıklamak listeyi filtreler. Aynı adda iki klasör varsa tam yolu kontrol edin. Bu filtre araçların kullanacağı proje seçimini değiştirmez. Durum yaklaşık üç saniyede bir kontrol edilir.

**Kod farkı** seçili Git projesinde son commit ile çalışma klasörünü karşılaştırır. Önce yalnızca dosya adları ve değişen satır sayıları görünür. Satırları görmek için bir dosya seçin. İzleme pencere açık ve görünür olduğu sürece devam eder. Bu işlem bir model çağırmaz. **Listeyi yenile** dosya seçimini kaldırır.

- En az bir commit gerekir. Git’in izlediği dosyalar ve indekse eklenen dosyalar desteklenir. İzlenmeyen dosyalar ve alt modüller dışarıda kalır.
- Liste sınırı 1 MiB, seçilen dosyanın yama sınırı 128 KiB’dir. İçerik UTF-8 olmalıdır.
- Bilinen hassas yollar atlanır ve olası gizli bilgiler içeren satırlar maskelenir. Bu denetim her gizli bilgiyi tanıyamaz. Panoya kopyalamadan veya bir başkasıyla paylaşmadan önce çıktıyı gözden geçirin.

## Kullanım ve hesap sırası

**Kullanım** son yedi günü, pazartesi başlayan altı haftayı veya son üç takvim ayını gösterir. İçinde bulunulan dönem dahildir. Gemini ve Claude/GPT ayrı görüntülenir. Bir çubuğun üzerinde bekleyerek hesaba göre dağılımı görebilirsiniz. Klavyeyle de çubuklara odaklanabilirsiniz.

Grafik kaydedilmiş kota ölçümlerindeki düşüşleri yüzde puanıyla toplar. Örneğin %72’den %68’e düşüş 4 puandır. Çizgi karşılaştırılabilir ölçüm olmadığını, sıfır ise ölçümlerde düşüş görülmediğini belirtir. Hesaplar ve dönemler toplandığında değer 100’ü geçebilir. Ölçümler arasında yenilenme veya uzun boşluk varsa gerçek tüketim daha yüksek olabilir.

Otomatik geçiş kartındaki bilgi düğmesi **Hesap sırası** ekranını açar. Her hesabın terminal rezervini ve ortak terminal önceliğini buradan ayarlayın. Tahmin yalnızca yeterli ölçüm olduğunda görünür. Ayrıntılar için [kota ayarlarını](quota.md) okuyun.

## Pano ve sesli görev

**Görev merkezi → Pano** altında taslakları ve sıradaki işleri sürükleyin veya ok düğmeleriyle sıralayın. Bir kartın üzerine bıraktığınız görev o kartın önüne, boş alana bıraktığınız görev sütunun sonuna geçer. **Sıraya** ve **Taslağa** düğmeleri klavyeyle de kullanılabilir. İlk sıradaki iş önce alınır. Çalışan ve sonuçlanmış işlerin durumunu yürütücü belirler.

**Görev ekle → Taslak olarak sakla** görevi otomatik çalıştırmadan kaydeder. GitHub’dan alınan taslakları düzenleyebilir, tam metni kontrol edebilir ve ayrı dal seçimini koruyarak sıraya alabilirsiniz. Onay sırasında metin veya çalışma seçenekleri değişirse işlem durur. Çalışan kuyruk yeni onaylanan işi alabilir.

**Sesli görev** Windows sesle yazmayı açar. Mikrofon izni, çevrimiçi konuşma tanıma ve giriş dili Windows ayarlarınıza bağlıdır. Kısayol açılmazsa görev kutusuna tıklayıp **Win+H** kullanın. Örneğin “Üç uzmanla ayrı dalda testleri yenile” deyin. Ayar önerisine basarsanız uzman sayısı ve ayrı dal seçilir, görev metninde “testleri yenile” kalır. Dikteyi durdurun ve metni gözden geçirin. Kaydetme veya sıraya alma için sizin işleminiz gerekir.

## Terminal grupları

**Gruplar** ekranında bir ad ve en fazla üç terminal için etiket ile proje içindeki klasörü girin. Kök klasör için `.` kullanın. Kullanmayacağınız klasör satırlarını boş bırakın. **Aç** düğmesi her klasörde ayrı bir etkileşimli Neon terminali açar. Etiketler kabuk komutu çalıştırmaz.

```powershell
neon grup kaydet Sabah Frontend=frontend Backend=backend Test=tests
neon grup liste
neon grup ac Sabah
neon grup sil Sabah
```

Örnekteki klasörlerin önceden var olması gerekir. Aynı adla kaydetmek grubu günceller. Proje başına 12 grup saklanır. Gruplar Windows kullanıcı hesabı altında şifreli tutulur. Grubu silmek açık terminalleri ve proje dosyalarını etkilemez.

## Diğer işlemler

- **Kurtar** seçtiğiniz klasörde kurtarılabilir konuşmaları onayınızla ayrı terminallerde açmayı dener.
- **Gece modu** mevcut kuyruk için bitiş saati ve 1–200 model çağrısı sınırı alır. Varsayılan değerler 09.00 ve 24 çağrıdır. Son gece özetini çalışmayı tekrar başlatmadan okuyabilirsiniz.
- **Disk alanı** tüm projelerin Neon geçici çıktılarını tarar. Önizlemeden sonra silmeyi ayrıca onaylayın. Otomatik temizlik başlangıçta kapalıdır. Açarsanız panel veya etkileşimli terminal başlangıcında günde en fazla bir kez uygulanır. Yalnızca üretimi tamamlanmış ve kaydı doğrulanmış çıktılar seçilir.
- **Güncellemeleri denetle** ile uygun Windows paketi bulunduğunda **Güncellemeyi kur** düğmesi görünür. Onaydan sonra paket denetlenir. Yeni sürüm Neon tekrar açıldığında kullanılır.
