# raft-lab

Sıfırdan Raft + tohumlu hata simülatörü + iz görüntüleyici (Go).

Sunucuları öldür, ağı kopar; veri yine de kaybolmasın. Hedef bunu 10.000 tohumla kanıtlamak.

[![ci](https://github.com/mvstii/raft-lab/actions/workflows/ci.yml/badge.svg)](https://github.com/mvstii/raft-lab/actions/workflows/ci.yml)

> **Durum:** 1. hafta (iskelet + simülatör). Seçim, çoğaltma ve KV henüz yok.
> Hedef rozet: **10.000 tohum · 0 invariant ihlali · porcupine: doğrusal** (6. hafta).

## Neden

Dağıtık sistemlerde hatalar ancak nadir bir zamanlama denk gelince ortaya çıkar. Bu projede Raft çekirdeği
ağdan ve saatten bağımsız yazılır (`Step` / `Tick` / `Ready`). Etrafındaki tohumlu simülatör düğüm öldürür,
mesaj geciktirir, ağı böler. Aynı tohum aynı kaosu üretir, yani her hata tek bir sayıyla birebir tekrar eder.

## Hızlı başlangıç

```sh
go run ./cmd/raftsim -seed 1                       # seed=1 nodes=3 sim=10s events=14 hash=b65a38
go run ./cmd/raftsim -seed 1 -trace out.jsonl      # JSONL izi yaz
go run ./cmd/raftsim -seed 7 -nodes 5 -duration 30s
```

Aynı tohum her makinede aynı iz hash'ini verir; bu, Windows ve Linux CI'da `TestGoldenHashSeed1` ile denetlenir.

## Nasıl tekrar üretilir

```sh
go test ./...                       # birim testler + import denetimi
go test ./raft ./sim -seeds=200     # 200 tohumda determinizm
go test -race ./...                 # yarış denetimi (Linux/WSL2)
```

Bir hata bulunduğunda tohumu `sim/regress_test.go`'ya eklenir ve asla silinmez.

## Mimari

```
İstemci ─▶ Raft çekirdeği ─▶ Ready ─▶ Simülatör / ağ ─▶ Uygula + denetle
           (Step, Tick;       (HardState, Entries,   (tohumla geciktir,   (KV, invariant'lar,
            yan etki yok)      Messages, Committed)   düşür, teslim et)    porcupine)
```

Kilit karar: çekirdek (`raft/`) saat okumaz, ağa yazmaz, goroutine açmaz. `time`, `net`, `os`, `sync`,
`math/rand`, cgo ve `fmt.Print*` bir test tarafından yasaklanır. Gerçek ağ (gRPC) sonradan aynı çekirdeğin
etrafına giydirilen bir kabuktur.

| Klasör | İçerik |
|---|---|
| `raft/` | I/O'suz çekirdek: `Node` arayüzü, `Ready`/`Advance` |
| `raft/raftpb/` | Mesaj tipleri (saf Go) |
| `sim/` | Tohumlu PCG, sahte saat, olay kuyruğu, hata menüsü, JSONL iz |
| `cmd/raftsim/` | Simülatör CLI |
| `kv/`, `transport/grpc/`, `cmd/raftd/`, `viewer/` | Sonraki haftalar |

## Yol haritası

| Hafta | Kilometre taşı | Durum |
|---|---|---|
| 1 | İskelet ve sahte dünya | ✅ |
| 2 | Lider seçimi (3A) · `v0.1-secim` | ✅ |
| 3 | Log çoğaltma (3B) · `v0.2-kayit` | ✅ |
| 4 | Kalıcılık (3C) + iz görüntüleyici | ✅ |
| 5 | Snapshot (3D) + bug enjeksiyonu | ☐ |
| 6 | KV + porcupine | ☐ |
| 7 | Gerçek ağ (gRPC) | ☐ |
| 8 | Cila ve yayın · `v1.0` | ☐ |

## Bu hafta öğrendiğim

<!-- Her Cumartesi 3 cümle. En yeni üstte. -->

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
