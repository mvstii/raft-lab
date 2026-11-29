# SPEC.md — Aktif Görev: 1. Hafta · İskelet ve sahte dünya (TEMEL)

Kaynak: `plan_03_raft.pdf` §6 Hafta 1 + Teknik Ek B/C. Genel bağlam: `PROJE.md`.

## Ön koşullar (Adım 0, 1-3. gün)
- [ ] Raft makalesi §5 okundu, RaftScope'ta lider ölümü izlendi.
- [x] Karar: repo GitHub açık (2026-11-30).
- [x] Karar: lisans MIT → `LICENSE` + `THIRD_PARTY.md` eklendi.
- [ ] Karar: iz formatı (öneri JSONL) — 1. haftada iz yazıcı yazıldığı için şimdi kesinleştir.
- [ ] Go 1.27.4 kurulu (`go version`).

## Hedefler
1. [ ] `go.mod`: `go 1.27` + `toolchain go1.27.4`; modül yolu `github.com/mvstii/raft-lab`.
2. [ ] Bağımlılıklar sabit: `go.etcd.io/bbolt@v1.5.0`, `github.com/anishathalye/porcupine@v1.3.1`.
3. [ ] Klasör iskeleti: `raft/ sim/ kv/ transport/grpc/ cmd/raftd/ cmd/raftsim/ viewer/`.
4. [ ] `.githooks/pre-commit`: gofmt + go vet + gitleaks (mevcut kancaya Go adımlarını ekle); `git config core.hooksPath .githooks`.
5. [ ] CI (GitHub Actions, ubuntu-latest): `go test -race ./...` + 500 tohumluk kısa simülasyon her push'ta.
6. [ ] `raft/node.go`: `Node` arayüzü (`Step`, `Tick`, `Propose`, `Ready`, `Advance`) ve `Ready` struct'ı — plandaki sözleşmeyle birebir.
7. [ ] Boş Ready döngüsü: `for { r := n.Ready(); disk.Save(r); net.Send(r.Messages); kv.Apply(r.Committed); n.Advance(r) }`.
8. [ ] `sim/`: tohumlu PCG (`math/rand/v2`), sahte saat (1 tık = 10 ms), mesaj kuyruğu, düğüm öldür/dirilt.
9. [ ] JSONL iz yazıcı + iz hash'i (aynı tohum → aynı hash).
10. [ ] Import denetim testi: `raft/` paketinde `time`, `net`, `os` import'u ve `go` ifadesi yok.
11. [ ] `cmd/raftsim`: `-seed`, `-trace out.jsonl` bayrakları.

## Kabul ölçütü (hafta sonu kanıtı)
- `raftsim -seed 1` boş düğümlerle 10 sn simüle eder; iki koşunun iz hash'i aynı.
- `go test ./...` yeşil; import denetim testi geçiyor.

## Kurallar / riskler
- Çekirdek saat okumaz, ağa yazmaz, goroutine açmaz (projenin taşıyıcı kararı).
- Map gezinme sırası determinizmi bozar → sıralı dilim kullan.
- Mesajlar diske yazımdan SONRA gönderilir (Ready sırası).
