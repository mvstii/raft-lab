# Üçüncü Taraf Bağımlılıklar ve Lisanslar

Kendi kodumuz MIT (`LICENSE`). Eklenen her bağımlılık buraya yazılır; lisanslar kurulum günü resmî sayfadan doğrulanır.

| Paket | Sürüm | Lisans | Kullanım | Durum |
|---|---|---|---|---|
| go.etcd.io/bbolt | v1.5.0 | MIT | Kalıcı log/durum (3C) | kullanılıyor |
| github.com/anishathalye/porcupine | v1.3.1 | MIT | Doğrusallık denetimi (`kv/kvmodel`; lisans doğrulandı 2026-12-02) | kullanılıyor |
| google.golang.org/grpc | v1.85.0 | Apache-2.0 | Gerçek ağ taşıyıcısı (H7; lisans modül `LICENSE` dosyasından doğrulandı 2026-12-03) | kullanılıyor |
| google.golang.org/protobuf | v1.36.12 | BSD-3-Clause | `protowire` ile elle wire kodlama (K44; lisans modül `LICENSE` dosyasından doğrulandı 2026-12-03) | kullanılıyor |

grpc ile gelen dolaylı bağımlılıklar (`go.mod`): golang.org/x/net, x/text, x/sys, google.golang.org/genproto/googleapis/rpc.

## Yalnız okuma referansı (kod kopyalanmaz)
- etcd-io/raft v3.7.0 — Apache-2.0
- hashicorp/raft v1.8.0 — MPL-2.0 (dosya bazlı copyleft; kesinlikle kod kopyalama)
