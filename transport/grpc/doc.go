// Package grpc: H7 — gerçek ağ taşıyıcısı (google.golang.org/grpc ile çakışmaz; ileride takma ad).
//
// Tasarım notu (K43, iskelet; bu hafta kod yok):
//   - Servis Raft: tek yönlü akış `Step(stream Message) returns (Ack)`; her eş için bir
//     uzun ömürlü akış, Send iletileri akışa yazar, kopuk akış sessizce yeniden kurulur
//     (ileti kaybı Raft'ça tolere edilir). Gelen iletiler Recv kanalına konur.
//   - Servis KV: `Do(Request) returns (Response)`; istemci kimliği ve seq istek içinde
//     taşınır (yinelenen istek tespiti kv paketinde), lider değilse yönlendirme ipucu döner.
//   - Çekirdek (raft, kv) bu paketi import etmez; raftd transport.Transport arayüzünü
//     bağlar. Zaman/ağ yalnız bu pakette ve cmd/raftd'de bulunur.
package grpc
