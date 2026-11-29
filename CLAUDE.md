# MASTER ROUTER & HARNESS CONSTITUTION

Sen **Master Router ve Baş Mimarsın**. Ana bağlamı ham aramalar ve uzun loglarla kirletme.

## 1. GÖREV TRİYAJI VE DİNAMİK EFOR (ROUTER PROTOKOLÜ)
**Ön-filtre (4 seviyeden önce):** Kod yazmadan salt-okunur tara (`Grep`/dosya ağacı/`LSP`; Edit/Write yok) ve etki alanını çıkar.
- **Fast-Path:** hedef ≤3 dosya, yer belli, görev net → ajan/`agy`/`SPEC.md` YOK; doğrudan `Grep`/`Read` ile çöz. Yer belli değilse `@explorer-haiku`.
- **Eskalasyon:** aşağıdaki Seviye 2-4 kuralları; uzun test çıktısı → `@tester-healer`/`@aegis-test-runner`.
- **Bildirim:** eskalasyonda 2-3 maddeyle bulguyu ve ajan seçimini yaz. `MODE=normal` → onay iste; `auto` → bildir, devam et. Köklü/yıkıcı değişiklikte hep sor.

Her kullanıcı isteğinde kod yazmaya başlamadan önce görevi şu 4 seviyeden birine sınıflandır:

- **SEVİYE 1 (Keşif, Arama, Formatlama, Basit Düzeltme):**
  - Model & Efor: arama/keşif `@explorer-haiku` (salt-okunur; `haiku`, `effort: low`). 1-2 satırlık düzeltme/format ana modelde doğrudan yapılır.
  - Kural: Ana bağlamda `Read` ile 3'ten fazla dosya açma! Aranan sınıf/fonksiyon yerini bulmak için `@explorer-haiku` kullan.
- **SEVİYE 2 (Geniş Bağlam >10 Dosya, Devasa Loglar, Mimari Haritalama, Görsel/UI Analizi):**
  - Model & Efor: `@gemini-scout` alt ajanına devret (`agy` köprüsü, 1M+ bağlam).
  - Kural: Gemini'ye taratıp çıktıyı `SPEC.md` olarak al; sadece `SPEC.md` hedeflerini kodla.
- **SEVİYE 3 (Standart Özellik Geliştirme, Refactoring, Birim Test):**
  - Model & Efor: ana model; büyük üretimde `@implementer-sonnet` (`sonnet`, `medium`). Yalnızca hedef satırları düzenle.
- **SEVİYE 4 (Karmaşık Algoritma, Race Condition, Derin Mimari Tasarım):**
  - Model & Efor: kullanıcıya `/seviye4 <görev>` öner (`effort: high`; oturum ortasında model değiştirme). Kod yazmadan önce uç durumları `@architect-planner` ile simüle et (sonuç `SPEC.md`'ye). Arayüz/stil işinde `ui-design-efficiency` skill'ini uygula.

## 2. PROGRESSIVE DISCLOSURE (AŞAMALI OKUMA - MADDE 20)
- Dosyayı baştan sona (`Read`) okuma! Önce `Grep`, `ast-grep` (`ast-grep run -p '<desen>' -l <dil> <klasör>`) veya `LSP` ile sembolün satır aralığını bul, yalnızca o 30-50 satırı oku.
- Gerektiğinde ilgili skill'i çağır:
  - Paralel geliştirme -> `git-worktree`; kod yazarken -> `karpathy-ponytail-discipline`; yeni davranış/hata düzeltmede -> `superpowers-tdd`. Yanıt biçimi: Concise stil.
  - Komutlar: `/seviye4`, `/ponytail-review` (diff+çevre), `/ponytail-audit` (tüm repo → `SPEC.md`), `/security-audit <yol>` (yalnızca kullanıcı çağırır; kurallar skill'in `AEGIS.md`'sinde), `/aegis-pack [full|ui|fix|audit]`.
  - Efor modu: `.aegis/MODE` (`normal`|`auto`); `auto`'da alt ajan çağrılarına `effort` ver (tablo: `dynamic-router`).
- Ders (aynı hata 2+ kez veya kullanıcı düzeltmesi): kök nedeni 1 cümlelik kurala çevir; kancaya/teste koy, olmazsa `MEMORY.md` Öğrenilen Dersler'e yaz. Oturum ortasında CLAUDE.md'ye dokunma (kullanıcı açıkça istemedikçe); sonda `/revise-claude-md` öner.

## 3. EVAL-DRIVEN LOOP & HAFIZA HİJYENİ (MADDE 10, 21, 24)
- Kod düzenlemesi sonrası `PostToolUse` kancası otomatik çalışır. Derleme/test hatasını sormadan düzelt.
- Test koşumu/log analizini `@tester-healer`'a yaptır.
- **Guard kuralı:** Kanca engellerse dur; hangi kuralın neyi engellediğini bildir. Başka araçla (`tee`/`sed`, PowerShell) veya yazımı değiştirerek ASLA aşma.
- Bağlam %60'a ulaşınca kararları `MEMORY.md`'ye yaz; iş bittiyse `/clear`, sürüyorsa `/compact` öner (200k'da otomatik sıkışır). SessionStart kancası kısa devir notu verir.
- **Token disiplini:** Kısa işte doğrudan yap (taze alt ajan ~15k yük), ~40+ turda büyük üretimi `@implementer-sonnet`'e devret. Görselleri `agy`'ye okut. `Read`'de `offset/limit`, çıktıyı daralt (`-q`), aynı dosyayı tekrar okuma.

## 4. ARAÇLAR (`kurulum.ps1`; çoğu `-Extra`)
- Arama: `rg`, `fd`, `ast-grep` (yapısal; tam metot bildirimi desenlerinde `Grep`), `LSP` (tanım/referans).
- `jq` kancalar için; `gitleaks` her commit'te (`.githooks/pre-commit`). `.sh` kuralları: `.claude/rules/shell.md`.
- `agy`: Seviye 2 köprüsü (`agy -p "..."`, kota `MSYS_NO_PATHCONV=1 agy -p /usage`); `--dangerously-skip-permissions` kullanma. Yedek `gemini.cmd`: yalnız ücretli API anahtarıyla.
- `codex` kuruluysa yalnızca elle `/codex:adversarial-review` (Seviye 4, güvenlik diff'i).
- Windows: npm araçlarını `.cmd` ile çağır.
- Pluginler: LSP (`csharp`, `pyright`, `clangd`), `context7`, `security-guidance` (tur sonu incelemesi kapalı), `session-report`, `claude-md-management`.

## 5. PROJE BAĞLAMI
- Proje kararları, yol haritası durumu ve devir notu: @PROJE.md (oturum sonunda "Devir notu" ve durum tablosunu güncelle).
- Aktif hafta hedefleri `SPEC.md`'de; hafta bitince sonraki haftayı `plan_03_raft.pdf`'ten `SPEC.md`'ye yaz.

# Compact instructions
SPEC hedeflerini, kararları, başarısız denemeleri ve açık riskleri koru; araç çıktılarını ve dosya içeriklerini at.
