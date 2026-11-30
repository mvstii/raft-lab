package raft

import (
	"testing"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

// leaderWith id=1 düğümünü verilen girdi term'leriyle lider yapar (term = son term+1);
// Ready boşaltılmış döner. next hepsi no-op'tan önceki lastIndex+1'dir.
func leaderWith(t *testing.T, peers []uint64, terms ...uint64) *node {
	t.Helper()
	c := baseConfig()
	c.Peers = peers
	for i, tm := range terms {
		c.Entries = append(c.Entries, Entry{Term: tm, Index: uint64(i) + 1})
		c.HardState.Term = tm
	}
	n := mustNode(t, c).(*node)
	n.Advance(n.Ready())
	tickN(n, 10)
	for _, p := range peers[1:] {
		if n.state == StateLeader {
			break
		}
		_ = n.Step(pb.Message{Type: pb.MsgVoteResp, From: p, To: 1, Term: n.hs.Term})
	}
	if n.state != StateLeader {
		t.Fatal("not leader")
	}
	n.Advance(n.Ready())
	return n
}

func okResp(from, term, index uint64) pb.Message {
	return pb.Message{Type: pb.MsgAppResp, From: from, To: 1, Term: term, Index: index}
}

func rejResp(from, term, index, logTerm, hint uint64) pb.Message {
	return pb.Message{Type: pb.MsgAppResp, From: from, To: 1, Term: term, Index: index, Reject: true, LogTerm: logTerm, RejectHint: hint}
}

func TestAppRespMatchMonotonicReordered(t *testing.T) {
	n := leaderWith(t, []uint64{1, 2, 3}) // term 1, no-op idx1
	for i := 0; i < 3; i++ {
		n.Propose([]byte("x"))
	}
	step(t, n, okResp(2, 1, 3))
	step(t, n, okResp(2, 1, 1)) // geç gelen eski yanıt
	if n.match[1] != 3 || n.next[1] != 4 {
		t.Fatalf("match=%d next=%d, want 3,4", n.match[1], n.next[1])
	}
	step(t, n, okResp(2, 1, 99)) // log dışı: yok say
	if n.match[1] != 3 {
		t.Fatalf("match beyond lastIndex accepted: %d", n.match[1])
	}
	if n.hs.Commit != 3 {
		t.Fatalf("commit = %d, want 3 (leader+S2 quorum)", n.hs.Commit)
	}
}

func TestRejectBacktracksWithHint(t *testing.T) {
	n := leaderWith(t, []uint64{1, 2, 3}, 1, 1, 2, 2, 2) // term 3, no-op idx6, next=6
	r := step(t, n, rejResp(2, 3, 5, 0, 3))              // follower kısa: hint 3
	if n.next[1] != 3 {
		t.Fatalf("next = %d, want 3", n.next[1])
	}
	if len(r.Messages) != 1 || r.Messages[0].Index != 2 || r.Messages[0].LogTerm != 1 || len(r.Messages[0].Entries) != 4 {
		t.Fatalf("no immediate resend with new prev: %+v", r.Messages)
	}
}

func TestFastBacktrackConflictTerm(t *testing.T) {
	n := leaderWith(t, []uint64{1, 2, 3}, 1, 1, 2, 2, 2) // next[1]=6
	// follower prev=5'te term 1 (uzun eski-term soneki): lider term 1'in sonu 2 → next=3
	step(t, n, rejResp(2, 3, 5, 1, 1))
	if n.next[1] != 3 {
		t.Fatalf("next = %d, want 3 (tek turda atlama)", n.next[1])
	}
	// lider term'i hiç bilmiyorsa hint kullanılır
	n2 := leaderWith(t, []uint64{1, 2, 3}, 1, 1, 2, 2, 2)
	step(t, n2, rejResp(2, 3, 5, 7, 2))
	if n2.next[1] != 2 {
		t.Fatalf("next = %d, want hint 2", n2.next[1])
	}
}

func TestFastBacktrackShortLog(t *testing.T) {
	n := leaderWith(t, []uint64{1, 2, 3}, 1, 1, 2, 2, 2)
	step(t, n, rejResp(2, 3, 5, 0, 2))
	if n.next[1] != 2 {
		t.Fatalf("next = %d, want 2", n.next[1])
	}
}

func TestFastBacktrackNeverBelowMatch(t *testing.T) {
	n := leaderWith(t, []uint64{1, 2, 3}, 1, 1, 2, 2, 2) // next=6
	n.match[1], n.next[1] = 2, 6
	step(t, n, rejResp(2, 3, 5, 0, 1)) // hint 1 < match+1
	if n.next[1] != 3 {
		t.Fatalf("next = %d, want match+1 = 3", n.next[1])
	}
	n.Advance(n.Ready())
	// next-1 ≤ match: yanıt çelişkili, yok say
	n.match[1], n.next[1] = 3, 4
	r := step(t, n, rejResp(2, 3, 3, 0, 1))
	if n.next[1] != 4 || len(r.Messages) != 0 {
		t.Fatalf("next=%d msgs=%v", n.next[1], r.Messages)
	}
}

func TestStaleRejectIgnored(t *testing.T) {
	n := leaderWith(t, []uint64{1, 2, 3}, 1, 1, 2, 2, 2)
	r := step(t, n, rejResp(2, 3, 3, 0, 1)) // Index != next-1
	if n.next[1] != 6 || len(r.Messages) != 0 {
		t.Fatalf("stale reject processed: next=%d msgs=%v", n.next[1], r.Messages)
	}
}

func TestCommitRequiresCurrentTerm(t *testing.T) {
	n := leaderWith(t, []uint64{1, 2, 3}, 1, 1) // term 2, no-op idx3
	step(t, n, okResp(2, 2, 2))                 // idx2 (term 1) çoğunlukta
	if n.hs.Commit != 0 {
		t.Fatalf("committed old-term entry by counting: %d", n.hs.Commit)
	}
	step(t, n, okResp(2, 2, 3))
	if n.hs.Commit != 3 {
		t.Fatalf("commit = %d, want 3", n.hs.Commit)
	}
}

func TestCommitQuorumFourNodes(t *testing.T) {
	n := leaderWith(t, []uint64{1, 2, 3, 4})
	step(t, n, okResp(2, 1, 1))
	if n.hs.Commit != 0 {
		t.Fatalf("commit with 2/4: %d", n.hs.Commit)
	}
	step(t, n, okResp(3, 1, 1))
	if n.hs.Commit != 1 {
		t.Fatalf("commit = %d, want 1 with 3/4", n.hs.Commit)
	}
}
