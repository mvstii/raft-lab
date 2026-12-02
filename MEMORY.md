# PROJE KALICI HAFIZASI (MEMORY CONSOLIDATION)
Bu dosya oturumlar arasında öğrenilen mimari kararları, çözülen kritik bug'ları ve proje kurallarını tutar.

## Mimari Kararlar
- Proje Adı: `raft-lab` (aegis-hybrid-harness koşum takımı ile kuruldu: 2026-11-30)
- Dil/framework: Go 1.27.4; bbolt v1.5.0, porcupine v1.3.1, (sonra) gRPC v1.85.0. Proje kararları `PROJE.md`'de.

## Öğrenilen Dersler & Yasaklı Desenler
- KURAL: Bash'te `ls a b` iki desenden biri eşleşmezse hata kodu döner; var olma testi için `find` veya `compgen -G` kullan.
- KURAL: Windows'ta npm global araçlarını `.cmd` uzantısıyla çağır (`gemini.cmd`, `codex.cmd`); PowerShell'de `npm.cmd` kullan.
- KURAL: Düzenlenen `.sh` dosyalarında CRLF kontrolü yap (`git ls-files --eol`); CRLF bash'i bozar.
- KURAL: Alt ajan raporları doğrulanmadan uygulanmaz; iddiayı komutla kontrol et.
- KURAL: Ajan tanımını değiştirdikten sonra yeni oturumda dene.
- KURAL (guard): Bir kanca işlemi engellerse dur; hangi kuralın neyi engellediğini kullanıcıya bildir. Başka araçla veya yazımı değiştirerek aşma.
- KURAL (Go test): Özel test bayrağı (`-seeds`) `go test` kalıbındaki TÜM paketlere geçer; tanımlamayan paket "flag provided but not defined" ile düşer → kalıbı dar tut (`./raft ./sim`) veya bayrağı her test paketinde tanımla; `./...` ile bayrak verme.
- KARAR (determinizm): İz hash'i = JSONL dosya baytlarının SHA-256'sı; ize tohum/zaman/yol/hostname yazılmaz; sim'de iki ayrı PCG akışı (fault/net), olay sırası (at, seq), map gezinmesi yok. Platformlar arası eşitlik ancak altın hash testiyle kanıtlanır.
- KURAL (harness): `aegis-test-runner` Bash izin listesi `.claude/agents/aegis-test-runner.md` kancasındaki argümanlardır; yeni dil/araç (Go: `go gofmt`) eklenince oraya da eklenir (2026-11-30, yeni oturumda geçerli).
- KARAR (H3 log invariant'ları): Denetim diske (memDisk) Save sonrası yapılır; LogMatching önek zincir hash'iyle (chain) yalnız firstNew..son karşılaştırılır (Save soneki kestiği için yeterli); committedAt = commit'i ilk kalıcılaştıran düğümün term'i. İş yükü ayrı `workStream` PCG akışıyla; yeni rastgelelik kaynağı = yeni akış, mevcut akıştan çekme yok.

- KURAL (H5 snapshot): Snapshot boyut/biçim sınırı (64 MiB, Index/Term ikisi birden sıfır-değil) tek yerde değil tüm yolda uygulanır: Compact + wellFormedSnap + Store.Save + Load; yalnız Save'de olursa raft belleği kırpılıp Save hata verir ve düğüm kalıcı takılır, Save'in kabul edip NewNode'un reddettiği veri diski açılmaz kılar (H5 denetimi 2026-12-02).

## Aşama Durumu
- Kurulum yapıldı. 2026-11-30: aktif iş = 1. hafta (`SPEC.md`); durum tablosu `PROJE.md`.
