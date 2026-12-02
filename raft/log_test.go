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

// snapNode snap.Index=5, snap.Term=2 olan elle kurulu düğümdür (K23); girdiler
// 6.. indeksinden terms ile; stabled=lastIndex, applied=5, commit=5.
func snapNode(t *testing.T, terms ...uint64) *node {
	t.Helper()
	c := baseConfig()
	hs := pb.HardState{Term: 9}
	c.HardState = hs
	n := mustNode(t, c).(*node)
	n.snap = pb.SnapshotMetadata{Index: 5, Term: 2}
	for i, tm := range terms {
		n.log = append(n.log, Entry{Term: tm, Index: 6 + uint64(i)})
	}
	n.stabled, n.applied, n.hs.Commit = n.lastIndex(), 5, 5
	n.prevHS = n.hs
	return n
}

func TestOffsetTermBounds(t *testing.T) {
	n := snapNode(t, 2, 3, 3) // 6,7,8
	if n.lastIndex() != 8 {
		t.Fatalf("lastIndex = %d", n.lastIndex())
	}
	for i, want := range map[uint64]uint64{0: 0, 1: 0, 4: 0, 5: 2, 6: 2, 7: 3, 8: 3, 9: 0, 1 << 63: 0} {
		if got := n.term(i); got != want {
			t.Fatalf("term(%d) = %d, want %d", i, got, want)
		}
	}
	if !n.matchTerm(0, 0) || !n.matchTerm(5, 2) || n.matchTerm(5, 3) || !n.matchTerm(8, 3) ||
		n.matchTerm(8, 2) || n.matchTerm(9, 3) || n.matchTerm(4, 0) || n.matchTerm(3, 2) {
		t.Fatal("matchTerm wrong with offset")
	}
	if !n.compacted(4) || n.compacted(5) || n.compacted(6) {
		t.Fatal("compacted wrong")
	}
	if e := snapNode(t); e.lastIndex() != 5 || e.term(5) != 2 || e.term(6) != 0 {
		t.Fatal("empty suffix bounds wrong")
	}
}

func TestOffsetReady(t *testing.T) {
	n := snapNode(t, 2, 3, 3, 3) // 6..9
	n.stabled, n.applied, n.hs.Commit = 7, 5, 8
	r := n.Ready()
	if len(r.Entries) != 2 || r.Entries[0].Index != 8 || r.Entries[1].Index != 9 {
		t.Fatalf("Entries = %+v", r.Entries)
	}
	if len(r.Committed) != 3 || r.Committed[0].Index != 6 || r.Committed[2].Index != 8 {
		t.Fatalf("Committed = %+v", r.Committed)
	}
	n.Advance(r)
	if n.stabled != 9 || n.applied != 8 {
		t.Fatalf("stabled=%d applied=%d", n.stabled, n.applied)
	}
	if r := n.Ready(); len(r.Entries) != 0 || len(r.Committed) != 0 {
		t.Fatalf("after Advance: %+v", r)
	}
}

func TestOffsetTruncateAppend(t *testing.T) {
	n := snapNode(t, 2, 3, 3) // 6,7,8
	n.hs.Commit = 6
	if !n.truncateAppend([]Entry{{Term: 9, Index: 5}, {Term: 2, Index: 6}, {Term: 3, Index: 7}}) ||
		n.lastIndex() != 8 || n.stabled != 8 {
		t.Fatal("entries at/below snapshot and matching must be skipped")
	}
	if n.truncateAppend([]Entry{{Term: 5, Index: 6}}) || n.lastIndex() != 8 {
		t.Fatal("conflict at <=commit must be refused")
	}
	if !n.truncateAppend([]Entry{{Term: 4, Index: 8}, {Term: 4, Index: 9}}) ||
		n.lastIndex() != 9 || n.term(8) != 4 || n.term(7) != 3 || n.stabled != 7 || len(n.log) != 4 {
		t.Fatalf("suffix replace wrong: last=%d stabled=%d log=%+v", n.lastIndex(), n.stabled, n.log)
	}
	if !n.truncateAppend([]Entry{{Term: 4, Index: 10}}) || n.lastIndex() != 10 {
		t.Fatal("append at lastIndex+1 failed")
	}
	// bitişik ek: snapshot'tan hemen sonra boş logla
	e := snapNode(t)
	if !e.truncateAppend([]Entry{{Term: 3, Index: 6}}) || e.lastIndex() != 6 || e.term(6) != 3 {
		t.Fatal("append onto empty suffix failed")
	}
}

func TestOffsetSendAppend(t *testing.T) {
	n := snapNode(t, 2, 3, 3) // 6,7,8
	n.state = StateLeader
	n.next = []uint64{9, 7, 6}
	n.match = make([]uint64, 3)
	n.sendAppend(1) // peer 2: prev=6
	m := n.msgs[len(n.msgs)-1]
	if m.Index != 6 || m.LogTerm != 2 || len(m.Entries) != 2 || m.Entries[0].Index != 7 {
		t.Fatalf("msg = %+v", m)
	}
	n.sendAppend(2) // peer 3: prev=5 = snap.Index, LogTerm=snap.Term
	m = n.msgs[len(n.msgs)-1]
	if m.Index != 5 || m.LogTerm != 2 || len(m.Entries) != 3 || m.Entries[0].Index != 6 {
		t.Fatalf("msg = %+v", m)
	}
	n.sendAppend(0) // next=last+1: boş
	m = n.msgs[len(n.msgs)-1]
	if m.Index != 8 || m.LogTerm != 3 || len(m.Entries) != 0 {
		t.Fatalf("msg = %+v", m)
	}
}

func TestOffsetHandleAppend(t *testing.T) {
	n := snapNode(t, 2, 3) // 6,7
	n.hs.Term = 3
	// prev = snap.Index eşleşir; girdiler eklenir, commit ilerler.
	n.Step(pb.Message{Type: pb.MsgApp, From: 2, To: 1, Term: 3, Index: 5, LogTerm: 2,
		Entries: []Entry{{Term: 2, Index: 6}, {Term: 3, Index: 7}, {Term: 3, Index: 8}}, Commit: 7})
	m := n.msgs[len(n.msgs)-1]
	if m.Reject || m.Index != 8 || n.lastIndex() != 8 || n.hs.Commit != 7 {
		t.Fatalf("resp=%+v last=%d commit=%d", m, n.lastIndex(), n.hs.Commit)
	}
	// prev log sonundan ileride: ipucu lastIndex+1.
	n.Step(pb.Message{Type: pb.MsgApp, From: 2, To: 1, Term: 3, Index: 12, LogTerm: 3})
	m = n.msgs[len(n.msgs)-1]
	if !m.Reject || m.RejectHint != 9 {
		t.Fatalf("resp=%+v", m)
	}
	// çelişen term: ipucu ilk indeks (snapshot sonrası aynı term bloğu başı).
	n.Step(pb.Message{Type: pb.MsgApp, From: 2, To: 1, Term: 3, Index: 8, LogTerm: 4})
	m = n.msgs[len(n.msgs)-1]
	if !m.Reject || m.LogTerm != 3 || m.RejectHint != 7 {
		t.Fatalf("resp=%+v", m)
	}
}
