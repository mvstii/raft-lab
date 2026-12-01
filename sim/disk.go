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
func (d *memDisk) Save(hs pb.HardState, ents []pb.Entry) error {
	if len(ents) > 0 && (ents[0].Index == 0 || ents[0].Index > uint64(len(d.entries))+1) {
		return errors.New("sim: disk: entry index gap")
	}
	for i := 1; i < len(ents); i++ {
		if ents[i].Index != ents[i-1].Index+1 {
			return errors.New("sim: disk: entry index gap")
		}
	}
	if !pb.IsEmptyHardState(hs) {
		d.hs = hs
	}
	for _, e := range ents {
		var prev uint64
		if e.Index > 1 {
			prev = d.chain[e.Index-2]
		}
		d.entries = append(d.entries[:e.Index-1], e)
		d.chain = append(d.chain[:e.Index-1], chainHash(prev, e))
	}
	return nil
}

// Load kalıcı durumu döndürür (girdi dilimi kopyadır).
func (d *memDisk) Load() (pb.HardState, []pb.Entry, error) {
	return d.hs, append([]pb.Entry(nil), d.entries...), nil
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
