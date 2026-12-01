package sim

import (
	"encoding/binary"
	"errors"
	"hash/fnv"

	"github.com/mvstii/raft-lab/raft"
	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

// memDisk bir düğümün "kalıcı" deposudur; düğüm ölünce korunur.
type memDisk struct {
	hs      raft.HardState
	entries []raft.Entry
	chain   []uint64 // chain[i]: girdi i+1'e kadar FNV-64a zincir hash'i (LogMatching)
}

// Save Ready'nin kalıcı kısmını yazar: HardState doluysa üzerine yazar; girdiler
// indeksle sondan kesilip eklenir (çakışan sonek silinir).
func (d *memDisk) Save(r raft.Ready) error {
	if !pb.IsEmptyHardState(r.HardState) {
		d.hs = r.HardState
	}
	for _, e := range r.Entries {
		if e.Index == 0 || e.Index > uint64(len(d.entries))+1 {
			return errors.New("sim: disk: entry index gap")
		}
		var prev uint64
		if e.Index > 1 {
			prev = d.chain[e.Index-2]
		}
		d.entries = append(d.entries[:e.Index-1], e)
		d.chain = append(d.chain[:e.Index-1], chainHash(prev, e))
	}
	return nil
}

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
