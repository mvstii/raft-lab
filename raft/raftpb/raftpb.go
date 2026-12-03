// Package raftpb: Raft mesaj tipleri. Elle yazılmış saf Go değer tipleridir;
// alan adları ve tipleri ileride protobuf ile birebir eşlenecek şekilde seçilmiştir
// (uint64, int32 enum, []byte). Yalnız strconv içe aktarır.
package raftpb

import "strconv"

// MessageType mesaj türü (proto int32 enum karşılığı).
type MessageType int32

const (
	MsgNone MessageType = iota
	MsgHup
	MsgHeartbeat
	MsgHeartbeatResp
	MsgVote
	MsgVoteResp
	MsgApp
	MsgAppResp
	MsgSnap
)

func (t MessageType) String() string {
	switch t {
	case MsgNone:
		return "MsgNone"
	case MsgHup:
		return "MsgHup"
	case MsgHeartbeat:
		return "MsgHeartbeat"
	case MsgHeartbeatResp:
		return "MsgHeartbeatResp"
	case MsgVote:
		return "MsgVote"
	case MsgVoteResp:
		return "MsgVoteResp"
	case MsgApp:
		return "MsgApp"
	case MsgAppResp:
		return "MsgAppResp"
	case MsgSnap:
		return "MsgSnap"
	}
	return "MessageType(" + strconv.Itoa(int(t)) + ")"
}

// Entry log girdisi.
type Entry struct {
	Term, Index uint64
	Data        []byte
}

// HardState kalıcı durum.
type HardState struct {
	Term, Vote, Commit uint64
}

// SnapshotMetadata anlık görüntü üst verisi.
type SnapshotMetadata struct {
	Index, Term uint64
}

// MaxSnapshotData Snapshot.Data üst sınırı (bayt); çekirdek, depolar ve sim aynı sınırı paylaşır.
const MaxSnapshotData = 64 << 20

// Snapshot anlık görüntü.
type Snapshot struct {
	Metadata SnapshotMetadata
	Data     []byte
}

// Message düğümler arası mesaj.
type Message struct {
	Type                                   MessageType
	From, To, Term, LogTerm, Index, Commit uint64
	Entries                                []Entry
	Reject                                 bool
	RejectHint                             uint64    // MsgAppResp reddinde: lider next için ipucu (K9)
	Snapshot                               *Snapshot // MsgSnap: parçasız tek mesaj anlık görüntü (K24)
	Context                                uint64    // ReadIndex turu; MsgApp/MsgSnap taşır, MsgAppResp yankılar; 0 = yok (K45)
}

// IsEmptyHardState h'nin sıfır değer olup olmadığını söyler.
func IsEmptyHardState(h HardState) bool { return h == HardState{} }
