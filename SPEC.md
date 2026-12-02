# SPEC.md — Aktif Görev: 5. Hafta · Snapshot (3D) + bug enjeksiyonu + gecelik 10k
Dal `feat/hafta5-snapshot`; H4 birleşti (PR #5, #6). Bağlam: `PROJE.md`. Okuma: makale §7, tez §5.1-5.4 (yalnız tek-mesaj kısmı). Kaynak `plan_03_raft.pdf` 5. Hafta: "Snapshot alma, InstallSnapshot, log kırpma (§7). 5 klasik hatayı bayrakla açılır yap (ör. eski term commit, oy kaydetmeme). Gecelik CI işi: 10.000 tohum." Kanıt: **tablo — 5 hatanın her birini simülatörün kaçıncı tohumda bulduğu** (README "Hafta 5").

## Hedef
Çekirdekte I/O'suz yerel kırpma (`Compact`) + `Ready.Snapshot` + tek mesajlık InstallSnapshot; `storage.Store` snapshot'ı HardState/girdilerle tek atomik Save'de yazar; yeniden başlatma snapshot'tan. Yeni invariant'lar I11-I13. `raft.Config.Bugs` ile 5 klasik hata; `raftsim -hunt` tablo üretir. Gecelik CI 10k tohum (4 yapılandırma), ihlalde artifact + issue. Kanıt: SnapChaos 1000 tohum 0 ihlal (gate'te 200), H4'ten devreden PersistCrash 5000 temiz, hunt tablosu 5/5 dolu (bulunamayan dürüstçe "—").

## Varsayımlar (V) ve kararlar (K) — K1-K20 aynen geçerli
- V1 KV H6'da: sim'in durum makinesi **özet**tir: uygulanan girdilerin `chainHash` zinciri (`sim/disk.go:87-96`); snapshot `Data` = 16 bayt LE (index, özet). Bu, kırpılmış önekin LogMatching zincir tabanını da taşır.
- V2 Varsayım: SnapChaos'ta ~20 ms'de bir öneri → 10 sn'de ~500 girdi; `Every=32` + 50-500 ms ölü/200-2000 ms bölünmüş takipçi → InstallSnapshot her tohumda birkaç kez (adım 10'da sayaçla doğrulanır; <1/tohum ise Every düşürülür).
- V3 Varsayım: gecelik süre bilinmiyor; adım 13'te 200 tohum ölçülüp 10k'ya ölçeklenir, 4 parça (matrix) ile <90 dk hedef.
- V4 Bug bayrakları üretim koduna girer ama sıfır değer = doğru Raft; hiçbir RNG çekmez (hash etkisiz).
- K21 **Tetikleme sürücüde**: `sim.Config.Snapshot.Every uint64` (0 = kapalı → altın hash aynı). drain'de Advance sonrası `applied - snapIndex ≥ Every` ise `n.Compact(applied, smData)`. Kırpma = applied'a kadar tüm önek (iz bırakılmaz; geride kalanı InstallSnapshot'a zorlamak için bilinçli). `SnapChaosConfig` = PersistCrashConfig + Every=32 (`sim/config.go:140-144` yanına).
- K22 **Node arayüzü + Ready**: `Compact(index uint64, data []byte) error` (`ErrCompacted` index≤snap.Index; `ErrUnavailable` index>min(applied,stabled)); Data kopyalanır. Bellek logu hemen kırpılır; `Ready.Snapshot` = `n.snap != n.prevSnap` iken yeni snapshot (HardState deseni). **Sıra**: `Save(hs, snap, ents)` TEK çağrı → Messages (I10) → `snap.Index > sm.index` ise durum makinesine yükle → Committed (hep > Snapshot.Index) → Advance. Advance: `prevSnap=snap`, `applied=max(applied,snap.Index)`, `stabled=max(stabled,snap.Index)`; `raft/raft.go:92` Snapshot panic'i kalkar.
- K23 **Ofsetler** (`raft/log.go:7-47`): `n.snap SnapshotMetadata` + `n.snapData`; `log[k].Index = snap.Index+1+k`; `lastIndex = snap.Index+len(log)`; `term(snap.Index)=snap.Term`, `term(i<snap.Index)=0` + `compacted(i)`. Ready: Entries=`log[stabled-snap.Index:]`, Committed=`log[max(applied,snap.Index)-snap.Index : commit-snap.Index]`. Değişmez: `snap.Index ≤ applied ≤ commit ≤ lastIndex`, `snap.Index ≤ stabled`. snap.Index=0'da formüller bugünküne indirgenir → altın hash adım 4'te DEĞİŞMEZ.
- K24 **InstallSnapshot, parçasız tek mesaj**: `raftpb.Message`'a `Snapshot *Snapshot` (`raft/raftpb/raftpb.go:70-76`; `MsgSnap` zaten 20. satırda). Lider `sendAppend` (`raft/replication.go:72-84`): `next[i]-1 < snap.Index` → `MsgSnap{Snapshot, Commit}`, `next[i]=snap.Index+1` (iyimser; yanıt gelmezse kalp atışı yeniden yollar, probe/pending durumu yok). Takipçi `handleSnapshot` (yeni `raft/snapshot.go`): bozuk (nil, Index/Term 0, Term>m.Term) → yanıtsız yok say (K12); `snap.Index ≤ commit` → eski/çift: `MsgAppResp{Index: commit}`; `matchTerm(snap.Index, snap.Term)` → önek kırpılır, sonek korunur; değilse log boşaltılır. Sonra `commit=snap.Index`, yanıt `MsgAppResp{Index: snap.Index}` (yeni yanıt türü yok). Step düşük term'de MsgSnap'e red AppResp (`raft/raft.go:39-50`).
- K25 **MsgApp kırpılmış önek**: `handleAppend` (`raft/replication.go:89-128`) `m.Index < snap.Index` → başarı `Index: commit` (yalnız snapshot varken; altın hash korunur); `truncateAppend` ≤snap.Index girdileri atlar. Conflict-term geri sarma (`raft/replication.go:160-172`) döngüsü `j > snap.Index`'te durur; `nn ≤ snap.Index` → sonraki sendAppend MsgSnap olur. Takipçi ipucu döngüsü (`:110`) ek sınır gerektirmez: kırpılmış indekslerde `term=0` olduğundan `ct` ile eşleşmez, döngü doğal durur.
- K26 **storage.Store** (`storage/storage.go:8-19`): `Save(hs HardState, snap *Snapshot, ents []Entry) error` atomik; sıra snap → hs → ents. snap: `Index < mevcut` hata, `==` (aynı term) no-op; diskteki (snap.Index) girdisi snap.Term ise ≤Index silinir, değilse tümü silinir. ents[0].Index ∈ [snap.Index+1, last+1]; sonuç `snap.Index ≤ Commit ≤ last`, aksi hata + durum aynı. `Load() (storage.State, error)`, `State{HardState, Snapshot, Entries}`, girdiler snap.Index+1'den ardışık.
- K27 **boltstore** (`storage/boltstore/boltstore.go:21-24,76,150`): yeni kova `snap` ("meta"=16 bayt LE index/term, "data"); tek `db.Update`; kırpma cursor `First()`→≤Index Delete. Load doğrular (yukarıdaki kurallar + ilk girdi term ≥ snap.Term); `snap` kovası yoksa boş snapshot (H4 dosyası açılır).
- K28 **Yeniden başlatma**: `raft.Config.Snapshot *Snapshot` (`raft/node.go:54-61`); NewNode (`:97-124`) girdileri snap.Index+1'den, `Commit ≥ snap.Index`, `snap.Term ≤ hs.Term` doğrular; `applied=prevSnap=snap.Index`. K11: Committed snap.Index+1'den yeniden oynatılır. sim `newIncarnation` (`sim/sim.go:170-186`) durum makinesini snap.Data'dan kurar; `resetApply` → `lastApply=snap.Index`.
- K29 **Determinizm/iz**: yeni olay `KindSnapshot` (`Index, Term, Note=local|install`) yalnız snapshot olunca; `Every=0 ∧ Bugs=0` → hash adım 1-9 boyunca aynı, adım 8'de doğrulanır. MsgSnap ize `Index=snap.Index` ile girer. Çekirdek I/O'suz: yeni dosyalar `raft/imports_test.go` denetiminde.
- K30 **Bug bayrakları**: `raft.Bugs` bit maskesi (yeni `raft/bugs.go`, isim↔bit tablosu), `raft.Config.Bugs`, `sim.Config.Bugs` → `newIncarnation`. `sim.Config.SafetyOnly` (yalnız hunt): I2/I3/I8/I10/I12/CommitMonotonic kapalı; ElectionSafety, LogMatching, LeaderCompleteness, StateMachineSafety, I11 açık.

## Bug bayrakları (hepsi SnapChaosConfig'te avlanır)
| Bayrak (`-bug`) | Kod noktası | Hata | Beklenen ilk yakalayan / yalnız-güvenlik |
|---|---|---|---|
| `commit-old-term` | `raft/replication.go:53` `term(mci)==Term` atlanır | §5.4.2 Şekil 8 | LeaderCompleteness / StateMachineSafety |
| `vote-not-persisted` | `raft/raft.go:77-79` Ready.HardState.Vote=0 (bellek tutar) | oy kaydetmeme | I10 PersistBeforeSend / ElectionSafety (çökme + ikinci oy) |
| `vote-no-uptodate` | `raft/election.go:71` upToDate=true | §5.4.1 | LeaderCompleteness |
| `stale-snapshot` | `raft/snapshot.go` `snap.Index ≤ commit` koruması atlanır | eski/çift InstallSnapshot | I12 SnapshotMonotonic / CommitMonotonic (güvenlikte bulunamayabilir → "—") |
| `snap-index-shift` | `raft/snapshot.go` yanıt `Index: snap.Index+1` | snapshot sonrası indeks kayması | I10 / StateMachineSafety (fazla match → çoğunluksuz commit) |
Hunt: `sim.Hunt(bug, maxSeeds, safetyOnly) HuntResult{Seed, Invariant, TMs}` tohum 1'den sırayla, ilk `*InvariantError`'da durur (sim hatası/panic ayrı sütun "hata", invariant sayılmaz). `raftsim -hunt 10000 -bug all [-safety-only]` bayrakları paralel (goroutine yalnız cmd'de), çıktı sabit sıralı markdown: `| bayrak | ilk tohum | invariant | t(ms) | yalnız-güvenlik tohum | invariant |`. Bulunan tohumlar `sim/regress_test.go:7` yanına `bugSeeds` (bayrak, tohum, invariant) — gate'te 5 koşu, beklenen ad eşleşmeli.

## Dosya / Satır Hedefleri (sıralı; her adım test-önce, sonunda `go test ./...` + `-seeds=200` yeşil, ayrı commit)
1. - [ ] **Depo imzası**: K26 `storage/storage.go:8-19`, `storage/storagetest` (snap=nil yolları), `sim/disk.go:22-75`, `sim/shadow.go:11-19`, `sim/sim.go:374`, boltstore uyarlaması. Hash DEĞİŞMEZ. Risk: imza kırılması tüm çağrı noktaları → derleyici listeler.
2. - [ ] **storagetest snapshot**: Save(snap) eşleşen/eşleşmeyen önek, eski snap hata, eşit no-op, Commit<snap.Index hata, snap+ents tek çağrı, ents boşluğu snap'e göre; memDisk ofsetli `entries/chain` + `baseChain`=snap.Data özeti. Test: `storagetest.Run` memDisk'te.
3. - [ ] **boltstore snap** (K27): `TestSnapSaveAtomicOnError`, `TestLoadH4FileNoSnapBucket`, `TestCorruptSnapMetaRejected`, Close/yeniden aç. Risk: büyük Data tek tx (sim'de 16 bayt).
4. - [ ] **Çekirdek ofset refaktörü** (K23) `raft/log.go:7-47`, `raft/raft.go:75-111`, `raft/replication.go:72-84,122-126`, `raft/election.go:63-66`: davranış aynı. Test: `raft/log_test.go` ofsetli tablo (snap.Index=5 elle kurulu); altın hash aynı (`sim/sim_test.go:463`).
5. - [ ] **Compact + Ready.Snapshot** (K22) `raft/node.go:25-50`, `raft/snapshot.go`: `TestCompactRange`, `TestReadySnapshotUntilAdvance`, `TestCommittedAfterSnapshotIndex`, stale Ready panic korunur.
6. - [ ] **Snapshot'tan başlatma** (K28) `raft/node.go:54-124`: doğrulama tablo testi + K11 yeniden oynatma snap.Index+1'den.
7. - [ ] **InstallSnapshot** (K24/K25): `TestLeaderSendsSnapWhenCompacted`, `TestFollowerInstallDiscard/RetainSuffix`, `TestStaleAndDupSnapIgnored`, `TestLowTermSnapRejected`, `TestConflictRewindStopsAtSnapshot`, `TestAppBelowSnapIndexAcksCommit`, `TestMalformedSnapIgnored`.
8. - [ ] **Sim entegrasyonu**: durum makinesi özeti (V1), `sim/config.go:51-60` `Snapshot`/`Bugs`/`SafetyOnly` + Validate, drain sırası `sim/sim.go:346-424`, revive, `KindSnapshot`; mid-drain "kalıcı kısım" Snapshot'ı da sayar (`sim/sim.go:362`). Test: `TestSnapshotOffHashUnchanged`, `TestSnapDeterministic`, `TestReviveFromSnapshot`.
9. - [ ] **Invariant uyarlaması + I11-I13** `sim/invariants.go:102-222`: disk erişimi `d.entry(i)/d.lastIndex()`; kırpılmış indeks LogMatching'de atlanır (I11 kapsar), LeaderCompleteness'te I11'e dayanır; I10 `d.lastIndex()`. Mutasyon testleri: elle bozuk snapshot → I11, geri giden snap → I12, Commit<snap → I13.
10. - [ ] **SnapChaos koşuları**: `runLogSafety` (`sim/chaos_test.go:194-222`) + `TestSnapChaosSeeds` (tohum başına ≥1 InstallSnapshot sayacı), PersistCrash 5000 (H4 devri). Bulunan tohum → `sim/regress_test.go`.
11. - [ ] **Bug bayrakları** (K30, tablo): `raft/bugs.go` + 5 kod noktası; her biri için çekirdek birim testi (açık → yanlış davranış, kapalı → doğru) + `TestBugsZeroHashUnchanged`.
12. - [ ] **Hunt**: `sim/hunt.go` + `cmd/raftsim/main.go:18-76` `-hunt/-bug/-safety-only` (`-bug` bilinmeyen ad → çıkış 2); `TestHuntFindsAll` (`-short` atlar), `bugSeeds` regresyonu; tabloyu README'ye.
13. - [ ] **Gecelik CI** `.github/workflows/nightly.yml` (aşağıda) + `TestNightly` (`-nightly` yoksa atlar; `-seed-from` bayrağı `sim/sim_test.go:15` yanına). Süre ölçümü 200 tohumla (V3).
14. - [ ] **Belgeler**: PROJE.md K21-K30 satırı + devir, README "Hafta 5" (hunt tablosu, SnapChaos p50/p99, gecelik süre), CI 500 tohum SnapChaos'u kapsar.

## Gecelik CI
`on: schedule: cron '17 1 * * *'` (UTC) + `workflow_dispatch` (input `seeds`, yalnız `^[0-9]{1,5}$`, env ile geçirilir, shell'e doğrudan gömülmez). `permissions: contents: read`; issue işi ayrı job, yalnız `issues: write`. Matrix `shard: [0,1,2,3]` → `go test ./sim -run TestNightly -nightly -seed-from=$((shard*2500+1)) -seeds=2500 -timeout 150m`; yapılandırmalar Chaos, Figure8, PersistCrash, SnapChaos. İhlalde test durmaz (ilk 20 kayıt), `$NIGHTLY_OUT/` altına `fail.txt` (config, tohum, invariant) + ilk ihlalin iz JSONL'i yazar; `if: failure()` → upload-artifact (sürüm adım 13'te doğrulanır, varsayım) 14 gün; ayrı job `gh issue create` başlık `nightly: ihlal <tarih>` (aynı gün açık issue varsa yorum). Ayrıca `raftsim -hunt 10000 -bug all` → `$GITHUB_STEP_SUMMARY` (tablo kayması = gerileme sinyali, başarısızlık değil).

## Uç Durumlar / yarış / çökme (girdi → beklenen)
- Compact(index ≤ snap.Index) → ErrCompacted; index > applied veya > stabled → ErrUnavailable; aynı Ready'de Snapshot + Entries → Entries hep > snap.Index.
- Snapshot yazımı sırasında çökme: mid=save → disk eski snapshot/tam log, lider yeniden MsgSnap yollar; mid=send → kalıcı ama yanıt gitmedi → tekrar gelen MsgSnap eski yolu: `AppResp{Index: commit}`.
- Geride kalan takipçi (next-1 < snap.Index) → MsgSnap; yanıt kaybı → kalp atışında yeniden; bölünmüş takipçi iyileşince önce reddedilen MsgApp → geri sarma snap sınırında → MsgSnap.
- Eski/çift/gecikmiş MsgSnap (Index ≤ commit veya ≤ kendi snapshot) → kurulum yok, commit geri gitmez; düşük term'li MsgSnap → red AppResp.
- Snapshot eşleşen girdiye denk → sonek korunur, commit=snap.Index; eşleşmeyen → log boş, `lastLog=(snap.Term, snap.Index)` oy karşılaştırmasında kullanılır.
- Snapshot sonrası conflict-term: takipçi ipucu ≤ snap.Index olabilir → lider MsgSnap'e düşer; `term(i<snap.Index)=0` döngüyü erken bitirir, panic yok (indeks taşması testleri).
- Lider değişimi sırasında snapshot: eski liderin MsgSnap'i yeni term'de reddedilir; lider kendi Compact'ı kalıcılaşmadan follower olursa Ready.Snapshot yine yazılır; yeni lider snapshot'sız takipçiye MsgApp ile devam eder.
- MsgApp `m.Index < snap.Index` → başarı Index=commit, girdiler yok sayılır. H4 bolt dosyası (snap kovası yok) → boş snapshot.

## Bileşen Hiyerarşisi / Veri Akışı
`Node.Compact` (sim drain, K21) → `n.snap` → `Ready{Snapshot,HardState,Entries,Messages,Committed}` → sim drain: [mid 0] → I12 ön denetim → `memDisk.Save(hs,snap,ents)` (tek tx) → afterSave (I4,I6,I7,I11,I13) → [mid 1] → I10 → send(ID) [mid 2] → sm.install(snap) → apply Committed (I8, özet) → Advance. Lider `sendAppend` → MsgSnap → takipçi `handleSnapshot` → Ready.Snapshot. Revive: `Load()` → `raft.Config{HardState, Snapshot, Entries}`. `Bugs`: sim.Config → raft.Config → 5 nokta. Hunt: raftsim → sim.Hunt → Run.

## Invariant'lar
I1-I10 aynen (ofsetli disk erişimiyle) + **I11 SnapshotConsistency**: kalıcı snapshot (Index, Term) = `committed[Index-1].term` ve Data özeti = küresel commit zinciri[Index]. **I12 SnapshotMonotonic**: düğümün disk snapshot indeksi enkarnasyonlar arası azalmaz (Save ÖNCESİ denetlenir; yoksa depo hatası sim hatası olurdu). **I13 CompactedPrefixCommitted**: `snap.Index ≤ disk Commit` ve kırpılmış önek commit kayıtlarıyla çelişmez; durum makinesi kurulumu `lastApply`'ı geri almaz (I8 uzantısı).

## Riskler / Kapsam dışı
R1 Ofset refaktörü (adım 4) sessiz off-by-one → altın hash + ofsetli tablo testleri önce. R2 Bug tespit oranı düşük olabilir (`stale-snapshot` güvenlikte) → tabloda "—" kabul, Every/hata oranı ayarı yapılmaz (tabloyu "kandırmamak"). R3 Gecelik süre/GitHub 6 sa sınırı → 4 parça, ölçüm adım 13. R4 Store imza değişikliği bolt dosya formatını büyütür → H4 dosya uyumu testi. R5 Bug bayrakları üretim yolunda → sıfır değer testi + raftd (H7) bayrağı açamaz. R6 İyimser next (probe yok) MsgSnap tekrarlarını artırır → sayaç README'ye.
Kapsam dışı: joint consensus/üyelik değişimi, parçalı (offset/done) snapshot, snapshot akışı/sıkıştırma, lider tarafı snapshot'ı arka planda alma, KV durum makinesi (H6), görüntüleyici değişikliği (bilinmeyen kind nokta olarak çizilir — varsayım), Pre-Vote/ReadIndex.

## Tehdit Modeli (STRIDE — yeni: MsgSnap girdisi, bolt `snap` kovası, CI issue yetkisi)
S MsgSnap kimliği Step'teki peer denetimiyle aynı (kimlik doğrulama H7). T bozuk snap meta/MsgSnap → doğrula, yok say/hata, panic yok. R KindSnapshot + KindKill notu; nightly artifact iz taşır. I ize Data yazılmaz; issue gövdesine yalnız tohum/invariant. D Data uzunluk sınırı Load'da; nightly timeout + parça. E workflow_dispatch girdisi regex + env; issue yazma yetkisi yalnız ayrı job'da, `persist-credentials: false`.

## Kabul Kriterleri / Bitti tanımı
- [ ] `go test ./...`, `-race` (CI), `go vet`, gofmt yeşil; `-seeds=200` gate süresi ölçülü (<60 sn).
- [ ] `go test ./sim -run 'SnapChaos|PersistCrash|Figure8|LogSafety' -seeds=1000` 0 ihlal; PersistCrash 5000 temiz; tohum başına ≥1 InstallSnapshot.
- [ ] storagetest memDisk + boltstore'da snapshot testleriyle yeşil; H4 bolt dosyası açılır.
- [ ] Altın hash adım 1-11 değişmez (`Every=0, Bugs=0`); `raft/imports_test.go` yeşil.
- [ ] `raftsim -hunt 10000 -bug all` tablosu README'de; `bugSeeds` regresyonu yeşil; gecelik iş elle (`workflow_dispatch`, 200 tohum) bir kez yeşil + bir kez bilerek bayraklı kırmızı (artifact/issue görüldü). PROJE.md güncel; PR → main.

## H5 bulguları
**Hunt tablosu** (`raftsim -hunt 2000 -bug all`, ~130 sn, gerçek çıktı):

| bayrak | config | ilk tohum | invariant | t(ms) | güvenlik config | güvenlik tohum | güvenlik invariant | hata |
|---|---|---|---|---|---|---|---|---|
| commit-old-term | — | — | — | — | — | — | — | — |
| vote-not-persisted | SnapChaos | 1 | PersistBeforeSend | 140 | — | — | — | — |
| vote-no-uptodate | SnapChaos | 1 | LeaderCompleteness | 7052 | SnapChaos | 1 | LeaderCompleteness | — |
| stale-snapshot | SnapChaos | 1 | CommitMonotonic | 945 | SnapChaos | 1 | SnapshotConsistency | — |
| snap-index-shift | SnapChaos | 1 | PersistBeforeSend | 936 | — | — | — | — |

SnapChaos (1000 tohum): 0 ihlal, commit gecikmesi p50/p99 = 22/253 ms, ~14606 InstallSnapshot.

**`commit-old-term` = eşdeğer mutant (sim'de erişilemez).** K7 (lider no-op) + "ack = ekleme sonu" birlikte: `becomeLeader` next'i no-op'tan önceki lastIndex+1'e kurar, no-op aynı MsgApp'te gider, takipçi ack'i ≥ no-op indeksi olur. Bayrak yalnız "eski girdi çoğunlukta, no-op değil" durumunda fark yaratır; bu durum normal akışta oluşmaz. Kanıt: çekirdekte `TestBugCommitOldTerm` + `TestFigure8/d` (`raft/harness_test.go:243`, elle enjekte MsgAppResp). Sim'de 2000×3 config ve 300'lük deneylerde 0 ihlal; no-op atlanırsa eski-term commit 300 tohumda 1433 kez oluşur ama makale senaryosu rastgele hatalarla oluşmaz, yönlendirilmiş takvim gerekir. Tabloda "—" kalır; parametre (Every/hata oranı) ayarlanmadı (R2).
**H6+ backlog** (seçenek 2): bayrak no-op'u atlasın + sim "kuyruğu kes" takvimi, ~60 satır.
