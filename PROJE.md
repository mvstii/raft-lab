# PROJE.md — Raft Laboratuvarı (kalıcı proje bağlamı)

> Her oturumda `CLAUDE.md` üzerinden yüklenir. Kararlar, durum ve devir notu burada tutulur.
> Aktif haftanın hedefleri: `SPEC.md`. Harness dersleri: `MEMORY.md`.

## Özet
Sıfırdan Raft (Go 1.27.4) + tohumlu hata simülatörü + JSONL iz + tek HTML iz görüntüleyici.
Hedef iddia: **10.000 tohum, 0 invariant ihlali, porcupine "doğrusal"**. 8 hafta, ~10-12 saat/hafta.
GitHub (açık): https://github.com/mvstii/raft-lab · İş akışı: her iş `feat/…`/`fix/…` dalında → PR → CI yeşil → main.
Kaynak plan: `plan_03_raft.pdf`. Adım sayfası (işaretlenebilir): https://claude.ai/artifact/LVFLjhwWGSrdBPZcy3V5ix

## Değişmez tasarım kuralları
- Çekirdek (`raft/`) I/O'suz: `time`, `net`, `os`, goroutine YASAK; zaman `Tick()`, mesaj `Step()` ile girer, her şey `Ready()` ile çıkar. Bir test import listesini denetler.
- Ready sırası: HardState + Entries diske → sonra Messages gönder → Committed uygula → `Advance`.
- Determinizm: aynı tohum = aynı iz hash'i. Map yerine sıralı dilim; hash farkı varsa önce o düzeltilir.
- Bulunan her hatalı tohum `sim/regress_test.go`'ya eklenir, asla silinmez.
- Commit öncesi `go test ./...` + `go test ./sim -seeds=200` yeşil. Commit mesajı: `tur: açıklama`.
- Kapsam dışı: joint consensus, Bizans hataları, üretim depolama motoru, etcd/hashicorp kodu kopyalama.
- MVP (6. hafta) bitmeden uzatma (ReadIndex, Pre-Vote, lease) yok.

## Yol haritası ve durum
| Adım | İçerik | Etiket | Durum |
|---|---|---|---|
| 0 | İlk 3 gün: okuma, repo, kurulum, kararlar | — | ✅ (okuma hariç) |
| H1 | İskelet, Node arayüzü, simülatör, JSONL iz | — | ✅ PR #1, #2 birleşti |
| H2 | Lider seçimi (3A), hata menüsü | v0.1-secim | ✅ PR #3, etiket v0.1-secim |
| H3 | Log çoğaltma (3B), Şekil 8 testi | v0.2-kayit | ✅ PR #4, etiket v0.2-kayit |
| H4 | Kalıcılık (3C, bbolt) + iz görüntüleyici | — | ✅ PR #6 (README/görüntüleyici tasarımı açık) |
| H5 | Snapshot (3D), 5 bug bayrağı, gecelik 10k | — | ✅ PR #7 birleşti (README Hafta 5 metni açık) |
| H6 | KV + porcupine (MVP sonu) | — | ✅ PR #10 birleşti, gecelik 10k × 5 config yeşil (README Hafta 6 açık) |
| H7 | gRPC, synctest, netem, ReadIndex | — | ✅ PR #11 birleşti, gecelik yeşil; netem failover p99 hedefi tutmadı; Pre-Vote yapılmadı (README Hafta 7 açık) |
| H8 | README, video, blog | v1.0 | ◐ PR #12 birleşti; video, blog yayını, etiket açık |

## Kararlar
| Karar | Ne zaman | Öneri | Verilen karar |
|---|---|---|---|
| Repo yeri/görünürlük | 1. gün | GitHub açık | **GitHub açık** (2026-11-30) |
| Kod lisansı | ilk açık commit | MIT | **MIT** (2026-11-30) |
| İz formatı | 3. hf (1. haftaya çekildi) | JSONL | **JSONL** (H1 uygulandı, 2026-11-30) |
| Proje adı | 4. hafta | raft-lab | — |
| Ağ katmanı | 5. hafta | gRPC | H6'da yalnız `transport.Transport` arayüzü (K43); gerçek gRPC H7 |
| Uzatma sırası | 7. hafta | ReadIndex → Pre-Vote | **ReadIndex → Pre-Vote (vakit kalırsa)** (2026-12-03) |
| Gerçek ağ (H7, A1-A5) | 2026-12-03 | SPEC H7 | Wire elle `protowire` + özel gRPC codec (protoc yok); grpc v1.85.0 + protobuf v1.36.12 onaylı; netem Docker (NET_ADMIN); `raftd -read` varsayılanı `log` |
| ReadIndex + ağ (H7, K44-K53) | 2026-12-03 | SPEC H7 | K44 elle protowire; K45-K46 çekirdekte I/O'suz ReadIndex; K47 tek goroutine sürücü; K48-K49 eş kuyruğu + boyut/loopback sınırları; K50 synctest yalnız sürücü; K51 raftbench; K52 sim ReadIndex + `read-no-quorum`; K53 Pre-Vote yapılmadı → H8 backlog; netem Docker'da (ayrıntı SPEC H7) |
| Anında çoğaltma (H7, K54) | 2026-12-03 | SPEC H7 bulguları (adım 7) | **Onaylandı:** `raft.Config.EagerAppend` (varsayılan kapalı, altın hash'ler aynı); Propose ve başarı ackı kalp atışını beklemeden MsgApp yollar, eş başına en çok bir uçuşta; `raftd` açar |
| Efor modu (Aegis) | 2026-11-30 | — | `auto` |
| Düğüm sözleşmesi (H2) | 2026-12-01 | — | `Status() Status` ve zorunlu `Config.Rand` eklendi (K1/K3); testler önce yazıldı |
| Kodlama modeli | 2026-11-30 | — | Kod üretimi `@implementer-sonnet` ile; ana model planlar/denetler |
| Log çoğaltma (H3, K7-K12) | 2026-12-01 | — | K7 lider no-op ekler, boş Propose red; K8 kalp atışı = MsgApp (+resp); K9 conflict-term hızlı geri sarma; K10 tek log + stabled/applied; K11 yeniden başlatmada Committed baştan oynatılır; K12 bozuk MsgApp yanıtsız yok sayılır (ayrıntı SPEC H3) |
| Kalıcılık + iz (H4, K13-K20) | 2026-12-01 | — | K13 `storage.Store` (Save/Load/Close) + uyum paketi; K14 bbolt (meta/entries, tek tx); K15 yırtık yazma yok (tx atomik); K16 ara-drain çökmesi (kendi RNG akışı, ‰=0 → hash aynı); K17 I10 PersistBeforeSend + I2/I3 disk tabanı (disk tarafı TermMonotonic/VoteOnce); K18 iz mesaj ID (v=2, dup yeni ID + `dup=<asıl>`); K19 bayt-özdeş hızlı kodlayıcı (fuzz); K20 tek dosya görüntüleyici (CSP, innerHTML yok) |
| Snapshot + bug bayrakları (H5, K21-K30) | 2026-12-02 | — | K21 Compact tetikleme sürücüde (`Snapshot.Every`, 0 = kapalı); K22 `Node.Compact` + `Ready.Snapshot`, tek `Save(hs,snap,ents)` → Messages → sm yükle → Committed; K23 log ofsetleri (`snap.Index+1+k`); K24 parçasız tek mesaj InstallSnapshot (iyimser next, yeniden gönderim kalp atışında); K25 MsgApp kırpılmış önek + conflict-term snap sınırında durur; K26 `Store.Save(hs,snap,ents)` atomik; K27 bolt `snap` kovası (H4 dosyası açılır); K28 snapshot'tan yeniden başlatma; K29 `KindSnapshot`, `Every=0∧Bugs=0` → hash aynı; K30 5 bug bayrağı (`raft.Bugs`) + `SafetyOnly` hunt (ayrıntı SPEC H5) |
| KV + porcupine (H6, K31-K43) | 2026-12-03 | — | `kv/` I/O'suz durum makinesi (Put/Get/Append, client id+seq dedup), sim'de istemci modeli + koşu sonu porcupine (anahtar başına), I14-I15 + Linearizability, 2 KV bug bayrağı (`kv-no-dedup`, `kv-local-read`) birleşik hunt tablosunda, `transport.Transport` iskeleti (K43; gRPC H7); ayrıntı SPEC H6 |
| Test süresi bütçesi (H3) | 2026-12-01 | HT=2 (V2/R2) | HT=2 YOK: darboğaz iz JSON kodlaması; tohum döngüleri `t.Parallel`, gate ~61 sn (Win). İz yazıcı hızlandırma (bayt-özdeş) → H4 |

## Plandaki tutarsızlıklar (bilinçli seçimler)
- İz formatı kararı 3. haftada ama JSONL iz yazıcı 1. haftada → kararı 1. haftaya çektik.
- gRPC haftası: teknik ek "6. hafta", yol haritası 7, kilometre taşı tablosu 8 → yol haritası (H6 iskelet, H7 transport) esas.
- Repo `C:\dev\raft-lab` (OneDrive dışı, uygun). `-race` ve netem testleri WSL2 `~/src`'de.

## Devir notu (her oturum sonunda güncelle)
- 2026-11-30: Plan incelendi, adım sayfası yayımlandı, `SPEC.md` = 1. hafta hedefleri. Henüz Go kodu yok. Sıradaki: Adım 0 kararları + `go.mod`.
- 2026-11-30 (2): H1 kodu `feat/hafta1-iskelet` dalında (implementer-sonnet → reviewer-guard → düzeltmeler). Testler, -seeds=200, -race yeşil; altın hash seed 1 = `b65a38cb…` (sim `TestGoldenHashSeed1`). Açık: R3 Advance çift çağrı denetimi → H2; Linux CI'da altın hash teyidi. `aegis-test-runner` izin listesine `go gofmt` eklendi (yeni oturumda geçerli). Sıradaki: PR'ı CI yeşilse birleştir, H2 (3A lider seçimi) SPEC'ini yaz.
- 2026-11-30 (3): PR #1 (H1, CI yeşil) ve PR #2 (README, #1 üstüne yığılı) kullanıcı incelemesinde. #1 birleşince #2 tabanı main yapılır. Kullanıcıda: PR okuma, README "Hafta 1" 3 cümle, §5/§5.2 okuması. Sonraki oturum: "2. haftaya başla" → H2 SPEC (architect-planner high).
- 2026-12-01: H2 adım 1-14 tamam (`feat/hafta2-secim`). Chaos 1000 tohum: 0 ihlal; ilk lider ort/p50/p99 = 129/123/252 ms; failover 154/140/310 ms (RNG id<<32 sonrası). Açık: PR, Linux CI/-race, README "Hafta 2" (p50/p99 + grafik), etiket `v0.1-secim`.
- 2026-12-01 (2): H2 birleşti (PR #3), etiket `v0.1-secim`. H3 `feat/hafta3-kayit`: SPEC (conflict-term geri sarma plan s.6 gereği kapsamda), çekirdek adım 1-6 commit'li (520eb1b; Şekil 8 testi mutasyonla doğrulandı; golden `1c705337`). Oturum kapanırken sim adımları 7-10 implementer-sonnet'te sürüyordu → sonraki oturum: `git log 520eb1b..` + `git status` ile ne kaldığını gör, yarım işi bitir; sonra reviewer-guard → PR → `v0.2-kayit`.
- 2026-12-01 (3): H3 adım 7-10 commit'li (f233a3e invariant'lar, b7ecf0f iş yükü — altın hash `f117f139…`, c94f4c7 chaos). 1000 tohum LogSafety/Figure8/CommitAfterHeal: 0 ihlal. Commit gecikmesi p50/p99: chaos 21/275 ms, figure8 22/243 ms. CI'a `-timeout 20m`. Açık: README "Hafta 3" (gecikme), gate 60 sn hedefi ~1 sn aşıyor (H4 iz yazıcı), Linux CI/-race teyidi. Sıradaki: reviewer-guard → PR → `v0.2-kayit`.
- 2026-12-01 (4): H3 birleşti (PR #4, merge 414292e), etiket `v0.2-kayit`. reviewer-guard: kritik yok; LeaderCompleteness geç commit + veri hash eklendi. İlk CI kırıldı (`cmd/raftsim` kill==Default; iş yükü artık seçimden bağımsız varsayılan) → pre-commit `go test ./...` + `./sim -seeds=200` oldu. Ertelenen (H4 başı): runLogSafety tohum başına commit şartı + p99 sınırı, LeadConsistency kayıtsız term atlamasını test bayrağına bağla, workload bölünme varsayımını SPEC'e yaz, MaxDown testinde JSON geçerlilik, CI süresi ölçümü, iz yazıcı hızlandırma (gate ~60 sn). Sıradaki: H4 SPEC (kalıcılık 3C bbolt + iz görüntüleyici) `plan_03_raft.pdf`'ten.
- 2026-12-01 (5): H4 adım 1-9 `feat/hafta4-kalicilik`'te (PR #5 dalı üstüne yığılı; #5 birleşince taban main). PersistCrash 1000 tohum: 0 ihlal, p50/p99 22/237 ms; gate ~28 sn (Win); altın hash `89f89bda…` (v=2). `raftsim -faults mid` etkisizdi → düzeltildi + test. Açık: görüntüleyici tarayıcıda denenmedi (kullanıcı) → sonra tasarım turu (yalnız `:root` bloğu); README "Hafta 4" taslak + 30 sn kayıt (kullanıcı); viewer testi raftsim kill ayarını kopyalıyor (kayma riski); -race/bbolt kilit Linux teyidi. Sıradaki: reviewer-guard → PR → birleştir.
- 2026-12-02: PR #5 ve #6 birleşti (H4 kod tamam). reviewer-guard düzeltmeleri 8da415b (I10 MsgVote, disk oy silme, mid nokta kapsamı, bolt Save/Load doğrulaması); fuzz 5 dk temiz; Linux CI -race yeşil. Kullanıcıda: görüntüleyiciyi tarayıcıda dene → tasarım turu (yalnız `:root`), README "Hafta 3/4" metinleri + 30 sn kayıt. Sonra: H5 SPEC (snapshot 3D, 5 bug bayrağı, gecelik 10k) `plan_03_raft.pdf`'ten.
- 2026-12-02 (2): H5 adım 1-14 `feat/hafta5-snapshot`'ta. SnapChaos 1000 tohum: 0 ihlal, commit p50/p99 22/253 ms, ~14606 InstallSnapshot; hunt tablosu SPEC "H5 bulguları"nda (`commit-old-term` "—": eşdeğer mutant, H6+ backlog). Açık: PR, gerçek CI `workflow_dispatch` yeşil + kırmızı koşu, README Hafta 3/4/5 metinleri (kullanıcıda), görüntüleyici denemesi.
- 2026-12-02 (3): H5 birleşti (PR #7, merge 8c4704f; reviewer-guard düzeltmeleri cf8ad2a: snapshot boyut/biçim sınırı tüm yolda). Gecelik CI doğrulandı: yeşil koşu 4×2500 tohum 0 ihlal (~2 dk) + hunt 10000 yeşil; kırmızı koşu (geçici bayraklı dal) artifact (`fail.txt` + iz) ve issue yolunu çalıştırdı, dal/issue temizlendi. Etiket atılmadı (H5 etiketi "—"). Backlog: nightly.yml action SHA sabitleme, safetyOnly'de I12 hata sınıflaması, commit-old-term yönlendirilmiş sim senaryosu (SPEC "H5 bulguları"). Kullanıcıda: README Hafta 3/4/5 + yol haritası tablosu H5 satırı, görüntüleyici denemesi + `:root` tasarım turu, 30 sn kayıt. Sıradaki: H6 SPEC (KV + porcupine, MVP sonu) `plan_03_raft.pdf`'ten.
- 2026-12-03: H6 adım 0-15 PR #10'da (reviewer-guard kritik yok; uyarılar SPEC "H6 bulguları" backlog'unda). KVChaos 1000 tohum: 0 ihlal, porcupine doğrusal; hunt: kv-no-dedup 298/300, kv-local-read 33/300. Açık: gerçek CI gecelik (workflow_dispatch) yeşil, README Hafta 6 (kullanıcıda). Sıradaki: H7 (gRPC `transport/grpc`, raftd ağı, ReadIndex).
- 2026-12-03 (2): H7 `feat/hafta7-ag`, taslak PR #11. ReadIndex (çekirdek + sim: 1000 tohum temiz), gRPC transport, `server/`, `raftd`/`raftctl`/`raftbench`, K54 anında çoğaltma (EagerChaos 1000 tohum temiz). Windows: failover p50/p99 569/880 ms; yazma/sn c=1/16/64 ≈ 200/1550/4600-5100 (5-20k tahmini tutmadı). Netem 50±20 ms %2: failover p99 2346 ms (**<2 sn tutmadı**), c=64 241/sn. Konteynerde -race temiz. reviewer-guard: kritik yok, düzeltmeler d29cd6b (cmd araçları, netem betikleri, sim kvclient ve wire'ın bir kısmı incelenmedi). Açık: dal CI + gecelik `workflow_dispatch`, PR birleştirme (kullanıcı), README Hafta 7, makine bilgisi (SPEC tablosu), yerel izlenmeyen `zz_synctest/` silinecek (kullanıcı). Sıradaki: H8 (README, video, blog).
- 2026-12-03 (3): H7 birleşti (PR #11, merge 51c22aa); dalda gecelik `workflow_dispatch` yeşil (run 47194202396, sweep + hunt). Açık (kullanıcı): README Hafta 7, makine bilgisi (SPEC tablosu), `zz_synctest/` silinecek. Sıradaki: H8 SPEC (README, video, blog) `plan_03_raft.pdf`'ten.
- 2026-12-17: H8 PR #12 (README, blog/video taslakları) birleşti. Temiz klonda (aynı Windows makine) raftsim/test/hunt/küme/raftbench tamam; `-race` ve netem denenmedi. Failover deneyi kullanıcıya anlatıldı (`-listen` 700N, `-api` 800N varsayılan). Açık (kullanıcı): blog/video taslaklarını oku, README "Bu hafta öğrendiğim", makine bilgisi, video kaydı, blog yayını, `zz_synctest/` silme. Sonra: `v1.0` etiketi (onayla).
