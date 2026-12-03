package raft

import (
	"errors"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

// Compact hata değişkenleri (K22).
var (
	ErrCompacted   = errors.New("raft: index already compacted")
	ErrUnavailable = errors.New("raft: index beyond applied/stabled")
	ErrTooLarge    = errors.New("raft: snapshot data exceeds MaxSnapshotData")
)

// Compact bellek logunu index'e kadar (dahil) kırpar ve (index, term(index), data)
// snapshot'ını Ready.Snapshot olarak sıraya koyar (K22). index ≤ snap.Index için
// ErrCompacted; index > min(applied, stabled) için ErrUnavailable. data kopyalanır.
func (n *node) Compact(index uint64, data []byte) error {
	if index <= n.snap.Index {
		return ErrCompacted
	}
	if index > min(n.applied, n.stabled) {
		return ErrUnavailable
	}
	if len(data) > pb.MaxSnapshotData {
		return ErrTooLarge
	}
	meta := pb.SnapshotMetadata{Index: index, Term: n.term(index)}
	n.log = append([]Entry(nil), n.log[index-n.snap.Index:]...)
	n.snap = meta
	n.snapData = append([]byte(nil), data...)
	return nil
}

// wellFormedSnap nil, sıfır Index/Term, mesaj term'inden büyük snapshot term'i veya MaxSnapshotData'yı aşan veriyi eler.
func wellFormedSnap(m pb.Message) bool {
	s := m.Snapshot
	return s != nil && s.Metadata.Index != 0 && s.Metadata.Term != 0 && s.Metadata.Term <= m.Term && len(s.Data) <= pb.MaxSnapshotData
}

// handleSnapshot takipçi tarafı (K24). m.Term == n.hs.Term varsayılır. Bozuk mesaj
// yanıtsız yok sayılır (K12). snap.Index ≤ commit eski/çift: ack = commit, kurulum yok.
// Aksi halde eşleşen girdiye denkse sonek korunur, değilse log boşaltılır.
func (n *node) handleSnapshot(m pb.Message) {
	if !wellFormedSnap(m) {
		return
	}
	switch n.state {
	case StateLeader:
		return // aynı term'de ikinci lider yok (K5)
	case StateCandidate:
		n.becomeFollower(n.hs.Term, m.From)
	default:
		n.lead = m.From
		n.resetElectionTimer()
	}
	resp := pb.Message{Type: pb.MsgAppResp, From: n.id, To: m.From, Term: n.hs.Term, Context: m.Context}
	meta := m.Snapshot.Metadata
	if meta.Index <= n.hs.Commit && !n.bugs.Has(BugStaleSnapshot) {
		resp.Index = n.hs.Commit
		n.msgs = append(n.msgs, resp)
		return
	}
	if n.matchTerm(meta.Index, meta.Term) {
		n.log = append([]Entry(nil), n.log[meta.Index-n.snap.Index:]...)
		n.stabled = max(n.stabled, meta.Index)
	} else {
		n.log = nil
		n.stabled = meta.Index
	}
	n.snap = meta
	n.snapData = append([]byte(nil), m.Snapshot.Data...)
	n.hs.Commit = meta.Index
	// K30 stale-snapshot: geri giden kurulumda applied/stabled snapshot'ın önüne geçmesin (panic yerine veri bozulması).
	n.applied = min(n.applied, meta.Index)
	n.stabled = min(n.stabled, n.lastIndex())
	resp.Index = meta.Index
	if n.bugs.Has(BugSnapIndexShift) {
		resp.Index++
	}
	n.msgs = append(n.msgs, resp)
}
