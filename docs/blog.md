# Raft'ımda 10.000 tohumun görmediği 3 hata

<!-- TASLAK: yayınlamadan önce kendi cümlelerinle düzenle. -->

Sıfırdan bir Raft yazdım ve onu tohumlu bir simülatörle dövdüm: düğüm ölümü, ağ bölünmesi, kayıp, kopya, gecikme.
Aynı tohum aynı olayları üretir. Gecelik taramada her yapılandırma 10.000 tohumla koşuyor ve 0 invariant ihlali
veriyor. Yine de hatalarım vardı. Aşağıdaki üçünü rastgele tohumlar yakalamadı.

## 1. Hiç gönderilmemiş bir turu onaylayan yanıt

ReadIndex'te lider her okuma turuna bir sayaç verir; takipçi onu yanıtta geri yollar. İlk sürümde lider,
henüz göndermediği bir tur numarası taşıyan yanıtı da kabul ediyordu. Böyle bir yanıt, sonraki okumaları
çoğunluk onayı olmadan serbest bırakabilirdi. Dürüst bir eş bunu üretmez; yalnız bozuk veya sahte ileti üretir.
Simülatör bozuk ileti üretmediği için hiçbir tohum bunu bulamazdı.

- Düzeltme: `795924e` (`m.Context <= n.readSeq`)
- Tekrar: `go test ./raft -run TestReadIndexFutureContextIgnored`

## 2. Açtığımı sandığım ama kapalı olan hata

`raftsim -faults mid`, düğümü diske yazma ile gönderme arasında öldürmeliydi. Seçenek kabul ediliyor, koşu yeşil
bitiyor, ama hata hiç enjekte edilmiyordu. Yeşil sonuç, sınanmamış bir durumu sınanmış gibi gösteriyordu.

- Düzeltme: `f9a9cb7`
- Tekrar: `go test ./cmd/raftsim -run TestFaultConfigMidEnables`

## 3. Kendini çatallayan gönderim zinciri

Anında çoğaltmada her eşe aynı anda tek bir uçuşta ileti olmalıydı. İlk tasarımda uçuş işareti bir bool idi ve her
yanıtta siliniyordu. Araya giren kalp atışı varken eski bir ack ikinci bir gönderim zinciri açıyordu. Güvenlik
bozulmuyor, yalnız fazladan trafik oluşuyor; bu yüzden hiçbir güvenlik invariant'ı bağırmaz. Çözüm: işaret, girdi
taşıyan son iletinin ucunu tutar ve yalnız onu kapsayan ack siler.

- Geliştirme sırasında yakalandı, hiçbir commit'e girmedi; tasarım notu K54, test `a587886` ile geldi.
- Tekrar: `go test ./raft -run TestEagerHeartbeatDoesNotForkChain`

## Tohumlar neyi yakaladı

Koda bilerek eklenen 8 klasik hatadan 7'si ilk 5 tohum içinde yakalanıyor (`go run ./cmd/raftsim -hunt 2000 -bug all`).
Sekizincisi `commit-old-term` (Şekil 8) 2000 tohumda hiç yakalanmadı; onu yalnız elle kurulan bir test görüyor.

## Çıkardığım ders

"0 ihlal" yalnız simülatörün üretebildiği olaylar ve denetlediği özellikler için geçerli. Bozuk ileti, etkisiz bir
test seçeneği ve verim hatası bu kümenin dışındaydı.
