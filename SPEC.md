# SPEC.md — Aktif Görev: 3. Hafta · Log çoğaltma (3B) + Şekil 8 · etiket `v0.2-kayit`
Dal `feat/hafta3-kayit`; H2 birleşti (`v0.1-secim`). Bağlam: `PROJE.md`. Okuma: makale §5.3, §5.4.2, Şekil 7-8; Student's Guide (çoğaltma).
Kaynak (`plan_03_raft.pdf`): s.6 "3. Hafta", s.4 kilometre taşı 3B satırı, Ek B s.9 klasör, Ek C s.10 CI/etiket. **Bu oturumda PDF açılamadı (pdftoppm yok); sayfa eşlemesi H2 SPEC'inden, metin doğrulanmadı (V1).**

## Hedef
AppendEntries (prevLog denetimi, çelişen sonek silme, nextIndex/matchIndex), yalnızca kendi term'indeki girdiyle commit (§5.4.2), gerçek `Propose`, Committed'ın Ready'de bir kez ve sırayla çıkması. Sim'de rastgele Propose iş yükü + her adımda log invariant'ları. Şekil 8 birebir test. Kanıt: 5 düğüm, Chaos + iş yükü, 1000 tohum, 0 ihlal.

## Varsayımlar (V) ve kararlar (K) — H2'nin K1-K5'i aynen geçerli
- V1 Plan doğrulandı (s.4: "Log eşleşmesi ve lider bütünlüğü invariant'ları 1000 tohumda temiz"; s.6 kanıt: "Bölünme + lider ölümü senaryosunda 1000 tohum temiz; Şekil 8 senaryosu test olarak var").
- V2 Sim sabitleri (tık 10 ms, ET=10, HT=1) değişmez; süre bütçesi aşılırsa yalnız HT=2 (H2 V5).
- K7 **No-op girdisi VAR**: `becomeLeader` `Entry{Term, Index: last+1, Data: nil}` ekler. Gerekçe: §5.4.2 nedeniyle no-op yoksa iş yükü durunca önceki term girdileri hiç commit olmaz (canlılık testleri, H6 KV, H7 ReadIndex buna dayanır). Sonuç: `Propose` boş/nil komutu reddeder `(0,0,false)`; KV boş Data'yı atlar.
- K8 **Kalp atışı = MsgApp** (birleştirildi): lider her HT'de her peer'e `MsgApp{Index: next-1, LogTerm, Entries: log[next..] (≤64), Commit}` yollar; follower her geçerli MsgApp'a `MsgAppResp` döner (K6 "yanıt yok" kalkar). Gerekçe: kayıp/kopya altında tek tekrar yolu, ayrı heartbeat→resp→resend mantığı yok. Bedel: mesaj ×2 (R2). `MsgHeartbeat` işleyicisi H2 testleri için kalır; lider artık üretmez.
- K9 Hızlı geri sarma conflict term ipucuyla (plan s.6 "Hızlı geri sarma (conflict term ipucu)" — KAPSAM İÇİ): redde follower `RejectHint` (=çakışan term'in ilk indeksi; log kısaysa lastIndex+1) ve `LogTerm` (=prev'deki çakışan term; log kısaysa 0) döner. Lider: `LogTerm` kendi logunda varsa `next = o term'in son indeksi+1`, yoksa `next = RejectHint`; her durumda `max(match+1, …)` ve `≤ next-1`. Redde hemen yeniden gönder; başarıda sonraki tıkı bekle. Test: `TestFastBacktrackConflictTerm` (follower'da uzun eski-term soneki → tek turda atlama), `TestFastBacktrackShortLog`, `TestFastBacktrackNeverBelowMatch`.
- K10 Tek log: `log []Entry` + `stabled, applied` indeksleri (`unstable/committed` kalkar). Ready: `Entries=log[stabled:]`, `Committed=log[applied:commit]`, HardState Commit dahil. Advance: girdi terimi hâlâ eşleşiyorsa `stabled` ilerler; kesme `stabled=min(stabled,i-1)`.
- K11 Yeniden başlatma: `applied=0`, ilk Ready `Committed=1..Commit`'i yeniden oynatır (sim durum makinesi uçucu; H5 snapshot değiştirir). `TestRestoreDoesNotReemit` bilinçli güncellenir: Entries/HardState yok, Committed var.
- K12 Ağ girdisi panic etmez (K5): bozuk MsgApp (ardışık olmayan indeks, term>m.Term) ve commit edilmiş girdiyi kesecek MsgApp yanıtsız yok sayılır; sim invariant'ı yakalar.

## Dosya / Satır Hedefleri (sıralı; her adım sonunda `go test ./raft ./sim` yeşil)
1. - [x] `raft/log.go` (yeni: `term(i)`, `lastIndex`, `matchTerm`, `truncateAppend`); `raft/raft.go:13-15` alanlar (K10), `raft/raft.go:66-96` Ready/Advance; `raft/election.go:71-77` lastLog; `raft/raftpb/raftpb.go:70-75` `RejectHint`. Test: `TestLogTermBounds`, `TestReadyEntriesFromStabled`, `TestAdvanceAfterTruncateKeepsUnstable`, `TestRestoreReplaysCommitted` (`raft/node_test.go:197-205` yerine). Risk: K4 gen denetimi korunmalı.
2. - [x] `raft/replication.go` (yeni): `becomeLeader` (`raft/election.go:62-68`) next/match `[]uint64` peer indeksli + no-op; `Propose` (`raft/raft.go:66`, Data kopyalanır). Test: `TestProposeNotLeader` (`raft/node_test.go:184-195` güncel), `TestProposeEmptyRejected`, `TestLeaderAppendsNoop`, `TestSingleNodeProposeCommits`, `TestProposeCopiesData`.
3. - [x] `bcastAppend` `raft/election.go:125-140`'ın yerine (K8). Test: `TestLeaderHeartbeatsEveryHeartbeatTick` (`raft/node_test.go:528`, MsgApp bekler), `TestAppBatchCapped64`.
4. - [ ] `handleAppend`: `raft/raft.go:39-54` dağıtım + eski term MsgApp'a red (kendi Term'i). Test: `TestAppRejectsPrevMismatch`, `TestAppTruncatesConflict`, `TestAppStaleShorterNoTruncate`, `TestAppDuplicateIdempotent`, `TestAppNeverTruncatesCommitted`, `TestAppMalformedIgnored`, `TestFollowerCommitMinLeaderCommitLastNew`, `TestCandidateStepsDownOnSameTermApp`, `TestStaleAppGetsRejectResp`; `TestUnknownTypesIgnored` (`raft/node_test.go:624`) listesinden MsgApp çıkar.
5. - [ ] `handleAppendResp` + `maybeCommit` (match kopyası sıralanır, çoğunluk indeksi, `term(N)==Term` şartı). Test: `TestAppRespMatchMonotonicReordered`, `TestRejectBacktracksWithHint`, `TestStaleRejectIgnored`, `TestCommitRequiresCurrentTerm`, `TestCommitQuorumFourNodes`.
6. - [ ] `raft/harness_test.go` (yeni; `raft/node_test.go:646` `pump` map'li → sıralı id'li ağ, `cut/heal`, `crash/restart` sahte diskle). Test: `TestFigure8` (a→e iki dal: (d) idx2 term2 asla commit edilmez ve üzerine yazılır; (e) no-op çoğunlukta → 2-3 commit, S5 seçilemez), `TestMinorityLeaderProposeNeverCommits`, `TestLogsConvergeAfterHeal`.
7. - [ ] `sim/invariants.go:30-66` + `sim/disk.go:11-29` (girdi başına FNV-64a zincir hash'i): LogMatching, StateMachineSafety, LeaderCompleteness, CommitMonotonic, ApplyOrder, LeadConsistency. Kanca: `sim/sim.go:341-343` (apply), `sim/sim.go:326` Save sonrası, `sim/sim.go:390` observe. Test: her biri için `Test<Ad>Detects` (fakeNode/elle disk).
8. - [ ] İş yükü: `sim/config.go:39-48` `Workload{ProposeMeanMs, UntilMs}` + Validate (`sim/config.go:63-91`); `sim/sim.go:20-23` `workStream`, `handle` (`sim/sim.go:256-289`) `evPropose`; `sim/trace.go:14-27` `KindPropose`. Hedef: rastgele canlı düğüm, lider değilse `Status.Lead`'e bir kez yönlen; Data `p<sayaç>`. Default 50 ms, Chaos 20 ms. Test: `TestWorkloadDeterministic`, `TestWorkloadStreamIndependent`, `TestProposalsCommitNoFaults`, `TestConfigValidate` genişler.
9. - [ ] `sim/chaos_test.go`: `TestLogSafetyChaosSeeds`, `TestFigure8ChaosSeeds` (`Figure8Config`: crash 300 ms, down 50-500, part açık, iş yükü), `TestCommitAfterHeal`. `sim/sim_test.go:434` altın hash yenilenir (gerekçe PR'da). Bulunan tohumlar `sim/regress_test.go:7`.
10. - [ ] `.github/workflows/ci.yml:26-27` 500 tohum korunur (yeni testleri kapsar); PROJE.md K7-K12 + devir notu.

## Uç Durumlar (girdi → beklenen)
- prev > lastIndex → red, hint=lastIndex+1, LogTerm=0; prev term farklı → red, hint=o term'in ilk indeksi, LogTerm=o term (K9); lider next'i ≥match+1'e sarar. prev=0 → her zaman eşleşir.
- Çelişen sonek → ilk farklı term'den kes + ekle; aynı term'li kısa/eski MsgApp → kesme YOK. Kesim ≤commit → yok say (K12).
- Yinelenen/sıra bozuk MsgAppResp → `match=max`, `next=max(next,match+1)`; red yalnız `m.Index==next-1` ise işlenir.
- Başarı yanıtı `Index = m.Index+len(Entries)` (follower lastIndex DEĞİL: doğrulanmamış kuyruk sayılmaz).
- Follower commit = `min(m.Commit, m.Index+len(Entries))`, asla azalmaz. Lider eski term girdisini sayarak commit etmez (Şekil 8).
- Lider değil / boş komut Propose → `(0,0,false)`, Ready boş. Azınlıktaki lider: Propose ok ama commit yok; yeni lider gelince kesilir.
- Çökme/diriliş: memDisk entries+HardState korunur; Committed yeniden oynar (K11), ApplyOrder enkarnasyon başına sıfırlanır.
- Taşma: indeks/term uint64; `m.Index+len` yalnız `m.Index≤lastIndex` sonrası hesaplanır. Data paylaşımı: Propose kopyalar, kimse mutasyon yapmaz.

## Bileşen Hiyerarşisi / Veri Akışı
`evPropose` → `Propose` → `drain`: Ready{HardState(Commit), Entries} → `memDisk.Save` (+zincir hash, LogMatching) → Messages → Committed (`apply`, SMSafety/ApplyOrder) → Advance. Lider: Tick → `bcastAppend`; `MsgAppResp` → match/next → `maybeCommit`. Follower: `MsgApp` → `handleAppend` → `MsgAppResp`. RNG akışları: fault, net, part, loss, spike, raft, **work** — birbirinden bağımsız.

## Invariant'lar (sim, her Step/Tick/drain)
I1 ElectionSafety, I2 TermMonotonic, I3 VoteOnce (H2) · I4 LogMatching: (index, term) aynı → zincir hash aynı · I5 LeaderCompleteness: yeni lider T, `committedAt<T` her girdiyi aynı term'le içerir · I6 StateMachineSafety: indeks başına tek (term, Data hash) · I7 CommitMonotonic (diskteki Commit, enkarnasyonlar arası) · I8 ApplyOrder (art arda, bir kez) · I9 LeadConsistency (follower Lead = o term'in kayıtlı lideri).

## Riskler / Kapsam dışı
R1 Altın hash ve H2 heartbeat testleri değişir (bilinçli, test silinmez). R2 MsgApp+resp trafiği ×2 → `-seeds=200` <60 sn tehlikede; ölç, aşarsa HT=2. R3 I5 için `committedAt` liderin Commit'i ilk aştığı term'dir; yanlış tanım sahte ihlal üretir. R4 Map/float yok; match sıralaması kopya üstünde.
Kapsam dışı: snapshot/sıkıştırma (H5), bbolt ve yazma kaybı (H4), inflight akış kontrolü, CheckQuorum/Pre-Vote/ReadIndex, üyelik, KV (H6).

## Tehdit Modeli (STRIDE — Step'e girdili MsgApp)
S kimlik yok (Bizans kapsam dışı). T bozuk/ardışık olmayan Entries yok sayılır. R iz: propose/apply olayları. I ize Data yazılmaz (yalnız indeks/term). D toplu ≤64 girdi, panic yok (K12). E değişmez.

## Kabul Kriterleri / Bitti tanımı
- [ ] Tüm testler yeşil: `go test ./...`, `go test -race ./...` (WSL2/CI); `-seeds=200` <60 sn.
- [ ] `go test ./sim -run 'LogSafety|Figure8' -seeds=1000` → 0 ihlal; `TestFigure8` yeşil; commit gecikmesi p50/p99 README "Hafta 3".
- [ ] Determinizm: aynı tohum iki koşu aynı hash; yeni altın hash gerekçeli; `raft/imports_test.go` yeşil.
- [ ] CI yeşil → PR birleşti → `main`'de etiket `v0.2-kayit`; PROJE.md güncel.
