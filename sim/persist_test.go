package sim

import (
	"strings"
	"testing"

	"github.com/mvstii/raft-lab/raft"
	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

func TestPersistBeforeSendDetects(t *testing.T) {
	for seed := uint64(1); seed <= 20; seed++ {
		s, err := New(noCrash(seed), nil)
		if err != nil {
			t.Fatal(err)
		}
		s.sendBeforeSave = true
		err = s.RunUntil(5000)
		if err == nil {
			continue
		}
		t.Logf("seed %d: %v", seed, err)
		wantInvariant(t, err, "PersistBeforeSend")
		return
	}
	t.Fatal("sendBeforeSave mutation not detected in 20 seeds")
}

func TestPersistBeforeSendClauses(t *testing.T) {
	v := newInvariants(3)
	d := &memDisk{hs: pb.HardState{Term: 3, Vote: 2}, entries: []pb.Entry{{Term: 1, Index: 1}, {Term: 3, Index: 2}}}
	ok := []pb.Message{
		{Type: pb.MsgVoteResp, To: 2, Term: 3},
		{Type: pb.MsgVoteResp, To: 1, Term: 3, Reject: true},
		{Type: pb.MsgAppResp, Term: 3, Index: 2},
		{Type: pb.MsgApp, Term: 3, Entries: []pb.Entry{{Term: 3, Index: 2}}},
		{Type: pb.MsgVote, From: 2, Term: 3},
	}
	for _, m := range ok {
		if det := v.persistBeforeSend(d, m); det != "" {
			t.Fatalf("%v: false positive %q", m.Type, det)
		}
	}
	bad := map[string]pb.Message{
		"term":      {Type: pb.MsgHeartbeat, Term: 4},
		"votee":     {Type: pb.MsgVoteResp, To: 1, Term: 3},
		"voteterm":  {Type: pb.MsgVoteResp, To: 2, Term: 2, Reject: false},
		"appresp":   {Type: pb.MsgAppResp, Term: 3, Index: 3},
		"appentry":  {Type: pb.MsgApp, Term: 3, Entries: []pb.Entry{{Term: 3, Index: 3}}},
		"appterm":   {Type: pb.MsgApp, Term: 3, Entries: []pb.Entry{{Term: 2, Index: 2}}},
		"votefrom":  {Type: pb.MsgVote, From: 1, Term: 3},
		"voteterm2": {Type: pb.MsgVote, From: 2, Term: 2},
	}
	// voteterm: disk term 3 != m.Term 2 (m.Term<=disk.Term holds)
	for name, m := range bad {
		if det := v.persistBeforeSend(d, m); det == "" {
			t.Fatalf("%s: not detected", name)
		}
	}
}

func TestRevivedTermBelowObservedNoFalsePositive(t *testing.T) {
	v := newInvariants(3)
	if n, _ := v.check(1, raft.Status{ID: 1, Term: 5, State: raft.StateFollower}); n != "" {
		t.Fatal(n)
	}
	v.resetMem(1, pb.HardState{Term: 3})
	if n, d := v.check(1, raft.Status{ID: 1, Term: 3, State: raft.StateFollower}); n != "" {
		t.Fatalf("false positive %s %s", n, d)
	}
	// Disk tarafı: Save term'i düşürürse TermMonotonic.
	disks := make([]memDisk, 3)
	disks[0].hs = pb.HardState{Term: 5, Vote: 2}
	if n, d := v.afterSave(1, disks, 0, 5, 0); n != "" {
		t.Fatal(n, d)
	}
	disks[0].hs = pb.HardState{Term: 3}
	n, d := v.afterSave(1, disks, 0, 3, 0)
	if n != "TermMonotonic" || !strings.Contains(d, "disk") {
		t.Fatalf("got %q %q", n, d)
	}
	// Aynı term'de oy değişimi.
	disks[0].hs = pb.HardState{Term: 5, Vote: 3}
	n, d = v.afterSave(1, disks, 0, 5, 0)
	if n != "VoteOnce" || !strings.Contains(d, "disk") {
		t.Fatalf("got %q %q", n, d)
	}
	// Aynı term'de oy silme (X -> 0) de ihlal.
	v2 := newInvariants(3)
	disks[0].hs = pb.HardState{Term: 5, Vote: 2}
	if n, d := v2.afterSave(1, disks, 0, 5, 0); n != "" {
		t.Fatal(n, d)
	}
	disks[0].hs = pb.HardState{Term: 5}
	n, d = v2.afterSave(1, disks, 0, 5, 0)
	if n != "VoteOnce" || !strings.Contains(d, "disk") {
		t.Fatalf("vote erase: got %q %q", n, d)
	}
	// Yeni term'de oy 0 olması meşru.
	disks[0].hs = pb.HardState{Term: 6}
	if n, d := v2.afterSave(1, disks, 0, 6, 0); n != "" {
		t.Fatalf("false positive %q %q", n, d)
	}
}
