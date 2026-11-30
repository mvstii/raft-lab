package raft

import (
	"reflect"
	"testing"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

func nodeWithLog(t *testing.T, terms ...uint64) *node {
	t.Helper()
	c := baseConfig()
	var hs pb.HardState
	for i, tm := range terms {
		c.Entries = append(c.Entries, Entry{Term: tm, Index: uint64(i) + 1})
		hs.Term = tm
	}
	c.HardState = hs
	return mustNode(t, c).(*node)
}

func TestLogTermBounds(t *testing.T) {
	n := nodeWithLog(t, 1, 1, 3)
	if n.lastIndex() != 3 {
		t.Fatalf("lastIndex = %d", n.lastIndex())
	}
	for i, want := range map[uint64]uint64{0: 0, 1: 1, 2: 1, 3: 3, 4: 0, 1 << 63: 0} {
		if got := n.term(i); got != want {
			t.Fatalf("term(%d) = %d, want %d", i, got, want)
		}
	}
	if !n.matchTerm(0, 0) || !n.matchTerm(3, 3) || n.matchTerm(3, 1) || n.matchTerm(4, 3) {
		t.Fatal("matchTerm wrong")
	}
	if e := nodeWithLog(t); e.lastIndex() != 0 || e.term(1) != 0 || !e.matchTerm(0, 0) {
		t.Fatal("empty log bounds wrong")
	}
}

func TestReadyEntriesFromStabled(t *testing.T) {
	n := nodeWithLog(t, 1, 1)
	if r := n.Ready(); len(r.Entries) != 0 {
		t.Fatalf("restored entries re-emitted: %+v", r.Entries)
	}
	n.log = append(n.log, Entry{Term: 1, Index: 3}, Entry{Term: 1, Index: 4})
	r := n.Ready()
	if !reflect.DeepEqual(r.Entries, n.log[2:]) {
		t.Fatalf("Entries = %+v", r.Entries)
	}
	n.Advance(r)
	if r := n.Ready(); len(r.Entries) != 0 || n.stabled != 4 {
		t.Fatalf("after Advance: %+v stabled=%d", r, n.stabled)
	}
}

func TestAdvanceAfterTruncateKeepsUnstable(t *testing.T) {
	n := nodeWithLog(t, 1, 1)
	n.log = append(n.log, Entry{Term: 1, Index: 3}, Entry{Term: 1, Index: 4})
	r := n.Ready() // 3,4 (term 1) yolda
	if !n.truncateAppend([]Entry{{Term: 2, Index: 3}}) {
		t.Fatal("truncateAppend refused")
	}
	if n.stabled != 2 || n.lastIndex() != 3 || n.term(3) != 2 {
		t.Fatalf("stabled=%d last=%d term3=%d", n.stabled, n.lastIndex(), n.term(3))
	}
	n.Advance(r) // eski Ready: term uyuşmuyor, stabled ilerlememeli
	if n.stabled != 2 {
		t.Fatalf("stabled advanced over replaced entry: %d", n.stabled)
	}
	if r2 := n.Ready(); len(r2.Entries) != 1 || r2.Entries[0].Term != 2 {
		t.Fatalf("replacement not pending: %+v", r2.Entries)
	}
}

func TestTruncateAppendRules(t *testing.T) {
	n := nodeWithLog(t, 1, 1, 2)
	n.hs.Commit = 2
	if !n.truncateAppend([]Entry{{Term: 1, Index: 2}}) || n.lastIndex() != 3 {
		t.Fatal("matching shorter suffix must not truncate")
	}
	if n.truncateAppend([]Entry{{Term: 5, Index: 2}}) || n.lastIndex() != 3 {
		t.Fatal("conflict at <=commit must be refused without change")
	}
	if !n.truncateAppend([]Entry{{Term: 3, Index: 3}, {Term: 3, Index: 4}}) || n.lastIndex() != 4 || n.term(3) != 3 {
		t.Fatal("conflict above commit must replace suffix")
	}
}
