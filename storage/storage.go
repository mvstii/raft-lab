// Package storage kalıcı depo arayüzünü tanımlar (HardState + log girdileri).
// Yalnız raft/raftpb içe aktarır; raft/ çekirdeği I/O'suz kalır.
package storage

import pb "github.com/mvstii/raft-lab/raft/raftpb"

// Store bir düğümün kalıcı deposudur.
type Store interface {
	// Save atomik yazar: hs boş değilse üzerine yazılır; ents boş değilse
	// ents[0].Index'ten itibaren sonek silinip ents eklenir. ents[0].Index
	// 0 ise ya da son indeks+1'den büyükse (boşluk) hata döner ve durum değişmez.
	// Girdiler ardışık indeksli olmalıdır.
	Save(hs pb.HardState, ents []pb.Entry) error
	// Load kalıcı durumu döndürür; girdiler indeks 1'den ardışıktır.
	// Bozuk veride hata döner, panic etmez.
	Load() (pb.HardState, []pb.Entry, error)
	// Close depoyu kapatır.
	Close() error
}
