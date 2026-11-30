# SPEC.md — Aktif Görev: 1. Hafta · İskelet ve sahte dünya (TEMEL)

Kaynak: `plan_03_raft.pdf` §6 Hafta 1 + Teknik Ek B/C. Genel bağlam: `PROJE.md`.

## Ön koşullar (Adım 0, 1-3. gün)
- [ ] Raft makalesi §5 okundu, RaftScope'ta lider ölümü izlendi.
- [x] Karar: repo GitHub açık (2026-11-30).
- [x] Karar: lisans MIT → `LICENSE` + `THIRD_PARTY.md` eklendi.
- [x] Karar: iz formatı JSONL.
- [x] Go 1.27.4 toolchain (go.mod ile otomatik indirildi; kurulu 1.27.0).

## Hedefler
1. [x] `go.mod`: `go 1.27` + `toolchain go1.27.4`; modül yolu `github.com/mvstii/raft-lab`.
2. [ ] Bağımlılıklar sabit: `go.etcd.io/bbolt@v1.5.0`, `github.com/anishathalye/porcupine@v1.3.1`.
3. [x] Klasör iskeleti: `raft/ sim/ kv/ transport/grpc/ cmd/raftd/ cmd/raftsim/ viewer/`.
4. [x] `.githooks/pre-commit`: gofmt + go vet + gitleaks (mevcut kancaya Go adımlarını ekle); `git config core.hooksPath .githooks`.
5. [x] CI (GitHub Actions, ubuntu-latest): `go test -race ./...` + 500 tohumluk kısa simülasyon her push'ta.
6. [x] `raft/node.go`: `Node` arayüzü (`Step`, `Tick`, `Propose`, `Ready`, `Advance`) ve `Ready` struct'ı — plandaki sözleşmeyle birebir.
7. [x] Boş Ready döngüsü: `for { r := n.Ready(); disk.Save(r); net.Send(r.Messages); kv.Apply(r.Committed); n.Advance(r) }`.
8. [x] `sim/`: tohumlu PCG (`math/rand/v2`), sahte saat (1 tık = 10 ms), mesaj kuyruğu, düğüm öldür/dirilt.
9. [x] JSONL iz yazıcı + iz hash'i (aynı tohum → aynı hash).
10. [x] Import denetim testi: `raft/` paketinde `time`, `net`, `os` import'u ve `go` ifadesi yok.
11. [x] `cmd/raftsim`: `-seed`, `-trace out.jsonl` bayrakları.

## Kabul ölçütü (hafta sonu kanıtı)
- `raftsim -seed 1` boş düğümlerle 10 sn simüle eder; iki koşunun iz hash'i aynı.
- `go test ./...` yeşil; import denetim testi geçiyor.

## Kurallar / riskler
- Çekirdek saat okumaz, ağa yazmaz, goroutine açmaz (projenin taşıyıcı kararı).
- Map gezinme sırası determinizmi bozar → sıralı dilim kullan.
- Mesajlar diske yazımdan SONRA gönderilir (Ready sırası).

## Uygulama planı (architect-planner)

### Hedef
Sözleşmedeki `Node`/`Ready` arayüzü + boş çekirdek + tek iş parçacıklı deterministik simülatör + JSONL iz/SHA-256 + `raftsim` CLI + kanca/CI. Seçim/çoğaltma YOK (H2-H3).

### Varsayımlar (ana ajan onaylasın)
- V1 Hedef 2 ertelenir: bbolt/porcupine 1. haftada import edilmez; `go.mod`'a eklenirse `go mod tidy` siler. `tools.go` hilesi YOK; sürümler `THIRD_PARTY.md`'de "planlandı" olarak sabit kalır; bbolt H4'te, porcupine H6'da `go get paket@sürüm` ile eklenir.
- V2 `raftpb` kalıcı olarak elle yazılmış saf Go tipleridir; protobuf gelince `.proto` + üretilmiş kod `transport/grpc/` içinde yaşar ve `raftpb`'ye dönüştürücü yazılır (üretilmiş proto mesajları değerle kopyalanamaz → `go vet copylocks`; sözleşme değer tipi kullanıyor). Alan adları/tipleri proto'ya birebir eşlenecek şekilde seçilir (uint64, int32 enum, []byte).
- V3 Boş çekirdekte tek "gerçek" kural: Step'te `m.Term > Term` → `Term=m.Term, Vote=0` (Raft §5.1, H2'de de kalır). Böylece Ready/Advance test edilebilir.
- V4 Düğüm kimlikleri `uint64`, 1..N; 0 = yok. Düğümler sim içinde dilimde (indeks id-1), map yok.
- V5 Go 1.27.0 kurulu; `toolchain go1.27.4` satırı GOTOOLCHAIN=auto ile 1.27.4'ü indirir (ağ gerekir). GOTOOLCHAIN=local ise 1.27.0 ile derlenir; hash sürüme bağlı olabileceği için CI ve yerel aynı toolchain'de olmalı.

### Dosya listesi (implementer birebir uygular)
| Dosya | İçerik |
|---|---|
| go.mod | `module github.com/mvstii/raft-lab` / `go 1.27` / `toolchain go1.27.4` (require yok) |
| raft/raftpb/raftpb.go | mesaj tipleri (aşağıda); import yalnız `strconv` |
| raft/raftpb/raftpb_test.go | String() ve IsEmptyHardState testleri |
| raft/doc.go | paket belgesi: I/O yok, goroutine-güvenli DEĞİL, çağıran seri çağırır |
| raft/node.go | tip takma adları, `Node`, `Ready`, `Ready.IsEmpty`, `Config`, `NewNode`, hata değişkenleri |
| raft/raft.go | `type node struct` (gerçekleme) |
| raft/node_test.go, raft/imports_test.go | birim + import denetimi |
| sim/config.go, queue.go, disk.go, trace.go, sim.go | simülatör |
| sim/sim_test.go, queue_test.go, trace_test.go, regress_test.go | testler |
| cmd/raftsim/main.go, main_test.go | CLI |
| kv/doc.go | `package kv` + "H6: KV durum makinesi" yorumu |
| transport/grpc/doc.go | `package grpc` + "H7" yorumu (google grpc ile çakışmaz; ileride alias) |
| cmd/raftd/main.go | `package main`; stderr'e "raftd: henüz yok (H7)", `os.Exit(2)`. doc.go olmaz: main paketinde `func main` yoksa `go build ./...` kırılır |
| viewer/.gitkeep | Go değil (tek HTML, H4) → doc.go anlamsız |

### Tipler ve imzalar
```go
// raft/raftpb
type MessageType int32
const (MsgNone MessageType = iota; MsgHup; MsgHeartbeat; MsgHeartbeatResp; MsgVote; MsgVoteResp; MsgApp; MsgAppResp; MsgSnap)
func (t MessageType) String() string // switch; bilinmeyen → "MessageType(" + strconv.Itoa + ")"
type Entry struct { Term, Index uint64; Data []byte }
type HardState struct { Term, Vote, Commit uint64 }
type SnapshotMetadata struct { Index, Term uint64 }
type Snapshot struct { Metadata SnapshotMetadata; Data []byte }
type Message struct { Type MessageType; From, To, Term, LogTerm, Index, Commit uint64; Entries []Entry; Reject bool }
func IsEmptyHardState(h HardState) bool // == HardState{} karşılaştırmasını tek yere toplar
// raft/node.go  (import pb "github.com/mvstii/raft-lab/raft/raftpb")
type Entry = pb.Entry; type HardState = pb.HardState; type Snapshot = pb.Snapshot
type Node interface { /* sözleşme birebir */ }; type Ready struct { /* sözleşme birebir */ }
func (r Ready) IsEmpty() bool
type Config struct { ID uint64; Peers []uint64; ElectionTick, HeartbeatTick int; HardState HardState; Entries []Entry }
func NewNode(c Config) (Node, error)
var ErrBadMessage, ErrWrongNode, ErrUnknownPeer = errors.New(...) // "raft: ..." önekli
```
- NewNode doğrular: ID≠0; Peers boş değil, tekrarsız, ID içinde; `HeartbeatTick>0 && ElectionTick>HeartbeatTick`; Vote 0 ya da peer; Entries indeksleri 1'den ardışık, terimler azalmaz ve ≤ HardState.Term; `Commit ≤ son indeks`. Peers kopyalanıp sıralanır.
- node durumu: `hs, prevHS HardState; msgs []pb.Message; unstable, committed []Entry; ticks uint64`. Restore: `prevHS = hs` (zaten diskte → yeniden yayılmaz).
- `Ready()` YAN ETKİSİZ: `HardState` yalnız `hs != prevHS` ise dolu, yoksa sıfır değer; dilimler yeni kopya (boşsa nil); Snapshot nil.
- `Advance(r)`: `r.HardState` doluysa `prevHS = r.HardState`; msgs/unstable/committed'dan `len(r.X)` kadar ÖN EK silinir; `len > bekleyen` veya beklenmeyen Snapshot → `panic("raft: Advance with stale Ready")`.
- `Step(m)`: `Type==MsgNone` → ErrBadMessage; `To≠ID` → ErrWrongNode; `From==0 || From==ID || From∉Peers` → ErrUnknownPeer; sonra V3 kuralı. Hata durumunda durum değişmez. `Tick()`: `ticks++`. `Propose`: her zaman `(0,0,false)` (lider yok).

### sim tasarımı
- `config.go`: `Config{Seed uint64; Nodes int; DurationMs int64; Net NetConfig; Faults Faults; NewNode func(raft.Config) (raft.Node, error)}`; `NetConfig{MinDelayMs, MaxDelayMs int64}` (vars. 1, 15); `Faults{CrashMeanMs, DownMinMs, DownMaxMs int64; MaxDown int}` (vars. 2000, 200, 1500, (N-1)/2; CrashMeanMs=0 → kapalı). H2'de alan eklenerek genişler (bölünme, kayıp, yeniden sıralama). `DefaultConfig(seed uint64) Config`, `(Config) Validate() error`: 1≤Nodes≤15; 1≤DurationMs≤86_400_000; 1≤Min≤Max≤60_000; 0≤DownMin≤DownMax; 0≤MaxDown<Nodes. NewNode nil → `raft.NewNode`.
- RNG: iki ayrı akış, `rand.New(rand.NewPCG(seed, 0x6661756c74))` (fault) ve `rand.New(rand.NewPCG(seed, 0x6e6574))` (net) — ağ çekimi değişse de hata takvimi kaymaz. Aralık çekimi `lo + r.Int64N(hi-lo+1)` (Validate sayesinde arg>0). float YOK.
- `queue.go`: `type event struct{ at int64; seq uint64; kind evKind; node uint64; msg pb.Message }`; `eventQueue []event` heap.Interface; `Less`: `at` sonra `seq` (artan, her push'ta `s.seq++`). evKind: evTick, evDeliver, evCrash, evRevive.
- `disk.go`: `memDisk{hs HardState; entries []Entry}`; `Save(r raft.Ready)`: hs doluysa yaz, Entries'i indeksle sondan kes-ekle (H3 için doğru semantik). Öldürmede KORUNUR (disk), düğüm nesnesi/KV/giden kuyruk SİLİNİR (bellek).
- `sim.go`: `New(cfg Config, trace io.Writer) (*Sim, error)`; `Kill(id) error`; `Revive(id) error`; `RunUntil(tMs int64) error`; `Now() int64`; `Close() (Result, error)`; `Run(cfg, trace) (Result, error)` = New+RunUntil(Duration)+Close. `Result{Events uint64; Hash [32]byte}` + `Short() string` (ilk 6 hex).
- Akış: ilk evTick t=10, sonra her 10 ms; tick'te canlı düğümler ARTAN id ile `Tick()`+`drain(id)`. `drain`: `for i:=0;;i++ { r:=n.Ready(); if r.IsEmpty() {break}; disk.Save(r); trace persist; her mesaj için trace send + evDeliver(now+netDelay); her Committed için trace apply; n.Advance(r); i>64 → hata "ready did not converge" }`.
- evDeliver: hedef ölü → `drop note=dead`; `To==From`/küme dışı → `drop note=bad_to`; yoksa `deliver` + `Step`; hata → `step_err note=err.Error()`; ardından drain. Uçuştaki mesaj gönderen ölse de teslim edilir.
- evCrash: canlı id'ler sıralı dilim; ölü sayısı ≥ MaxDown ise atla; değilse `victim = live[faultRng.IntN(len)]`, kill + evRevive(now+[DownMin,DownMax]); her durumda sonraki evCrash `now+[1,2*CrashMeanMs]`. evRevive: düğüm zaten canlıysa (elle diriltildi) no-op, iz yok.
- Revive: `NewNode(Config{..., HardState: disk.hs, Entries: disk.entries})` — yeni enkarnasyon; drain. Kill/Revive hataları: bilinmeyen id, zaten ölü/canlı, Close sonrası.
- Döngü: kuyruk boşalana ya da `next.at > tMs` olana dek pop; sonunda `now = tMs`. `t == DurationMs` olayları işlenir (dahil).

### JSONL iz (`sim/trace.go`)
```go
type Event struct { TMs int64 `json:"t_ms"`; Node uint64 `json:"node,omitempty"`; Kind string `json:"kind"`
  From uint64 `json:"from,omitempty"`; To uint64 `json:"to,omitempty"`; Msg string `json:"msg,omitempty"`
  Term uint64 `json:"term,omitempty"`; Index uint64 `json:"index,omitempty"`; Commit uint64 `json:"commit,omitempty"`
  Vote uint64 `json:"vote,omitempty"`; Note string `json:"note,omitempty"` }
func NewTraceWriter(w io.Writer) *TraceWriter // w nil olabilir → yalnız hash
func (t *TraceWriter) Emit(e Event) error     // json.Marshal(struct) + '\n'
func (t *TraceWriter) Close() (n uint64, sum [32]byte, err error) // ÖNCE bufio.Flush, SONRA Sum
```
- Yazım zinciri: `bufio.NewWriter(io.MultiWriter(sha256, dosya))`; hash = dosya baytlarının SHA-256'sı. Satır sonu her zaman tek `\n` (Go dosya yazımında CRLF çevirisi yok).
- Kind sabitleri: start, kill, revive, persist, send, deliver, drop, step_err, apply, end. İlk satır `start` note=`v=1 nodes=N duration_ms=D` — TOHUM YAZILMAZ (yoksa "farklı tohum → farklı hash" testi anlamsızlaşır); zaman damgası/yol/hostname asla yazılmaz.
- Tık izlenmez (10s×3=3000 gürültü satırı, viewer ve diff'i boğar). Bunun yerine Close'ta her düğüm için artan id ile `end` note=`ticks=T alive=B` (T tüm enkarnasyonlar toplamı, sim sayar) → tık ilerlemesi hash'e yine girer. kill/revive tohumdan üretildiği için her koşuda ≥1 kill olur (ilk crash ≤4000 ms).

### cmd/raftsim
- `func main(){ os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }`; `run` `flag.NewFlagSet(ContinueOnError)` kullanır → test edilebilir.
- Bayraklar: `-seed` uint64 (1), `-nodes` int (3), `-duration` time.Duration (10s; ms katı değilse veya ≤0 → çıkış 2), `-trace` string ("" = dosya yok; varsa `os.Create`, üzerine yazar).
- stdout tek satır: `seed=1 nodes=3 sim=10s events=N hash=xxxxxx` (sim=`d.String()`). Çıkış: 0 başarı, 1 çalışma/dosya hatası (satır basılmaz), 2 bayrak hatası.

### Testler
- raftpb: `TestMessageTypeString` (tüm sabitler farklı, bilinmeyen biçimi), `TestIsEmptyHardState`.
- raft/node_test.go (d): `TestNewNodeConfigValidation` (tablo), `TestFreshNodeReadyEmpty`, `TestStepHigherTermPersistsHardState` (Term 5 → Ready.HardState{Term:5}; Advance → IsEmpty), `TestReadyIdempotentUntilAdvance` (iki Ready `reflect.DeepEqual`), `TestStepLowerOrEqualTermNoChange`, `TestStepRejects` (tablo: MsgNone, yanlış To, From 0/kendisi/yabancı → hata, durum aynı), `TestTickNoReady` (1000 tık), `TestProposeNoLeader` (nil ve dolu cmd), `TestRestoreDoesNotReemit`, `TestAdvanceStaleReadyPanics` (recover).
- raft/imports_test.go (b): `filepath.WalkDir(".")` (raft/ + raftpb/), `testdata` ve `_test.go` atlanır; `parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)` (`ParseDir` kullanılmaz: deprecated). Yasak tam eşleşme: time, net, os, syscall, unsafe, runtime, sync, sync/atomic, context, math/rand, math/rand/v2, crypto/rand, hash/maphash, log, embed, plugin, io/ioutil, io/fs; önek: `net/`, `os/`, `runtime/`, `log/`, `time/`. AST: `*ast.GoStmt` yasak; `fmt.Print*` seçici çağrıları ve `print/println` yerleşikleri yasak (os importsuz stdout'a yazar). Taranan dosya ≥2 olmalı (yanlış dizinde sessiz geçmeyi önler). `TestAuditDetects`: sentetik kaynaklarla (import "time", `go f()`, `fmt.Println`, temiz) denetçinin kendisi test edilir.
- sync kararı: YASAK. Çekirdek sözleşme gereği tek iş parçacıklıdır; kilit/atomic çekirdekte eşzamanlılık varsayımını gizler ve -race'in yakalayacağı hatayı maskeler. Seri hale getirme sürücünün (sim/raftd) işidir.
- math/rand/v2 de yasak: global fonksiyonlar tohumsuz; H2'de rastgele seçim zaman aşımı için `Config.Rand interface{ Uint64N(uint64) uint64 }` enjekte edilir (`*rand.Rand` bunu sağlar).
- `-seeds` bayrağı: `var seeds = flag.Int("seeds", 20, ...)` hem sim hem raft test paketlerinde (PROJE kuralı `go test ./raft ./sim -seeds=200`; raft tanımlamazsa "flag provided but not defined" ile düşer). raft'ta şimdilik kullanılmaz.
- sim (a,c,e): `TestDeterminismSeeds` (tohum 1..*seeds, her biri iki Run, tam Hash+Events eşit), `TestDifferentSeedsDiffer` (farklı tam hash oranı ≥%95), `TestKilledNodeGetsNoMessage` (iç test: t=0'da 1→2 MsgHeartbeat Term 1 kuyruğa, 2 öldür, RunUntil(100): izde `drop note=dead`, `deliver` yok, disk[2].hs.Term==0), `TestLiveNodeGetsMessage` (kontrol: deliver var, Term==1), `TestMaxDownRespected` (seeds boyunca izden canlı sayısı), `TestReviveKeepsDiskDropsMemory`, `TestKillReviveAPIErrors`, `TestReadyOrderPersistBeforeSend` (Config.NewNode ile sahte düğüm: Step'te HardState+mesaj üretir; izde persist < send < deliver), `TestConfigValidate` (tablo).
- `TestQueueOrdersByTimeThenSeq`; trace: `TestEventExactBytes` (sabit bayt karşılaştırma, alan sırası), `TestHashMatchesFileBytes` (sha256.Sum256(buf)==sum), `TestNoCR`. `sim/regress_test.go`: boş `regressSeeds []uint64` tablosu + döngü (PROJE kuralı).
- cmd/raftsim: `TestRunOutputFormat` (regex `^seed=1 nodes=3 sim=10s events=\d+ hash=[0-9a-f]{6}\n$`), `TestRunDeterministic` (iki koşu + iki iz dosyası bayt bayt eşit, `t.TempDir()`), `TestRunBadFlags` (→2).

### Uç durumlar (girdi → beklenen)
- Eşit zamanlı olaylar → `seq` artan; tık içinde id artan → sıra tamamen belirli.
- Ölü düğümün Ready'si → düğüm nesnesi nil, hiç çağrılmaz; ona giden teslim `drop`.
- Advance'siz ikinci Ready → aynı içerik (+ arada gelen yeni şeyler); Advance yalnız r'deki kadar ön ek siler. Advance iki kez/eski r → panic (belgelenir: tam bir Ready→Advance çifti).
- Dirilen düğüm → HardState/Entries diskten, tık sayacı/giden kuyruk/KV sıfır; zaten canlıya planlı revive → no-op.
- Nodes=1 veya 2 → MaxDown=0, hiç kill yok; start+end olayları yine var.
- Taşma: süre ≤24 h ms (int64), gecikme ≤60 s, seq/tick uint64 → pratikte imkânsız; Int64N arg Validate ile >0.
- `-duration 1500us`, `0`, negatif → çıkış 2; `-seed` negatif → flag hatası 2; `-trace` yazılamaz yol → 1, kısmi dosya kalabilir.
- Step hatası (yabancı From) → `step_err`, durum değişmez, sim devam eder.

### Altyapı
- `.gitattributes:1-3` zaten `* text=auto eol=lf` → *.go LF; ek: `*.go text eol=lf` (açıklık) ve `*.jsonl -text` (iz fikstürü bayt bayt korunsun, hash bozulmasın).
- `.gitignore:31-32` sonrasına: `*.jsonl` ve `!**/testdata/**/*.jsonl`.
- `.githooks/pre-commit:6-15` gitleaks bloğundan SONRA (exit 0'dan önce): `command -v go` yoksa uyarı + geç; `mapfile -d '' -t GOFILES < <(git diff --cached --name-only -z --diff-filter=ACMR -- '*.go')`; boş değilse `gofmt -l "${GOFILES[@]}"` çıktı varsa exit 1, `go vet ./...` başarısızsa exit 1, `go test ./raft ./sim -seeds=200` başarısızsa exit 1. (xargs kullanma: girdisiz gofmt stdin bekler.) Not: gofmt çalışma ağacını denetler, kısmi stage farkı kabul. Sonra `shellcheck -S warning .githooks/pre-commit`, LF denetimi; çalıştırma biti için `git update-index --chmod=+x .githooks/pre-commit`.
- `.github/workflows/ci.yml`: on push+pull_request, `permissions: contents: read`, ubuntu-latest; `actions/checkout@v7` (harness CI ile aynı), `actions/setup-go` güncel major (kurulum günü doğrula) `go-version-file: go.mod`; adımlar: `test -z "$(gofmt -l .)"`, `go vet ./...`, `go test -race ./...`, `go test ./sim -seeds=500`, determinizm: `go build -o bin/raftsim ./cmd/raftsim`, aynı tohumla iki koşu, stdout eşit VE `cmp a.jsonl b.jsonl`. Ayrı iş: shellcheck + LF denetimi (harness CI deseni).

### Uygulama sırası (her adım sonunda `go build ./... && go test ./...` yeşil)
1. go.mod, .gitattributes/.gitignore eki, kv/doc.go, transport/grpc/doc.go, cmd/raftd/main.go, viewer/.gitkeep.
2. raft/raftpb + testleri. 3. raft/doc.go, node.go, raft.go + node_test.go. 4. raft/imports_test.go (+ -seeds bayrağı).
5. sim/trace.go + test. 6. sim/queue.go + test. 7. sim/config.go, disk.go, sim.go + sim_test, regress_test.
8. cmd/raftsim + test; `go run ./cmd/raftsim -seed 1` iki kez → aynı satır. 9. pre-commit Go adımları. 10. ci.yml.
11. (ana ajan) SPEC kutucukları, PROJE.md iz formatı kararı = JSONL, devir notu.

### Riskler
- R1 Hash'in Go sürümüne bağımlılığı: `encoding/json` kaçış davranışı veya `rand/v2` `Int64N` algoritması toolchain değişince değişebilir → toolchain sabit, `TestEventExactBytes` erken uyarır; regress tablosu hash değil TOHUM saklar.
- R2 Platformlar arası determinizm (Windows yerel vs Linux CI) bu hafta yalnız dolaylı denetlenir; H4'te altın hash (seed 1) veya windows-latest matris işi eklenebilir.
- R3 Ready/Advance ön ek sayımı: sırasız/çift Advance sessizce yanlış mesaj silebilir; şimdilik yalnız fazlası panic. H3'te gerekirse Ready'ye nesil sayacı eklenir.
- R4 Map gezinme: import denetimi map range'i yakalamaz; reviewer kuralı + sim/raft'ta map yok kuralı. Gerekirse H2'de go/types ile denetim.
- R5 `toolchain go1.27.4` ağsız ortamda indirme hatası verir (V5).

### Tehdit modeli (STRIDE; yalnız yerel dosya yazımı/serileştirme)
- S: yok (yerel CLI). T: iz dosyası elle değiştirilirse hash tutmaz → tespit edilir. R: hash stdout'ta.
- I: ize yol/zaman/hostname yazılmaz. D: süre/düğüm sınırları Validate'te; iz boyutu sınırlı (tık izlenmez). E: `-trace` kullanıcının kendi yetkisiyle yazar, yükseltme yok.

### İnceleme düzeltmeleri (H1)
1. `raft/imports_test.go`: `import "C"` yasak; fmt yasağı gerçek import yoluna göre (takma ad/nokta import); Fprint* serbest (os yok); raft/ altında .s/.c/.h/.cc/.cpp/.syso/.m varsa test düşer; her biri için negatif test.
2. `-seeds` bayrağı raft/raftpb ve cmd/raftsim test paketlerinde de tanımlı.
3. `sim/queue.go` Pop: `old[n-1]` sıfırlanır (referans sızıntısı).
4. `DefaultConfig` MaxDown = `(Nodes-1)/2` (3 düğümde 1; seed 1 hash'i değişmedi). CLI satırı Nodes bayrağı için kalır.
5. Planlı evRevive düğüm başına ölüm nesliyle (`gen`) eşleşmezse yok sayılır; test eklendi. New hata yolunda iz yazıcı kapatılır.
6. `TestGoldenHashSeed1`: seed 1 tam SHA-256 sabiti.
7. `ci.yml`: checkout adımlarına `persist-credentials: false`.

Açık: R3 (Advance sıra/çift çağrı denetimi) H2'ye ertelendi. Pre-commit vet/test'i staged yerine çalışma ağacında koşar (bilinçli, tek geliştirici).
