// Package transport: düğümler arası ileti taşıyıcısının arayüzü (K43). Yalnız tip/arayüz;
// I/O yok, çekirdeğe (raft, kv) bağımlılık yönü tersine çevrilmez: çekirdek bu paketi
// import etmez. Gerçek gRPC gerçeklemesi H7'de transport/grpc altında gelir.
package transport

import (
	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

// Transport düğümün ağ ucudur.
//
// Send iletileri en-iyi-çaba gönderir (Raft kayıp/yineleme/yeniden sıralamaya dayanıklıdır);
// hata yalnız taşıyıcının kendisi bozulduysa (örn. kapalı) döner, tek tek hedef
// erişilemezliği hata değildir. Recv gelen iletileri verir; Close sonrası kanal kapanır.
// Close tekrar çağrılabilir ve ilk hatayı döner.
type Transport interface {
	Send(msgs []pb.Message) error
	Recv() <-chan pb.Message
	Close() error
}
