package sim

import (
	"errors"

	"github.com/mvstii/raft-lab/raft"
	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

// smState durum makinesi özeti (V1): uygulanan girdilerin chainHash zinciri.
// snapIdx: bu enkarnasyonda bilinen en son snapshot indeksi (Compact tetikleyicisi).
type smState struct {
	index, hash, snapIdx uint64
}

func (m *smState) apply(e raft.Entry) {
	m.index = e.Index
	m.hash = chainHash(m.hash, e)
}

// install snapshot verisini yükler; sim verisi değilse veya KV yükü config ile
// uyuşmuyorsa (kvOn ≠ yük var) hata (K35). KV yükünü çağırana döner.
func (m *smState) install(snap *pb.Snapshot, kvOn bool) ([]byte, error) {
	si, sh, payload, ok := parseSmData(snap.Data)
	if !ok || si != snap.Metadata.Index || kvOn != (len(payload) > 0) {
		return nil, errors.New("sim: snapshot data malformed")
	}
	m.index, m.hash = si, sh
	if si > m.snapIdx {
		m.snapIdx = si
	}
	return payload, nil
}

// kvOn KV durum makinesi açık mı (K35). Config.KV adım 7'de gelir; o zamana dek kapalı.
func (s *Sim) kvOn() bool { return false }

// maybeCompact Every doluysa düğümü applied'a kadar kırpar (K21). Hata yutulmaz
// (ErrCompacted/ErrUnavailable yarış durumları hariç).
func (s *Sim) maybeCompact(id uint64, n raft.Node) error {
	every := s.cfg.Snapshot.Every
	m := &s.sm[id-1]
	if every == 0 || m.index < m.snapIdx+every {
		return nil
	}
	err := n.Compact(m.index, smData(m.index, m.hash))
	switch {
	case err == nil:
		m.snapIdx = m.index
	case errors.Is(err, raft.ErrCompacted), errors.Is(err, raft.ErrUnavailable):
	default:
		return err
	}
	return nil
}

// traceIndex iz olayının Index değeri: MsgSnap için snap.Index (K29), diğerleri m.Index.
func traceIndex(m pb.Message) uint64 {
	if m.Type == pb.MsgSnap && m.Snapshot != nil {
		return m.Snapshot.Metadata.Index
	}
	return m.Index
}
