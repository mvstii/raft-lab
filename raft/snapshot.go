package raft

import (
	"errors"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

// Compact hata değişkenleri (K22).
var (
	ErrCompacted   = errors.New("raft: index already compacted")
	ErrUnavailable = errors.New("raft: index beyond applied/stabled")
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
	meta := pb.SnapshotMetadata{Index: index, Term: n.term(index)}
	n.log = append([]Entry(nil), n.log[index-n.snap.Index:]...)
	n.snap = meta
	n.snapData = append([]byte(nil), data...)
	return nil
}
