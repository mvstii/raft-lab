# Demo videosu senaryosu (2-3 dk)

| süre | ekran | söylenecek |
|---|---|---|
| 0:00-0:20 | README başı | "Sıfırdan Raft. İddia: sunucuları öldür, ağı kopar, veri kaybolmasın." |
| 0:20-0:50 | `go run ./cmd/raftsim -seed 7 -nodes 5 -duration 30s -faults all -trace out.jsonl` iki kez | "Aynı tohum, aynı hash: her hata tek sayıyla tekrar eder." |
| 0:50-1:30 | `viewer/index.html` + `out.jsonl`: bir lider ölümü ve bölünme | "Liderin ölümü, yeni seçim, logun yakalanması." |
| 1:30-1:55 | `go run ./cmd/raftsim -hunt 300 -bug all` | "Bilerek eklenen hataları simülatör yakalıyor; birini yakalayamıyor." |
| 1:55-2:40 | 5 `raftd` terminali, `raftctl put`, `status`, lideri Ctrl+C, `get` | "Gerçek küme: lider ölür, değer yerinde." |
| 2:40-2:55 | nightly rozeti | "Her gece yapılandırma başına 10.000 tohum." |

Kayıttan önce `data/` klasörünü sil; terminal yazı tipini büyüt.
