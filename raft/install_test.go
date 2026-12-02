package raft

import (
	"testing"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

// snapFollower id=1, term/commit/girdiler verilen takipçi (Ready boşaltılmış).
func snapFollower(t *testing.T, term, commit uint64, snap *Snapshot, ents ...Entry) *node {
	t.Helper()
	c := baseConfig()
	c.HardState = pb.HardState{Term: term, Commit: commit}
	c.Snapshot = snap
	c.Entries = ents
	n := mustNode(t, c).(*node)
	n.Advance(n.Ready())
	return n
}

func snapMsg(term, index, snapTerm uint64, data string) pb.Message {
	return pb.Message{Type: pb.MsgSnap, From: 2, To: 1, Term: term, Index: index, Commit: index,
		Snapshot: &Snapshot{Metadata: pb.SnapshotMetadata{Index: index, Term: snapTerm}, Data: []byte(data)}}
}

func ents(term uint64, from, to uint64) []Entry {
	var es []Entry
	for i := from; i <= to; i++ {
		es = append(es, Entry{Term: term, Index: i})
	}
	return es
}

func wantAck(t *testing.T, r Ready, term, index uint64) {
	t.Helper()
	if len(r.Messages) != 1 {
		t.Fatalf("messages = %+v, want one ack", r.Messages)
	}
	m := r.Messages[0]
	if m.Type != pb.MsgAppResp || m.Reject || m.Index != index || m.To != 2 || m.Term != term {
		t.Fatalf("ack = %+v, want MsgAppResp ok Index=%d Term=%d", m, index, term)
	}
}

// compactedLeader: id=1, term 2, girdiler 1..3 (term 1) + no-op 4 + 5..7 (term 2); commit=applied=7,
// snapshot (5, term 2). next[1]=8 elle kurulur, Ready boş.
func compactedLeader(t *testing.T) *node {
	t.Helper()
	n := leaderWith(t, []uint64{1, 2, 3}, 1, 1, 1)
	for i := 0; i < 3; i++ {
		n.Propose([]byte("x"))
	}
	step(t, n, okResp(3, 2, 7))
	n.Advance(n.Ready())
	if err := n.Compact(5, []byte("snapdata")); err != nil {
		t.Fatal(err)
	}
	n.Advance(n.Ready())
	n.next[1] = 8
	return n
}

func TestLeaderSendsSnapWhenCompacted(t *testing.T) {
	n := leaderWith(t, []uint64{1, 2, 3}) // term 1, no-op idx1
	for i := 0; i < 5; i++ {
		n.Propose([]byte("x"))
	}
	step(t, n, okResp(3, 1, 6))
	n.Advance(n.Ready())
	if err := n.Compact(4, []byte("d")); err != nil {
		t.Fatal(err)
	}
	n.bcastAppend()
	var toS2, toS3 pb.Message
	for _, m := range n.msgs {
		if m.To == 2 {
			toS2 = m
		} else {
			toS3 = m
		}
	}
	if toS2.Type != pb.MsgSnap || toS2.Term != 1 || toS2.Index != 4 || toS2.Commit != 6 ||
		toS2.Snapshot == nil || toS2.Snapshot.Metadata != (pb.SnapshotMetadata{Index: 4, Term: 1}) ||
		string(toS2.Snapshot.Data) != "d" {
		t.Fatalf("to S2 = %+v", toS2)
	}
	if n.next[1] != 5 {
		t.Fatalf("next[S2] = %d, want snap.Index+1", n.next[1])
	}
	toS2.Snapshot.Data[0] = 'X'
	if string(n.snapData) != "d" {
		t.Fatal("message snapshot aliases node snapData")
	}
	if toS3.Type != pb.MsgApp || toS3.Index != 6 {
		t.Fatalf("to S3 = %+v, want MsgApp prev=6 (not compacted)", toS3)
	}
	// prev == snap.Index hâlâ MsgApp (term biliniyor)
	n.next[1] = 5
	n.msgs = nil
	n.sendAppend(1)
	if m := n.msgs[0]; m.Type != pb.MsgApp || m.Index != 4 || m.LogTerm != 1 || len(m.Entries) != 2 {
		t.Fatalf("prev==snap.Index: %+v", m)
	}
}

func TestFollowerInstallDiscard(t *testing.T) {
	n := snapFollower(t, 2, 1, nil, ents(1, 1, 3)...)
	r := step(t, n, snapMsg(2, 5, 2, "S"))
	if n.snap != (pb.SnapshotMetadata{Index: 5, Term: 2}) || len(n.log) != 0 || n.lastIndex() != 5 ||
		n.hs.Commit != 5 || n.stabled != 5 || n.lead != 2 {
		t.Fatalf("state: snap=%+v log=%d commit=%d stabled=%d lead=%d", n.snap, len(n.log), n.hs.Commit, n.stabled, n.lead)
	}
	if lt, li := n.lastLog(); lt != 2 || li != 5 {
		t.Fatalf("lastLog = (%d,%d), want (2,5)", lt, li)
	}
	if r.Snapshot == nil || r.Snapshot.Metadata.Index != 5 || string(r.Snapshot.Data) != "S" ||
		len(r.Entries) != 0 || len(r.Committed) != 0 || r.HardState.Commit != 5 {
		t.Fatalf("ready = %+v", r)
	}
	wantAck(t, r, 2, 5)
	n.Advance(r)
	if n.applied != 5 || !n.Ready().IsEmpty() {
		t.Fatalf("after advance applied=%d ready=%+v", n.applied, n.Ready())
	}
}

func TestFollowerInstallRetainSuffix(t *testing.T) {
	terms := func() []Entry {
		return []Entry{{Term: 1, Index: 1}, {Term: 1, Index: 2}, {Term: 1, Index: 3}, {Term: 2, Index: 4}, {Term: 2, Index: 5}, {Term: 2, Index: 6}}
	}
	n := snapFollower(t, 3, 2, nil, terms()...)
	r := step(t, n, snapMsg(3, 4, 2, "S"))
	if len(n.log) != 2 || n.log[0].Index != 5 || n.log[1].Index != 6 || n.lastIndex() != 6 || n.hs.Commit != 4 || n.stabled != 6 {
		t.Fatalf("suffix lost: log=%+v commit=%d stabled=%d", n.log, n.hs.Commit, n.stabled)
	}
	if r.Snapshot == nil || len(r.Entries) != 0 || len(r.Committed) != 0 {
		t.Fatalf("ready = %+v", r)
	}
	wantAck(t, r, 3, 4)

	// term uyuşmuyor: sonek atılır
	m := snapFollower(t, 3, 2, nil, terms()...)
	r = step(t, m, snapMsg(3, 4, 3, "S"))
	if len(m.log) != 0 || m.lastIndex() != 4 || m.stabled != 4 || m.term(4) != 3 {
		t.Fatalf("mismatch must discard: log=%+v", m.log)
	}
	wantAck(t, r, 3, 4)

	// log kısa: snapshot log sonunu aşar
	k := snapFollower(t, 3, 0, nil, ents(1, 1, 2)...)
	step(t, k, snapMsg(3, 9, 2, "S"))
	if len(k.log) != 0 || k.lastIndex() != 9 || k.stabled != 9 {
		t.Fatalf("beyond-log install: last=%d", k.lastIndex())
	}
}

func TestInstallReplacesOlderSnapshotAndEntriesFlow(t *testing.T) {
	n := snapFollower(t, 2, 6, &Snapshot{Metadata: pb.SnapshotMetadata{Index: 5, Term: 1}, Data: []byte("old")},
		ents(2, 6, 8)...)
	r := step(t, n, snapMsg(2, 7, 2, "new"))
	if n.snap.Index != 7 || len(n.log) != 1 || n.log[0].Index != 8 || n.hs.Commit != 7 || string(n.snapData) != "new" {
		t.Fatalf("state: snap=%+v log=%+v", n.snap, n.log)
	}
	if r.Snapshot == nil || r.Snapshot.Metadata.Index != 7 || len(r.Committed) != 0 {
		t.Fatalf("ready = %+v", r)
	}
	n.Advance(r)
	// akış devam: lider 8..9'u taşır
	r = step(t, n, pb.Message{Type: pb.MsgApp, From: 2, To: 1, Term: 2, Index: 7, LogTerm: 2,
		Entries: ents(2, 8, 9), Commit: 9})
	if n.lastIndex() != 9 || n.hs.Commit != 9 || len(r.Committed) != 2 || r.Committed[0].Index != 8 {
		t.Fatalf("append after install: last=%d commit=%d committed=%+v", n.lastIndex(), n.hs.Commit, r.Committed)
	}
	wantAck(t, r, 2, 9)
}

func TestStaleAndDupSnapIgnored(t *testing.T) {
	n := snapFollower(t, 2, 7, &Snapshot{Metadata: pb.SnapshotMetadata{Index: 5, Term: 2}, Data: []byte("keep")},
		ents(2, 6, 8)...)
	for _, idx := range []uint64{1, 3, 5, 6, 7} { // ≤ commit: eski/çift
		r := step(t, n, snapMsg(2, idx, 2, "evil"))
		if n.snap.Index != 5 || string(n.snapData) != "keep" || n.hs.Commit != 7 || n.lastIndex() != 8 || r.Snapshot != nil {
			t.Fatalf("idx %d installed/changed state: snap=%+v commit=%d", idx, n.snap, n.hs.Commit)
		}
		wantAck(t, r, 2, 7) // commit geri gitmez, ack = commit
		n.Advance(r)
	}
	// yükleme sonrası çift teslim
	m := snapFollower(t, 2, 0, nil, ents(1, 1, 2)...)
	r := step(t, m, snapMsg(2, 9, 2, "S"))
	m.Advance(r)
	r = step(t, m, snapMsg(2, 9, 2, "S"))
	if r.Snapshot != nil || m.hs.Commit != 9 {
		t.Fatalf("dup re-installed: %+v", r)
	}
	wantAck(t, r, 2, 9)
}

func TestLowTermSnapRejected(t *testing.T) {
	n := snapFollower(t, 3, 1, nil, ents(1, 1, 2)...)
	r := step(t, n, snapMsg(2, 9, 2, "S"))
	if n.snap.Index != 0 || n.lastIndex() != 2 || n.hs.Commit != 1 || r.Snapshot != nil {
		t.Fatal("low-term snapshot changed state")
	}
	if len(r.Messages) != 1 || r.Messages[0].Type != pb.MsgAppResp || !r.Messages[0].Reject || r.Messages[0].Term != 3 {
		t.Fatalf("messages = %+v, want reject with own term", r.Messages)
	}
}

func TestMalformedSnapIgnored(t *testing.T) {
	mods := map[string]func(*pb.Message){
		"nil snapshot": func(m *pb.Message) { m.Snapshot = nil },
		"index zero":   func(m *pb.Message) { m.Snapshot.Metadata.Index = 0 },
		"term zero":    func(m *pb.Message) { m.Snapshot.Metadata.Term = 0 },
		"term above m": func(m *pb.Message) { m.Snapshot.Metadata.Term = 3 },
		"both zero":    func(m *pb.Message) { m.Snapshot.Metadata = pb.SnapshotMetadata{} },
		"too large":    func(m *pb.Message) { m.Snapshot.Data = make([]byte, pb.MaxSnapshotData+1) },
	}
	for name, mod := range mods {
		t.Run(name, func(t *testing.T) {
			n := snapFollower(t, 2, 1, nil, ents(1, 1, 2)...)
			m := snapMsg(2, 9, 2, "S")
			mod(&m)
			r := step(t, n, m)
			if !r.IsEmpty() || n.snap.Index != 0 || n.lastIndex() != 2 || n.hs.Commit != 1 {
				t.Fatalf("malformed snapshot not ignored: %+v", r)
			}
		})
	}
}

func TestSnapRoleHandling(t *testing.T) {
	// aynı term'de lider: yok say
	l := leaderWith(t, []uint64{1, 2, 3})
	r := step(t, l, snapMsg(1, 9, 1, "S"))
	if l.state != StateLeader || l.snap.Index != 0 || !r.IsEmpty() {
		t.Fatalf("leader processed same-term snapshot: %+v", r)
	}
	// daha yüksek term: lider takipçi olur ve kurar (lider değişimi)
	r = step(t, l, snapMsg(2, 9, 2, "S"))
	if l.state != StateFollower || l.snap.Index != 9 || l.lead != 2 || r.Snapshot == nil {
		t.Fatalf("new-term snapshot: state=%v snap=%+v", l.state, l.snap)
	}
	wantAck(t, r, 2, 9)
	// aday, aynı term: takipçi olur
	c := snapFollower(t, 1, 0, nil)
	tickN(c, 10)
	if c.state != StateCandidate {
		t.Fatal("not candidate")
	}
	c.Advance(c.Ready())
	r = step(t, c, snapMsg(c.hs.Term, 3, 1, "S"))
	if c.state != StateFollower || c.snap.Index != 3 || r.Snapshot == nil {
		t.Fatalf("candidate: state=%v snap=%+v", c.state, c.snap)
	}
}

func lastMsg(n *node) pb.Message { return n.msgs[len(n.msgs)-1] }

func TestConflictRewindStopsAtSnapshot(t *testing.T) {
	// ipucu kırpılmış bölgede, lider term'i logda yok: MsgSnap
	n := compactedLeader(t)
	step(t, n, rejResp(2, 2, 7, 1, 2))
	if n.next[1] != 6 || lastMsg(n).Type != pb.MsgSnap || lastMsg(n).Snapshot.Metadata.Index != 5 {
		t.Fatalf("next=%d msgs=%+v, want MsgSnap", n.next[1], n.msgs)
	}
	// ipucu snapshot sonrasında: normal MsgApp
	k := compactedLeader(t)
	step(t, k, rejResp(2, 2, 7, 2, 6))
	if k.next[1] != 7 || lastMsg(k).Type != pb.MsgApp || lastMsg(k).Index != 6 {
		t.Fatalf("next=%d msgs=%+v", k.next[1], k.msgs)
	}
	// lider hiç görmediği term: döngü j>snap.Index'te biter, nn=hint
	j := compactedLeader(t)
	step(t, j, rejResp(2, 2, 7, 3, 6))
	if j.next[1] != 6 || lastMsg(j).Type != pb.MsgApp || lastMsg(j).Index != 5 {
		t.Fatalf("next=%d", j.next[1])
	}
	// hint snapshot'ın tam altında
	h := compactedLeader(t)
	step(t, h, rejResp(2, 2, 7, 1, 1))
	if h.next[1] != 6 || lastMsg(h).Type != pb.MsgSnap {
		t.Fatalf("next=%d", h.next[1])
	}
}

func TestSnapAckAdvancesLeader(t *testing.T) {
	n := compactedLeader(t)
	n.next[1] = 1
	n.sendAppend(1)
	if lastMsg(n).Type != pb.MsgSnap {
		t.Fatal("no MsgSnap")
	}
	step(t, n, okResp(2, 2, 5))
	if n.match[1] != 5 || n.next[1] != 6 {
		t.Fatalf("match=%d next=%d", n.match[1], n.next[1])
	}
	// eski/çift ack geri götürmez
	step(t, n, okResp(2, 2, 3))
	if n.match[1] != 5 || n.next[1] != 6 {
		t.Fatalf("regressed: match=%d next=%d", n.match[1], n.next[1])
	}
}

func TestAppBelowSnapIndexAcksCommit(t *testing.T) {
	n := snapFollower(t, 2, 7, &Snapshot{Metadata: pb.SnapshotMetadata{Index: 5, Term: 2}, Data: []byte("k")},
		ents(2, 6, 8)...)
	r := step(t, n, pb.Message{Type: pb.MsgApp, From: 2, To: 1, Term: 2, Index: 3, LogTerm: 1,
		Entries: []Entry{{Term: 1, Index: 4}, {Term: 2, Index: 5}, {Term: 2, Index: 6}}, Commit: 99})
	if n.lastIndex() != 8 || n.hs.Commit != 7 || n.snap.Index != 5 || n.term(6) != 2 {
		t.Fatalf("state changed: last=%d commit=%d", n.lastIndex(), n.hs.Commit)
	}
	wantAck(t, r, 2, 7)
	n.Advance(r)
	// bozuk MsgApp hâlâ yanıtsız
	r = step(t, n, pb.Message{Type: pb.MsgApp, From: 2, To: 1, Term: 2, Index: 3, LogTerm: 1,
		Entries: []Entry{{Term: 9, Index: 4}}})
	if len(r.Messages) != 0 {
		t.Fatalf("malformed MsgApp answered: %+v", r.Messages)
	}
	// snapshot yokken bu yol yok: eski davranış korunur
	m := snapFollower(t, 2, 0, nil, ents(1, 1, 2)...)
	r = step(t, m, pb.Message{Type: pb.MsgApp, From: 2, To: 1, Term: 2, Index: 5, LogTerm: 1})
	if len(r.Messages) != 1 || !r.Messages[0].Reject {
		t.Fatalf("no-snap path changed: %+v", r.Messages)
	}
}

func TestSnapshotRejectHintNoPanic(t *testing.T) {
	n := snapFollower(t, 3, 5, &Snapshot{Metadata: pb.SnapshotMetadata{Index: 5, Term: 2}}, ents(2, 6, 7)...)
	r := step(t, n, pb.Message{Type: pb.MsgApp, From: 2, To: 1, Term: 3, Index: 7, LogTerm: 3})
	if len(r.Messages) != 1 || !r.Messages[0].Reject || r.Messages[0].LogTerm != 2 || r.Messages[0].RejectHint != 5 {
		t.Fatalf("reject = %+v", r.Messages)
	}
}
