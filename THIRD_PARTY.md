# Üçüncü Taraf Bağımlılıklar ve Lisanslar

Kendi kodumuz MIT (`LICENSE`). Eklenen her bağımlılık buraya yazılır; lisanslar kurulum günü resmî sayfadan doğrulanır.

| Paket | Sürüm | Lisans | Kullanım | Durum |
|---|---|---|---|---|
| go.etcd.io/bbolt | v1.5.0 | MIT | Kalıcı log/durum (3C) | planlandı |
| github.com/anishathalye/porcupine | v1.3.1 | MIT | Doğrusallık denetimi (`kv/kvmodel`; lisans doğrulandı 2026-12-02) | kullanılıyor |
| google.golang.org/grpc | v1.85.0 | Apache-2.0 | Gerçek ağ (H7; H6'da yalnız `transport` arayüz iskeleti, bağımlılık eklenmedi) | planlandı |
| google.golang.org/protobuf | v1.36.12 | BSD-3-Clause | Mesaj tanımları | planlandı |

## Yalnız okuma referansı (kod kopyalanmaz)
- etcd-io/raft v3.7.0 — Apache-2.0
- hashicorp/raft v1.8.0 — MPL-2.0 (dosya bazlı copyleft; kesinlikle kod kopyalama)
