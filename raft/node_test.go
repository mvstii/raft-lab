package raft

import (
	"errors"
	"reflect"
	"testing"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

func baseConfig() Config {
	return Config{ID: 1, Peers: []uint64{1, 2, 3}, ElectionTick: 10, HeartbeatTick: 1, Rand: fakeRand{}}
}

func mustNode(t *testing.T, c Config) Node {
	t.Helper()
	n, err := NewNode(c)
	if err != nil {
		t.Fatalf("NewNode: %v", err)
	}
	return n
}

func TestNewNodeConfigValidation(t *testing.T) {
	cases := []struct {
		name string
		mod  func(*Config)
		ok   bool
	}{
		{"valid", func(c *Config) {}, true},
		{"id zero", func(c *Config) { c.ID = 0 }, false},
		{"no peers", func(c *Config) { c.Peers = nil }, false},
		{"duplicate peers", func(c *Config) { c.Peers = []uint64{1, 2, 2} }, false},
		{"id not in peers", func(c *Config) { c.Peers = []uint64{2, 3} }, false},
		{"zero peer id", func(c *Config) { c.Peers = []uint64{0, 1} }, false},
		{"heartbeat zero", func(c *Config) { c.HeartbeatTick = 0 }, false},
		{"election <= heartbeat", func(c *Config) { c.ElectionTick = 1 }, false},
		{"vote unknown", func(c *Config) { c.HardState = pb.HardState{Term: 1, Vote: 9} }, false},
		{"vote peer", func(c *Config) { c.HardState = pb.HardState{Term: 1, Vote: 2} }, true},
		{"entries ok", func(c *Config) {
			c.HardState = pb.HardState{Term: 2, Commit: 2}
			c.Entries = []Entry{{Term: 1, Index: 1}, {Term: 2, Index: 2}}
		}, true},
		{"entries not from 1", func(c *Config) {
			c.HardState = pb.HardState{Term: 2}
			c.Entries = []Entry{{Term: 1, Index: 2}}
		}, false},
		{"entries gap", func(c *Config) {
			c.HardState = pb.HardState{Term: 2}
			c.Entries = []Entry{{Term: 1, Index: 1}, {Term: 1, Index: 3}}
		}, false},
		{"entries term decreasing", func(c *Config) {
			c.HardState = pb.HardState{Term: 3}
			c.Entries = []Entry{{Term: 2, Index: 1}, {Term: 1, Index: 2}}
		}, false},
		{"entry term above hs", func(c *Config) {
			c.HardState = pb.HardState{Term: 1}
			c.Entries = []Entry{{Term: 2, Index: 1}}
		}, false},
		{"commit beyond log", func(c *Config) {
			c.HardState = pb.HardState{Term: 1, Commit: 1}
		}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := baseConfig()
			tc.mod(&c)
			_, err := NewNode(c)
			if (err == nil) != tc.ok {
				t.Fatalf("err = %v, want ok=%v", err, tc.ok)
			}
		})
	}
}

func TestNewNodeCopiesPeers(t *testing.T) {
	c := baseConfig()
	c.Peers = []uint64{3, 1, 2}
	n := mustNode(t, c)
	c.Peers[0] = 99
	if err := n.Step(pb.Message{Type: pb.MsgHeartbeat, From: 3, To: 1}); err != nil {
		t.Fatalf("peer 3 should be known: %v", err)
	}
}

func TestFreshNodeReadyEmpty(t *testing.T) {
	n := mustNode(t, baseConfig())
	if r := n.Ready(); !r.IsEmpty() {
		t.Fatalf("fresh Ready not empty: %+v", r)
	}
}

func TestStepHigherTermPersistsHardState(t *testing.T) {
	n := mustNode(t, baseConfig())
	if err := n.Step(pb.Message{Type: pb.MsgHeartbeat, From: 2, To: 1, Term: 5}); err != nil {
		t.Fatal(err)
	}
	r := n.Ready()
	if r.HardState != (pb.HardState{Term: 5}) {
		t.Fatalf("HardState = %+v", r.HardState)
	}
	if r.IsEmpty() {
		t.Fatal("Ready must not be empty")
	}
	n.Advance(r)
	if r2 := n.Ready(); !r2.IsEmpty() {
		t.Fatalf("after Advance not empty: %+v", r2)
	}
}

func TestStepHigherTermClearsVote(t *testing.T) {
	c := baseConfig()
	c.HardState = pb.HardState{Term: 1, Vote: 2}
	n := mustNode(t, c)
	if r := n.Ready(); !r.IsEmpty() {
		t.Fatalf("restore must not re-emit: %+v", r)
	}
	if err := n.Step(pb.Message{Type: pb.MsgApp, From: 3, To: 1, Term: 2}); err != nil {
		t.Fatal(err)
	}
	if r := n.Ready(); r.HardState != (pb.HardState{Term: 2}) {
		t.Fatalf("HardState = %+v", r.HardState)
	}
}

func TestReadyIdempotentUntilAdvance(t *testing.T) {
	n := mustNode(t, baseConfig())
	_ = n.Step(pb.Message{Type: pb.MsgHeartbeat, From: 2, To: 1, Term: 3})
	a, b := n.Ready(), n.Ready()
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("Ready not idempotent: %+v vs %+v", a, b)
	}
}

func TestStepLowerOrEqualTermNoChange(t *testing.T) {
	c := baseConfig()
	c.HardState = pb.HardState{Term: 4}
	n := mustNode(t, c)
	for _, term := range []uint64{0, 3, 4} {
		if err := n.Step(pb.Message{Type: pb.MsgHup, From: 2, To: 1, Term: term}); err != nil {
			t.Fatal(err)
		}
		if r := n.Ready(); !r.IsEmpty() {
			t.Fatalf("term %d changed state: %+v", term, r)
		}
	}
}

func TestStepRejects(t *testing.T) {
	cases := []struct {
		name string
		m    pb.Message
		want error
	}{
		{"none", pb.Message{Type: pb.MsgNone, From: 2, To: 1, Term: 9}, ErrBadMessage},
		{"wrong to", pb.Message{Type: pb.MsgHeartbeat, From: 2, To: 3, Term: 9}, ErrWrongNode},
		{"from zero", pb.Message{Type: pb.MsgHeartbeat, From: 0, To: 1, Term: 9}, ErrUnknownPeer},
		{"from self", pb.Message{Type: pb.MsgHeartbeat, From: 1, To: 1, Term: 9}, ErrUnknownPeer},
		{"from stranger", pb.Message{Type: pb.MsgHeartbeat, From: 7, To: 1, Term: 9}, ErrUnknownPeer},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n := mustNode(t, baseConfig())
			if err := n.Step(tc.m); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if r := n.Ready(); !r.IsEmpty() {
				t.Fatalf("state changed on error: %+v", r)
			}
		})
	}
}

func TestTickBelowTimeoutNoReady(t *testing.T) {
	n := mustNode(t, baseConfig())
	for i := 0; i < 9; i++ {
		n.Tick()
	}
	if r := n.Ready(); !r.IsEmpty() {
		t.Fatalf("ticks produced Ready: %+v", r)
	}
}

func TestProposeNotLeader(t *testing.T) {
	n := mustNode(t, baseConfig())
	for _, cmd := range [][]byte{nil, []byte("x")} {
		i, term, ok := n.Propose(cmd)
		if i != 0 || term != 0 || ok {
			t.Fatalf("Propose = %d,%d,%v", i, term, ok)
		}
	}
	if r := n.Ready(); !r.IsEmpty() {
		t.Fatalf("Propose produced Ready: %+v", r)
	}
}

func TestRestoreReplaysCommitted(t *testing.T) {
	c := baseConfig()
	c.HardState = pb.HardState{Term: 2, Vote: 3, Commit: 1}
	c.Entries = []Entry{{Term: 1, Index: 1, Data: []byte("a")}, {Term: 2, Index: 2}}
	n := mustNode(t, c)
	r := n.Ready()
	if !pb.IsEmptyHardState(r.HardState) || len(r.Entries) != 0 || len(r.Messages) != 0 {
		t.Fatalf("restored node re-emitted persisted state: %+v", r)
	}
	if !reflect.DeepEqual(r.Committed, c.Entries[:1]) {
		t.Fatalf("Committed = %+v, want entry 1 replayed (K11)", r.Committed)
	}
	n.Advance(r)
	if r := n.Ready(); !r.IsEmpty() {
		t.Fatalf("replay repeated: %+v", r)
	}
}

func TestAdvanceStaleReadyPanics(t *testing.T) {
	n := mustNode(t, baseConfig())
	_ = n.Step(pb.Message{Type: pb.MsgHeartbeat, From: 2, To: 1, Term: 2})
	r := n.Ready()
	n.Advance(r)
	cases := []struct {
		name string
		r    Ready
	}{
		{"messages", Ready{Messages: []pb.Message{{Type: pb.MsgHeartbeat}}}},
		{"entries", Ready{Entries: []Entry{{Term: 1, Index: 1}}}},
		{"committed", Ready{Committed: []Entry{{Term: 1, Index: 1}}}},
		{"snapshot", Ready{Snapshot: &Snapshot{}}},
	}
	for _, tc := range cases {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: Advance did not panic", tc.name)
				}
			}()
			n.Advance(tc.r)
		}()
	}
}

func mustPanic(t *testing.T, name string, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Errorf("%s: did not panic", name)
		}
	}()
	f()
}

func TestAdvanceTwicePanics(t *testing.T) {
	n := mustNode(t, baseConfig())
	_ = n.Step(pb.Message{Type: pb.MsgHeartbeat, From: 2, To: 1, Term: 2})
	r := n.Ready()
	n.Advance(r)
	mustPanic(t, "second Advance", func() { n.Advance(r) })
}

func TestAdvanceWithoutReadyPanics(t *testing.T) {
	n := mustNode(t, baseConfig())
	mustPanic(t, "zero Ready", func() { n.Advance(Ready{}) })
}

func TestAdvanceOlderReadyOfSameGenOK(t *testing.T) {
	n := mustNode(t, baseConfig())
	_ = n.Step(pb.Message{Type: pb.MsgHeartbeat, From: 2, To: 1, Term: 2})
	old := n.Ready()
	_ = n.Step(pb.Message{Type: pb.MsgHeartbeat, From: 2, To: 1, Term: 3})
	_ = n.Ready()
	n.Advance(old) // aynı nesil: eski ama geçerli ön ek
	if r := n.Ready(); r.HardState != (pb.HardState{Term: 3}) {
		t.Fatalf("HardState = %+v", r.HardState)
	}
}

// fakeRand her çağrıda sabit k döner (n'e kırpılmaz; testler k<n seçer).
type fakeRand struct{ k uint64 }

func (f fakeRand) Uint64N(n uint64) uint64 { return f.k }

func TestNewNodeRequiresRand(t *testing.T) {
	c := baseConfig()
	c.Rand = nil
	if _, err := NewNode(c); err == nil {
		t.Fatal("nil Rand must be rejected")
	}
}

func TestStatusFreshFollower(t *testing.T) {
	c := baseConfig()
	c.HardState = pb.HardState{Term: 3, Vote: 2}
	n := mustNode(t, c)
	want := Status{ID: 1, Term: 3, Vote: 2, Lead: 0, State: StateFollower}
	if got := n.Status(); got != want {
		t.Fatalf("Status = %+v, want %+v", got, want)
	}
	if StateFollower.String() != "follower" || StateCandidate.String() != "candidate" || StateLeader.String() != "leader" {
		t.Fatal("StateType.String")
	}
}

func TestElectionTimeoutRange(t *testing.T) {
	const et = 10
	for k := uint64(0); k < et; k++ {
		c := baseConfig()
		c.Rand = fakeRand{k: k}
		n := mustNode(t, c)
		for i := 0; i < et+int(k)-1; i++ {
			n.Tick()
		}
		if st := n.Status(); st.State != StateFollower || st.Term != 0 {
			t.Fatalf("k=%d: candidate too early: %+v", k, st)
		}
		n.Tick()
		if st := n.Status(); st.State != StateCandidate || st.Term != 1 {
			t.Fatalf("k=%d: not candidate at tick ET+k: %+v", k, st)
		}
	}
}

func tickN(n Node, k int) {
	for i := 0; i < k; i++ {
		n.Tick()
	}
}

func TestCampaignReadyHasVoteAndMessages(t *testing.T) {
	c := baseConfig()
	c.HardState = pb.HardState{Term: 2, Vote: 0}
	c.Entries = []Entry{{Term: 1, Index: 1}, {Term: 2, Index: 2}}
	n := mustNode(t, c)
	tickN(n, 10)
	r := n.Ready()
	if r.HardState != (pb.HardState{Term: 3, Vote: 1}) {
		t.Fatalf("HardState = %+v", r.HardState)
	}
	want := []pb.Message{
		{Type: pb.MsgVote, From: 1, To: 2, Term: 3, LogTerm: 2, Index: 2},
		{Type: pb.MsgVote, From: 1, To: 3, Term: 3, LogTerm: 2, Index: 2},
	}
	if !reflect.DeepEqual(r.Messages, want) {
		t.Fatalf("Messages = %+v", r.Messages)
	}
	if st := n.Status(); st.State != StateCandidate || st.Vote != 1 {
		t.Fatalf("Status = %+v", st)
	}
}

func TestSingleNodeBecomesLeader(t *testing.T) {
	c := baseConfig()
	c.Peers = []uint64{1}
	n := mustNode(t, c)
	tickN(n, 10)
	r := n.Ready()
	// K7: lider no-op ekler; tek düğümde hemen commit olur (Commit 1).
	if r.HardState != (pb.HardState{Term: 1, Vote: 1, Commit: 1}) || len(r.Messages) != 0 ||
		len(r.Entries) != 1 || len(r.Committed) != 1 {
		t.Fatalf("Ready = %+v", r)
	}
	if st := n.Status(); st.State != StateLeader || st.Lead != 1 || st.Term != 1 {
		t.Fatalf("Status = %+v", st)
	}
}

func vote(from, term, logTerm, index uint64) pb.Message {
	return pb.Message{Type: pb.MsgVote, From: from, To: 1, Term: term, LogTerm: logTerm, Index: index}
}

func resp(to, term uint64, reject bool) pb.Message {
	return pb.Message{Type: pb.MsgVoteResp, From: 1, To: to, Term: term, Reject: reject}
}

func step(t *testing.T, n Node, m pb.Message) Ready {
	t.Helper()
	if err := n.Step(m); err != nil {
		t.Fatal(err)
	}
	return n.Ready()
}

func TestVoteGrantOncePerTerm(t *testing.T) {
	n := mustNode(t, baseConfig())
	r := step(t, n, vote(2, 1, 0, 0))
	if r.HardState != (pb.HardState{Term: 1, Vote: 2}) || !reflect.DeepEqual(r.Messages, []pb.Message{resp(2, 1, false)}) {
		t.Fatalf("grant Ready = %+v", r)
	}
	n.Advance(r)
	r = step(t, n, vote(3, 1, 0, 0))
	if !pb.IsEmptyHardState(r.HardState) || !reflect.DeepEqual(r.Messages, []pb.Message{resp(3, 1, true)}) {
		t.Fatalf("second candidate Ready = %+v", r)
	}
}

func TestVoteIdempotentSameCandidate(t *testing.T) {
	n := mustNode(t, baseConfig())
	n.Advance(step(t, n, vote(2, 1, 0, 0)))
	r := step(t, n, vote(2, 1, 0, 0))
	if !pb.IsEmptyHardState(r.HardState) || !reflect.DeepEqual(r.Messages, []pb.Message{resp(2, 1, false)}) {
		t.Fatalf("duplicate vote Ready = %+v", r)
	}
}

func TestVoteRejectsStaleLog(t *testing.T) {
	cases := []struct {
		name         string
		logTerm, idx uint64
		grant        bool
	}{
		{"candidate term lower", 1, 5, false},
		{"same term index lower", 2, 1, false},
		{"empty candidate log vs non-empty", 0, 0, false},
		{"same term same index", 2, 2, true},
		{"same term higher index", 2, 9, true},
		{"higher term lower index", 3, 1, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := baseConfig()
			c.HardState = pb.HardState{Term: 2}
			c.Entries = []Entry{{Term: 1, Index: 1}, {Term: 2, Index: 2}}
			n := mustNode(t, c)
			r := step(t, n, vote(2, 3, tc.logTerm, tc.idx))
			if len(r.Messages) != 1 || r.Messages[0].Reject == tc.grant {
				t.Fatalf("Ready = %+v, grant want %v", r, tc.grant)
			}
			if got := r.HardState.Vote != 0; got != tc.grant {
				t.Fatalf("vote recorded = %v, want %v", got, tc.grant)
			}
		})
	}
	// boş-boş: kabul
	n := mustNode(t, baseConfig())
	if r := step(t, n, vote(2, 1, 0, 0)); r.Messages[0].Reject {
		t.Fatalf("empty vs empty must grant: %+v", r)
	}
}

func TestGrantResetsTimer(t *testing.T) {
	n := mustNode(t, baseConfig()) // zaman aşımı 10 tık
	tickN(n, 9)
	step(t, n, vote(2, 1, 0, 0))
	tickN(n, 9)
	if st := n.Status(); st.State != StateFollower {
		t.Fatalf("timer not reset by grant: %+v", st)
	}
	n.Tick()
	if st := n.Status(); st.State != StateCandidate {
		t.Fatalf("want candidate: %+v", st)
	}
}

func TestLowerTermVoteRejectedWithOwnTerm(t *testing.T) {
	c := baseConfig()
	c.HardState = pb.HardState{Term: 4, Vote: 3}
	n := mustNode(t, c)
	r := step(t, n, vote(2, 3, 0, 0))
	if !pb.IsEmptyHardState(r.HardState) || !reflect.DeepEqual(r.Messages, []pb.Message{resp(2, 4, true)}) {
		t.Fatalf("Ready = %+v", r)
	}
}

func voteResp(from, term uint64, reject bool) pb.Message {
	return pb.Message{Type: pb.MsgVoteResp, From: from, To: 1, Term: term, Reject: reject}
}

func candidate(t *testing.T, peers ...uint64) Node {
	t.Helper()
	c := baseConfig()
	c.Peers = peers
	n := mustNode(t, c)
	tickN(n, 10)
	if n.Status().State != StateCandidate {
		t.Fatal("not candidate")
	}
	return n
}

func TestCandidateWinsWithQuorum(t *testing.T) {
	n := candidate(t, 1, 2, 3)
	step(t, n, voteResp(2, 1, false))
	if st := n.Status(); st.State != StateLeader || st.Lead != 1 || st.Term != 1 {
		t.Fatalf("Status = %+v", st)
	}
	n5 := candidate(t, 1, 2, 3, 4, 5)
	step(t, n5, voteResp(5, 1, false))
	if n5.Status().State != StateCandidate {
		t.Fatal("2 of 5 must not win")
	}
	step(t, n5, voteResp(3, 1, false))
	if n5.Status().State != StateLeader {
		t.Fatal("3 of 5 must win")
	}
}

func TestDuplicateVoteRespCountedOnce(t *testing.T) {
	n := candidate(t, 1, 2, 3, 4, 5)
	for i := 0; i < 3; i++ {
		step(t, n, voteResp(2, 1, false))
	}
	if n.Status().State != StateCandidate {
		t.Fatal("duplicate grants elected")
	}
}

func TestStaleTermVoteRespIgnored(t *testing.T) {
	n := candidate(t, 1, 2, 3)
	step(t, n, voteResp(2, 0, false))
	if n.Status().State != StateCandidate {
		t.Fatal("stale-term grant counted")
	}
}

func TestRejectsDoNotElect(t *testing.T) {
	n := candidate(t, 1, 2, 3)
	step(t, n, voteResp(2, 1, true))
	step(t, n, voteResp(3, 1, true))
	if st := n.Status(); st.State != StateCandidate {
		t.Fatalf("rejects elected: %+v", st)
	}
	// aynı peer'in ilk yanıtı geçerlidir; sonradan gelen kabul sayılmaz
	step(t, n, voteResp(3, 1, false))
	if n.Status().State != StateCandidate {
		t.Fatal("second response from same peer must not flip the count")
	}
}

func hb(from, term uint64) pb.Message {
	return pb.Message{Type: pb.MsgHeartbeat, From: from, To: 1, Term: term}
}

func leader3(t *testing.T) Node {
	t.Helper()
	n := candidate(t, 1, 2, 3)
	n.Advance(step(t, n, voteResp(2, 1, false)))
	return n
}

func TestLeaderHeartbeatsEveryHeartbeatTick(t *testing.T) {
	c := baseConfig()
	c.HeartbeatTick = 3
	want := func(r Ready) {
		t.Helper()
		exp := []pb.Message{
			{Type: pb.MsgApp, From: 1, To: 2, Term: 1, Entries: []Entry{{Term: 1, Index: 1}}},
			{Type: pb.MsgApp, From: 1, To: 3, Term: 1, Entries: []Entry{{Term: 1, Index: 1}}},
		}
		if !reflect.DeepEqual(r.Messages, exp) {
			t.Fatalf("Messages = %+v", r.Messages)
		}
	}
	// seçilme anı: Advance edilmemiş olsa da yayın yapılmış olmalı
	n2 := mustNode(t, c)
	tickN(n2, 10)
	n2.Advance(n2.Ready())
	r := step(t, n2, voteResp(2, 1, false))
	if len(r.Messages) != 2 {
		t.Fatalf("no immediate broadcast: %+v", r)
	}
	n2.Advance(r)
	for round := 0; round < 3; round++ {
		tickN(n2, 2)
		if r := n2.Ready(); len(r.Messages) != 0 {
			t.Fatalf("early heartbeat: %+v", r)
		}
		n2.Tick()
		r := n2.Ready()
		want(r)
		n2.Advance(r)
	}
}

func TestHeartbeatResetsFollowerTimer(t *testing.T) {
	n := mustNode(t, baseConfig())
	tickN(n, 9)
	r := step(t, n, hb(2, 0))
	if len(r.Messages) != 0 {
		t.Fatalf("valid heartbeat answered: %+v", r)
	}
	tickN(n, 9)
	if st := n.Status(); st.State != StateFollower || st.Lead != 2 {
		t.Fatalf("Status = %+v", st)
	}
	n.Tick()
	if n.Status().State != StateCandidate {
		t.Fatal("want candidate after full timeout")
	}
}

func TestCandidateStepsDownOnSameTermHeartbeat(t *testing.T) {
	n := candidate(t, 1, 2, 3)
	n.Advance(n.Ready())
	r := step(t, n, hb(3, 1))
	if st := n.Status(); st != (Status{ID: 1, Term: 1, Vote: 1, Lead: 3, State: StateFollower}) {
		t.Fatalf("Status = %+v", st)
	}
	if len(r.Messages) != 0 || !pb.IsEmptyHardState(r.HardState) {
		t.Fatalf("Ready = %+v", r)
	}
}

func TestStaleHeartbeatGetsRejectResp(t *testing.T) {
	c := baseConfig()
	c.HardState = pb.HardState{Term: 4}
	n := mustNode(t, c)
	r := step(t, n, hb(2, 3))
	exp := []pb.Message{{Type: pb.MsgHeartbeatResp, From: 1, To: 2, Term: 4, Reject: true}}
	if !reflect.DeepEqual(r.Messages, exp) || !pb.IsEmptyHardState(r.HardState) {
		t.Fatalf("Ready = %+v", r)
	}
	// eski term'li HeartbeatResp yok sayılır
	n.Advance(r)
	if r := step(t, n, pb.Message{Type: pb.MsgHeartbeatResp, From: 2, To: 1, Term: 3}); !r.IsEmpty() {
		t.Fatalf("stale resp: %+v", r)
	}
}

func TestLeaderStepsDownOnHigherTerm(t *testing.T) {
	n := leader3(t)
	r := step(t, n, hb(2, 5))
	if st := n.Status(); st != (Status{ID: 1, Term: 5, Vote: 0, Lead: 2, State: StateFollower}) {
		t.Fatalf("Status = %+v", st)
	}
	if r.HardState != (pb.HardState{Term: 5}) {
		t.Fatalf("HardState = %+v", r.HardState)
	}
	// aynı term'de ikinci liderin kalp atışı lideri düşürmez, panic de etmez (K5)
	n2 := leader3(t)
	step(t, n2, hb(2, 1))
	if n2.Status().State != StateLeader {
		t.Fatal("same-term heartbeat must not depose leader")
	}
}

func TestUnknownTypesIgnored(t *testing.T) {
	for _, ty := range []pb.MessageType{pb.MsgHup, pb.MsgSnap} {
		n := mustNode(t, baseConfig())
		if r := step(t, n, pb.Message{Type: ty, From: 2, To: 1, Term: 0}); !r.IsEmpty() {
			t.Fatalf("%v at same term changed state: %+v", ty, r)
		}
		r := step(t, n, pb.Message{Type: ty, From: 2, To: 1, Term: 7})
		if r.HardState != (pb.HardState{Term: 7}) || len(r.Messages) != 0 {
			t.Fatalf("%v higher term: %+v", ty, r)
		}
		if st := n.Status(); st.Lead != 0 || st.State != StateFollower {
			t.Fatalf("%v: %+v", ty, st)
		}
	}
}

// varRand k'yi testin ortasında değiştirmeye izin verir.
type varRand struct{ k *uint64 }

func (v varRand) Uint64N(uint64) uint64 { return *v.k }

// pump düğümlerin Ready'lerini boşaltıp mesajları hedefe taşır; düğüm 3 "ölü" (mesajı atılır).
func pump(t *testing.T, nodes map[uint64]Node) {
	t.Helper()
	for moved := true; moved; {
		moved = false
		for _, id := range []uint64{1, 2} {
			r := nodes[id].Ready()
			nodes[id].Advance(r)
			for _, m := range r.Messages {
				if dst, ok := nodes[m.To]; ok {
					moved = true
					if err := dst.Step(m); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
	}
}

func TestSplitVoteResolves(t *testing.T) {
	var k1, k2 uint64
	nodes := map[uint64]Node{}
	for id, k := range map[uint64]*uint64{1: &k1, 2: &k2} {
		c := baseConfig()
		c.ID = id
		c.Rand = varRand{k}
		nodes[id] = mustNode(t, c)
	}
	// İki aday aynı tıkta zaman aşımına uğrar (k=0 → 10. tık); 2'nin yeniden çekimi 3 olur.
	for i := 0; i < 9; i++ {
		nodes[1].Tick()
		nodes[2].Tick()
	}
	k2 = 3
	nodes[1].Tick()
	nodes[2].Tick()
	for id := uint64(1); id <= 2; id++ {
		if st := nodes[id].Status(); st.State != StateCandidate || st.Term != 1 || st.Vote != id {
			t.Fatalf("node %d after timeout: %+v", id, st)
		}
	}
	pump(t, nodes)
	for id := uint64(1); id <= 2; id++ {
		if st := nodes[id].Status(); st.State != StateCandidate || st.Term != 1 {
			t.Fatalf("split vote must elect nobody, node %d: %+v", id, st)
		}
	}
	// Yeniden çekilen zaman aşımı: 1 → 10 tık, 2 → 13 tık; 1 term 2'de tek başına kazanır.
	for i := 0; i < 10; i++ {
		nodes[1].Tick()
		nodes[2].Tick()
		pump(t, nodes)
	}
	s1, s2 := nodes[1].Status(), nodes[2].Status()
	if s1.State != StateLeader || s1.Term != 2 {
		t.Fatalf("node 1 = %+v, want leader term 2", s1)
	}
	if s2.State != StateFollower || s2.Term != 2 || s2.Vote != 1 || s2.Lead != 1 {
		t.Fatalf("node 2 = %+v, want follower term 2 vote 1 lead 1", s2)
	}
}

func TestHigherTermVoteAfterVotingGrants(t *testing.T) {
	n := mustNode(t, baseConfig())
	n.Advance(step(t, n, vote(2, 5, 0, 0)))
	if st := n.Status(); st.Term != 5 || st.Vote != 2 {
		t.Fatalf("setup: %+v", st)
	}
	r := step(t, n, vote(3, 6, 0, 0))
	if r.HardState != (pb.HardState{Term: 6, Vote: 3}) {
		t.Fatalf("HardState = %+v, want {6,3}", r.HardState)
	}
	if !reflect.DeepEqual(r.Messages, []pb.Message{resp(3, 6, false)}) {
		t.Fatalf("Messages = %+v", r.Messages)
	}
	if st := n.Status(); st.Term != 6 || st.Vote != 3 || st.State != StateFollower {
		t.Fatalf("Status = %+v", st)
	}
}

func TestNewNodeSnapshotValidation(t *testing.T) {
	snap := func(i, tm uint64) *Snapshot {
		return &Snapshot{Metadata: pb.SnapshotMetadata{Index: i, Term: tm}, Data: []byte("d")}
	}
	cases := []struct {
		name string
		mod  func(*Config)
		ok   bool
	}{
		{"snap only", func(c *Config) {
			c.HardState = pb.HardState{Term: 2, Commit: 5}
			c.Snapshot = snap(5, 2)
		}, true},
		{"snap and suffix", func(c *Config) {
			c.HardState = pb.HardState{Term: 3, Commit: 6}
			c.Snapshot = snap(5, 2)
			c.Entries = []Entry{{Term: 2, Index: 6}, {Term: 3, Index: 7}}
		}, true},
		{"empty snap ignored", func(c *Config) {
			c.Snapshot = snap(0, 0)
		}, true},
		{"index zero term set", func(c *Config) { c.HardState = pb.HardState{Term: 2}; c.Snapshot = snap(0, 1) }, false},
		{"index set term zero", func(c *Config) { c.HardState = pb.HardState{Term: 2, Commit: 5}; c.Snapshot = snap(5, 0) }, false},
		{"snap term above hs", func(c *Config) { c.HardState = pb.HardState{Term: 1, Commit: 5}; c.Snapshot = snap(5, 2) }, false},
		{"commit below snap", func(c *Config) { c.HardState = pb.HardState{Term: 2, Commit: 4}; c.Snapshot = snap(5, 2) }, false},
		{"entries not from snap+1", func(c *Config) {
			c.HardState = pb.HardState{Term: 2, Commit: 5}
			c.Snapshot = snap(5, 2)
			c.Entries = []Entry{{Term: 2, Index: 5}}
		}, false},
		{"entries start at 1 with snap", func(c *Config) {
			c.HardState = pb.HardState{Term: 2, Commit: 5}
			c.Snapshot = snap(5, 2)
			c.Entries = []Entry{{Term: 2, Index: 1}}
		}, false},
		{"first entry term below snap", func(c *Config) {
			c.HardState = pb.HardState{Term: 3, Commit: 5}
			c.Snapshot = snap(5, 2)
			c.Entries = []Entry{{Term: 1, Index: 6}}
		}, false},
		{"commit beyond last", func(c *Config) {
			c.HardState = pb.HardState{Term: 2, Commit: 7}
			c.Snapshot = snap(5, 2)
			c.Entries = []Entry{{Term: 2, Index: 6}}
		}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := baseConfig()
			tc.mod(&c)
			_, err := NewNode(c)
			if (err == nil) != tc.ok {
				t.Fatalf("err = %v, want ok=%v", err, tc.ok)
			}
		})
	}
}

func TestRestoreFromSnapshotReplaysAfterSnapIndex(t *testing.T) {
	c := baseConfig()
	c.HardState = pb.HardState{Term: 2, Vote: 3, Commit: 7}
	c.Snapshot = &Snapshot{Metadata: pb.SnapshotMetadata{Index: 5, Term: 1}, Data: []byte("d")}
	c.Entries = []Entry{{Term: 1, Index: 6, Data: []byte("a")}, {Term: 2, Index: 7}, {Term: 2, Index: 8}}
	n := mustNode(t, c).(*node)
	if n.snap != c.Snapshot.Metadata || n.prevSnap != n.snap || n.applied != 5 || n.stabled != 8 ||
		n.lastIndex() != 8 || n.term(5) != 1 || n.term(4) != 0 {
		t.Fatalf("state: snap=%+v prev=%+v applied=%d stabled=%d last=%d", n.snap, n.prevSnap, n.applied, n.stabled, n.lastIndex())
	}
	r := n.Ready()
	if r.Snapshot != nil || !pb.IsEmptyHardState(r.HardState) || len(r.Entries) != 0 || len(r.Messages) != 0 {
		t.Fatalf("restored node re-emitted persisted state: %+v", r)
	}
	if !reflect.DeepEqual(r.Committed, c.Entries[:2]) {
		t.Fatalf("Committed = %+v, want 6..7 replayed (K11)", r.Committed)
	}
	n.Advance(r)
	if r := n.Ready(); !r.IsEmpty() {
		t.Fatalf("replay repeated: %+v", r)
	}
	if string(n.snapData) != "d" {
		t.Fatalf("snapData = %q", n.snapData)
	}
}
