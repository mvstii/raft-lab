# SPEC.md — Aktif Görev: 6. Hafta · KV + porcupine (MVP sonu)
Dal `feat/hafta6-kv` (main'den); H5 kapanışı PR #9'da (PROJE.md o PR'da, bu dal dokunmaz — adım 15 hariç). Bağlam: `PROJE.md` (değişmez kurallar + K1-K30 aynen geçerli). Kaynak `plan_03_raft.pdf` 6. Hafta: "Put/Get/Append KV durumu, yinelenen istek tespiti (client id + seq). porcupine modeli; anahtar başına bölme. Ağ kararı: gRPC kabuğunun iskeleti." Kanıt: **10.000 tohum: 0 invariant ihlali, porcupine "doğrusal"; determinizm hash'i CI'da** (README "Hafta 6").

## Hedef
`kv/` paketinde I/O'suz, deterministik KV durum makinesi (Put/Get/Append + client id/seq dedup), snapshot'a seri hâli; sim'de V1 özet durum makinesinin üstüne KV (KV kapalıyken bugünkü davranış bayt-bayt aynı). Sim'de istemci modeli (zaman aşımı, yeniden deneme, lider yönlendirme) + sanal zamanlı geçmiş → koşu sonunda porcupine (anahtar başına bölme). Yeni denetimler I14-I15 + "Linearizability". 2 KV bug bayrağı hunt'a girer. `transport` arayüz iskeleti (gRPC bağımlılığı YOK). Kanıt: KVChaos 1000 tohum yerelde 0 ihlal + doğrusal; gecelik 10k × 5 config; altın hash'ler (KV kapalı eski, KV açık yeni) CI'da.

## Varsayımlar (V) — belirsiz noktalar
- V1 Varsayım: porcupine v1.3.1 API'si `porcupine.Model{Partition, Init, Step, Equal, DescribeOperation}` + `CheckOperationsVerbose(model, ops, timeout) (CheckResult, LinearizationInfo)` (`Ok/Illegal/Unknown`); adım 5'te `go doc` ile doğrulanır, farklıysa uyarlanır. Lisans MIT (THIRD_PARTY.md:8 "planlandı"), kurulum günü resmî sayfadan doğrulanır.
- V2 Varsayım: belirsiz (dönmedi) Put/Append porcupine'de `Return = math.MaxInt64` ile verilir (makale/6.5840 deseni: sona kadar her an doğrusallaşabilir = "uygulanmamış" da sayılabilir); dönmemiş Get geçmişten atılır (gözlemlenebilir etkisi yok).
- V3 Varsayım: KVChaos boyutu 5 istemci × 4 anahtar, ~20 ms'de bir işlem, zaman aşımı 400 ms → 10 sn'de anahtar başına ~100 işlem; porcupine tohum başına <50 ms. Adım 12'de ölçülür; tohum başı checker timeout 10 sn.
- V4 Varsayım: gecelik 4 parça × 5 config 150 dk'ya sığar (H5 süresi + KVChaos ölçümü adım 15'te); sığmazsa parça 6'ya çıkar (matrix), tohum sayısı düşürülmez.
- V5 Varsayım: görüntüleyici bilinmeyen `kind`'ı nokta olarak çizer (H5 V'si); KV olayları için görüntüleyici değişmez, yalnız `viewer_test` KV fikstürüyle "çökmüyor" denetler.
- V6 Varsayım: "gRPC kabuğunun iskeleti" = arayüz + paket belgesi + proto taslağı yorum olarak; `google.golang.org/grpc` go.mod'a H7'de girer (kapsam dışı kuralı ile uyumlu).

## Kararlar (K31+)
- K31 **KV durum makinesi** (`kv/store.go`, yeni): `Store` anahtarlar `[]kvPair` (anahtara göre sıralı, ikili arama; map YOK), `sessions []session{client, seq, op, result}` (client'a göre sıralı). `Apply(index uint64, cmd []byte) Result{Value []byte, Dup, Stale, Err}`; çözülemeyen cmd → `Err=ErrBadCommand`, durum değişmez (deterministik, panic yok). Sınırlar: anahtar ≤256 B, değer ≤1 MiB, toplam `Size()` artımlı izlenir; `Size()+δ > MaxStateBytes = pb.MaxSnapshotData-16-1 MiB` → `Err=ErrStateFull`, durum değişmez. Çekirdek kuralı gibi `kv/` I/O'suz (`kv/imports_test.go`, `raft/imports_test.go` deseni).
- K32 **Komut kodlaması** (`kv/command.go`): `op u8 (1 Put,2 Get,3 Append) | client u64 | seq u64 | klen u16 | key | vlen u32 | val` LE; katı çözücü (fazla/eksik bayt, bilinmeyen op, client=0 veya seq=0 → hata). Get de log'a girer (K34).
- K33 **Dedup**: istemci başına tek bekleyen istek, seq 1'den artar. `seq == last.seq` → `Dup`, önbellekteki sonuç döner, durum değişmez; `seq < last.seq` → `Stale`, etkisiz, yanıtlanmaz; `seq > last.seq` → uygula, oturumu (seq, sonuç) güncelle. Oturum tablosu snapshot'a dahil; istemci sayısı sınırlı (sim ≤16) → tablo budaması yok (varsayım; H7'de TTL).
- K34 **Get doğrusallığı log üzerinden**: Get öneri olarak commit+apply edilir, değer apply anında okunur; ReadIndex/lease YOK (PROJE.md:19). Azınlıktaki eski lider Get'i commit edemez → yanıt yok → zaman aşımı.
- K35 **Snapshot Data biçimi**: `[0:16]` H5 başlığı aynen (index, chainHash) + `[16:]` KV yükü (yalnız KV açıkken; KV kapalı → tam 16 bayt, H5 ile özdeş). Yük `kv.Marshal`: `'K',1 | digest u64 | nKeys u32 | (klen,key,vlen,val)* sıralı | nSess u32 | (client,seq,op,rlen,result)* sıralı`; `kv.Unmarshal` katı (sıra/tekrar/taşma/fazla bayt → hata). `parseSmData` (`sim/disk.go:166-171`) `len==16` şartı `len≥16` + yük dilimi döner olur; `snapBase` (`sim/disk.go:175-179`) ve I11 (`sim/invariants.go:193`) yalnız başlığı kullanır → değişmez. KV açık ∧ yük yok (veya tersi) → "malformed" hata (`sim/smstate.go:22-32`, `sim/sim.go:183-187`). Boyut: MaxSnapshotData (64 MiB, `raft/raftpb/raftpb.go:64`) K31 sınırı ile asla aşılmaz; Compact `ErrTooLarge` dönerse sim hatası (yutulmaz).
- K36 **Digest**: `Store.Digest()` = zincir FNV64a(önceki, index, dataHash(cmd), dataHash(result), dupBayrağı); snapshot yükünde taşınır. Aynı index → aynı digest (I14).
- K37 **Sim istemci modeli** (`sim/kvclient.go`, yeni): `Config.KV KVConfig{Clients, Keys int; OpMeanMs, TimeoutMs, RetryMs int64; GetPermille, AppendPermille int64}`; `Clients=0` → kapalı, `kvStream` RNG hiç çekilmez → altın hash aynı. KV açık ∧ `Workload.ProposeMeanMs>0` → Validate hatası (ikisi birden yok; `sim/config.go:87-123`). Yeni RNG akışı `kvStream` (mevcut akışlar etkilenmez). Akış: istemci işlem seçer (kvRng) → `kv_call` → bildiği lidere (yoksa sıradaki canlı düğüm); lider değil ∧ `Lead` canlı → bir kez yönlen (`sim/workload.go:31-37` deseni); `Propose` ok → düğüme bekleyen kaydı `waiter{idx, term, client, seq}` (idx'e göre sıralı dilim). O düğüm idx'i uyguladığında: `e.Term==term` ∧ cmd (client,seq) eşleşir → yanıt `kvRng` gecikmesiyle [Net.MinDelayMs, MaxDelayMs] (kayıpsız) → `kv_ret`; terim farklı → `kv_fail` → `RetryMs` sonra yeniden. `TimeoutMs` dolarsa `kv_timeout` → AYNI seq ile sıradaki düğüme. Düğüm ölürse bekleyenleri silinir (yanıt yok → zaman aşımı). Koşu sonunda dönmemiş işlem = belirsiz (V2). Ret, aynı istemcinin eski seq'ine gelirse yok sayılır.
- K38 **Geçmiş** (`sim/kvhist.go`): `[]histOp{client, input{op,key,val}, output{val}, call, ret int64}`; zaman damgası = olay sayacı (aynı ms içinde sim'in gerçek sırası; `t_ms` ayrıca tutulur). Append değerleri benzersiz (`c<id>s<seq>;`) → çift uygulama Get'te görünür.
- K39 **porcupine modeli** (`kv/kvmodel/model.go`, yeni alt paket; `kv/` bağımlılıksız kalır): durum `string`, `Partition` = anahtar başına (tüm işlemler tek anahtarlı → P-bileşimli). Step: Put → val; Append → durum+val; Get → çıktı==durum. `Run` (`sim/sim.go:142-155`) KV açıkken RunUntil sonrası `checkLinearizable`: `Illegal` → `*InvariantError{Name:"Linearizability"}` + `KindViolation`; `Unknown` (timeout) → ayrı hata "porcupine timeout" (başarı SAYILMAZ). İhlalde `-viz` istenirse porcupine HTML'i `$NIGHTLY_OUT`'a (opsiyonel, adım 11).
- K40 **İz**: yeni kind'lar `kv_call|kv_ret|kv_fail|kv_timeout` (`sim/trace.go:12-29`): `Node`=hedef düğüm, `Index`=log indeksi (ret), `Note="c3#7 append k2 len=8"` — DEĞER ize yazılmaz (boyut + gizlilik), uzunluk/özet yazılır. Sürüm: başlangıç notu (`sim/sim.go:117`) KV kapalıyken `v=2` kalır (hash aynı); KV açıkken `v=3 kv=1` (eklemeli değişiklik; bilinmeyen kind görüntüleyicide nokta — V5). Hızlı kodlayıcı (`sim/trace_enc.go`, K19) yeni alanları ekstra gerektirmez; fuzz testi KV olaylarıyla genişler.
- K41 **Altın hash**: `TestGoldenHashSeed1` (`sim/sim_test.go:471-482`) DEĞİŞMEZ; adım 0'da `SnapChaosConfig(1)` hash'i sabitlenir, KV kapalı yolda tüm adımlar boyunca aynı kalır; KV yolu için yeni `TestGoldenHashKVSeed1` (adım 12'de sabitlenir). CI (Linux) + yerel (Windows) eşitliği = platform determinizm kanıtı.
- K42 **KV bug bayrakları**: `kv.Bugs` bit maskesi + isim tablosu (`kv/bugs.go`); `sim.Config.KVBugs`; hunt isim tablosu raft+kv birleşik (`sim/hunt.go`, `cmd/raftsim/main.go` `-bug`), KV bayrakları `KVChaosConfig`'te avlanır. Sıfır değer = doğru; RNG çekmez.
- K43 **Ağ iskeleti** (V6): `transport/transport.go` `type Transport interface { Send(msgs []pb.Message) error; Recv() <-chan pb.Message; Close() error }` + `transport/grpc/doc.go` tasarım notu (servis `Raft.Step` akışı, `KV.Do`); I/O'suz test sahtesi yok, yalnız derleme + belge. PROJE.md "Ağ katmanı → gRPC" kararı adım 15'te.

## Bug bayrakları
| Bayrak | Kod noktası | Hata | Beklenen yakalayan (yalnız-güvenlikte de) |
|---|---|---|---|
| `kv-no-dedup` | `kv/store.go` Apply oturum denetimi atlanır | yeniden deneme iki kez uygulanır | I15 DedupOnce (önce) / Linearizability |
| `kv-local-read` | `sim/kvclient.go` lider sanan düğüm Get'i log'suz yerel durumdan yanıtlar | bölünmede eski okuma | Linearizability (yalnız porcupine; bulunamazsa "—", parametre ayarlanmaz) |

## Uç Durumlar (girdi → beklenen)
- Lider değişiminde yinelenen istek: A (term 3) idx10'a ekler, bölünür; istemci zaman aşımıyla B'ye aynı seq → idx12. idx10 korunursa ikisi de commit: 10 uygulanır, 12 `Dup` → önbellek sonucu döner, durum bir kez değişir; idx10 ezilirse A'daki bekleyen `kv_fail` olur.
- Snapshot sonrası dedup: oturum tablosu yükte; düğüm idx10'u snapshot kurulumuyla atlayıp idx12'yi uygular → `Dup` (tablo yükten gelir). Yükte oturum yoksa I15 yakalar.
- Kısmi bölünmede eski lider Get'i: commit edilemez → yanıt yok → zaman aşımı; yerel yanıt yalnız `kv-local-read` ile (porcupine Illegal).
- İstemci yeniden denemesi: aynı seq ile N kez önerilebilir; durum tek uygulama, porcupine'de tek işlem (call = ilk gönderim, ret = ilk başarılı yanıt).
- Zaman aşımlı Put sonradan uygulanır: istemci aynı seq ile dener → ilk commit edilen uygular, sonraki `Dup`; istemci sonraki seq'e geçtikten sonra eski kopya commit olursa `Stale` → etkisiz. Koşu sonunda dönmemiş Put → `Return=∞` (V2).
- Yanıtlayan düğüm apply sonrası ölür: yanıt zaten planlı → teslim (kayıpsız varsayım); apply öncesi ölür → bekleyen silinir → zaman aşımı.
- Boş/sınır: hiç Put'suz Get → "" ; boş değerli Put/Append geçerli; anahtar 257 B / değer >1 MiB → istemci tarafı kodlama hatası (önerilmez); `ErrStateFull` deterministik reddedilir, porcupine çıktısı hata → model hata çıktısını "etkisiz" sayar.
- Bozuk yük: `kv.Unmarshal` sırasız anahtar, tekrar, uzunluk taşması (u32 > kalan), fazla bayt → hata, panic yok (fuzz). Yük KV kapalı config'te gelirse → malformed.
- Lead=0 veya tüm düğümler ölü → istemci `RetryMs` bekler; koşu sonu bekleyenler belirsiz.

## Bileşen Hiyerarşisi / Veri Akışı
`kvclient` (kvRng) → `kv_call` → düğüm `Propose(kv.Encode)` → waiter → Raft → drain `r.Committed` (`sim/sim.go:451-457`) → `smState.apply` (chainHash + `kv.Store.Apply`) → I8/I14/I15 → waiter eşleşir → yanıt olayı → `kv_ret` → `kvhist`. Compact (`sim/smstate.go:36-51`): `smData(index, hash) ++ store.Marshal()`. Install/revive (`sim/smstate.go:22-32`, `sim/sim.go:180-188`): başlık + `kv.Unmarshal`. Run sonu: `kvhist` → `kvmodel` → porcupine. Hunt/nightly: `*InvariantError` aynı yol.

## Invariant'lar / denetimler
I1-I13 aynen. **I14 KVApplyConsistency**: index başına ilk uygulayan düğümün (Result özeti, Digest) küresel kaydı; diğer düğümler/enkarnasyonlar eşleşmeli; install'da yük Digest'i = kayıt[snap.Index]. **I15 DedupOnce**: küresel `(client, seq) → ilk etkili index` (client başına sıralı dilim); başka index'te `Dup=false ∧ Stale=false` uygulama → ihlal (kv'nin kendi tablosuna güvenmez; sim cmd'yi ayrıca çözer). **Linearizability**: K39. SafetyOnly'de üçü de açık.

## Dosya / Satır Hedefleri (sıralı; test-önce, her adım `go test ./...` + `-seeds=200` yeşil, ayrı commit)
0. - [ ] **Hash kilidi**: `sim/sim_test.go:471` yanına `TestGoldenHashSnapChaosSeed1` (bugünkü değer). Risk: yok.
1. - [ ] **Komut kodlaması** `kv/command.go` + `kv/command_test.go` (tablo + `FuzzDecode` round-trip) + `kv/imports_test.go`.
2. - [ ] **Store** `kv/store.go`: Put/Get/Append, sıralı dilim, Size/sınırlar, oturum dedup (Dup/Stale), Digest. Test: tablo, `TestDedupRetry`, `TestStaleSeqNoEffect`, `TestStateFull`, aynı komut dizisi → aynı Digest.
3. - [ ] **Snapshot serileştirme** `kv/snapshot.go`: Marshal/Unmarshal katı + `FuzzUnmarshal` + Marshal(Unmarshal(b))==b + oturumların korunması.
4. - [ ] **KV bayrakları** `kv/bugs.go` (`kv-no-dedup` noktası) + açık/kapalı birim testi.
5. - [ ] **porcupine** `go.mod`/`go.sum` (v1.3.1, V1), THIRD_PARTY.md:8 "kullanılıyor" + lisans doğrulama tarihi; `kv/kvmodel/model.go`: bilinen doğrusal/doğrusal-olmayan elle geçmişler, belirsiz Put (`Return=∞`) kabul, çift Append ret, bölme testi. CI `go mod verify` (`.github/workflows/ci.yml:21`).
6. - [ ] **smData yükü** (K35) `sim/disk.go:157-179`, `sim/smstate.go:22-32`, `sim/sim.go:180-188`: KV kapalı → adım 0 hash'i + `TestGoldenHashSeed1` aynı. Test: yük round-trip, yük/config uyuşmazlığı hata.
7. - [ ] **Config** `sim/config.go:43-71,87-123`: `KVConfig`, `KVBugs`, Validate (aralıklar, Workload ile dışlama), `KVChaosConfig` (SnapChaos + KV, ProposeMeanMs=0) `:160-164` yanına; `kvStream`. `TestConfigValidate` (`sim/sim_test.go:400`) genişler.
8. - [ ] **İstemci modeli + geçmiş** `sim/kvclient.go`, `sim/kvhist.go`, olay türleri (`sim/sim.go:325` yanına evKVOp/evKVRet/evKVTimeout), K40 iz kind'ları. Test: tek istemci kaosuz → her işlem döner; lider ölümü → timeout + aynı seq; yönlendirme.
9. - [ ] **Apply entegrasyonu** `sim/sim.go:443-457`, `sim/smstate.go`: Store, waiter eşleştirme, kill'de bekleyen temizliği; revive'da Store yükten. Test: `TestKVReviveFromSnapshot`, `TestKVOffHashUnchanged`.
10. - [ ] **I14/I15** `sim/invariants.go:228-260` yanına + mutasyon testleri (elle bozuk Digest → I14; dedup'suz çift uygulama → I15).
11. - [ ] **Linearizability** `sim/sim.go:142-155` Run sonu; elle bozulmuş geçmiş → Illegal; checker timeout → "porcupine timeout" hatası.
12. - [ ] **KVChaos koşuları** `sim/chaos_test.go` `TestKVChaosSeeds` (sayaçlar: dup, stale, timeout, belirsiz, porcupine ms p99) + `TestGoldenHashKVSeed1`; bulunan tohum → `sim/regress_test.go`. 1000 tohum yerelde.
13. - [ ] **Hunt** `sim/hunt.go` + `cmd/raftsim/main.go:18-76` birleşik `-bug` tablosu, `kv-local-read` noktası `sim/kvclient.go`; `bugSeeds` genişler; `raftsim -kv` bayrağı (KVChaos tek koşu, iz).
14. - [ ] **Ağ iskeleti** (K43) `transport/transport.go`, `transport/grpc/doc.go`; `go vet` yeşil, yeni bağımlılık yok.
15. - [ ] **CI/gecelik/belgeler**: `sim/nightly_test.go:23-28` KVChaos eklenir; `.github/workflows/nightly.yml:36-47` süre ölçümü (200 tohum → 10k tahmini, V4); ci.yml 500 tohum KVChaos'u kapsar; README "Hafta 6" (10k sonucu, porcupine süreleri, hunt tablosu), PROJE.md H6 satırı + K31-K43 + ağ kararı (PR #9 birleştikten sonra rebase).

## Gecelik CI / süre bütçesi
Matrix 4 parça × 2500 tohum × 5 config (Chaos, Figure8, PersistCrash, SnapChaos, KVChaos). porcupine tohum başına timeout 10 sn; `Unknown` = hata (fail.txt'ye "porcupine timeout" + tohum). İhlalde iz JSONL + (varsa) porcupine HTML artifact; issue akışı H5 ile aynı. Gate (`-seeds=200`) <60 sn hedefi KVChaos ile yeniden ölçülür; aşarsa KVChaos gate'te 100 tohum.

## Riskler / Kapsam dışı
R1 porcupine API/sürüm farkı (V1) → adım 5 en başta, modeli tek dosyada izole et. R2 Belirsiz işlem çokluğu porcupine aramasını patlatır (Return=∞ her biri) → zaman aşımı dolmadan istemci aynı seq'te kalır, koşu sonu belirsizleri ≤ istemci sayısı (≤5); ölçüm adım 12. R3 Snapshot yükü + K35 biçimi I11/memDisk tabanını bozarsa → başlık değişmez, adım 0 hash kilidi. R4 Yanıt-eşleme hatası (yanlış term/index) yanlış "doğrusal değil" üretir → adım 8-9 testleri + I15 bağımsız. R5 `kv-local-read` güvenlik koşusunda nadir (bölünme + istemci zamanlaması) → "—" kabul. R6 Determinizm: porcupine kendi içinde goroutine kullanabilir → yalnız karar (Ok/Illegal) kullanılır, ize/hash'e girmez.
Kapsam dışı: ReadIndex, Pre-Vote, lease, gerçek gRPC transport/raftd ağı (H7), oturum TTL/budama, çok anahtarlı işlem, görüntüleyicide KV paneli, H6+ backlog `commit-old-term` takvimi.

## Tehdit Modeli (STRIDE — yeni: KV komut çözücü, snapshot yükü serileştirme, porcupine bağımlılığı)
S client id doğrulanmaz (sahte client id başka oturumu ezer) → H7 kimlik doğrulama, şimdilik sim içi. T bozuk cmd/yük → katı çözücü + fuzz, panic yok, durum değişmez. R kv_* olayları ize; değerler değil uzunluk/özet. I ize değer yazılmaz; porcupine HTML yalnız artifact. D değer/anahtar/toplam boyut sınırı (K31), Unmarshal uzunlukları kalan bayta karşı; porcupine timeout. E yeni bağımlılık `go mod verify` + sürüm sabit; CI izinleri değişmez.

## Kabul Kriterleri / Bitti tanımı
- [ ] `go test ./...`, `-race` (CI), `go vet`, gofmt yeşil; `kv/imports_test.go` yeşil; fuzz hedefleri 60 sn yerelde temiz.
- [ ] `TestGoldenHashSeed1` ve `TestGoldenHashSnapChaosSeed1` değişmedi; `TestGoldenHashKVSeed1` Linux CI + Windows'ta aynı.
- [ ] `go test ./sim -run KVChaos -seeds=1000` 0 ihlal, porcupine Ok (Unknown 0); gecelik 10k × 5 config bir kez yeşil (workflow_dispatch) → README.
- [ ] Hunt tablosunda `kv-no-dedup` bulundu (DedupOnce); `kv-local-read` bulundu veya dürüstçe "—"; `bugSeeds` yeşil.
- [ ] THIRD_PARTY.md güncel; `transport` iskeleti derleniyor; PROJE.md güncel; PR → main.

## H6 bulguları
- KVChaos 1000 tohum (yerel): 0 ihlal, porcupine hepsi doğrusal (Unknown 0); 43 sn; 677120 işlem, 3571 açık (dönmemiş) işlem; Dup=59340, timeout=18925; porcupine tohum başına p50/p99/max 1/11/39 ms. Stale sayacı bu konfigürasyonda 0 (tetiklenmiyor; Stale yolu birim testlerle kapsanır).
- Gecelik süre (adım 15): 5 config × 100 tohum yerelde ~9 sn → parça başına 2500 tohum ~4 dk tahmini; 170 dk sınırının çok altında, V4 parça sayısı 4 kalır (matrix değişmedi, nightly.yml yalnız adım adı güncellendi). `hunt` işi `raftsim -hunt 10000 -bug all` ile birleşik tabloyu (kv-no-dedup, kv-local-read dahil) zaten çağırıyor.
- Hunt `-hunt 300`: kv-no-dedup → DedupOnce 298/300 tohumda; kv-local-read → Linearizability 33/300 (R5: yalnız bölünme + istemci zamanlaması ile nadir).
- kv-no-dedup'ın kaçırdığı 2 tohum: 91 ve 292. Bu tohumlarda koşu boyunca hiç yinelenen (Dup) uygulama oluşmuyor (kvDup=0; yeniden deneme çifte girdi üretmemiş), yani hata hiç tetiklenmediği için yakalanamıyor; bu, bayrağın yanlış-negatifi değil iş yükünün tesadüfü sayıldı (tetiklenmeme nedeni sayaçla doğrulandı, tohum izi ayrıca incelenmedi).
