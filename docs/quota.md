# Kota tahmini, terminal rezervi ve bekleme sırası

Birinci hesabın son %20’sini terminalde kullanmak ve kota yenilendiğinde bekleyen terminallere öncelik vermek için şu iki komutu çalıştırın.

```powershell
neon kota rezerv 1 20
neon kota oncelik ac
```

| İşlem | Komut |
|---|---|
| Bağlı hesapların rezervlerini ve öncelik ayarını öğrenin | `neon kota` |
| Aynı ayarları JSON olarak okuyun | `neon kota --json` |
| İkinci hesabı yalnızca etkileşimli terminallere ayırın | `neon kota rezerv 2 100` |
| Birinci hesabın rezervini kaldırın | `neon kota rezerv 1 0` |
| Terminal önceliğini ve kademeli başlatmayı kapatın | `neon kota oncelik kapat` |
| Terminalin kontrol sırasını ve tahminleri yerel verilerden görün | `neon rota` |
| Gemini hesaplarının durumunu yeniden ölçün | `neon rota --canli` |
| Claude ve GPT grubunu sorgulayın | `neon rota --model claude --canli --json` |
| İki model grubunun tahminlerini karşılaştırın | `neon tahmin` |

İlk kurulumda tüm rezervler %0 ve öncelik kapalıdır. Ayarlar aynı kullanıcının projeleri arasında paylaşılır. Rezervi yazarken hesap numarasını kullanın. Kayıt hesap kimliğine bağlıdır. Aynı yuvaya başka bir hesap eklediğinizde önceki hesabın rezervini devralmaz.

## Rezerv ne zaman devreye girer?

Neon, Auto görevleri, incelemeler, medya işlemleri ve `neon -p` çağrıları için hesap seçerken etkin kota pencerelerini kontrol eder. Örneğin beş saatlik kotanın %46’sı, haftalık kotanın %20’si kaldıysa %20 rezervli hesabı atlar. Kararı yuvarlanmamış oranla verir. Kota doğrulanamazsa rezervli hesabı korur. Otomatik geçiş açıksa diğer uygun hesapları dener. Etkileşimli `neon` oturumu aynı hesabı kullanabilir.

**Rezerv, yeni işlerin hesap seçimini sınırlar.** Başlamış bir işlem, aynı anda kabul edilen başka bir görev veya Neon dışındaki kullanım kalan kotayı eşiğin altına indirebilir. Bir isteğin ne kadar kota harcayacağını önceden kesin olarak bilmek mümkün değildir.

Uygun hesap kalmazsa bekleme açık olan görevler, bilinen ilk uygun yenilenme zamanında kotayı tekrar kontrol eder. Tüm hesaplar yalnızca terminale ayrılmışsa veya doğrulanabilir bir bekleme süresi yoksa görev açıklama ile durur. Tek seferlik bir komutu beklemeye almak için `neon -p "İstek" --bekle` kullanın. Medya işlemleri uzun süre beklemeden sonuç döndürür. Rezervi değiştirirseniz bekleyen işler bunu sonraki kontrolde görür. Beklemeyi **Ctrl+C** ile kesebilirsiniz.

## Yenilenme sırası

Öncelik açıkken aynı model grubunda kontrol zamanı gelen terminaller, bekleyen arka plan görevlerinden önce kota sorgular. Aynı türde önce kontrol zamanı, ardından oturumun başlangıç zamanı dikkate alınır. Önceki kontrol tamamlanınca bir sonraki için 400 milisaniye beklenir. Bir kontrol 15 saniyeden uzun sürerse sıradaki iş ilerleyebilir. Bu kural açık konuşmaları durdurmaz. Yenilenme dışında oturumlar paralel çalışabilir.

`neon rota --json` içindeki `waiting` listesinde sıra, iş türü ve en erken kontrol zamanı bulunur. `order` ve `next`, yeni bir etkileşimli terminal için olası seçimlerdir. Arka plan işleri ayrıca `reserve_pct` sınırını uygular. Önizleme hesabı ayırmaz. `ready_at` ve `measured_at` değerleri Unix zamanını milisaniye cinsinden gösterir.

## Kalan süre ve günlük kullanım

Neon, durum okumalarından ve hesap seçimi sırasında aldığı ölçümlerden hesap ve model grubu başına ayrı bir hız hesaplar. Beş saatlik ve haftalık pencerelerden tahmin yapılabilenler arasında önce dolması bekleneni gösterir. Örneğin 10 dakikada %50’den %40’a düşen kota aynı hızla yaklaşık 40 dakika daha yeter. Tahmin hesap seçimini değiştirmez.

Tahmin için en az üç ölçüm, beş dakikalık gözlem ve 0,5 yüzde puanı düşüş gerekir. Son ölçüm veya son düşüş 15 dakika önceyse, kota hızını gösteren yeterli veri yoksa ya da pencere daha erken yenilenecekse süre gösterilmez. Kota artışı, yenilenme zamanının değişmesi veya bir saatten uzun ölçüm arası yeni seri başlatır. `forecast` alanında dakika, pencere, ölçüm sayısı ve son ölçüm zamanı bulunur.

Panelin günlük geçmişi, yerel takvime göre son 90 gündeki gözlenen düşüşleri yüzde puanı cinsinden toplar. Beş saatlik pencereye öncelik verir. Aynı harcamayı iki kez saymamak için haftalık veriyi kısa dönem ölçümleri yoksa kullanır. Bir günde birkaç yenilenme olursa toplam 100’ü aşabilir. Gece yarısını aşan aralıklar ve ölçülmeyen tüketimler toplama girmez. Boş değer karşılaştırılabilir ölçüm bulunmadığını, sıfır ise ölçümler arasında düşüş gözlenmediğini belirtir. Bu veriler faturalanan kredi miktarını göstermez.

Neon, ayarları `quota-rules.bin` dosyasında, ölçümleri ve günlük toplamları `meter-v6.bin` dosyasında Windows kullanıcı hesabına bağlı şifrelemeyle saklar. Bu kayıtlara konuşma metni eklenmez. Ayar dosyası okunamazsa arka plan işleri durur. Etkileşimli terminali kullanmaya devam edebilirsiniz.
