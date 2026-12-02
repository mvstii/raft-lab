package sim

import (
	"testing"

	"github.com/mvstii/raft-lab/raft"
	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

// snapSetup: düğüm 1 diskinde 1..5 (term 1) commit 5; küresel zincir kaydı afterSave ile oluşur.
func snapSetup(t *testing.T) (*invariants, []memDisk) {
	t.Helper()
	v, disks := newInvariants(2), make([]memDisk, 2)
	put(t, &disks[0], 1, 5, []uint64{1, 1, 1, 1, 1}, "a", "b", "c", "d", "e")
	if n, d := v.afterSave(1, disks, 0, 1, 1); n != "" {
		t.Fatalf("setup: %s %s", n, d)
	}
	return v, disks
}

// goodSnap düğüm 1'in zincirinden 3. indekste doğru snapshot kurar.
func goodSnap(disks []memDisk, idx uint64) pb.Snapshot {
	h, _ := disks[0].chainAt(idx)
	return pb.Snapshot{Metadata: pb.SnapshotMetadata{Index: idx, Term: 1}, Data: smData(idx, h)}
}

func TestSnapshotConsistencyOK(t *testing.T) {
	v, disks := snapSetup(t)
	disks[1].applySnap(goodSnap(disks, 3), true)
	disks[1].apply(raft.HardState{Term: 1, Commit: 3}, nil)
	n, d := v.afterSave(2, disks, 0, 1, 0)
	wantName(t, n, d, "")
}

func TestSnapshotConsistencyDetectsBadTerm(t *testing.T) {
	v, disks := snapSetup(t)
	s := goodSnap(disks, 3)
	s.Metadata.Term = 2
	disks[1].applySnap(s, true)
	disks[1].apply(raft.HardState{Term: 2, Commit: 3}, nil)
	n, d := v.afterSave(2, disks, 0, 2, 0)
	wantName(t, n, d, "SnapshotConsistency")
}

func TestSnapshotConsistencyDetectsBadData(t *testing.T) {
	v, disks := snapSetup(t)
	s := goodSnap(disks, 3)
	s.Data = smData(3, 12345)
	disks[1].applySnap(s, true)
	disks[1].apply(raft.HardState{Term: 1, Commit: 3}, nil)
	n, d := v.afterSave(2, disks, 0, 1, 0)
	wantName(t, n, d, "SnapshotConsistency")
}

func TestSnapshotMonotonicDetects(t *testing.T) {
	v, disks := snapSetup(t)
	disks[1].applySnap(goodSnap(disks, 3), true)
	disks[1].apply(raft.HardState{Term: 1, Commit: 3}, nil)
	if n, d := v.afterSave(2, disks, 0, 1, 0); n != "" {
		t.Fatalf("%s %s", n, d)
	}
	older := goodSnap(disks, 2)
	n, d := v.beforeSave(2, &older)
	wantName(t, n, d, "SnapshotMonotonic")
	same := goodSnap(disks, 3)
	n, d = v.beforeSave(2, &same)
	wantName(t, n, d, "")
	n, d = v.beforeSave(2, nil)
	wantName(t, n, d, "")
}

func TestCompactedPrefixCommittedDetects(t *testing.T) {
	v, disks := snapSetup(t)
	disks[1].applySnap(goodSnap(disks, 3), true)
	disks[1].apply(raft.HardState{Term: 1, Commit: 2}, nil) // Commit < snap.Index
	n, d := v.afterSave(2, disks, 0, 1, 0)
	wantName(t, n, d, "CompactedPrefixCommitted")
}

func TestInstallRollbackDetects(t *testing.T) {
	v := newInvariants(1)
	v.lastApply[0] = 7
	n, d := v.onInstall(1, 5)
	wantName(t, n, d, "CompactedPrefixCommitted")
}

func TestPersistBeforeSendMsgSnap(t *testing.T) {
	v, disks := snapSetup(t)
	disks[1].applySnap(goodSnap(disks, 3), true)
	disks[1].apply(raft.HardState{Term: 1, Commit: 3}, nil)
	ok := pb.Message{Type: pb.MsgSnap, Term: 1, Snapshot: &pb.Snapshot{Metadata: pb.SnapshotMetadata{Index: 3, Term: 1}}}
	if det := v.persistBeforeSend(&disks[1], ok); det != "" {
		t.Fatal(det)
	}
	bad := pb.Message{Type: pb.MsgSnap, Term: 1, Snapshot: &pb.Snapshot{Metadata: pb.SnapshotMetadata{Index: 4, Term: 1}}}
	if det := v.persistBeforeSend(&disks[1], bad); det == "" {
		t.Fatal("unpersisted snapshot not detected")
	}
}
