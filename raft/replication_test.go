package raft

import (
	"reflect"
	"testing"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

func TestProposeEmptyRejected(t *testing.T) {
	n := leader3(t)
	n.Advance(n.Ready())
	for _, cmd := range [][]byte{nil, {}} {
		if i, term, ok := n.Propose(cmd); i != 0 || term != 0 || ok {
			t.Fatalf("Propose(%v) = %d,%d,%v", cmd, i, term, ok)
		}
	}
	if r := n.Ready(); !r.IsEmpty() {
		t.Fatalf("rejected Propose produced Ready: %+v", r)
	}
}

func TestLeaderAppendsNoop(t *testing.T) {
	n := candidate(t, 1, 2, 3)
	n.Advance(n.Ready())
	r := step(t, n, voteResp(2, 1, false))
	if !reflect.DeepEqual(r.Entries, []Entry{{Term: 1, Index: 1}}) {
		t.Fatalf("Entries = %+v, want single no-op (K7)", r.Entries)
	}
	n.Advance(r)
	if i, term, ok := n.Propose([]byte("x")); !ok || i != 2 || term != 1 {
		t.Fatalf("Propose = %d,%d,%v", i, term, ok)
	}
}

func TestSingleNodeProposeCommits(t *testing.T) {
	c := baseConfig()
	c.Peers = []uint64{1}
	n := mustNode(t, c)
	tickN(n, 10)
	r := n.Ready()
	if len(r.Committed) != 1 || r.Committed[0].Index != 1 || r.HardState.Commit != 1 {
		t.Fatalf("no-op not committed on election: %+v", r)
	}
	n.Advance(r)
	i, term, ok := n.Propose([]byte("x"))
	if !ok || i != 2 || term != 1 {
		t.Fatalf("Propose = %d,%d,%v", i, term, ok)
	}
	r = n.Ready()
	if len(r.Entries) != 1 || len(r.Committed) != 1 || string(r.Committed[0].Data) != "x" || r.HardState.Commit != 2 {
		t.Fatalf("Ready = %+v", r)
	}
	n.Advance(r)
	if r := n.Ready(); !r.IsEmpty() {
		t.Fatalf("not drained: %+v", r)
	}
}

func TestProposeCopiesData(t *testing.T) {
	n := leader3(t)
	cmd := []byte("abc")
	if _, _, ok := n.Propose(cmd); !ok {
		t.Fatal("Propose refused")
	}
	cmd[0] = 'z'
	r := n.Ready()
	if got := string(r.Entries[len(r.Entries)-1].Data); got != "abc" {
		t.Fatalf("entry Data aliased caller buffer: %q", got)
	}
}

func TestBecomeLeaderProgressInit(t *testing.T) {
	n := leader3(t).(*node)
	if !reflect.DeepEqual(n.next, []uint64{1, 1, 1}) || !reflect.DeepEqual(n.match, []uint64{1, 0, 0}) {
		t.Fatalf("next=%v match=%v", n.next, n.match)
	}
}

func TestAppBatchCapped64(t *testing.T) {
	n := candidate(t, 1, 2, 3)
	n.Advance(n.Ready())
	n.Advance(step(t, n, voteResp(2, 1, false)))
	for i := 0; i < 99; i++ {
		if _, _, ok := n.Propose([]byte("x")); !ok {
			t.Fatal("Propose refused")
		}
	}
	n.Tick()
	r := n.Ready()
	if len(r.Messages) != 2 {
		t.Fatalf("Messages = %d", len(r.Messages))
	}
	for _, m := range r.Messages {
		if m.Type != pb.MsgApp || m.Index != 0 || m.LogTerm != 0 || len(m.Entries) != 64 ||
			m.Entries[0].Index != 1 || m.Entries[63].Index != 64 {
			t.Fatalf("batch wrong: type=%v prev=%d len=%d", m.Type, m.Index, len(m.Entries))
		}
	}
}
