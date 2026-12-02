package sim

import (
	"bytes"
	"errors"

	"github.com/mvstii/raft-lab/raft"
)

// shadowSave test gölge deposuna (varsa) aynı Save'i uygular.
func (s *Sim) shadowSave(id uint64, r raft.Ready) error {
	if s.shadow == nil {
		return nil
	}
	return s.shadow[id-1].Save(r.HardState, r.Snapshot, r.Entries)
}

// shadowCheck revive'da gölge deponun Load'unun memDisk ile aynı olduğunu denetler.
func (s *Sim) shadowCheck(id uint64) error {
	if s.shadow == nil {
		return nil
	}
	s.shadowN++
	st, err := s.shadow[id-1].Load()
	if err != nil {
		return err
	}
	hs, ents := st.HardState, st.Entries
	d := &s.disks[id-1]
	if hs != d.hs || len(ents) != len(d.entries) {
		return errors.New("sim: shadow store diverged from memDisk")
	}
	for i, e := range ents {
		o := d.entries[i]
		if e.Term != o.Term || e.Index != o.Index || !bytes.Equal(e.Data, o.Data) {
			return errors.New("sim: shadow store entry diverged from memDisk")
		}
	}
	return nil
}
