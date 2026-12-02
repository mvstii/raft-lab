package sim

import (
	"encoding/binary"
	"errors"
	"hash/fnv"

	"github.com/mvstii/raft-lab/raft"
	pb "github.com/mvstii/raft-lab/raft/raftpb"
	"github.com/mvstii/raft-lab/storage"
)

// memDisk bir düğümün "kalıcı" deposudur; düğüm ölünce korunur.
type memDisk struct {
	hs      raft.HardState
	entries []raft.Entry
	chain   []uint64 // chain[i]: girdi i+1'e kadar FNV-64a zincir hash'i (LogMatching)
}

// Save storage.Store: HardState boş değilse üzerine yazılır; girdiler indeksle
// sondan kesilip eklenir (çakışan sonek silinir). Boşlukta hata, durum değişmez.
func (d *memDisk) Save(hs pb.HardState, snap *pb.Snapshot, ents []pb.Entry) error {
	if snap != nil {
		return errors.New("sim: disk: snapshot not supported yet")
	}
	if len(ents) > 0 && (ents[0].Index == 0 || ents[0].Index > uint64(len(d.entries))+1) {
		return errors.New("sim: disk: entry index gap")
	}
	for i := 1; i < len(ents); i++ {
		if ents[i].Index != ents[i-1].Index+1 {
			return errors.New("sim: disk: entry index gap")
		}
	}
	if pb.IsEmptyHardState(hs) && len(ents) == 0 {
		return nil
	}
	// Sonuç durumu kalıcı depo kuralına uymalı (boltstore.Load ile aynı); aksi halde değişmez.
	rhs := d.hs
	if !pb.IsEmptyHardState(hs) {
		rhs = hs
	}
	newLast, newLastTerm := uint64(len(d.entries)), uint64(0)
	if newLast > 0 {
		newLastTerm = d.entries[newLast-1].Term
	}
	if n := len(ents); n > 0 {
		newLast, newLastTerm = ents[n-1].Index, ents[n-1].Term
	}
	if rhs.Commit > newLast {
		return errors.New("sim: disk: commit beyond last index")
	}
	if newLast > 0 && rhs.Term < newLastTerm {
		return errors.New("sim: disk: hardstate term below last entry term")
	}
	d.apply(rhs, ents)
	return nil
}

// apply doğrulamasız yazar (Save'in çekirdeği; invaryant testleri bozuk durum kurmak için de kullanır).
func (d *memDisk) apply(rhs pb.HardState, ents []pb.Entry) {
	d.hs = rhs
	for _, e := range ents {
		var prev uint64
		if e.Index > 1 {
			prev = d.chain[e.Index-2]
		}
		d.entries = append(d.entries[:e.Index-1], e)
		d.chain = append(d.chain[:e.Index-1], chainHash(prev, e))
	}
}

// Load kalıcı durumu döndürür (girdi dilimi kopyadır).
func (d *memDisk) Load() (storage.State, error) {
	return storage.State{HardState: d.hs, Entries: append([]pb.Entry(nil), d.entries...)}, nil
}

// Close no-op'tur (bellek diski düğüm ölünce de korunur).
func (d *memDisk) Close() error { return nil }

var _ storage.Store = (*memDisk)(nil)

// dataHash girdi verisinin FNV-64a özeti.
func dataHash(b []byte) uint64 {
	h := fnv.New64a()
	_, _ = h.Write(b)
	return h.Sum64()
}

// chainHash önceki zincir hash'ine (term, index, veri) ekler.
func chainHash(prev uint64, e raft.Entry) uint64 {
	var b [32]byte
	binary.LittleEndian.PutUint64(b[0:], prev)
	binary.LittleEndian.PutUint64(b[8:], e.Term)
	binary.LittleEndian.PutUint64(b[16:], e.Index)
	binary.LittleEndian.PutUint64(b[24:], dataHash(e.Data))
	h := fnv.New64a()
	_, _ = h.Write(b[:])
	return h.Sum64()
}
