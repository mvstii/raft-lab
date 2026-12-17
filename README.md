# raft-lab

Sıfırdan Raft + tohumlu hata simülatörü + iz görüntüleyici (Go).

Sunucuları öldür, ağı kopar; veri yine de kaybolmasın. Hedef bunu 10.000 tohumla kanıtlamak.

[![ci](https://github.com/mvstii/raft-lab/actions/workflows/ci.yml/badge.svg)](https://github.com/mvstii/raft-lab/actions/workflows/ci.yml)
[![nightly](https://github.com/mvstii/raft-lab/actions/workflows/nightly.yml/badge.svg)](https://github.com/mvstii/raft-lab/actions/workflows/nightly.yml)

Lider seçimi, log çoğaltma, kalıcılık (bbolt), snapshot, doğrusallığı denetlenen KV, ReadIndex ve gRPC üzerinde
gerçek küme. Öğrenme projesidir; üretimde kullanılmaz (TLS ve kimlik doğrulama yok, üyelik değişimi yok).

## Neden

Dağıtık sistemlerde hatalar ancak nadir bir zamanlama denk gelince ortaya çıkar. Bu projede Raft çekirdeği
ağdan ve saatten bağımsız yazılır (`Step` / `Tick` / `Ready`). Etrafındaki tohumlu simülatör düğüm öldürür,
mesaj geciktirir, ağı böler. Aynı tohum aynı kaosu üretir, yani her hata tek bir sayıyla birebir tekrar eder.

## Hızlı başlangıç

Go sürümü `go.mod` dosyasındadır (1.27).

### Simülatör

```sh
go run ./cmd/raftsim -seed 1                       # seed=1 nodes=3 sim=10s events=9172 hash=89f89b leader_ms=136
go run ./cmd/raftsim -seed 1 -kv                   # KV istemcileri + doğrusallık denetimi
go run ./cmd/raftsim -seed 7 -nodes 5 -duration 30s -faults all -trace out.jsonl
```

İzi görmek için `viewer/index.html` dosyasını tarayıcıda aç ve `out.jsonl` dosyasını üstüne bırak.

### Gerçek küme (5 süreç, localhost)

Her düğümü ayrı bir terminalde başlat; `N` 1'den 5'e:

```sh
go run ./cmd/raftd -id N -data data/N -peers 1=127.0.0.1:7001,2=127.0.0.1:7002,3=127.0.0.1:7003,4=127.0.0.1:7004,5=127.0.0.1:7005
```

```sh
go run ./cmd/raftctl put anahtar değer
go run ./cmd/raftctl get anahtar
go run ./cmd/raftctl status        # lideri bul, sürecini Ctrl+C ile kapat, tekrar get
```

## Nasıl tekrar üretilir

```sh
go test ./...                                  # birim testler + import denetimi
go test ./sim -seeds=200                       # 200 tohumda determinizm ve invariant'lar
go test -race ./...                            # yarış denetimi (cgo gerekir; Linux/WSL2)
go test ./sim -run 'TestNightly$' -nightly -seed-from=1 -seeds=2500 -timeout 150m   # gecelik taramanın bir parçası
go run ./cmd/raftsim -hunt 2000 -bug all       # aşağıdaki hata avı tablosu
go run ./cmd/raftbench failover -n 20          # failover ölçümü
go run ./cmd/raftbench write -c 1,16,64        # yazma hızı
bash scripts/netem/run.sh build && bash scripts/netem/run.sh netem                  # Docker; 50±20 ms, %2 kayıp
```

Aynı tohum her makinede aynı iz hash'ini verir; bu, Windows ve Linux CI'da altın hash testleriyle denetlenir.
Bir hata bulunduğunda tohumu `sim/regress_test.go`'ya eklenir ve asla silinmez.

## Mimari

```mermaid
flowchart LR
    C["İstemci<br/>raftctl / sim istemcisi"] --> D["Sürücü<br/>server/ veya sim/"]
    D -- "Step, Tick" --> R["Raft çekirdeği<br/>raft/ (I/O yok)"]
    R -- Ready --> D
    D -- "1. HardState + girdiler" --> S[("storage/<br/>bbolt veya bellek")]
    D -- "2. mesajlar" --> N["gRPC veya<br/>tohumlu ağ"]
    D -- "3. commit edilenler" --> K["kv/ durum makinesi"]
```

Kilit karar: çekirdek (`raft/`) saat okumaz, ağa yazmaz, goroutine açmaz. `time`, `net`, `os`, `sync`,
`math/rand`, cgo ve `fmt.Print*` bir test tarafından yasaklanır. Simülatör ve gerçek sunucu aynı çekirdeği sürer.
Sıra sabittir: önce diske yaz, sonra gönder, sonra uygula, sonra `Advance`.

| Klasör | İçerik |
|---|---|
| `raft/` | I/O'suz çekirdek: seçim, çoğaltma, snapshot, ReadIndex |
| `raft/raftpb/` | Mesaj tipleri (saf Go) |
| `kv/` | Put/Get/Append durum makinesi, yinelenen istek tespiti, porcupine modeli |
| `storage/` | `Store` arayüzü, bellek ve bbolt gerçeklemeleri |
| `sim/` | Tohumlu PCG, sahte saat, hata menüsü, invariant'lar, JSONL iz |
| `server/` | Gerçek zamanlı sürücü döngüsü |
| `transport/` | Taşıyıcı arayüzü, gRPC ve elle yazılmış protobuf wire |
| `cmd/` | `raftsim`, `raftd`, `raftctl`, `raftbench` |
| `viewer/` | Tek dosyalık iz görüntüleyici |

## Kanıt: 10.000 tohum

[Gecelik koşu 49796837056](https://github.com/mvstii/raft-lab/actions/runs/49796837056) (16 Aralık 2026, `main`, commit `51c22aa`):
Chaos, Figure8, PersistCrash, SnapChaos, KVChaos, KVReadChaos ve EagerChaos yapılandırmalarının her biri 10.000 tohumla
(4 parça × 2500) koştu; 0 invariant ihlali, KV yapılandırmalarında geçmişler doğrusal (porcupine).

## Denetim işe yarıyor mu: hata avı

Simülatörün gerçekten hata yakaladığını görmek için koda bilerek klasik hatalar eklenebiliyor
(`go run ./cmd/raftsim -hunt 2000 -bug all`):

| bayrak | yapılandırma | ilk tohum | yakalayan |
|---|---|---|---|
| vote-not-persisted | SnapChaos | 1 | PersistBeforeSend |
| vote-no-uptodate | SnapChaos | 1 | LeaderCompleteness |
| stale-snapshot | SnapChaos | 1 | CommitMonotonic |
| snap-index-shift | SnapChaos | 1 | PersistBeforeSend |
| read-no-quorum | KVReadChaos | 5 | Linearizability |
| kv-no-dedup | KVChaos | 1 | DedupOnce |
| kv-local-read | KVChaos | 1 | Linearizability |
| commit-old-term | — | bulunamadı | — |

`commit-old-term` rastgele hatalarla yakalanmadı: lider no-op'u ve "ack = ekleme sonu" birlikte Şekil 8 durumunu
erişilemez kılıyor. Yalnız yönlendirilmiş çekirdek testi yakalıyor.

## Ölçümler

Tek makine, loopback, fsync açık; her tablo tek veya iki koşudur. Sayılar donanıma göre değişir.
Ölçüm makinesi: 8 çekirdek (12 mantıksal), 16 GB RAM, NVMe SSD, Windows 11 Pro, Go 1.27.4.

| failover, 20 deneme (süreç kill → yeni liderde yazma) | p50 | p99 = max |
|---|---|---|
| Windows | 569 ms | 880 ms |
| Docker, netem yok | 536 ms | 742 ms |
| Docker, netem 50±20 ms, %2 kayıp | 1252 ms | 2346 ms |

| yazma/sn, 16 B | c=1 | c=16 | c=64 |
|---|---|---|---|
| Windows (iki koşu) | 187 / 217 | 1552 / 1591 | 5082 / 4566 |
| Docker, netem yok | 122 | 935 | 3372 |
| Docker, netem | 4 | 61 | 241 |

Tutmayan hedefler: netem altında failover p99 < 2 sn (2,35 sn ölçüldü) ve 5-20k yazma/sn tahmini
(yalnız c=64'te alt sınıra ulaşıyor).

## Yol haritası

| Hafta | Kilometre taşı | Durum |
|---|---|---|
| 1 | İskelet ve sahte dünya | ✅ |
| 2 | Lider seçimi (3A) · `v0.1-secim` | ✅ |
| 3 | Log çoğaltma (3B) · `v0.2-kayit` | ✅ |
| 4 | Kalıcılık (3C) + iz görüntüleyici | ✅ |
| 5 | Snapshot (3D) + bug enjeksiyonu | ✅ |
| 6 | KV + porcupine | ✅ |
| 7 | Gerçek ağ (gRPC) + ReadIndex | ✅ |
| 8 | Cila ve yayın · `v1.0` | ☐ |

Yapılmayanlar: Pre-Vote, lease okuması, üyelik değişimi (joint consensus), Bizans hataları.

## Bu hafta öğrendiğim

<!-- Her Cumartesi 3 cümle. En yeni üstte. -->

### Hafta 7
<!-- TASLAK: kendi cümlelerinle düzenle. -->
- Simülatör ve gerçek sunucu aynı I/O'suz çekirdeği sürüyor; gRPC taşıyıcısı için protobuf kodlamasını elle yazdım (protoc yok) ve katı bir çözücüyü fuzz'ladım. `testing/synctest` gerçek soketli gRPC ile güvenilir değildi, bu yüzden yalnız sürücüde kullandım.
- ReadIndex ile okumalar log'a yazılmadan çoğunluk onayıyla yanıtlanıyor; KVReadChaos'ta 1000 tohum 0 ihlal ve doğrusal. Çoğunluk onayını atlayan `read-no-quorum` bayrağı 5. tohumda Linearizability'ye takıldı.
- İlk sürümde çoğaltma yalnız kalp atışıyla (50 ms) gidiyordu, yazma tavanı kabaca 1280/sn'ydi. Anında çoğaltma (`EagerAppend`, varsayılan kapalı, altın hash'ler aynı) ekledim; Windows'ta c=64 ile ~4600-5100 yazma/sn, failover p50/p99 569/880 ms.
- Tutmayan hedefler: netem altında failover p99 2346 ms (hedef < 2 sn) ve 5-20k yazma/sn tahmini; Pre-Vote yapılmadı.

### Hafta 6
<!-- TASLAK: kendi cümlelerinle düzenle. -->
- Raft'ın doğruluğunu istemcinin gözünden denetlemek için Put/Get/Append yapan bir KV durum makinesi ve simülatörde istemci modeli ekledim; koşu sonunda porcupine her anahtarın geçmişinin doğrusal olup olmadığına bakıyor. KVChaos'ta 1000 tohum: 0 ihlal, tüm geçmişler doğrusal.
- Yeniden denenen isteğin iki kez uygulanmaması için istemci kimliği + sıra numarasıyla yinelenen istek tespiti var; kapatan `kv-no-dedup` bayrağı 300 tohumun 298'inde DedupOnce'a takıldı. Kaçan 2 tohumda (91, 292) hiç yinelenen uygulama oluşmamıştı, yani hata tetiklenmemişti.
- Yerel okuma yapan `kv-local-read` bayrağı 300 tohumun yalnız 33'ünde ihlal verdi: bölünme ve istemci zamanlaması birlikte gerekiyor. Nadir hatalar rastgele avda geç çıkıyor.

### Hafta 5
<!-- TASLAK: kendi cümlelerinle düzenle. -->
- Log artık snapshot'tan sonra kırpılıyor; geride kalan takipçiye lider tek mesajlık InstallSnapshot yolluyor, kopya/eski snapshot'lar commit'i geri götürmüyor.
- Snapshot'ı da diske "göndermeden önce" yazıyorum; SnapChaos'ta 1000 tohum, tohum başına ortalama ~15 InstallSnapshot ile 0 invariant ihlali; commit gecikmesi p50/p99 = 22/253 ms.
- Beş bug bayrağı simülatörün invariant'larını sınıyor: dördü ilk tohumda yakalandı; `commit-old-term` hiç yakalanmadı çünkü lider no-op'u ve "ack = ekleme sonu" birlikte Şekil 8 durumunu rastgele hatalarla erişilemez kılıyor (çekirdek testi yakalıyor).

| bayrak | ilk tohum | invariant | yalnız-güvenlik invariant |
|---|---|---|---|
| commit-old-term | — | — | — |
| vote-not-persisted | 1 | PersistBeforeSend | — |
| vote-no-uptodate | 1 | LeaderCompleteness | LeaderCompleteness |
| stale-snapshot | 1 | CommitMonotonic | SnapshotConsistency |
| snap-index-shift | 1 | PersistBeforeSend | — |

### Hafta 4
<!-- TASLAK: kendi cümlelerinle düzenle; 30 sn görüntüleyici kaydı eklenecek. -->
- Kalıcılığı çökme anına göre sınamak için düğümü Ready'nin ortasında (diske yazmadan önce, yazdıktan sonra, mesajların bir kısmını gönderdikten sonra) öldüren bir hata ekledim; 1000 tohumda 0 ihlal.
- "Göndermeden önce diske yaz" kuralını (I10) her mesajda gönderenin diskine karşı denetliyorum; kuralı bozan bir test bayrağı ilk tohumda yakalanıyor.
- Darboğaz iz yazımıydı: `json.Marshal` ile bayt-özdeş elle kodlayıcı (fuzz ile doğrulandı) commit öncesi testi ~60 sn'den ~21 sn'ye indirdi (yeni çökme testleriyle bugün ~28 sn).
- Tek dosyalık `viewer/index.html` JSONL izini düğüm şeritleri ve mesaj oklarıyla gösteriyor; mesajlar artık iz içinde kimlikle eşleşiyor (iz formatı v=2).

### Hafta 3
- §5.4.2 (lider yalnız kendi term'indeki girdiyi sayarak commit eder) olmadan Şekil 8 senaryosunda commit edilmiş girdi üzerine yazılıyor; `TestFigure8` bunu mutasyonla yakaladı.
- Kalp atışını MsgApp ile birleştirmek kayıp/kopya altında tek bir tekrar yolu bıraktı; bedeli iki kat mesaj.
- Log eşleşmesini her düğüm çifti için girdi girdi karşılaştırmak yerine FNV zincir hash'iyle denetlemek invariant'ı ucuzlattı.
- 5 düğüm, ölüm + bölünme + kayıp + kopya + iş yükü altında 1000 tohum: 0 invariant ihlali; commit gecikmesi p50/p99 = 21/275 ms (Şekil 8 yapılandırması: 22/243 ms).

### Hafta 2
- Seçim zaman aşımının rastgeleliğini çekirdeğe dışarıdan (tohumdan türetilen PCG) vermek, bölünmüş oyları hem seyrek hem tekrar üretilebilir yaptı.
- §5.4.1 log güncelliği kuralını log henüz boşken bile koymak bedavaydı; H3'te unutulursa Lider Bütünlüğü sessizce bozulurdu.
- 5 düğüm, ölüm + bölünme + kayıp + kopya altında 1000 tohum: 0 invariant ihlali; ilk lider ort/p50/p99 = 129/123/252 ms, failover 154/140/310 ms.

```
İlk lider süresi (5 düğüm, hatasız, 1000 tohum; 50 ms kova)
100-149 ms  ██████████████████████████████████████████ 901
150-199 ms  ███                                         72
200-249 ms  ▌                                           13
250-299 ms  ▌                                           12
300-349 ms  ▌                                            2
```

### Hafta 1
- Çekirdeği I/O'suz tutmak (zaman `Tick()`, mesaj `Step()`, çıktı `Ready()`) tüm zamanı ve ağı simülatöre bıraktı; aynı tohum her seferinde aynı iz hash'ini veriyor.
- Go'da map yineleme sırası rastgele; determinizm için her yerde sıralı dilim kullanmak zorunda kaldım.
- Seed 1 altın hash testi Windows'ta ve Linux CI'da aynı sonucu verdi; platform kaymasını erken yakalayan ucuz bir alarm.

## Kaynaklar

- Ongaro & Ousterhout, *In Search of an Understandable Consensus Algorithm* (Raft makalesi)
- MIT 6.5840 Lab 3–4 · RaftScope · Jon Gjengset, *Students' Guide to Raft*
- etcd-io/raft ve hashicorp/raft yalnız okuma referansıdır; kod kopyalanmaz.

## Lisans

MIT. Bkz. [`LICENSE`](LICENSE) ve [`THIRD_PARTY.md`](THIRD_PARTY.md).
