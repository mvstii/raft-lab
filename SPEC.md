# SPEC.md — Aktif Görev: 2. Hafta · Lider seçimi (3A) + hata menüsü · etiket `v0.1-secim`

Dal: `feat/hafta2-secim`. H1 tamamlandı (git geçmişi, PR #1/#2). Genel bağlam: `PROJE.md`.
Kaynak (`plan_03_raft.pdf`): s.6 "2. Hafta — Lider seçimi (3A)" (yapılacaklar + hafta sonu kanıtı);
s.4 kilometre taşı "Seçim (3A): 5 düğüm, rastgele ölüm/bölünme altında 1000 tohum; her term'de en fazla 1 lider"
ve "Kendini nasıl denetlersin?"; s.3 kapsam (12 maddelik hata menüsü + 4 invariant); s.2 demo hata menüsü
(düğüm öldür, ağ bölünmesi, gecikme 0-200 ms); Ek B s.9 klasör (`raft/election.go`, `sim/faults.go`,
`sim/invariants.go`, `raftsim -faults`); Ek C s.10 (CI 500 tohum, etiket `v0.1-secim`). Okuma: makale §5.2, §5.4.1; Gjengset Student's Guide (seçim).

## Hedef
Rastgele seçim zaman aşımı + RequestVote + oy kuralları + kalp atışı (çekirdek, I/O'suz); simülatörde
4'lü hata menüsü (öldür, böl, geciktir, düşür; + kopyala) ve her adımda Election Safety denetimi.
Kanıt: 5 düğüm, 1000 tohum, 0 ihlal; ortalama seçim/failover süresi simülasyonda <1 sn.

## Varsayımlar (V) ve tasarım kararları (K)
- V1 "Kalp atışı (boş AppendEntries)" → H2'de `MsgHeartbeat`/`MsgHeartbeatResp` (raftpb'de var). `MsgApp` H3'te prevLog denetimiyle gelir; H2'de boş MsgApp'ın tutarlılık kontrolü olmadan anlamı yok.
- V2 "Gecikme 0-200 ms" → `MinDelayMs ≥ 1` kalır (H1 Validate); 200 ms'ye kadar gecikme yalnız olasılıklı "sıçrama" olarak verilir. Sabit 100-200 ms gecikme seçim zaman aşımıyla (100-200 ms) eşitlenip canlılığı öldürür.
- V3 Plan "12 maddelik menü"yü listelemiyor; H2 alt kümesi: kill (H1), partition, delay-spike, drop, dup. Yeniden sıralama ayrı hata değil: her mesajın bağımsız gecikmesi zaten sırayı bozar (test ile kanıtlanır). Disk yazma kaybı H4.
- K1 Rastgelelik çekirdeğe enjekte: `Config.Rand interface{ Uint64N(uint64) uint64 }` (H1 kararı); `nil` → `NewNode` hatası (sessiz sabit zaman aşımı = sonsuz bölünmüş oy). Zaman aşımı `ElectionTick + Rand.Uint64N(ElectionTick)` ∈ [ET, 2ET-1] tık; her follower/candidate geçişinde ve oy verince yeniden çekilir. Sim her enkarnasyona ayrı PCG: `rand.NewPCG(seed, raftStream + id<<32 + gen)` → tohumdan deterministik, fault/net akışlarından bağımsız.
- K2 §5.4.1 log güncelliği H2'de YERİNDE: MsgVote `LogTerm/Index` = son girdinin term/indeksi; oy ancak `(m.LogTerm > myLastTerm) || (eşit && m.Index ≥ myLastIndex)` ise. Gerekçe: maliyeti sıfır, `Config.Entries` restore ile şimdiden test edilebilir, H3'te unutulması Lider Bütünlüğü'nü sessizce bozar.
- K3 Gözlem için sözleşmeye `Status() Status` eklenir (yan etkisiz; `Status{ID, Term, Vote, Lead uint64; State StateType}`, `StateFollower/Candidate/Leader` + `String()`). Mesaj izinden lider çıkarımı tek düğümde (mesaj yok) ve ölü liderde yanılır. Plan "sözleşmeyi değiştirirsen önce testleri" der → önce testler, PROJE.md'ye karar satırı.
- K4 R3: `Ready`'ye dışa kapalı `gen uint64` alanı; `node.advGen` 1'den başlar, her Advance'te artar. `Advance(r)`: `r.gen != advGen` → panic (çift Advance, Ready'siz/sıfır Ready, eski Ready). Herkese açık API değişmez.
- K5 Ağdan gelen girdi çekirdeği panic ettirmez (aynı term'de ikinci liderin kalp atışı dahil): yok sayılır, sim invariant'ı yakalar. Panic yalnız sürücü sözleşme ihlalinde (Advance).
- K6 Lider H2'de: no-op girdisi YOK, `Propose` hâlâ `(0,0,false)`, CheckQuorum/lease/Pre-Vote YOK (PROJE kuralı). Geçerli kalp atışına yanıt verilmez (yalnız eski term'e red); bu iz gürültüsünü yarıya indirir, eski lider yüksek term'i başka mesajla öğrenir.
- V4 Kalıcılık: bbolt H4'te; ama sim `memDisk` (H1) öldürmede korunur ve HardState (Term, Vote) Ready ile çıkar → dirilen düğüm aynı term'de ikinci kez oy veremez. "Diske yazmadan ölme" H4 hatası; H2'de drain atomik olduğu için oluşamaz.
- V5 Sim sabitleri değişmez: tık 10 ms, `electionTick=10`, `heartbeatTick=1` (`sim/sim.go:16-23`). Süre bütçesi (`-seeds=200` < 60 sn) aşılırsa yalnız `heartbeatTick=2` denenir, PR'da gerekçe.

## Dosya / Satır Hedefleri (işaretlenebilir, sıralı; her adım sonunda `go test ./raft ./sim` yeşil)
1. - [x] `raft/raft.go:40-66` `Ready`/`Advance` + `raft/node.go:35-41` gizli `gen` (K4). Test: `TestAdvanceTwicePanics`, `TestAdvanceWithoutReadyPanics`, `TestAdvanceOlderReadyOfSameGenOK`; mevcut `TestAdvanceStaleReadyPanics` korunur. Risk: DeepEqual testleri aynı gen'de eşit kalır.
2. - [x] `raft/node.go:25-31` Node'a `Status()`; `raft/node.go:51-57` `Config.Rand`; `raft/node.go:84-89` doğrulama (Rand nil → hata). `raft/node_test.go:11-13` `baseConfig` sabit Rand ile. Test: `TestNewNodeRequiresRand`, `TestStatusFreshFollower`. Risk: `sim/sim_test.go:302-326` `fakeNode`'a `Status()` eklenmeli.
3. - [x] `raft/election.go` (yeni): `tickElection`, `resetElectionTimer`, `becomeFollower(term, lead)`; `raft/raft.go:35` Tick yönlendirir. Test: `TestElectionTimeoutRange` (Rand=k → tam ET+k. tıkta aday), `TestTickBelowTimeoutNoReady` (`raft/node_test.go:174` `TestTickNoReady` bununla değişir: 1000 tık artık seçim başlatır).
4. - [x] `election.go` `campaign`/`becomeCandidate`: Term++, Vote=self, sıralı peer'lere MsgVote{LogTerm, Index}; tek düğümde anında lider. Test: `TestCampaignReadyHasVoteAndMessages` (HardState{T:1,V:1} + 2 MsgVote aynı Ready'de), `TestSingleNodeBecomesLeader`.
5. - [x] `raft/raft.go:18-33` Step: §5.1 kuralı `becomeFollower`'a taşınır; tip dağıtımı. `election.go` `handleVote` (K2). Test: `TestVoteGrantOncePerTerm`, `TestVoteIdempotentSameCandidate`, `TestVoteRejectsStaleLog` (tablo: term↓, eşit term index↓, boş log), `TestGrantResetsTimer`, `TestLowerTermVoteRejectedWithOwnTerm`.
6. - [x] `handleVoteResp` + `becomeLeader`: `votes []int8` peer indeksli (map yok), çoğunluk `len(peers)/2+1`. Test: `TestCandidateWinsWithQuorum`, `TestDuplicateVoteRespCountedOnce`, `TestStaleTermVoteRespIgnored`, `TestRejectsDoNotElect`.
7. - [x] Kalp atışı: lider her `HeartbeatTick`'te + seçildiği anda yayın; `handleHeartbeat`. Test: `TestLeaderHeartbeatsEveryHeartbeatTick`, `TestHeartbeatResetsFollowerTimer`, `TestCandidateStepsDownOnSameTermHeartbeat`, `TestStaleHeartbeatGetsRejectResp`, `TestLeaderStepsDownOnHigherTerm`, `TestUnknownTypesIgnored` (MsgApp/MsgHup/MsgSnap: yalnız §5.1).
8. - [x] `sim/sim.go:129-139` `newIncarnation` Rand verir (K1); `sim/sim.go:228-271` Tick/Step sonrası `observe(id)`: Status değiştiyse `state` olayı (Term, Vote, Note `role=leader lead=3`) + invariant denetimi. `sim/trace.go:14-23` yeni Kind: `state`, `partition`, `heal`, `violation` (Event struct DEĞİŞMEZ → `TestEventExactBytes` aynı kalır).
9. - [x] `sim/invariants.go` (yeni): ElectionSafety (sıralı `[]termLeader`, ikili arama; ölü liderin kaydı silinmez), TermMonotonic (düğüm başına, enkarnasyonlar arası), VoteOnce (aynı term'de Vote≠0 iken değişmez). İhlal → `violation` olayı + `*InvariantError{Name, TMs, Detail}`; Run hata döner. Test: `TestElectionSafetyCheckerDetects` (fakeNode ile aynı term iki lider), `TestVoteOnceCheckerDetects`, `TestTermMonotonicDetects`.
10. - [x] `sim/faults.go` (yeni) + `sim/config.go:17-27,53-69`: `NetConfig{SpikePermille, SpikeMaxMs}`; `Faults{PartitionMeanMs, PartMinMs, PartMaxMs, DropPermille, DupPermille, UntilMs}`. Her hata kendi akışı (`partStream`, `lossStream`); kapalı hata akışından çekim yapılmaz. Bölünme: Perm ile karıştır, azınlık boyu [1, N/2], tek aktif bölünme, teslim anında denetlenir (`drop note=partition`). Test: `TestPartitionDropsCrossTraffic`, `TestDropAndDupDeterministic`, `TestFaultStreamsIndependent` (drop açık/kapalı → kill takvimi aynı), `TestReorderHappens`, `TestConfigValidate` genişler (permille 0..1000, Min≤Max, UntilMs ≤ Duration).
11. - [x] `sim/config.go:41-50` yanına `ChaosConfig(seed)`: 5 düğüm, MaxDown 2, tüm H2 hataları (crash 2000; part 3000 / 200-2000; drop 50‰; dup 20‰; spike 50‰ ≤200 ms). `sim/sim_test.go` testleri: `TestElectionSafetyChaosSeeds` (1..seeds), `TestLivenessNoFaults` (5 düğüm, her tohum ilk lider ≤3000 ms, ortalama ≤1000 ms), `TestLivenessAfterHeal` (UntilMs=6000, t=10000'de tüm canlılar aynı Term/Lead), `TestFailoverLatency` (lideri öldür → yeni lider süresi; ortalama <1000 ms, `t.Logf` ile p50/p99).
12. - [x] H1 testleri bilinçli güncelleme: `sim/sim_test.go:128-143` `TestLiveNodeGetsMessage` (deliver sayısı yerine t=1 MsgHeartbeat teslimi + Term ≥1), `sim/sim_test.go:98` `TestKilledNodeGetsNoMessage` gözden geçir; `sim/sim_test.go:411-422` `TestGoldenHashSeed1` yeni hash (gerekçe: seçim trafiği + `state` olayı; PR açıklamasında). Silme yok, yalnız iddia güncelleme.
13. - [x] `cmd/raftsim/main.go:20-23` `-faults` (virgüllü: `kill,part,delay,drop,dup`, `all`, `none`; varsayılan `kill` = DefaultConfig, CI determinizm adımı değişmez); bilinmeyen öğe → çıkış 2. Çıktı satırı `main.go:64` + ` leader_ms=N` (−1: yok); `TestRunOutputFormat` regex'i güncellenir. Test: `TestRunFaultsFlag`, `TestRunBadFlags` genişler.
14. - [x] `.github/workflows/ci.yml:26-27` sonrası: `go test ./sim -run 'Chaos|Liveness' -seeds=500`. `sim/regress_test.go:6` tabloya bulunan tohumlar (ChaosConfig ile koşar). PROJE.md: K3 sözleşme kararı + devir notu.

## Uç Durumlar (girdi → beklenen → test)
| Durum | Beklenen | Test |
|---|---|---|
| İki aday aynı tıkta zaman aşımı (bölünmüş oy) | Kimse çoğunluk alamaz; yeni çekilen zaman aşımıyla tekrar; tohum aynıysa iz aynı | `TestSplitVoteResolves` (fakeRand), `TestDeterminismSeeds` |
| Aynı term'de ikinci adaydan MsgVote | Red (Vote≠0, ≠From); HardState değişmez | `TestVoteGrantOncePerTerm` |
| Aynı adaydan MsgVote kopyası | Yine kabul (idempotent), sayım değişmez | `TestVoteIdempotentSameCandidate`, `TestDuplicateVoteRespCountedOnce` |
| Oy verip çöken + dirilen düğüm, aynı term'de yeni aday | Diskteki Vote korunur → red | `TestRestartKeepsVote` (sim) |
| `m.Term < Term` MsgVote / MsgHeartbeat | Red yanıtı kendi Term'iyle; durum aynı | `TestLowerTermVoteRejectedWithOwnTerm`, `TestStaleHeartbeatGetsRejectResp` |
| `m.Term < Term` yanıt (VoteResp/HeartbeatResp) | Yok sayılır | `TestStaleTermVoteRespIgnored` |
| `m.Term > Term` (her tip) | Follower, Term=m.Term, Vote=0, Lead=From yalnız heartbeat'te; zaman aşımı yeniden çekilir | `TestLeaderStepsDownOnHigherTerm`, mevcut `TestStepHigherTermClearsVote` |
| Aynı term'de adaya heartbeat | Follower, Lead=From, Term aynı, Vote korunur | `TestCandidateStepsDownOnSameTermHeartbeat` |
| Aynı term'de lidere başka liderden heartbeat | Yok say (K5); sim `ElectionSafety` ihlali raporlar | `TestElectionSafetyCheckerDetects` |
| Aday log'u eski (§5.4.1; boş log dahil) | Red; boş-boş karşılaştırmada kabul | `TestVoteRejectsStaleLog` |
| Geçerli heartbeat | `electionElapsed=0`; yanıt yok | `TestHeartbeatResetsFollowerTimer` |
| Tek düğümlü küme | İlk zaman aşımında lider, mesaj yok, HardState{T:1,V:1} | `TestSingleNodeBecomesLeader` |
| 2 düğüm, biri ölü/bölünmüş | Lider yok (çoğunluk 2); güvenlik bozulmaz | `TestElectionSafetyChaosSeeds` (Nodes=2 alt durumu) |
| Ağ bölünmesi 2-3 → iyileşme | Azınlık term şişirir (Pre-Vote yok), iyileşince yeniden seçim; sonunda tek lider | `TestLivenessAfterHeal` |
| Uçuştaki mesaj bölünme başlarken | Teslim anında taraf farklıysa `drop note=partition` | `TestPartitionDropsCrossTraffic` |
| Kopya / gecikme sıçraması / sıra bozulması | Kopyalar bağımsız gecikir; durum makinesi idempotent | `TestDropAndDupDeterministic`, `TestReorderHappens` |
| Ölü lider, aynı term'de yeni lider | Kayıt silinmediği için ihlal yakalanır | `TestElectionSafetyCheckerDetects` |
| `Advance` iki kez / `Advance(Ready{})` | panic `raft: Advance with stale Ready` | `TestAdvanceTwicePanics`, `TestAdvanceWithoutReadyPanics` |
| Lider `Propose` | `(0,0,false)` (H3) | `TestProposeNoLeader` güncel |
| Taşma | Term uint64; `electionElapsed` her resetle sıfır; liderin seçim sayacı işlemez; termLeader dilimi yalnız seçilen lider sayısı kadar | — |

## Bileşen Hiyerarşisi / Veri Akışı
`sim.handle(evTick)` → artan id ile `Tick()` → `observe(id)` (Status farkı → `state`; invariant'lar) → `drain(id)`: Ready → `disk.Save` (Term/Vote) → `persist` → her mesaj `send` + `faults.route` (drop? dup? gecikme+sıçrama) → `evDeliver` → teslimde bölünme/ölü denetimi → `Step` → `observe` → `drain`.
Çekirdek içi: `Step` → §5.1 (`becomeFollower`) → tip: `handleVote` | `handleVoteResp` | `handleHeartbeat` | yok say (`MsgHeartbeatResp` geçerliyse yok sayılır, K6). `Tick` → follower/aday: `tickElection` → `campaign`; lider: `tickHeartbeat`. Mesajlar sıralı peer döngüsüyle `msgs`'e eklenir.
RNG akışları: fault (kill, H1), net (gecikme, H1), part, loss, raft/düğüm/enkarnasyon — hepsi `seed`'den, birbirinden bağımsız.

## Invariant'lar
- I1 Election Safety (§5.2): her term'de en çok bir lider — her `Tick`/`Step` sonrası, tüm geçmiş üzerinden.
- I2 TermMonotonic: düğümün Term'i (ölüm/diriliş dahil) azalmaz. I3 VoteOnce: bir term'de Vote bir kez atanır.
- L1 Canlılık (yalnız ölçülen, güvenlik değil): hatasız 5 düğümde ilk lider ≤3000 ms (ortalama ≤1000); hatalar `UntilMs`'de durduktan ≤4000 ms sonra tek, herkesçe bilinen lider. Hatalar sürerken canlılık iddia edilmez (FLP); yalnız istatistik.

## Hata menüsü (H2)
| Hata | Plan | Parametre | Varsayılan (Chaos) |
|---|---|---|---|
| Düğüm öldür/dirilt | s.2, s.6 | CrashMeanMs, Down[Min,Max], MaxDown | 2000; 200-1500; (N-1)/2 |
| Ağ bölünmesi | s.2, s.6 | PartitionMeanMs, Part[Min,Max]Ms | 3000; 200-2000 |
| Gecikme (+sıçrama ≤200 ms) | s.2 | Min/MaxDelayMs, SpikePermille, SpikeMaxMs | 1-15; 50‰; 200 |
| Mesaj düşür | s.6 | DropPermille | 50‰ |
| Mesaj kopyala (+sıra bozma) | görev | DupPermille | 20‰ |
| Tümünü durdur | canlılık | UntilMs (0 = hiç) | 0 |

## Riskler
- R1 Golden hash ve H1 testleri kırılır (seçim trafiği). Bilinçli güncelleme; kırılan her testin gerekçesi PR'da, test silinmez.
- R2 Sözleşme değişikliği (`Status`, `Config.Rand`): H7 gRPC kabuğu ve sahte düğümler etkilenir; önce testler.
- R3 Determinizm kaçağı: oy sayımında map, `votes` için map range, sim'de map'li lider tablosu → sıralı dilim; float yok (permille tamsayı).
- R4 Canlılık testi kırılganlığı: nadir tohumda art arda bölünmüş oy sınırı aşabilir → sınır cömert (3000 ms), aşan tohum regress'e girer ve incelenir (ihlal değil).
- R5 Süre bütçesi: 5 düğüm × heartbeatTick=1 izi büyütür; `-seeds=200` <60 sn hedef (V5).

## Kapsam dışı
Log çoğaltma/MsgApp/commit (H3), no-op girdisi, Propose; Pre-Vote, CheckQuorum, lease, ReadIndex (MVP sonrası); bbolt ve "diske yazmadan ölme" (H4); iz görüntüleyici (H4); bug bayrakları ve gecelik 10k (H5); asimetrik/tek yönlü bölünme.

## Tehdit Modeli (STRIDE — yeni dış girdi: `-faults` bayrağı; ağ girdisi Step)
- S: yerel CLI, kimlik yok. T: iz değişirse hash tutmaz. R: stdout'ta seed+hash+leader_ms.
- I: ize yol/saat/host yazılmaz (H1 kuralı). D: permille/süre Validate'te sınırlı; Step hiçbir ağ girdisinde panic etmez (K5).
- E: yetki değişmez; Bizans girdisi kapsam dışı.

## Kabul Kriterleri / Bitti tanımı
- [ ] Yukarıdaki tüm testler yeşil: `go test ./...`; `go test -race ./...` (WSL2/CI).
- [ ] `go test ./raft ./sim -seeds=200` yeşil (commit öncesi; pre-commit kancası).
- [ ] Hafta sonu kanıtı: `go test ./sim -run Chaos -seeds=1000` → 0 ihlal; `TestFailoverLatency`/`TestLivenessNoFaults` ortalama <1 sn; değerler (p50/p99) README "Hafta 2" bölümüne + grafik (CSV/ASCII histogram).
- [ ] Determinizm: aynı tohum iki koşu → aynı hash (ChaosConfig dahil); `TestGoldenHashSeed1` yeni değer, gerekçe PR'da; `raft/imports_test.go` yeşil (çekirdekte math/rand yok).
- [ ] CI yeşil (gofmt, vet, race, 500 tohum, Chaos/Liveness 500 tohum, determinizm `cmp`).
- [ ] PR birleşti → `main`'de etiket `v0.1-secim`; PROJE.md tablo/karar/devir notu güncel; bulunan tohumlar `sim/regress_test.go`'da.
