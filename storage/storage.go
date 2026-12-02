// Package storage kalıcı depo arayüzünü tanımlar (HardState + log girdileri).
// Yalnız raft/raftpb içe aktarır; raft/ çekirdeği I/O'suz kalır.
package storage

import pb "github.com/mvstii/raft-lab/raft/raftpb"

// State Load'un döndürdüğü kalıcı durumdur.
type State struct {
	HardState pb.HardState
	Snapshot  pb.Snapshot
	Entries   []pb.Entry
}

// Store bir düğümün kalıcı deposudur.
type Store interface {
	// Save atomik yazar; sıra snap → hs → ents (K26). snap nil olabilir.
	// snap: Index < mevcut hata, == (aynı term) no-op; diskteki snap.Index girdisi
	// snap.Term ise ≤Index silinir, değilse tüm girdiler silinir. hs boş değilse
	// üzerine yazılır; ents boş değilse ents[0].Index'ten itibaren sonek silinip
	// ents eklenir. ents[0].Index ∈ [snap.Index+1, son+1] olmalı (boşluk hata).
	// Sonuç snap.Index ≤ Commit ≤ son olmalı; hata durumunda durum değişmez.
	Save(hs pb.HardState, snap *pb.Snapshot, ents []pb.Entry) error
	// Load kalıcı durumu döndürür; girdiler snap.Index+1'den ardışıktır.
	// Bozuk veride hata döner, panic etmez.
	Load() (State, error)
	// Close depoyu kapatır.
	Close() error
}
