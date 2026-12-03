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
- K54 **Anında çoğaltma** (kullanıcı onaylı): `raft.Config.EagerAppend` (varsayılan false → davranış ve altın hash'ler aynı). Açıkken Propose boş eşe hemen MsgApp yollar; başarı ackı sonrası next ≤ lastIndex ise sıradaki grup (≤64 girdi) gider. Eş başına uçuş işareti = girdi taşıyan son iletinin ucu (kalp atışı, ReadIndex ve red yolu gönderimleri dahil); yalnız o ucu kapsayan ack, red sonrası yeniden gönderim, kalp atışı (silip yeniden kurar) ve becomeLeader değiştirir. next iyimser ilerletilmez (K9 aynen). Anında yol MsgSnap göndermez: match, snapshot indeksinin altındaysa eş kalp atışına bırakılır (K24). `raftd` açar; sim `EagerChaosConfig` = KVReadChaos + EagerAppend (gecelik 7. config; HuntConfigs aynı).

## Dosya / Satır Hedefleri (sıralı; test-önce; her adım `go test ./...` + `go test ./sim -seeds=200` yeşil, ayrı commit)
0. - [x] **Bağımlılık** (A2 onayı sonrası): `go.mod:7-10` grpc v1.85.0 + protobuf v1.36.12; `THIRD_PARTY.md:9-10` "kullanılıyor" + lisans tarihi; V1 `go doc`. Risk: grpc'nin dolaylı yükseltmeleri bbolt'un `golang.org/x/sys` (`go.mod:12`) sürümünü kaydırır → hash testleri koşulur.
1. - [x] **API iskeleti** (K45): `raft/raftpb/raftpb.go:73-80` Context; `raft/node.go:25-33` ve `raft/node.go:38-52` ReadIndex/ReadStates; `raft/raft.go:81-99` ve `raft/raft.go:104-129` Ready/Advance; `sim/invariants_test.go:21-30` scriptNode'a `ReadIndex`. ReadIndex şimdilik false. Risk: yok; üç altın hash (`sim/sim_test.go:526-549`, `sim/kvapply_test.go:305`) aynı.
2. - [x] **ReadIndex çekirdek** (K46): `raft/replication.go:72-91` (Context), `raft/replication.go:96-140` + `raft/snapshot.go:58` (yankı), `raft/replication.go:155-167` (ack, erken dönüşten önce), `raft/replication.go:13-25` ve `raft/election.go:26-60` (sıfırla/sil). Test `raft/readindex_test.go`: Uç Durumlar tablosu. Risk: ack kaydını `m.Index <= match` erken dönüşünden sonra koymak → kalp atışı ackları kaybolur.
3. - [x] **Bayrak** `raft/bugs.go:7-33` BugReadNoQuorum + birim testi; `AllBugs` güncel.
4. - [x] **Sim** (K52): `sim/config.go:60-67`, `sim/config.go:144-169`, `sim/config.go:213-218`; `sim/kvclient.go:124-166` Get yolu (kv-local-read `sim/kvclient.go:147` aynen); `sim/sim.go:500-512` ReadStates; `sim/hunt.go:42-85` yönlendirme; `sim/nightly_test.go:24-28` 6. config; `TestKVReadChaosSeeds` 1000 tohum + `TestGoldenHashKVReadSeed1`. Risk: ReadState'in applied'dan önce yanıtlanması → sahte "doğrusal değil".
5. - [x] **wire** (K44): `transport/grpc/wire/` encode/decode + `FuzzDecode` + round-trip + dynamicpb uyum testi; `wire/raft.proto` belge.
6. - [x] **gRPC transport** (K48-K49): `transport/grpc/doc.go:1-11` → gerçek paket (codec, ServiceDesc `Raft.Stream`, `KV.Do`, `Status`); `transport/transport.go:16-20` arayüzü korunur. Test: 3 uç loopback, eş kapat/aç → yeniden bağlanma, 73 MiB mesaj reddi, sızıntı.
7. - [x] **Sürücü** (K47, K50): `server/` + `fakeTransport`; synctest: 5 düğüm seçim <1 sn sanal, lider kesilince <2 sn, yavaş eş sürücüyü bloklamaz, kapanışta balon temiz, toplulaştırma (Save çağrı sayısı < öneri sayısı).
8. - [x] **synctest+grpc denemesi** (1 saat kutu) → sonucu "H7 bulguları"na.
9. - [x] **raftd/raftctl**: `cmd/raftd/main.go:9-12` bayraklar (`-id -peers -listen -data -read=log|readindex`), SIGINT → K47 kapanış; `cmd/raftctl` put/get/status. H6 (c): raftd'nin `kv.NewWithBugs/SetBugs` çağırmadığını denetleyen test.
9b. - [x] **Anında çoğaltma** (K54): `raft/replication.go`, `raft/election.go` (kalp atışı), `raft/node.go` Config; `sim/config.go` EagerChaos; `server/server.go` Config; `cmd/raftd/main.go`. Testler: `raft/eager_test.go`, `sim/eager_test.go`, `server/eager_test.go`.
10. - [x] **raftbench** (K51) + Windows ölçümü → "H7 bulguları".
11. - [x] **netem** (netem altında failover p99 hedefi TUTMADI, bkz. H7 bulguları adım 11) `scripts/netem/` Dockerfile (golang + iproute2) + betik; V3 doğrula; netem altında failover/yazma; `-race` konteynerde.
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
- Adım 6: gRPC alma sınırı sunucu geneli olduğundan eş (72 MiB) ve KV/Status (2 MiB) ayrı sunucu ve ayrı porttur (Transport ve APIServer; adım 9 ikinci bir dinleme bayrağı eklemeli); aşan ileti tahsisten önce ResourceExhausted. Sürücü Handler arayüzünü gerçekleyip ServeAPI ile bağlar; kapanışta önce APIServer (GracefulStop, 1 sn sonra Stop), sonra Transport (eş akışları bitmediği için doğrudan Stop). İstemci alma sınırı MaxStateBytes+1 MiB (sınır değerde Get testli). Loopback denetimi yalnız dinleme adresinde; eş hedef adresleri denetlenmez. Açık kalan: bağlantı sayısı sınırsız, Recv tamponu (64 ileti) bayt sınırsız. count=20 (cpu 1 ve 8) ve race ile 3 tekrar Windows'ta yeşil.
- Adım 0: V1 `go doc` ile doğrulandı (`ForceServerCodecV2`, `encoding.CodecV2`, `CallContentSubtype`, elle `ServiceDesc/StreamDesc`, `Max(Call)RecvMsgSize`; `ForceServerCodecV2` "EXPERIMENTAL" işaretli). `golang.org/x/sys` v0.45.0 → v0.48.0 yükseldi.
- Adım 2 (adım 7'ye devir): azınlık liderinde bekleyen okumalar yüksek term görülene dek sınırsız birikir; her `ReadIndex` bir `bcastAppend` üretir (geride kalan eşe 64 girdi/MsgSnap tekrarı) → sürücü bekleyen okumayı sınırlamalı ve bir turda toplulaştırmalı. Gönderilmemiş turu taşıyan ack sayılmaz (795924e).
- Adım 4 (Windows, 1000 tohum): KVReadChaos 0 ihlal + doğrusal; işlem 724215, dönmeyen 3520, dup 45205, stale 0, zaman aşımı 17544, ReadIndex ile yanıtlanan okuma 217004, porcupine ms p50=0 p99=1 max=10. Aynı koşuda KVChaos: işlem 677120, dönmeyen 3571, dup 59340, zaman aşımı 18925, porcupine ms p99=2 max=10.
- Adım 4 hunt (300 tohum): read-no-quorum KVReadChaos tohum 5, Linearizability (yalnız-güvenlik avında da tohum 5); regresyona eklendi. Altın KVReadChaos tohum 1 hash b4284cc6… (Linux eşitliği CI'da doğrulanacak).
- Adım 4 notları: term/rol değişiminde sim onaylanmış ama henüz uygulanmamış okumaları da düşürür (K47; K46'ya göre onay geçerli kalırdı, istemci yeniden dener). Sim'de lider ReadState'i aldığı drain'de zaten uygulamış olduğundan applied < Index bekleme yolu yalnız birim testiyle kapsanır (adım 7 sürücüsünde tekrar sınanmalı).
- Adım 7: sürücü sınırları: tur başına en çok 256 girdi ve 4 MiB, bekleyen okuma/yazma 4096 (aşımda ErrOverloaded; gRPC üzerinden Unknown), onaylanmamış ReadIndex turu 8, ctx biten waiter sonraki tıkta düşer; ağdan geçersiz ileti (bozuk snapshot yükü dahil) çekirdeğe girmeden düşer. Kapanışta API dinleyicisi Server.Attach ile bağlanır (raftd, adım 9). applied < ReadState.Index bekleme yolu sahte Node ile sınandı (girdi ve snapshot).
- Adım 7 bulgusu (adım 10 öncesi karar gerekir): çekirdekte Propose ve başarı ackı MsgApp tetiklemiyor; çoğaltma yalnız kalp atışıyla (50 ms, eş başına 64 girdi). Sıralı yazma ~50 ms, tavan kabaca 1280 yazma/sn; 5-20k hedefi raft çekirdeğinde değişiklik ister (adım 7 kapsamı dışı, dokunulmadı).
- Adım 7 açık risk: azınlık liderinde iptal edilen yazmalar yer açtıkça yeni öneriler loga eklenir (çekirdek logu yüksek term görülene dek sınırsız büyüyebilir).
- Adım 8 (denendi): synctest balonunda grpc v1.85.0 + net.Pipe (elle Listener, WithContextDialer, grpc health servisi, unary çağrılar, aralarda sanal bekleme) Windows'ta count=20 yeşil. race ve count=100 sonucu YOK; Raft.Stream ve kendi Transport'umuz denenmedi (New yalnız TCP dinler). K50 B planı geçerli: transport testleri gerçek loopback + gerçek zaman; deneme kodu commit edilmez.
- Adım 9: eş ve API ayrı port olduğundan listede olmayan api bayrağı eklendi (listen varsayılanı loopback port 7000+id, api 8000+id); peers kendisini de içerir; ek bayraklar allow-remote ve snapshot-every (varsayılan 10000). Yönlendirme/yeniden deneme yeni paket cmd/internal/ctl'de (raftbench de kullanacak); raftctl'ye append, elle güvenli tekrar için client + seq bayrakları. Uçtan uca test gerçek alt süreçlerle (5 log, 3 readindex): lider kill, snapshot ile yakalama, tüm küme kill + diskten dönüş; count=8 ve race count=2 Windows'ta yeşil. Elle duman (5 süreç): lider kill sonrası Put 0,57 sn (tek ölçüm), CTRL_BREAK ile 5 düğüm çıkış kodu 0. Açık: her raftctl çağrısı yeni oturum açar (V5 oturum büyümesi); veri dizini düğüm kimliğini saklamaz (yanlış id ile açma denetlenmez).
- K54 (anında çoğaltma, Windows): EagerChaos 1000 tohum 0 ihlal + doğrusal (regresyona eklenecek hatalı tohum yok); işlem 753098, dönmeyen 3484, dup 44690, stale 0, zaman aşımı 16789, ReadIndex ile yanıtlanan okuma 225257, porcupine ms p99=3 max=8. Aynı koşuda KVReadChaos sayıları adım 4 kaydıyla birebir aynı; mevcut altın hash'ler değişmedi; EagerChaos tohum 1 altın hash db21f370… (Linux eşitliği CI'da doğrulanacak). server synctest (bellek içi ağ, sanal süre): 20 sıralı yazma kapalıyken 1 sn, açıkken 0 sn. Gerçek yazma/sn ölçülmedi (adım 10).
- K54 tasarım notu: eş başına bool uçuş işareti "her yanıtta sil" ile araya giren kalp atışı ikinci bir gönderim zinciri açıyordu; işaret bu yüzden son girdili iletinin ucudur ve yalnız onu kapsayan ack siler (raft/eager_test.go, TestEagerHeartbeatDoesNotForkChain). Test düzeneğinin disk modeli snapshot kurulumunda eksik indekslere yer tutucu koyar.
- K54 kalan sınırlar: gidiş-dönüş kalp atışından uzunsa (netem RTT 100 ms > 50 ms) sürekli ve 64 girdiden az birikmeli yükte yeni kalp atışı ucu ilerlettiği için ack zinciri tetiklenmez; kazanç yalnız eş yakalamışken veya birikme ≥64 iken (önceki davranıştan kötü değil; adım 11'de ölçülecek). Toplu turda ilk MsgApp tek girdi taşır, kalanı ackı bekler. Takipçi commit'i yine sonraki MsgApp ile öğrenir. Sim kalp atışı 10 ms olduğundan EagerChaos'ta ack zinciri raftd'ye (50 ms) göre daha az çalışır. raftd'nin bayrağı açtığını ayrıca denetleyen test yok.

### Adım 10: raftbench, Windows ölçümü (2026-12-03)
Koşul: Windows yerel, go1.27.4, 5 raftd + yük üreteci aynı makinede, loopback, tek disk, fsync açık, raftd varsayılanları (log okuma, snapshot-every 10000, EagerAppend). Veri dizini oturum scratchpad'i altında. Makine bilgisi (işlemci, bellek, disk, güç durumu, arka plan yükü): kullanıcı ekleyecek.

Komutlar (depo kökünden, sırayla; DIZIN = scratchpad bench dizini): go run ./cmd/raftbench fsync -d 10s -data DIZIN; go run ./cmd/raftbench failover -n 20 -data DIZIN; go run ./cmd/raftbench write -c 1,16,64 -d 20s -warmup 3s -data DIZIN (write iki kez).

| failover, n=20 | p50 | p99 | max |
|---|---|---|---|
| kill → yeni liderde Put commit | 569 ms | 880 ms | 880 ms |
| kill → yeni lider görülür | 564 ms | 875 ms | 875 ms |

Hedef p99 < 2 sn Windows'ta tuttu (en yakın sıra yüzdeliği: n=20 için p99 = max). Başarısız Put denemesi 0. Süre neredeyse tamamen seçim (zaman aşımı 500-990 ms).

| write, 16 B, 20 sn | yazma/sn koşu 1 / 2 | p50 ms | p99 ms | max ms | yeniden denenen / başarısız |
|---|---|---|---|---|---|
| c=1 | 187 / 217 | 5,08 / 4,41 | 9,97 / 9,25 | 80,5 / 82,3 | 0 / 0 |
| c=16 | 1552 / 1591 | 9,51 / 9,50 | 20,2 / 17,7 | 155 / 86,0 | 0 / 0 |
| c=64 | 5082 / 4566 | 11,46 / 12,65 | 22,0 / 55,8 | 175 / 163 | 0 / 0 |

5-20k tahmini tutmadı: yalnız c=64 alt sınırda (bir koşu üstünde, biri altında); ayar değiştirilmedi. Her c taze kümede, ölçüm boyunca terim 1 (lider değişmedi). Sayılan yalnız ilk denemede onaylanan ve tamamı pencerede kalan yazma.

| fsync tabanı (tek süreç boltstore.Save, 10 sn) | Save/sn | girdi/sn | p50 | p99 | max |
|---|---|---|---|---|---|
| 1 girdi/tx | 564 | 564 | 1,67 ms | 3,97 ms | 18,4 ms |
| 64 girdi/tx | 528 | 33784 | 1,69 ms | 4,58 ms | 39,1 ms |

- Darboğaz: Save maliyeti 1 ve 64 girdide hemen hemen aynı, yani tavanı tur başına toplulaşan girdi sayısı belirler. Sürücü Save sonrası gönderdiğinden (K47) bir yazma en az lider fsync + takipçi fsync ardışık bekler (taban p50 ile ≥ 3,3 ms); c=1 p50 4,4-5,1 ms bununla uyumlu. c=64'te gecikme ~12 ms ve eş başına tek uçuş (K54) hızı sınırlar. Bu çıkarımdır: tur başına girdi sayısı ve süreç içi fsync süresi sunucuda ölçülmedi; taban tek süreçtir, 5 süreç aynı diskte yarışırken daha yavaş olabilir.
- Ölçümlerde süreç hatası/paniği görülmedi (raftbench günlükleri ve beklenmeyen çıkışı denetler). Her koşuda başlatılan ve Wait ile beklenen süreç sayısı eşit (failover 25/25, her write kümesi 5/5). Sistem süreç listesiyle ayrıca doğrulama yapılmadı (kullanıcı kararı).
- Sapmalar: fsync alt komutu K51'de yoktu; ctl'ye yeniden denemeyi saymak için Attempts eklendi; write için -d varsayılanı 10 sn, ölçümde 20 sn. Docker/netem tablosu adım 11'de.
- Kalan riskler: raftbench zorla öldürülürse (ikinci Ctrl+C, TerminateProcess) çocuklar açık kalır (Windows job object yok); port seçiminde küçük yarış payı.

### Adım 11: netem (Docker) ölçümü ve -race (2026-12-03)
Koşul: Docker Desktop, linux server 29.9.2, imaj golang:1.27.4 + iproute2 + iputils-ping, çekirdek 6.18.58.1-microsoft-standard-WSL2 (V3'teki "LinuxKit" değil). Konteynerler `--rm --network none`, yalnız netem koşusunda `--cap-add NET_ADMIN`; depo imaja kopyalanır (beyaz liste), bağlama yok. 5 raftd + yük üreteci tek konteynerde, veri dizini konteyner dosya sistemi, fsync açık. Makine bilgisi: kullanıcı ekleyecek. Her tablo tek koşudur.

Komutlar: `bash scripts/netem/run.sh build|base|netem|race`. netem: `tc qdisc add dev lo root netem delay 50ms 20ms loss 2%`; içeride `raftbench failover -n 20` ve `raftbench write -c 1,16,64,256 -d 20s -warmup 3s` (netem'de ikisine de `-status-timeout 1s`).

V3 doğrulandı: önce `qdisc noqueue`; sonra `qdisc netem 8001: root refcnt 2 limit 1000 delay 50ms  20ms loss 2% seed ...`; koşu sonunda `Sent 253743 pkt (dropped 5539)` (≈%2,1).

| ping 127.0.0.1, 100 paket | kayıp | rtt min / avg / max / mdev (ms) |
|---|---|---|
| netem yok | %0 | 0,024 / 0,040 / 0,275 / 0,025 |
| netem | %2 | 66,6 / 98,7 / 131,7 / 16,7 |

| failover n=20, kill → ... | netem yok p50 / p99=max | netem p50 / p99=max |
|---|---|---|
| yeni liderde Put commit | 536 ms / 742 ms | 1252 ms / **2346 ms** |
| yeni lider görülür | 530 ms / 737 ms | 959 ms / 2106 ms |

**Hedef p99 < 2 sn netem altında TUTMADI** (2,35 sn; 20 denemenin 5'i 2 sn üstü: 2,14 / 2,16 / 2,18 / 2,23 / 2,35; hepsi commit etti, başarısız Put 0). Ayar değiştirilmedi, koşu tekrarlanmadı. Kök neden hipotezi (iz/günlükle doğrulanmadı):
- Terimin 2 arttığı 5 deneme (4, 5, 6, 17, 20; commit 1,80-2,23 sn) en az bir sonuçsuz seçim turuna işaret eder (bölünmüş oy veya kayıp oy iletisi); her tur 500-990 ms zaman aşımı daha ekler. RTT ~99 ms rakip adayların çakışma penceresini büyütür. 2 sn üstü 5 denemenin 4'ü bunlardandır; 19. deneme terim +1 ile 2,35 sn (nedeni bilinmiyor).
- Ölçüm yükü dahildir: Status yoklaması sıralıdır (4 düğüm × ~1 RTT, tur başına ~400 ms'ye kadar) ve netem istemci trafiğini de geciktirir; görülme → commit farkı netem'de deneme başına ~0,2-0,34 sn, netem yokken ~5 ms. Sunucu içi seçim süresi ayrıca ölçülmedi.
- Aday çareler (denenmedi): Pre-Vote tek başına bölünmüş oyu gidermez; seçim aralığını RTT'ye göre genişletmek/ayarlamak ve raftbench'te paralel yoklama ayrı ölçüm ister.

| write 16 B, 20 sn | netem yok: yazma/sn, p50 / p99 / max ms | netem: yazma/sn, p50 / p99 / max ms | netem yeniden denenen / başarısız |
|---|---|---|---|
| c=1 | 122; 7,91 / 12,5 / 22,6 | 4 (80 işlem); 220 / 675 / 675 | 0 / 0 |
| c=16 | 935; 16,2 / 28,7 / 98,8 | 61; 242 / 642 / 709 | 0 / 0 |
| c=64 | 3372; 17,7 / 44,2 / 142 | 241; 242 / 648 / 985 | 1 / 0 |
| c=256 | 6151; 37,8 / 119 / 193 | 467; 501 / 893 / 997 | 53 / 0 |

Netem yokken yeniden denenen / başarısız her c'de 0 / 0. Her c boyunca terim 1.

| fsync tabanı, konteyner | batch=1: Save/sn, p50 / p99 | batch=64: Save/sn (girdi/sn), p50 / p99 |
|---|---|---|
| netem yok koşusu | 547; 1,76 / 3,79 ms | 327 (20902); 3,10 / 4,83 ms |
| netem koşusu | 690; 1,38 / 3,09 ms | 359 (23002); 2,70 / 4,78 ms |

- K54 notu (RTT ~99 ms > kalp atışı 50 ms): c=1/16/64'te p50 220-242 ms neredeyse sabit, hız c ile doğrusal artar (4 → 61 → 241/sn); taban istemci RTT + çoğaltma RTT ≈ 197 ms, kalan ~23-45 ms çıkarımla fsync + gönderim bekleme. c=256'da (birikme ≥ 64) hız yalnız 1,9 kat artıp 467/sn, p50 iki katı: eş başına tek uçuş × ≤64 girdi için kaba tavan 64 / 0,099 s ≈ 650/sn ile uyumlu (çıkarım; ileti başına ölçülmedi). EagerAppend kapalı karşılaştırması yok (raftd bayrağı yok), yani K54'ün netem altındaki kazancı ayrıca ölçülmedi.
- `-race`: konteynerde `go test -race -count=1 ./...` tüm paketler ok, yarış raporu yok (sim 150 sn, transport/grpc 21 sn).
- Sapmalar: raftbench'e `-status-timeout` bayrağı (varsayılan 100 ms aynı; netem RTT'si bu sınırda) SPEC adım 11 hedef listesinde yoktu; K51'e ek c=256; `--network none`. V5/V7 değişmedi.
- Kalan riskler: tek koşu, n=20'de p99 = max; netem tohumu rastgele (tekrar farklı sayı verir); apt paketleri ve temel imaj özeti sabitlenmedi; konteynerde root.

### H7 inceleme düzeltmeleri (2026-12-03)
- Alma tamponu artık bayt sınırlı (adım 6'daki "Recv tamponu bayt sınırsız" kaydı kapandı): bekleyen iletilerin yaklaşık boyu (msgSize) en çok 128 MiB ve 64 ileti; sınırdan büyük tek ileti yalnız tampon boşken girer. Dolunca akış işleyicisi bekler (geri basınç); tüketici kanaldan doğrudan okuduğundan boşalan yer 1 ms'lik yoklamayla görülür. Test: transport/grpc TestRecvByteLimit.
- Sınırın kapsamadıkları: her akış beklerken çözülmüş bir iletiyi ayrıca elinde tutar (64 akış × 72 MiB'a kadar, sunucu geneli akış sayısı da bağlantı başınadır); bağlantı sayısı sınırsız; msgSize yaklaşıktır (çok sayıda küçük girdide gerçek bellek daha büyük); bekleyenler arasında sıra garantisi yok, sürekli küçük ileti altında büyük ileti gecikebilir. 1 ms yoklamanın dolu tamponda hıza etkisi ölçülmedi.
- TestHuntFindsAll: read-no-quorum "bulunamazsa geç" muafiyeti kaldırıldı.
- Sürücü ağ girdisi denetimi Context ile girdi Term/Index alanlarını da maxWireNum ile sınırlar (Context çekirdeğin tur sayacıdır, meşru değer küçüktür).
- Açık (düzeltilmedi): MsgSnap yükü sürücüde iki kez kv.Unmarshal ediliyor (giriş denetimi ve kurulum).
- Açık (düzeltilmedi): m.Index <= match olan başarı ackında inflight silinmeden dönülüyor; eager zinciri sonraki kalp atışına kadar duruyor.

### Adım 13: CI (2026-12-03)
- Gecelik tarama listesi (sim/nightly_test.go nightlyConfigs) 7 config içeriyor: Chaos, Figure8, PersistCrash, SnapChaos, KVChaos, KVReadChaos, EagerChaos; iş akışındaki adım adı buna göre güncellendi. Yerel Windows: TestNightly 1..100 tohum x 7 config, 22 sn, 0 ihlal; doğrusal oranla parça başına 2500 tohum ~9-10 dk (sınır 150 dk; CI'da ölçülmedi).
- CI iş akışı değişmedi: race adımı tüm paketleri (yeni ağ paketleri dahil) zaten koşuyor. Ağ test süreleri, yerel Windows, race'siz: cmd/raftbench 21 sn, cmd/raftd 12 sn, cmd/raftctl 1-2 sn, transport/grpc 2-3 sn, wire 6 sn, server 1 sn; konteyner race süreleri adım 11'de. netem CI'a eklenmedi (SPEC istemiyor).
- Açık: push yapılmadı, CI ve gecelik koşu bu dalda görülmedi (kabul kutuları işaretlenmedi); adım 13'ün PROJE.md ve README kısmı ana oturum/kullanıcıda; H6 backlog (b) porcupine Unknown ayrımına bakılmadı, H8'e kalır.
