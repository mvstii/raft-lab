# SPEC.md — Aktif Görev: 8. Hafta · Cila ve yayın (`v1.0`)
Dal `feat/hafta8-yayin`. Bağlam: `PROJE.md` (değişmez kurallar ve kararlar geçerli). H7 SPEC ve ölçümleri: `git show f08f0f0:SPEC.md`.
Kaynak `plan_03_raft.pdf` 8. Hafta: "README: mimari şeması, 'nasıl tekrar üretilir', rozetler. 2-3 dk demo videosu. Blog: 'Raft'ımda bulduğum 3 hata ve tohumları'. Kendi README'ni yabancı gözüyle oku; kurulum adımlarını temiz makinede dene."
**Kanıt:** `v1.0` etiketi, video linki, blog yayında.

## Kurallar
- README'deki her sayı bir komutla üretilir veya kaynağı (koşu, ortam) yazılır. Tutmayan hedef (netem p99, yazma/sn) gizlenmez.
- Blog yalnız git geçmişi / SPEC kaydıyla doğrulanabilen hataları anlatır; bilerek eklenen bayraklar "bulunan hata" diye sunulmaz.
- Çekirdek davranışı değişmez; altın hash'ler aynı kalır.

## Hedefler
1. - [x] README yeniden yazımı: durum, rozetler (ci, nightly), hızlı başlangıç (sim + 5 düğümlü küme), tekrar üretme, mimari şeması, klasörler, kanıt tabloları (hunt, ölçüm), sınırlar, yol haritası.
2. - [x] `THIRD_PARTY.md`: bbolt "planlandı" → "kullanılıyor" (lisans doğrulaması).
3. - [x] 10.000 tohum iddiası: güncel main'de yeşil gecelik koşu linki README'de.
4. - [x] Temiz kurulum denemesi: README komutları sıfır klonda (kullanıcı veya izinle). 2026-12-17: aynı Windows makinede sıfır klonda raftsim, test, hunt, küme, raftbench tamam; `-race` ve netem denenmedi; yazma c=64 3408/sn (README 4566-5082).
5. - [x] Blog taslağı `docs/blog.md`: 3 hata, her biri commit + tekrar komutu.
6. - [x] Video senaryosu `docs/video.md` (2-3 dk); kayıt ve yükleme kullanıcıda.
7. - [ ] PR → CI yeşil → main → `v1.0` etiketi (onayla); PROJE.md durum ve devir notu.

## Kullanıcıda
README "Bu hafta öğrendiğim" (H3-H7 kendi cümleleri), makine bilgisi (ölçüm tablosu), görüntüleyici denemesi, video kaydı, blog yayını, `zz_synctest/` silme.

## Kapsam dışı (H8 backlog, yayını bekletmez)
Pre-Vote; H6 (a)-(e); netem failover ayarı; nightly.yml action SHA sabitleme.
