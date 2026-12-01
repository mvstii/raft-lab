# SPEC.md — Aktif Görev: 4. Hafta · Kalıcılık (3C) + iz görüntüleyici
Dal `feat/hafta4-kalicilik`; H3 birleşti (`v0.2-kayit`). Bağlam: `PROJE.md`. Okuma: makale §5.6, bbolt README. Kaynak `plan_03_raft.pdf` 4. Hafta: "HardState + girdileri bbolt'a yaz (gönderimden önce!); çökme: düğüm diske yazmadan ölebilir; HTML iz görüntüleyici: zaman çizelgesi, düğüm durumları, mesaj okları". Kanıt: görüntüleyicide bir lider değişimini adım adım gösteren 30 sn ekran kaydı (kullanıcı çeker).

## Hedef
Depolama arayüzü + bbolt deposu (tek tx, atomik), sim'de "Ready alındı, diske yazılmadan/yarı gönderimde öldü" hatası ve gönderim-öncesi-kalıcılık invariant'ı; mesaj kimlikli iz + tek dosyalık HTML görüntüleyici. Kanıt: `PersistCrash` 1000 tohum 0 ihlal; mutasyon (Save'den önce gönder) yakalanır. (5000 tohum 3C kilometre taşı H5.)

## Varsayımlar (V) ve kararlar (K) — H2/H3 K1-K12 aynen geçerli
- V1 Plan metni kullanıcı mesajından; bbolt `go.etcd.io/bbolt v1.5.0` (MIT) varlığı/Win desteği adım 4'te `go get` ile doğrulanır. V2 Sim sabitleri değişmez. V3 `cmd/raftd` H7'ye kadar boş; bolt deposunu bu hafta yalnız testler kullanır.
- V4 İş yükü bölünmeyi bilmez (`sim/workload.go:17-45`): rastgele canlı düğüm, Lead'e bir kez yönlenir; azınlık liderine giden öneri commit olmaz, kesilir ve gecikme örneğine girmez (bilinçli).
- K13 **Arayüz** `storage.Store` (yeni `storage/storage.go`, yalnız `raft/raftpb` içe aktarır): `Save(hs pb.HardState, ents []pb.Entry) error` (hs boşsa dokunma; ents[0].Index ≤ last+1 değilse hata; ents[0]'dan itibaren sonek silinip eklenir), `Load() (pb.HardState, []pb.Entry, error)`, `Close() error`. `raft/` değişmez (I/O'suz).
- K14 **boltstore** (`storage/boltstore`): kovalar `meta`("hs"=24 bayt LE) ve `entries` (anahtar 8 bayt BE indeks, değer term(8)+Data); tek `db.Update` = atomik Save; kesme = cursor Seek(ents[0].Index) → Delete döngüsü. Load doğrular (indeks 1'den ardışık, anahtar=indeks, term azalmaz, Commit ≤ last, uzunluklar) → hata, asla panic. `Open(path)` `Timeout:1s`; fsync açık (NoSync yalnız sim-gölge testinde).
- K15 **Yırtık yazma yok**: bbolt tx hep-ya-hiç → modelde Save atomik; kısmi önek modellenmez.
- K16 **Ara-drain çökmesi** `Faults.MidDrainPermille`, kendi akışı `drainStream=0x6472616e`("dran"). `crash()` kurban ve kapalı süreyi faultRng'den AYNEN çeker (akış hizası); sonra (yalnız ‰>0 ise) drainRng ile "silahlı mı + nokta" çekilir: 0 Save öncesi, 1 Save sonrası/gönderim öncesi, 2 ilk k mesaj gönderildikten sonra (k drainRng). Silahlı düğüm kalıcı kısmı dolu ilk Ready'de o noktada ölür (Advance yok); 100 ms içinde ateşlenmezse normal öldürülür (`gen` denetimli olay). Silahlı = MaxDown'da kapalı sayılır; `faultsActive()` değilse silah iptal. ‰=0 → çekim yok → altın hash değişmez.
- K17 **I10 PersistBeforeSend** (gönderim anında): `m.Term ≤ disk.Term`; oy verilen MsgVoteResp → `disk.Vote==m.To ∧ disk.Term==m.Term`; başarılı MsgAppResp → `m.Index ≤ disk last`; MsgApp girdileri diskte aynı term'le. I2/I3 bellek gözlemidir: revive'da taban diskten yeniden kurulur; diskte ayrıca term azalmaz/aynı term'de oy değişmez denetlenir. MsgVote → `disk.Vote==m.From ∧ disk.Term==m.Term`; diskte aynı term'de oy silme (X→0) de VoteOnce. I10 MsgApp kuralı bilinçli olarak katı: lider girdiyi diske yazmadan paralel göndermez (tez §10.2.1 optimizasyonu kapsam dışı).
- K18 **İz mesaj kimliği**: `Event.ID` (`json:"id,omitempty"`, To'dan sonra), sayaç `msgN`; send/dup-send/deliver/drop aynı ID'yi taşır, kuyruk olayına `mid`. start notu `v=2`. Altın hash yalnız bu adımda değişir.
- K19 **Hızlı iz kodlayıcı**: `json.Marshal` yerine elle `appendEvent` (encoding/json kuralları: HTML kaçışı `<>&`, U+2028/2029, geçersiz UTF-8→U+FFFD, omitempty). Bayt-özdeşlik: fuzz `json.Marshal`'a karşı + altın hash değişmeden. ID adımından ÖNCE.
- K20 **Görüntüleyici** `viewer/index.html` tek dosya: vanilla JS + SVG, CDN/derleme yok, CSP meta `default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'`; dosya seçici + sürükle-bırak (FileReader). Metin yalnız `textContent` (innerHTML yok). Renk/boyut tek `:root` CSS değişken bloğunda (repoda mevcut UI token'ı/bileşeni YOK). JS yürütme testi kapsam dışı; Go testleri yapı/veri sözleşmesini denetler.

## Dosya / Satır Hedefleri (sıralı; her adım sonunda `go test ./...` + `-seeds=200` yeşil, ayrı commit)
1. - [x] **H3 borçları**: `sim/chaos_test.go:193-208` tohum başına ≥1 commit + p99 ≤1000 ms; `sim/invariants.go:63-69` kayıtsız term atlaması yalnız test bayrağıyla (`allowUnrecordedLead`, elle mesaj enjekte eden testler açar; bulunmazsa kırmızı test listesiyle bulunur); `sim/sim_test.go:31-47,202-232` her satır `json.Valid` (ilk 20 tohum). Test: `TestLeadConsistencyUnrecordedDetects`. Risk: sahte LeadConsistency → bayrak kapsamı.
2. - [x] **İz hızlandırma** `sim/trace.go:66-80` (K19). Test: `FuzzAppendEventMatchesJSON`, `TestEventExactBytes` korunur, `sim/sim_test.go:461-472` hash DEĞİŞMEZ. Ölç: gate süresi önce/sonra (PROJE.md). Risk: kaçış farkı → fuzz tohum korpusuna `<`, ` `, `\xff`.
3. - [x] **Arayüz** `storage/storage.go` + `storage/storagetest` (dışa açık `Run(t, open func() Store)`: boş Load, Save/Load, hs boş korunur, sonek kesme, boşluk hatası, Close/yeniden aç). `sim/disk.go:13-37` → `Save(hs, ents)`, `Load`; çağrı `sim/sim.go:337`. Test: `sim/disk_conformance_test.go`. Altın hash değişmez.
4. - [x] **boltstore** (K14), `go.mod` bbolt v1.5.0. Test: storagetest.Run, `TestReopenAfterClose`, `TestTruncateConflictingSuffix`, `TestCorruptValueRejected`, `TestSaveAtomicOnError` (geçersiz Save → önceki durum aynen), `TestSimBoltShadow` (-short atlar: 3 tohum, 2 sn, NoSync; her revive'da bolt.Load == memDisk). Risk: Windows dosya kilidi (`t.TempDir` temizliği önce Close).
5. - [x] **I10 + I2/I3 disk tabanı** (K17): `sim/sim.go:359-362` send öncesi denetim, `sim/invariants.go:51-62,90-97` + `resetApply` yanına `resetMem(id, hs)`, `sim/sim.go:159-171`. Mutasyon: test bayrağı `sendBeforeSave` (drain sırasını çevirir) → `TestPersistBeforeSendDetects`; `TestRevivedTermBelowObservedNoFalsePositive`. `sim/sim_test.go:360-388` korunur.
6. - [x] **Ara-drain çökmesi** (K16): `sim/config.go:25-37` alan + Validate, `PersistCrashConfig` (Figure8 + ‰500) `sim/config.go:125-131` yanına; `sim/sim.go:326-391` drain/crash; `KindKill` Note `mid=save|send|sendk=N`; `cmd/raftsim/main.go:24,79-118` `mid` hatası (`all` içinde). Test: `TestMidDrainDeterministic`, `TestMidDrainOffNoDraws` (hash aynı), `TestMidDrainBeforeSaveNothingPersisted`, `TestMidDrainMaxDownRespected`, `TestPersistCrashSeeds` (runLogSafety). Bulunan tohum → `sim/regress_test.go`.
7. - [x] **İz ID** (K18): `sim/trace.go:33-45`, `sim/queue.go:18-25`, `sim/faults.go:25-39`, `sim/sim.go:301-323,359-362`. Test: `TestMessageIDsPairSendDeliver` (her ID tek send; ≤1 deliver/drop; dup yeni ID), fuzz güncel; altın hash yenilenir (gerekçe: format v=2).
8. - [x] **Görüntüleyici** `viewer/index.html` (`viewer/.gitkeep` silinir) + `viewer/testdata/leader-change.jsonl` (`raftsim -seed N -nodes 3 -duration 3s`, ≥1 lider değişimi, <1 MB). Özellik: düğüm şeritleri, rol/term bantları, kill/revive işaretleri, send→deliver okları (drop = X), önceki/sonraki olay, "sonraki lider değişimi", zaman sürgüsü/yakınlaştırma, mesaj türü filtresi (MsgApp varsayılan soluk), olay ayrıntı paneli. Test `viewer/viewer_test.go`: örnek iz yeniden üretilip bayt-eşit (`-update`), tüm satırlar geçerli, ≥1 lider değişimi; HTML'de `http`/`<script src`/`innerHTML` yok, CSP var.
9. - [x] CI: `go mod verify`; 500 tohum yeni testleri kapsar. PROJE.md K13-K20 + devir; README "Hafta 4" (gate süresi, PersistCrash sonucu).

## Uç Durumlar (girdi → beklenen)
- Save(boş hs, girdi yok) → no-op; ents[0].Index > last+1 → hata, durum değişmez; ents[0].Index=1 → tüm log yerine.
- Bozuk bolt değeri / eksik anahtar / Commit>last → Load hata (panic yok); kilitli dosya → 1 sn sonra hata.
- Silahlı düğüm hiç kalıcı Ready üretmez → 100 ms'de normal kill; silah varken düğüm elle öldürülür → `gen` farkı, olay yok sayılır.
- Nokta 2, k=len(Messages) → gönderim tam, apply/Advance yok; k=0 → nokta 1 ile eşdeğer.
- Save öncesi ölen aday/seçmen: oyu kaybolur, mesajı gitmemiştir → aynı term'de başka oy meşru; I3 sahte ihlal üretmemeli.
- ID: kayıp (loss) → send + drop aynı ID; partition/dead/bad_to drop → ID'li; dup → iki send iki ID.
- Görüntüleyici: boş dosya, bozuk satır (atla + say), v≠2 (uyar), eşsiz deliver (oksuz nokta), 100k+ satır (pencere içi çizim).

## Bileşen Hiyerarşisi / Veri Akışı
`raft.Node.Ready` → sim `drain`: [silah noktası 0] → `memDisk.Save(hs, ents)` (storage.Store) → afterSave (I4,I6,I7, disk I2/I3) → [nokta 1] → her m: I10 → send(ID) → route [nokta 2: k sonra] → apply → Advance. Revive: `memDisk` → `raft.Config{HardState, Entries}`. `storage/boltstore` ← storagetest ← sim-gölge testi. İz JSONL → `viewer/index.html` (FileReader → parse → olay dizisi → SVG). RNG: fault, net, part, loss, spike, raft, work, **drain** bağımsız.

## Invariant'lar
I1-I9 (H2/H3) + I2/I3 diskte de · **I10 PersistBeforeSend** (K17). Hafta sonu: `PersistCrash` 1000 tohum temiz; `sendBeforeSave` mutasyonu tek tohumda I10 ile yakalanır (I10 kapalıyken I1/I5/I6 yakalama oranı bilgi amaçlı ölçülür).

## Riskler / Kapsam dışı
R1 Gate süresi (~60 sn) PersistCrash testiyle artar → adım 2 önce; aşarsa PersistCrash gate'te `-seeds/2`. R2 Elle kodlayıcı kaçış farkı → fuzz + altın hash. R3 I2/I3 tabanını diskten kurmak gerçek hatayı gizleyebilir → disk tarafı denetimleri şart. R4 Silahlı çökme MaxDown'u aşabilir → silahlı = kapalı. R5 bbolt mmap/kilit Windows'ta test temizliğini bozabilir.
Kapsam dışı: yırtık/yarım yazma modeli (K15), fsync kaybı, disk dolu, bolt'un sim'de varsayılan kullanımı, raftd (H7), snapshot (H5), JS birim testi.

## Tehdit Modeli (STRIDE — dosya girdisi: bolt dosyası, kullanıcı JSONL'i)
S yerel dosya, kimlik yok. T bozuk bolt/JSONL → doğrulanır, hata/atla, panic yok. R iz olayları + kill notu. I görüntüleyici ağa çıkmaz (CSP `default-src 'none'`), ize Data yazılmaz. D Load uzunluk sınırları; görüntüleyici çok büyük dosyada uyarır. E Note/Msg yalnız `textContent` → XSS yok.

## Kabul Kriterleri / Bitti tanımı
- [ ] `go test ./...`, `-race` (WSL2/CI), `go vet`, gofmt yeşil; `-seeds=200` gate süresi ölçülü (<60 sn hedef).
- [ ] `go test ./sim -run 'PersistCrash|LogSafety|Figure8' -seeds=1000` → 0 ihlal; `TestPersistBeforeSendDetects` yeşil.
- [ ] storagetest hem memDisk hem boltstore'da yeşil; yeniden-açma ve kesme testleri yeşil.
- [ ] Altın hash: adım 2-6 değişmez, adım 7'de gerekçeli yenilenir; `raft/imports_test.go` yeşil.
- [ ] `viewer/index.html` örnek izi açar, lider değişimi adım adım izlenir; 30 sn kayıt (kullanıcı). PROJE.md güncel; PR → main.
