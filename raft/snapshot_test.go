package raft

import (
	"errors"
	"testing"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

// appliedNode 1..5 (term 1) girdili, commit=4, Ready/Advance ile applied=4, stabled=5.
func appliedNode(t *testing.T) *node {
	t.Helper()
	c := baseConfig()
	for i := uint64(1); i <= 5; i++ {
		c.Entries = append(c.Entries, Entry{Term: 1, Index: i})
	}
	c.HardState = pb.HardState{Term: 1, Commit: 4}
	n := mustNode(t, c).(*node)
	if err := n.Compact(1, nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Compact before apply: %v", err)
	}
	n.Advance(n.Ready())
	if n.applied != 4 || n.stabled != 5 {
		t.Fatalf("applied=%d stabled=%d", n.applied, n.stabled)
	}
	return n
}

func TestCompactRange(t *testing.T) {
	n := appliedNode(t)
	if err := n.Compact(0, nil); !errors.Is(err, ErrCompacted) {
		t.Fatalf("Compact(0): %v", err)
	}
	if err := n.Compact(5, nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Compact(5>applied): %v", err)
	}
	if err := n.Compact(9, nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Compact(9): %v", err)
	}
	d := []byte("abc")
	if err := n.Compact(3, d); err != nil {
		t.Fatal(err)
	}
	d[0] = 'X' // çağıranın değişikliği snapshot'a sızmamalı
	if string(n.snapData) != "abc" || n.snap != (pb.SnapshotMetadata{Index: 3, Term: 1}) {
		t.Fatalf("snap=%+v data=%q", n.snap, n.snapData)
	}
	if n.lastIndex() != 5 || len(n.log) != 2 || n.term(3) != 1 || n.term(2) != 0 || !n.compacted(2) {
		t.Fatalf("log after compact wrong: last=%d len=%d", n.lastIndex(), len(n.log))
	}
	for _, i := range []uint64{3, 2, 1} {
		if err := n.Compact(i, nil); !errors.Is(err, ErrCompacted) {
			t.Fatalf("Compact(%d) after snap=3: %v", i, err)
		}
	}
	if err := n.Compact(4, nil); err != nil || n.snap.Index != 4 || n.lastIndex() != 5 {
		t.Fatalf("Compact(4): %v snap=%+v", err, n.snap)
	}
	// stabled sınırı: applied=4 ama stabled=2 iken 3 kırpılamaz
	m := appliedNode(t)
	m.stabled = 2
	if err := m.Compact(3, nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Compact above stabled: %v", err)
	}
}

func TestReadySnapshotUntilAdvance(t *testing.T) {
	n := appliedNode(t)
	if r := n.Ready(); r.Snapshot != nil {
		t.Fatalf("unexpected snapshot: %+v", r.Snapshot)
	}
	if err := n.Compact(3, []byte("s3")); err != nil {
		t.Fatal(err)
	}
	r := n.Ready()
	if r.Snapshot == nil || r.Snapshot.Metadata != (pb.SnapshotMetadata{Index: 3, Term: 1}) || string(r.Snapshot.Data) != "s3" || r.IsEmpty() {
		t.Fatalf("Ready.Snapshot = %+v", r.Snapshot)
	}
	if r2 := n.Ready(); r2.Snapshot == nil || r2.Snapshot.Metadata.Index != 3 {
		t.Fatal("snapshot must repeat until Advance")
	}
	// Ready ile Advance arasında ikinci Compact: sonraki Ready yeni olanı verir.
	if err := n.Compact(4, []byte("s4")); err != nil {
		t.Fatal(err)
	}
	n.Advance(r)
	r3 := n.Ready()
	if r3.Snapshot == nil || r3.Snapshot.Metadata.Index != 4 || string(r3.Snapshot.Data) != "s4" {
		t.Fatalf("second snapshot lost: %+v", r3.Snapshot)
	}
	n.Advance(r3)
	if r4 := n.Ready(); r4.Snapshot != nil {
		t.Fatalf("snapshot repeated after Advance: %+v", r4.Snapshot)
	}
}

func TestCommittedAfterSnapshotIndex(t *testing.T) {
	n := appliedNode(t)
	n.stabled = 4 // 5. girdi henüz diskte değil
	if err := n.Compact(4, []byte("s")); err != nil {
		t.Fatal(err)
	}
	n.hs.Commit = 5
	r := n.Ready()
	if r.Snapshot == nil || len(r.Entries) != 1 || r.Entries[0].Index != 5 ||
		len(r.Committed) != 1 || r.Committed[0].Index != 5 {
		t.Fatalf("Ready = %+v", r)
	}
	n.Advance(r)
	if n.applied != 5 || n.stabled != 5 || n.prevSnap.Index != 4 {
		t.Fatalf("applied=%d stabled=%d prevSnap=%+v", n.applied, n.stabled, n.prevSnap)
	}
}

func TestAdvanceWithSnapshotStaleStillPanics(t *testing.T) {
	n := appliedNode(t)
	if err := n.Compact(3, nil); err != nil {
		t.Fatal(err)
	}
	r := n.Ready()
	n.Advance(r)
	defer func() {
		if recover() == nil {
			t.Fatal("second Advance of same Ready must panic")
		}
	}()
	n.Advance(r)
}

func TestCompactTooLarge(t *testing.T) {
	n := appliedNode(t)
	if err := n.Compact(3, make([]byte, pb.MaxSnapshotData+1)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Compact too large: %v", err)
	}
	if n.snap.Index != 0 || len(n.log) != 5 {
		t.Fatalf("state changed after rejected Compact: snap=%+v len=%d", n.snap, len(n.log))
	}
	if err := n.Compact(3, make([]byte, pb.MaxSnapshotData)); err != nil {
		t.Fatalf("Compact at limit: %v", err)
	}
}
