package sim

import (
	"errors"

	"github.com/mvstii/raft-lab/raft"
	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

// memDisk bir düğümün "kalıcı" deposudur; düğüm ölünce korunur.
type memDisk struct {
	hs      raft.HardState
	entries []raft.Entry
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
		d.entries = append(d.entries[:e.Index-1], e)
	}
	return nil
}
