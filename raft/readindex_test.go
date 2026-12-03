package raft

import (
	"reflect"
	"testing"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

// readLeader id=1 lideri: term 1, no-op (idx1) çoğunlukla commit edilip uygulanmış, Ready boş.
func readLeader(t *testing.T, peers ...uint64) *node {
	t.Helper()
	n := leaderWith(t, peers)
	for _, p := range peers[1 : len(peers)/2+1] {
		step(t, n, okResp(p, n.hs.Term, n.lastIndex()))
	}
	n.Advance(n.Ready())
	if n.hs.Commit != 1 || n.applied != 1 {
		t.Fatalf("setup: commit=%d applied=%d, want 1/1", n.hs.Commit, n.applied)
	}
	return n
}

// ctxResp ReadIndex turunu yankılayan başarılı MsgAppResp.
func ctxResp(from, term, index, ctx uint64) pb.Message {
	m := okResp(from, term, index)
	m.Context = ctx
	return m
}

// mustRead ReadIndex'in kabul edildiğini doğrular ve Ready'yi boşaltıp döner.
func mustRead(t *testing.T, n *node, ctx uint64) Ready {
	t.Helper()
	if !n.ReadIndex(ctx) {
		t.Fatalf("ReadIndex(%d) rejected", ctx)
	}
	r := n.Ready()
	n.Advance(r)
	return r
}

func wantReads(t *testing.T, got []ReadState, want ...ReadState) {
	t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ReadStates = %+v, want %+v", got, want)
	}
}

// stepReads m'yi işler, yayınlanan ReadStates'i döner ve Ready'yi onaylar.
func stepReads(t *testing.T, n *node, m pb.Message) []ReadState {
	t.Helper()
	r := step(t, n, m)
	n.Advance(r)
	return r.ReadStates
}

func TestReadIndexNotLeader(t *testing.T) {
	follower := mustNode(t, baseConfig()).(*node)
	candidate := mustNode(t, baseConfig()).(*node)
	candidate.campaign()
	candidate.Advance(candidate.Ready())
	for name, n := range map[string]*node{"follower": follower, "candidate": candidate} {
		if n.ReadIndex(1) {
			t.Errorf("%s: ReadIndex accepted", name)
		}
		if r := n.Ready(); !r.IsEmpty() {
			t.Errorf("%s: Ready not empty: %+v", name, r)
		}
	}
}

// Uç durum (V6): yeni lider, kendi teriminde commit yoksa reddeder; no-op commit sonrası kabul.
func TestReadIndexNewLeaderNeedsOwnTermCommit(t *testing.T) {
	c := newCluster(t, 3)
	c.campaign(1)
	c.settle()
	c.rounds(1) // commit takipçilere de yayılır
	c.queue = nil
	c.campaign(2)
	c.votes()
	n := c.raw(2)
	if n.state != StateLeader || n.hs.Commit != 1 || n.term(n.hs.Commit) == n.hs.Term {
		t.Fatalf("setup: state=%v commit=%d term=%d", n.state, n.hs.Commit, n.hs.Term)
	}
	if n.ReadIndex(5) {
		t.Fatal("ReadIndex accepted before own-term commit")
	}
	if n.readSeq != 0 || len(n.reads) != 0 {
		t.Fatalf("rejected read left state: seq=%d pending=%d", n.readSeq, len(n.reads))
	}
	c.settle() // no-op commit
	if !n.ReadIndex(6) {
		t.Fatal("ReadIndex rejected after no-op commit")
	}
	c.drain(2)
	c.settle()
	wantReads(t, c.reads[1], ReadState{Index: n.hs.Commit, Ctx: 6})
}

// Uç durum: tek düğümde aynı Ready'de ReadState{commit}; ack beklenmez.
func TestReadIndexSingleNode(t *testing.T) {
	n := leaderWith(t, []uint64{1})
	if !n.ReadIndex(42) {
		t.Fatal("rejected")
	}
	r := n.Ready()
	wantReads(t, r.ReadStates, ReadState{Index: 1, Ctx: 42})
	if len(r.Messages) != 0 {
		t.Fatalf("single node sent messages: %+v", r.Messages)
	}
}

func TestReadIndexBroadcastsContextAndReleasesOnQuorum(t *testing.T) {
	n := readLeader(t, 1, 2, 3)
	r := mustRead(t, n, 7)
	if len(r.Messages) != 2 || len(r.ReadStates) != 0 {
		t.Fatalf("Ready = msgs %+v reads %+v, want 2 MsgApp and no ReadState", r.Messages, r.ReadStates)
	}
	for _, m := range r.Messages {
		if m.Type != pb.MsgApp || m.Context != 1 {
			t.Fatalf("message = %+v, want MsgApp Context=1", m)
		}
	}
	wantReads(t, stepReads(t, n, ctxResp(2, 1, 1, 1)), ReadState{Index: 1, Ctx: 7})
	wantReads(t, stepReads(t, n, ctxResp(3, 1, 1, 1))) // ikinci ack: yeniden yayın yok
}

// Context ReadIndex'siz sıfırdır; ilk turdan sonra kalp atışı güncel turu taşır (kayıp ack telafisi).
func TestReadIndexHeartbeatCarriesContext(t *testing.T) {
	n := readLeader(t, 1, 2, 3)
	beat := func(want uint64) {
		t.Helper()
		n.Tick()
		r := n.Ready()
		n.Advance(r)
		if len(r.Messages) != 2 || r.Messages[0].Context != want || r.Messages[1].Context != want {
			t.Fatalf("heartbeat = %+v, want Context=%d", r.Messages, want)
		}
	}
	beat(0)
	mustRead(t, n, 7) // mesajlar "kaybolur"
	beat(1)
}

func TestReadIndexSnapshotCarriesContext(t *testing.T) {
	n := compactedLeader(t)
	n.next[1] = 1 // peer 2'nin gereken öneki kırpılmış
	r := mustRead(t, n, 7)
	if m := r.Messages[0]; m.To != 2 || m.Type != pb.MsgSnap || m.Context != 1 {
		t.Fatalf("message = %+v, want MsgSnap to 2 Context=1", m)
	}
}

// Takipçi her yanıtta (kabul, red, snapshot) Context'i yankılar.
func TestFollowerEchoesContext(t *testing.T) {
	snap := func() *Snapshot { return &Snapshot{Metadata: pb.SnapshotMetadata{Index: 5, Term: 2}} }
	cases := []struct {
		name   string
		n      *node
		m      pb.Message
		reject bool
	}{
		{"append ok", followerAt(t, 2, 0, 1, 1), app(2, 2, 1, 0), false},
		{"reject short log", followerAt(t, 2, 0, 1, 1), app(2, 5, 2, 0), true},
		{"reject term conflict", followerAt(t, 2, 0, 1, 1), app(2, 2, 2, 0), true},
		{"below snapshot", snapFollower(t, 2, 5, snap()), app(2, 3, 2, 5), false},
		{"snapshot install", snapFollower(t, 2, 0, nil), snapMsg(2, 8, 2, "d"), false},
		{"snapshot retain suffix", snapFollower(t, 2, 0, nil, ents(2, 1, 4)...), snapMsg(2, 3, 2, "d"), false},
		{"stale snapshot", snapFollower(t, 2, 5, snap()), snapMsg(2, 3, 2, "d"), false},
	}
	for _, tc := range cases {
		tc.m.Context = 9
		r := step(t, tc.n, tc.m)
		if m := onlyResp(t, r); m.Context != 9 || m.Reject != tc.reject {
			t.Errorf("%s: resp = %+v, want Context=9 Reject=%v", tc.name, m, tc.reject)
		}
	}
}

// Uç durum: tur 3 beklerken tur 2'nin geç ackı tur 3'ü saymaz; Context=0 hiç sayılmaz.
func TestReadIndexStaleRoundAndZeroContextNotCounted(t *testing.T) {
	n := readLeader(t, 1, 2, 3)
	for ctx := uint64(11); ctx <= 13; ctx++ {
		mustRead(t, n, ctx)
	}
	wantReads(t, stepReads(t, n, ctxResp(2, 1, 1, 0)))
	wantReads(t, stepReads(t, n, ctxResp(3, 1, 1, 0)))
	wantReads(t, stepReads(t, n, ctxResp(2, 1, 1, 2)), ReadState{1, 11}, ReadState{1, 12}) // FIFO
	wantReads(t, stepReads(t, n, ctxResp(3, 1, 1, 2)))                                     // geç ack: tur 3 değil
	wantReads(t, stepReads(t, n, ctxResp(3, 1, 1, 1)))                                     // daha eski ack geri almaz
	wantReads(t, stepReads(t, n, ctxResp(3, 1, 1, 3)), ReadState{1, 13})
}

// Henüz gönderilmemiş tur (Context > readSeq) dürüst eşten gelemez: sonraki okumaları onaylayamaz.
func TestReadIndexFutureContextIgnored(t *testing.T) {
	n := readLeader(t, 1, 2, 3)
	wantReads(t, stepReads(t, n, ctxResp(2, 1, 1, 100)))
	wantReads(t, mustRead(t, n, 21).ReadStates)
	wantReads(t, stepReads(t, n, ctxResp(2, 1, 1, 1)), ReadState{1, 21})
}

// 5 düğüm: kendisi + 2 farklı peer; q'ıncı en büyük ack kadarı yayınlanır.
func TestReadIndexFiveNodeQuorum(t *testing.T) {
	n := readLeader(t, 1, 2, 3, 4, 5)
	mustRead(t, n, 11)
	mustRead(t, n, 12)
	wantReads(t, stepReads(t, n, ctxResp(2, 1, 1, 2)))
	wantReads(t, stepReads(t, n, ctxResp(2, 1, 1, 2))) // aynı peer iki kez sayılmaz
	wantReads(t, stepReads(t, n, ctxResp(4, 1, 1, 1)), ReadState{1, 11})
	wantReads(t, stepReads(t, n, ctxResp(5, 1, 1, 2)), ReadState{1, 12})
}

// Ack, eski/çift yanıtların erken dönüşünden ÖNCE sayılır (kalp atışı yanıtı match'i ilerletmez).
func TestReadIndexAckCountedBeforeEarlyReturns(t *testing.T) {
	cases := []struct {
		name string
		m    pb.Message
	}{
		{"index <= match", okResp(2, 1, 1)},
		{"index beyond last", okResp(2, 1, 99)},
		{"stale reject", rejResp(2, 1, 0, 0, 1)},
	}
	for _, tc := range cases {
		n := readLeader(t, 1, 2, 3)
		if n.match[1] != 1 {
			t.Fatalf("setup: match = %v", n.match)
		}
		mustRead(t, n, 7)
		tc.m.Context = 1
		if got := stepReads(t, n, tc.m); !reflect.DeepEqual(got, []ReadState{{1, 7}}) {
			t.Errorf("%s: ReadStates = %+v", tc.name, got)
		}
	}
}

// Uç durum: aynı term'de red yanıtı (log uyuşmazlığı) liderlik onayı sayılır.
func TestReadIndexRejectCountsAsAck(t *testing.T) {
	n := leaderWith(t, []uint64{1, 2, 3}, 1, 1) // term 2, no-op idx3, next=3
	step(t, n, okResp(2, 2, 3))
	n.Advance(n.Ready())
	mustRead(t, n, 7)
	m := rejResp(3, 2, 2, 0, 1) // peer 3'ün logu boş: gerçek geri sarma
	m.Context = 1
	r := step(t, n, m)
	wantReads(t, r.ReadStates, ReadState{3, 7})
	if len(r.Messages) != 1 || r.Messages[0].Index != 0 || r.Messages[0].Context != 1 {
		t.Fatalf("backtrack resend = %+v, want MsgApp prev=0 Context=1", r.Messages)
	}
}

// Uç durum: onay beklerken daha yüksek term → bekleyenler silinir; onaylanmış olanlar kalır.
func TestReadIndexDroppedOnTermOrRoleChange(t *testing.T) {
	cases := []struct {
		name   string
		change func(n *node)
	}{
		{"higher term append", func(n *node) { _ = n.Step(app(2, 1, 1, 1)) }},
		{"higher term response", func(n *node) { _ = n.Step(okResp(3, 2, 0)) }},
		{"campaign", func(n *node) { n.campaign() }},
	}
	for _, tc := range cases {
		n := readLeader(t, 1, 2, 3)
		mustRead(t, n, 11)
		step(t, n, ctxResp(2, 1, 1, 1)) // 11 onaylı ama henüz Advance edilmedi
		if !n.ReadIndex(12) {
			t.Fatal("rejected")
		}
		tc.change(n)
		if len(n.reads) != 0 {
			t.Errorf("%s: pending reads survived: %+v", tc.name, n.reads)
		}
		r := n.Ready()
		if !reflect.DeepEqual(r.ReadStates, []ReadState{{1, 11}}) {
			t.Errorf("%s: ReadStates = %+v, want only the confirmed one", tc.name, r.ReadStates)
		}
		n.Advance(r)
		if got := stepReads(t, n, ctxResp(2, 1, 1, 2)); len(got) != 0 { // eski term'in geç ackı
			t.Errorf("%s: dropped read released: %+v", tc.name, got)
		}
	}
}

// readSeq liderlikler arasında monoton; becomeLeader ackSeq'i sıfırlar.
func TestReadIndexReelection(t *testing.T) {
	n := readLeader(t, 1, 2, 3)
	mustRead(t, n, 11)
	step(t, n, ctxResp(2, 1, 1, 1))
	n.Advance(n.Ready())
	_ = n.Step(okResp(3, 2, 0)) // term 2: lider düşer
	tickN(n, 10)
	_ = n.Step(pb.Message{Type: pb.MsgVoteResp, From: 2, To: 1, Term: n.hs.Term})
	if n.state != StateLeader || n.hs.Term != 3 {
		t.Fatalf("setup: state=%v term=%d", n.state, n.hs.Term)
	}
	if !reflect.DeepEqual(n.ackSeq, []uint64{0, 0, 0}) {
		t.Fatalf("ackSeq = %v, want zeroed", n.ackSeq)
	}
	step(t, n, ctxResp(2, 3, 2, 0)) // yeni term no-op commit
	n.Advance(n.Ready())
	r := mustRead(t, n, 12)
	if r.Messages[0].Context != 2 {
		t.Fatalf("Context = %d, want 2 (monotonic)", r.Messages[0].Context)
	}
	wantReads(t, stepReads(t, n, ctxResp(2, 1, 1, 2))) // eski term yanıtı elenir
	wantReads(t, stepReads(t, n, ctxResp(2, 3, 2, 2)), ReadState{2, 12})
}

// Uç durum (çekirdek kısmı): Index istek anındaki commit'tir; applied geride olabilir,
// beklemek uygulamanın işidir. Sonradan ilerleyen commit Index'i değiştirmez.
func TestReadIndexIndexFixedAtRequest(t *testing.T) {
	n := readLeader(t, 1, 2, 3)
	n.Propose([]byte("a"))
	step(t, n, okResp(2, 1, 2)) // commit 2, Advance edilmedi: applied 1
	if !n.ReadIndex(7) {
		t.Fatal("rejected")
	}
	n.Propose([]byte("b"))
	step(t, n, okResp(2, 1, 3)) // commit 3
	r := step(t, n, ctxResp(3, 1, 0, 1))
	if n.applied != 1 {
		t.Fatalf("setup: applied = %d", n.applied)
	}
	wantReads(t, r.ReadStates, ReadState{2, 7})
}

// Uç durum: azınlıkta kalan eski lider ReadIndex'i kabul eder ama hiç onaylayamaz.
func TestReadIndexMinorityLeaderNeverReleases(t *testing.T) {
	c := newCluster(t, 3)
	c.campaign(1)
	c.settle()
	c.cut(1, 2)
	c.cut(1, 3)
	c.campaign(2)
	c.settle()
	if !c.raw(1).ReadIndex(5) {
		t.Fatal("stale leader rejected ReadIndex")
	}
	c.drain(1)
	c.rounds(5)
	wantReads(t, c.reads[0])
	if !c.raw(2).ReadIndex(6) {
		t.Fatal("new leader rejected ReadIndex")
	}
	c.drain(2)
	c.settle()
	wantReads(t, c.reads[1], ReadState{Index: c.raw(2).hs.Commit, Ctx: 6})
	c.heal()
	c.rounds(5)
	wantReads(t, c.reads[0])
	if n := c.raw(1); n.state != StateFollower || len(n.reads) != 0 {
		t.Fatalf("after heal: state=%v pending=%+v", n.state, n.reads)
	}
}

// K45: ReadStates Ready'nin parçasıdır; Advance tam olarak verilen ön eki siler.
func TestReadyReadStates(t *testing.T) {
	n := mustNode(t, baseConfig()).(*node)
	n.readStates = []ReadState{{Index: 1, Ctx: 7}}
	r := n.Ready()
	if r.IsEmpty() || !reflect.DeepEqual(r.ReadStates, []ReadState{{Index: 1, Ctx: 7}}) {
		t.Fatalf("Ready = %+v (empty=%v), want one ReadState", r.ReadStates, r.IsEmpty())
	}
	n.readStates = append(n.readStates, ReadState{Index: 2, Ctx: 8}) // Ready'den sonra gelen
	r.ReadStates[0].Ctx = 99                                         // kopya: düğüm etkilenmez
	if n.readStates[0].Ctx != 7 {
		t.Fatal("Ready.ReadStates aliases node memory")
	}
	n.Advance(r)
	r2 := n.Ready()
	if !reflect.DeepEqual(r2.ReadStates, []ReadState{{Index: 2, Ctx: 8}}) {
		t.Fatalf("after Advance: ReadStates = %+v, want only the later one", r2.ReadStates)
	}
	n.Advance(r2)
	if r3 := n.Ready(); !r3.IsEmpty() {
		t.Fatalf("not empty after draining: %+v", r3)
	}
}

func TestAdvanceExcessReadStatesPanics(t *testing.T) {
	n := mustNode(t, baseConfig()).(*node)
	r := n.Ready()
	r.ReadStates = []ReadState{{Index: 1, Ctx: 1}}
	mustPanic(t, "excess ReadStates", func() { n.Advance(r) })
}
