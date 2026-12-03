package raft

import (
	"testing"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

func TestBugNamesTable(t *testing.T) {
	var all Bugs
	for _, b := range BugNames {
		if got, ok := BugByName(b.Name); !ok || got != b.Bit || b.Bit == 0 || b.Bit&(b.Bit-1) != 0 {
			t.Fatalf("bug %q: bit %b lookup (%b,%v)", b.Name, b.Bit, got, ok)
		}
		all |= b.Bit
	}
	if all != AllBugs || len(BugNames) != 6 {
		t.Fatalf("table covers %b, want AllBugs %b (6 entries)", all, AllBugs)
	}
	if last := BugNames[len(BugNames)-1]; last.Name != "read-no-quorum" || last.Bit != BugReadNoQuorum {
		t.Fatalf("yeni bayrak SONA eklenmeli (K52): son = %+v", last)
	}
	if _, ok := BugByName("nope"); ok {
		t.Fatal("unknown bug name accepted")
	}
}

// bugConfig baseConfig + bayrak.
func bugConfig(b Bugs) Config {
	c := baseConfig()
	c.Bugs = b
	return c
}

// §5.4.2: lider eski term girdisini çoğunlukla commit etmemeli.
func TestBugCommitOldTerm(t *testing.T) {
	for _, on := range []bool{false, true} {
		n := leaderWith(t, []uint64{1, 2, 3}, 1, 1) // term 2, no-op idx3
		if on {
			n.bugs = BugCommitOldTerm
		}
		step(t, n, okResp(2, 2, 2)) // çoğunlukta yalnız eski term girdisi (idx2, term1)
		got := n.hs.Commit
		if on && got != 2 {
			t.Fatalf("bug on: commit = %d, want 2 (old-term entry committed)", got)
		}
		if !on && got != 0 {
			t.Fatalf("bug off: commit = %d, want 0", got)
		}
	}
}

func TestBugVoteNotPersisted(t *testing.T) {
	for _, on := range []bool{false, true} {
		var b Bugs
		if on {
			b = BugVoteNotPersisted
		}
		n := mustNode(t, bugConfig(b)).(*node)
		r := step(t, n, vote(2, 1, 0, 0))
		wantVote := uint64(2)
		if on {
			wantVote = 0
		}
		if r.HardState != (pb.HardState{Term: 1, Vote: wantVote}) {
			t.Fatalf("on=%v: Ready.HardState = %+v, want Vote=%d", on, r.HardState, wantVote)
		}
		if n.hs.Vote != 2 {
			t.Fatalf("on=%v: memory vote = %d, want 2 (bellek tutar)", on, n.hs.Vote)
		}
		n.Advance(r)
		if r2 := n.Ready(); !pb.IsEmptyHardState(r2.HardState) {
			t.Fatalf("on=%v: HardState re-emitted after Advance: %+v", on, r2.HardState)
		}
	}
}

func TestBugVoteNoUpToDate(t *testing.T) {
	for _, on := range []bool{false, true} {
		var b Bugs
		if on {
			b = BugVoteNoUpToDate
		}
		c := bugConfig(b)
		c.HardState = pb.HardState{Term: 2}
		c.Entries = []Entry{{Term: 2, Index: 1}}
		n := mustNode(t, c).(*node)
		n.Advance(n.Ready())
		r := step(t, n, vote(2, 3, 0, 0)) // aday logu boş: güncel değil
		reject := r.Messages[0].Reject
		if on && reject {
			t.Fatal("bug on: stale candidate rejected, want granted")
		}
		if !on && !reject {
			t.Fatal("bug off: stale candidate granted, want rejected")
		}
	}
}

func TestBugStaleSnapshot(t *testing.T) {
	for _, on := range []bool{false, true} {
		var b Bugs
		if on {
			b = BugStaleSnapshot
		}
		c := bugConfig(b)
		c.HardState = pb.HardState{Term: 2, Commit: 7}
		c.Snapshot = &Snapshot{Metadata: pb.SnapshotMetadata{Index: 5, Term: 2}, Data: []byte("new")}
		c.Entries = ents(2, 6, 7)
		n := mustNode(t, c).(*node)
		n.Advance(n.Ready())
		r := step(t, n, snapMsg(2, 3, 1, "old")) // eski snapshot (3 ≤ commit 7)
		if on {
			if n.snap.Index != 3 || n.hs.Commit != 3 {
				t.Fatalf("bug on: snap=%d commit=%d, want both 3 (regressed)", n.snap.Index, n.hs.Commit)
			}
			if r.Snapshot == nil {
				t.Fatal("bug on: no Ready.Snapshot for stale install")
			}
			n.Advance(r) // panic etmemeli
			n.Ready()
		} else {
			if n.snap.Index != 5 || n.hs.Commit != 7 {
				t.Fatalf("bug off: snap=%d commit=%d, want 5/7", n.snap.Index, n.hs.Commit)
			}
			wantAck(t, r, 2, 7)
		}
	}
}

// §6.4: çoğunluk ackı gelmeden okuma yayınlanmamalı; bayrak yalnız bu beklemeyi kaldırır.
func TestBugReadNoQuorum(t *testing.T) {
	for _, on := range []bool{false, true} {
		n := readLeader(t, 1, 2, 3)
		fresh := leaderWith(t, []uint64{1, 2, 3}) // kendi teriminde commit yok
		if on {
			n.bugs, fresh.bugs = BugReadNoQuorum, BugReadNoQuorum
		}
		r := mustRead(t, n, 7)
		if len(r.Messages) != 2 || r.Messages[0].Context != 1 {
			t.Fatalf("on=%v: messages = %+v, want broadcast with Context=1", on, r.Messages)
		}
		if on {
			wantReads(t, r.ReadStates, ReadState{Index: 1, Ctx: 7})
		} else {
			wantReads(t, r.ReadStates)
		}
		if fresh.ReadIndex(8) {
			t.Fatalf("on=%v: V6 denetimi bayraktan bağımsız olmalı", on)
		}
	}
}

func TestBugSnapIndexShift(t *testing.T) {
	for _, on := range []bool{false, true} {
		var b Bugs
		if on {
			b = BugSnapIndexShift
		}
		c := bugConfig(b)
		c.HardState = pb.HardState{Term: 2}
		n := mustNode(t, c).(*node)
		n.Advance(n.Ready())
		r := step(t, n, snapMsg(2, 5, 2, "d"))
		want := uint64(5)
		if on {
			want = 6
		}
		wantAck(t, r, 2, want)
	}
}
