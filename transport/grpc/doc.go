// Package grpc: gerçek ağ taşıyıcısı (google.golang.org/grpc burada ggrpc takma adıyla).
//
// Üretilmiş kod yoktur (K44): "raftwire" codec'i (wire paketi) ve elle ServiceDesc.
//
//   - Eş dinleyicisi (Transport): raftlab.wire.Raft/Stream, istemci akışı. Her eş için bir
//     gönderici goroutine + sınırlı kuyruk; kopuk akış üstel geri çekilmeyle yeniden kurulur,
//     ileti kaybı Raft'ça tolere edilir (K48). Alma sınırı 72 MiB.
//   - İstemci dinleyicisi (APIServer): raftlab.wire.KV/Do ve /Status; Handler'ı sürücü
//     gerçekler. Alma sınırı 2 MiB. gRPC sınırı sunucu geneli olduğundan ayrı porttur (K49).
//   - TLS/kimlik yoktur: loopback dışı dinleme açık izin ister.
//
// Çekirdek (raft, kv) bu paketi import etmez.
package grpc
