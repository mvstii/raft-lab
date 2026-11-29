---
name: git-worktree
description: Aynı repoda 2+ yazan alt ajan/oturum paralel çalışacaksa veya uncommitted değişiklik varken ayrı dalda iş açılacaksa başlamadan önce çağır. Worktree/isolation kuralları.
---
# PARALEL ÇALIŞMA: WORKTREE KURALLARI

Mekanizma yerleşik: Agent çağrısında `isolation: "worktree"`, oturumda `EnterWorktree` / `claude -w`. Elle `git worktree add` gerekmez. Kurallar:
- Worktree üst oturumun HEAD'inden değil varsayılan daldan açılır; commit edilmemiş değişiklikler ve `SPEC.md` görünmez. `SPEC.md` içeriğini çağrı istemine göm.
- Ajanların dosya kümeleri ayrık olmalı (örn. `src/api/**` ve `src/ui/**`); çakışan dosya varsa paralel çalıştırma.
- Sonuç her worktree'nin dalındadır; testler geçtikten sonra elle birleştir (`git merge`). Değişiklik yapılmayan worktree kendiliğinden temizlenir.
- `isolation`'ı ajan frontmatter'ına KOYMA; seri SPEC → uygula → test zincirini bozar. Çağrı başına ver.
- Worktree oturumlarında `CLAUDE_PROJECT_DIR` ana depodur (kancalar oradan çalışır).
