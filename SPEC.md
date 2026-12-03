# SPEC.md — Aktif Görev: 7. Hafta · Gerçek ağ (gRPC) + ReadIndex
Dal `feat/hafta7-ag` (main'den). Bağlam: `PROJE.md` (değişmez kurallar + K1-K43 aynen geçerli; H6 SPEC git geçmişinde). Kaynak `plan_03_raft.pdf` 7. Hafta: "gRPC transport; testing/synctest ile zaman testleri. 5 süreç localhost; WSL2 netem (`tc qdisc add dev lo root netem delay 50ms 20ms loss 2%`). ReadIndex (vakit kalırsa Pre-Vote). Okuma: Ongaro §6.4, §9.6." Kanıt: **lider süreci kill → yeni lider <2 sn; yazma/sn ölçüldü (5-20k tahmin)**. Bütçe ~10-12 saat.

## Hedef
(1) Çekirdekte I/O'suz ReadIndex (§6.4) + sim'de ReadIndex'li Get, bug bayrağı, porcupine denetimi; ReadIndex kapalıyken tüm altın hash'ler bayt-bayt aynı. (2) `transport/grpc` (protobuf wire, gRPC akışı) + `server/` sürücü döngüsü + `cmd/raftd` (5 süreç localhost, bbolt, KV servisi). (3) `cmd/raftbench`: failover süresi (süreç kill) ve yazma/sn ölçümü; netem altında tekrar. Pre-Vote yalnız vakit kalırsa.

## Varsayımlar (V)
- V1 grpc v1.85.0 API'si: `grpc.ServiceDesc/StreamDesc` elle tanımlanabilir, `encoding.CodecV2` (veya eski `Codec`) + `grpc.ForceServerCodecV2`/`grpc.CallContentSubtype` mevcut, `MaxRecvMsgSize`/`MaxCallRecvMsgSize` seçenekleri var; adım 0'da `go doc` ile doğrulanır, farklıysa uyarlanır. Lisanslar (Apache-2.0, BSD-3) kurulum günü resmî sayfadan doğrulanır.
- V2 `testing/synctest` (Go 1.25+ `synctest.Test`): gerçek soket G/Ç'si "durably blocked" sayılmaz, `sync.Mutex` beklemesi de sayılmaz → grpc-go balon içinde güvenilir değil (B planı K50). `net.Pipe` belgeye göre balonda kullanılabilir.
- V3 Docker Desktop LinuxKit çekirdeği `sch_netem` içerir, `--cap-add NET_ADMIN` ile konteyner `lo`'suna `tc` uygulanabilir; adım 11'de `tc qdisc show` ile doğrulanır. Değilse B: GitHub ubuntu runner (`sudo modprobe sch_netem`), C: transport sarmalayıcıda Go içi gecikme/kayıp (gerçek netem değil, README'de böyle etiketlenir).
- V4 Windows'ta bbolt tx başı 2 fsync ~2-10 ms → toplulaştırmasız ~100-300 yazma/sn; 5-20k ancak Ready başına çok öneri (K47) ile. Ölçülmeden iddia yok.
- V5 Oturum tablosu (K33) budamasız kalır: her `raftbench` koşusu yeni rastgele client id'ler (crypto/rand) kullanır; birkaç bin oturum × ~30 B ≪ MaxStateBytes. TTL/§6.3 oturum süresi → H8+ backlog.
- V6 Lider, kendi teriminde commit yoksa ReadIndex'i kuyruğa almaz, `ok=false` döner (istemci RetryMs sonra dener; no-op commit ~1 RTT). etcd'nin bekletme kuyruğundan basit, uç durum azaltır.
- V7 `-race` yerelde yok (Windows'ta cgo/gcc yok) → CI Linux + (V3 tutarsa) Docker `golang` imajı içinde.

## Kararlar (K44+)
- K44 **Wire formatı = elle protobuf** (öneri; Açık karar A1): yeni `transport/grpc/wire` paketi `google.golang.org/protobuf/encoding/protowire` ile `raftpb.Message`/KV istek-yanıtını gerçek protobuf ikili biçiminde kodlar; `wire/raft.proto` yalnız belge (alan numaraları sözleşmesi). gRPC'ye özel codec (`Name()="raftwire"`, content-subtype) + elle `ServiceDesc`; protoc/buf/üretilmiş kod YOK. Gerekçe: protoc kurulu değil; üretilmiş `.pb.go` `sync/reflect/unsafe` import eder ve `raft/imports_test.go:116-152` `raft/` altını (raftpb dahil) taradığı için çekirdeğe giremez; K19 elle kodlayıcı + fuzz kültürüne uyar. Uyum kanıtı: test içinde `descriptorpb` ile `.proto` eşdeğeri elle kurulur, `dynamicpb` ile bizim baytlar çözülüp alan alan karşılaştırılır (ve tersi). Ödünleşim: grpcurl/reflection yok; ~300 satır elle kod hata riski (fuzz + round-trip + dynamicpb ile kapanır). B (protoc): Docker'da sabit sürüm `protoc` + `protoc-gen-go v1.36.12` + `protoc-gen-go-grpc`, üretilmiş dosya `transport/grpc/pb/`'ye commit, CI'da yeniden üret + `git diff --exit-code`; +1.5-2 saat kurulum.
- K45 **raftpb/Node genişlemesi**: `Message.Context uint64` (ReadIndex turu; sıfır = yok), `raft.ReadState{Index, Ctx uint64}`, `Ready.ReadStates []ReadState` (IsEmpty'ye dahil, Advance `len` kadar kırpar, fazlası stale panic), `Node.ReadIndex(ctx uint64) bool`. İz kodlaması alanları tek tek yazar (`sim/sim.go:528`) → Context ize girmez, hash değişmez.
- K46 **ReadIndex semantiği** (§6.4): lider değil → false; `term(commit) != hs.Term` → false (V6); tek düğüm → anında `ReadState{commit, ctx}`. Aksi: `readSeq++` (düğüm ömrü boyunca monoton, kalıcı değil), bekleyen `{ctx, index=commit, seq}` FIFO dilim, `bcastAppend` Context=readSeq ile (K8: kalp atışı=MsgApp). Takipçi `handleAppend`/`handleSnapshot` yanıtlarının HEPSİNDE (kabul ve red) Context'i yankılar. Lider `handleAppendResp`'te term/lider denetiminden SONRA, erken dönüşlerden ÖNCE `ackSeq[peer]=max(.., m.Context)`; çoğunluğun (kendisi=readSeq) q-ıncı en büyük ackSeq'i ≥ seq olan bekleyenler sırayla `readStates`'e. Eski tur ack'i (Context < seq) sayılmaz; eski term yanıtı zaten elenir. `becomeLeader` ackSeq sıfırlar; `becomeFollower/becomeCandidate` bekleyenleri siler (yayınlanmış readStates geçerli kalır: onay o anda alınmıştı). Uygulama tarafı `applied ≥ Index` olana dek bekletir.
- K47 **Sürücü** (`server/` yeni paket; `cmd/raftd` ince sarmalayıcı): Node, `storage.Store`, `kv.Store` TEK goroutine'e aittir. Girdiler: `tickC` (10 ms; HT=5, ET=50 → seçim 500-990 ms), `tr.Recv()`, `proposeC`, `readC`, `ctx.Done()`. Bir girdi alınır, sonra bloksuz en çok 256 girdi daha çekilir (toplulaştırma) → Ready döngüsü: `Save(hs,snap,ents)` TEK tx → `tr.Send(msgs)` (bloksuz) → snapshot kur → Committed uygula + waiter (index,term,client,seq) eşle → ReadStates'i `applied ≥ Index` olanları yanıtla, kalanları index'e göre sıralı beklet → `Advance` → `Every` ile Compact. Yanıt kanalları 1 tamponlu (sürücü asla bloklanmaz). Term/rol değişince bekleyen okuma ve öneri waiter'ları `ErrNotLeader`(+ipucu) ile düşer. Kapanış: ctx iptal → sürücü döngüden çıkar, tüm waiter'lar `ErrStopped` → `tr.Close()` (GracefulStop 1 sn sonra Stop) → `store.Close()` → `wg.Wait()`.
- K48 **Eş bağlantısı**: eş başına bir gönderici goroutine + sınırlı kuyruk (1024 mesaj ve 128 MiB); dolu → yeni mesaj DÜŞER + sayaç (Raft kayba dayanıklı); kuyrukta en çok 1 MsgSnap. Akış hatasında üstel geri çekilme 50 ms→1 s (+jitter), kopukken gelenler düşer. Gelen akış: ilk mesajın From'u akışı sabitler, farklı From'lu mesaj düşer; `To≠self` düşer; Recv kanalı dolunsa akış işleyicisi bloklanır (karşı tarafın gönderici goroutine'ine geri basınç; sürücüye değil).
- K49 **Boyut/girdi sınırları**: eş akışı `MaxRecvMsgSize = MaxSnapshotData+8 MiB` (72 MiB; 64×(1 MiB değer) MsgApp da sığar), KV servisi 2 MiB; `wire` çözücü katı: uzunluk ≤ kalan bayt, Entries ≤ 1024, Snapshot.Data ≤ MaxSnapshotData, bilinmeyen alan atlanır, tekrarlı tekil alan son-kazanır (protobuf kuralı), panic yok (fuzz). `-listen` varsayılanı loopback (127.0.0.1, port = taban+id); loopback dışı adres `-allow-remote` olmadan reddedilir (TLS/kimlik yok).
- K50 **synctest kapsamı**: synctest yalnız `server/` sürücüsü + bellek içi `fakeTransport` (kanal tabanlı) + memStore için (tık, failover, yavaş eş, kapanışta goroutine kalmaması — balon çıkışı sızıntı denetimidir). gRPC transport testleri gerçek loopback soket (port 0) + gerçek zaman + kısa deadline; sızıntı `runtime.NumGoroutine` önce/sonra (deadline'lı yoklama). synctest+grpc+`net.Pipe` denemesi adım 8'de 1 saatle sınırlı; tutmazsa yalnız "denendi, B planı" notu.
- K51 **Ölçüm** (`cmd/raftbench`): `failover -n 20`: 5 raftd başlat (os/exec), Status RPC ile lideri bul, `Process.Kill` (Windows TerminateProcess), kalanları 10 ms'de yokla; süre = kill → daha yüksek terimde lider + bir Put commit; p50/p99/max. `write -c 1,16,64 -d 10s`: kapalı döngü Put 16 B, onaylı işlem/sn + p50/p99 gecikme. Windows yerel + Docker(+netem) iki tablo; fsync açık (OpenNoSync YASAK).
- K52 **Sim ReadIndex**: `KVConfig.ReadIndex bool` (false → kvStream/hash aynı), Get → `Node.ReadIndex(ctx)` (ctx = client<<32 | att), drain ReadStates'i işler; `KVReadChaosConfig` = KVChaos+ReadIndex; yeni `raft.BugReadNoQuorum` (çoğunluk ackı beklemeden yayınla) BugNames SONUNA eklenir (mevcut sıra/isimler değişmez); hunt'ta ReadIndex gerektiren raft bayrağı `KVReadChaos`'ta avlanır. Beklenen yakalayan: Linearizability (nadir olabilir → dürüstçe "—").
- K53 **Pre-Vote (vakit kalırsa)**: `raft.Config.PreVote` (sıfır=kapalı → hash aynı), `MsgPreVote/Resp` enum SONUNA; yoksa H8 backlog.

## Dosya / Satır Hedefleri (sıralı; test-önce; her adım `go test ./...` + `go test ./sim -seeds=200` yeşil, ayrı commit)
0. - [x] **Bağımlılık** (A2 onayı sonrası): `go.mod:7-10` grpc v1.85.0 + protobuf v1.36.12; `THIRD_PARTY.md:9-10` "kullanılıyor" + lisans tarihi; V1 `go doc`. Risk: grpc'nin dolaylı yükseltmeleri bbolt'un `golang.org/x/sys` (`go.mod:12`) sürümünü kaydırır → hash testleri koşulur.
1. - [x] **API iskeleti** (K45): `raft/raftpb/raftpb.go:73-80` Context; `raft/node.go:25-33` ve `raft/node.go:38-52` ReadIndex/ReadStates; `raft/raft.go:81-99` ve `raft/raft.go:104-129` Ready/Advance; `sim/invariants_test.go:21-30` scriptNode'a `ReadIndex`. ReadIndex şimdilik false. Risk: yok; üç altın hash (`sim/sim_test.go:526-549`, `sim/kvapply_test.go:305`) aynı.
2. - [x] **ReadIndex çekirdek** (K46): `raft/replication.go:72-91` (Context), `raft/replication.go:96-140` + `raft/snapshot.go:58` (yankı), `raft/replication.go:155-167` (ack, erken dönüşten önce), `raft/replication.go:13-25` ve `raft/election.go:26-60` (sıfırla/sil). Test `raft/readindex_test.go`: Uç Durumlar tablosu. Risk: ack kaydını `m.Index <= match` erken dönüşünden sonra koymak → kalp atışı ackları kaybolur.
3. - [x] **Bayrak** `raft/bugs.go:7-33` BugReadNoQuorum + birim testi; `AllBugs` güncel.
4. - [x] **Sim** (K52): `sim/config.go:60-67`, `sim/config.go:144-169`, `sim/config.go:213-218`; `sim/kvclient.go:124-166` Get yolu (kv-local-read `sim/kvclient.go:147` aynen); `sim/sim.go:500-512` ReadStates; `sim/hunt.go:42-85` yönlendirme; `sim/nightly_test.go:24-28` 6. config; `TestKVReadChaosSeeds` 1000 tohum + `TestGoldenHashKVReadSeed1`. Risk: ReadState'in applied'dan önce yanıtlanması → sahte "doğrusal değil".
5. - [x] **wire** (K44): `transport/grpc/wire/` encode/decode + `FuzzDecode` + round-trip + dynamicpb uyum testi; `wire/raft.proto` belge.
6. - [ ] **gRPC transport** (K48-K49): `transport/grpc/doc.go:1-11` → gerçek paket (codec, ServiceDesc `Raft.Stream`, `KV.Do`, `Status`); `transport/transport.go:16-20` arayüzü korunur. Test: 3 uç loopback, eş kapat/aç → yeniden bağlanma, 73 MiB mesaj reddi, sızıntı.
7. - [ ] **Sürücü** (K47, K50): `server/` + `fakeTransport`; synctest: 5 düğüm seçim <1 sn sanal, lider kesilince <2 sn, yavaş eş sürücüyü bloklamaz, kapanışta balon temiz, toplulaştırma (Save çağrı sayısı < öneri sayısı).
8. - [ ] **synctest+grpc denemesi** (1 saat kutu) → sonucu "H7 bulguları"na.
9. - [ ] **raftd/raftctl**: `cmd/raftd/main.go:9-12` bayraklar (`-id -peers -listen -data -read=log|readindex`), SIGINT → K47 kapanış; `cmd/raftctl` put/get/status. H6 (c): raftd'nin `kv.NewWithBugs/SetBugs` çağırmadığını denetleyen test.
10. - [ ] **raftbench** (K51) + Windows ölçümü → "H7 bulguları".
11. - [ ] **netem** `scripts/netem/` Dockerfile (golang + iproute2) + betik; V3 doğrula; netem altında failover/yazma; `-race` konteynerde.
12. - [ ] *(vakit kalırsa)* Pre-Vote K53.
13. - [ ] **CI/belgeler**: `.github/workflows/ci.yml:26-29` (race yeni paketleri kapsar; ağ testleri süresi ölçülür), PROJE.md H7 + K44-K53 + "Uzatma sırası" kararı, README Hafta 7 (kullanıcı).

## Uç Durumlar (girdi → beklenen)
- Yeni lider, no-op commit olmadan ReadIndex → false; no-op commit sonrası → ok (V6).
- Tek düğüm → aynı Ready'de ReadState{commit}; ack beklenmez.
- Tur 3 bekliyor, tur 2'nin geç ackı (Context=2) → tur 3 sayılmaz; Context=0 (ReadIndex'siz kalp atışı yanıtı) → hiç sayılmaz.
- Red yanıtı (log uyuşmazlığı) aynı term'de → liderlik onayı sayılır (term'i kabul etti).
- Lider onay beklerken daha yüksek term görür → bekleyenler silinir, sürücü/sim okuma waiter'ını düşürür → istemci yeniden dener.
- ReadState{Index=12}, applied=10 → 11-12 uygulanınca yanıt; arada snapshot kurulursa applied=snap.Index ≥ 12 → yanıt.
- Azınlıktaki eski lider ReadIndex → çoğunluk ackı gelmez → zaman aşımı (bayrak açıkken eski değer → porcupine Illegal).
- Eş ölü/yavaş → kuyruk dolar, mesaj düşer, sürücü tıklamaya devam; MsgSnap kuyrukta en çok 1.
- 73 MiB eş mesajı / 3 MiB KV isteği → gRPC ResourceExhausted, süreç ayakta. Bozuk wire → akış düşer, panic yok.
- Kapanışta bekleyen Propose → ErrStopped; kapanışta gelen mesaj → düşer; `Close` iki kez → ilk hata.
- raftd yeniden başlatma → `store.Load` → raft.Config (K28) → Committed baştan oynatılır (K11), KV snapshot'tan.

## Bileşen Hiyerarşisi / Veri Akışı
`raftctl/raftbench` → gRPC `KV.Do` → `server` handler (waiter, 1 tamponlu kanal) → `proposeC`/`readC` → sürücü goroutine → `raft.Node` → Ready → `boltstore.Save` → `transport/grpc` eş kuyruğu → akış → karşı `Recv()` → karşı sürücü `Step`. Committed → `kv.Store.Apply` → waiter → yanıt. ReadIndex: `Node.ReadIndex` → MsgApp(Context) → MsgAppResp(Context) → ReadState → applied ≥ Index → `kv.Peek`. Çekirdek ve `kv/` I/O'suz kalır; zaman/ağ yalnız `server/`, `transport/grpc`, `cmd/`.

## Kabul Kriterleri
- [ ] `go test ./...`, `-seeds=200`, `go vet`, gofmt, CI `-race` yeşil; `raft/imports_test.go` yeşil; `FuzzDecode` (wire) 60 sn temiz.
- [ ] `TestGoldenHashSeed1`, `TestGoldenHashSnapChaosSeed1`, `TestGoldenHashKVSeed1` DEĞİŞMEDİ; `TestGoldenHashKVReadSeed1` Linux = Windows.
- [ ] KVReadChaos 1000 tohum 0 ihlal + doğrusal; hunt'ta `read-no-quorum` bulundu veya "—"; gecelik 6 config bir kez yeşil.
- [ ] 5 raftd localhost; failover 20 deneme p99 < 2 sn (Windows ve netem); yazma/sn c=1/16/64 tablosu "H7 bulguları"nda.
- [ ] THIRD_PARTY.md, PROJE.md güncel; PR → main.

## Tehdit Modeli (STRIDE — yeni: ağ girdisi, IPC, serileştirme)
S kimlik doğrulama yok: eş From'u ve client id taklit edilebilir → yalnız loopback varsayılanı, akış-From sabitleme; mTLS H8+ backlog. T bozuk/sahte wire → katı çözücü + fuzz; çekirdek K12 bozuk mesajı yok sayar. R istek/kill/failover olayları raftd günlüğüne (değer değil uzunluk). I değerler günlüğe yazılmaz; TLS yok → loopback dışı yalnız `-allow-remote` ile açık rıza. D boyut sınırları (K49), eş kuyruğu sınırlı + düşürme, oturum büyümesi V5, `MaxConcurrentStreams` 64. E yeni bağımlılık `go mod verify` + sürüm sabit; raftd ayrıcalıksız, veri dizini 0700 / bolt 0600.

## Kullanıcı kararları (2026-12-03: önerilerin tümü KABUL)
- A1 Wire: **öneri elle protowire + özel codec (K44)**; alternatif protoc (Docker'da) + üretilmiş kod commit + CI diff.
- A2 Bağımlılık onayı: grpc v1.85.0 + protobuf v1.36.12 (+ dolaylı x/net, x/text, genproto/rpc).
- A3 netem ortamı: **öneri Docker konteyneri (NET_ADMIN)**; alternatif WSL Ubuntu kurulumu (~1 saat, plana sadık) veya CI runner.
- A4 Uzatma sırası: **öneri ReadIndex → Pre-Vote (vakit kalırsa)**; PROJE.md Kararlar tablosu "Uzatma sırası" satırı kesinleşir.
- A5 `raftd -read` varsayılanı: **öneri `log`** (K34 korunur), `readindex` bayrakla.

## H6 bulgularından devralınan backlog
(a) `onKVInstall` yük içeriği (pairs/sessions) denetimi — H8. (b) porcupine `Unknown` duvar saati: nightly/hunt'ta ihlalden ayır — adım 13'te bak, yoksa H8. (c) `kv.NewWithBugs/SetBugs/Peek` dışa açık — adım 9 testi raftd'yi korur; derleme bariyeri H8. (d) `ErrStateFull`/Stale'i zorlayan sim testi — H8. (e) `commit-old-term` yönlendirilmiş senaryo — H8.

## H7 bulguları
(ölçümler adım 8, 10, 11'de buraya)
- Adım 5: FuzzDecode (dynamicpb farksal) 60 sn, 2,86 M koşu temiz. KV yanıt değeri sınırı MaxStateBytes (Append değeri MaxValueBytes'ı aşabilir) → adım 6/9 istemci alma sınırı buna göre ele alınmalı. Bilinen alanda yanlış wire tipi hata (protobuf bilinmeyen sayardı); gömülü mesaj tekrarı protobuf gibi birleşir; mesaj türü/op/client/seq anlamsal denetimi sürücünün işi.
- Adım 0: V1 `go doc` ile doğrulandı (`ForceServerCodecV2`, `encoding.CodecV2`, `CallContentSubtype`, elle `ServiceDesc/StreamDesc`, `Max(Call)RecvMsgSize`; `ForceServerCodecV2` "EXPERIMENTAL" işaretli). `golang.org/x/sys` v0.45.0 → v0.48.0 yükseldi.
- Adım 2 (adım 7'ye devir): azınlık liderinde bekleyen okumalar yüksek term görülene dek sınırsız birikir; her `ReadIndex` bir `bcastAppend` üretir (geride kalan eşe 64 girdi/MsgSnap tekrarı) → sürücü bekleyen okumayı sınırlamalı ve bir turda toplulaştırmalı. Gönderilmemiş turu taşıyan ack sayılmaz (795924e).
- Adım 4 (Windows, 1000 tohum): KVReadChaos 0 ihlal + doğrusal; işlem 724215, dönmeyen 3520, dup 45205, stale 0, zaman aşımı 17544, ReadIndex ile yanıtlanan okuma 217004, porcupine ms p50=0 p99=1 max=10. Aynı koşuda KVChaos: işlem 677120, dönmeyen 3571, dup 59340, zaman aşımı 18925, porcupine ms p99=2 max=10.
- Adım 4 hunt (300 tohum): read-no-quorum KVReadChaos tohum 5, Linearizability (yalnız-güvenlik avında da tohum 5); regresyona eklendi. Altın KVReadChaos tohum 1 hash b4284cc6… (Linux eşitliği CI'da doğrulanacak).
- Adım 4 notları: term/rol değişiminde sim onaylanmış ama henüz uygulanmamış okumaları da düşürür (K47; K46'ya göre onay geçerli kalırdı, istemci yeniden dener). Sim'de lider ReadState'i aldığı drain'de zaten uygulamış olduğundan applied < Index bekleme yolu yalnız birim testiyle kapsanır (adım 7 sürücüsünde tekrar sınanmalı).
