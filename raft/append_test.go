package raft

import (
	"reflect"
	"testing"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

// followerAt id=1 düğümünü verilen term/commit ve girdi term'leriyle kurar.
func followerAt(t *testing.T, term, commit uint64, terms ...uint64) *node {
	t.Helper()
	c := baseConfig()
	for i, tm := range terms {
		c.Entries = append(c.Entries, Entry{Term: tm, Index: uint64(i) + 1})
	}
	c.HardState = pb.HardState{Term: term, Commit: commit}
	n := mustNode(t, c).(*node)
	n.Advance(n.Ready()) // yeniden oynatma temizlensin
	return n
}

func app(term, prev, prevTerm, commit uint64, es ...Entry) pb.Message {
	return pb.Message{Type: pb.MsgApp, From: 2, To: 1, Term: term, Index: prev, LogTerm: prevTerm, Commit: commit, Entries: es}
}

func logTerms(n *node) []uint64 {
	var out []uint64
	for _, e := range n.log {
		out = append(out, e.Term)
	}
	return out
}

func onlyResp(t *testing.T, r Ready) pb.Message {
	t.Helper()
	if len(r.Messages) != 1 || r.Messages[0].Type != pb.MsgAppResp {
		t.Fatalf("Messages = %+v, want one MsgAppResp", r.Messages)
	}
	return r.Messages[0]
}

func TestAppRejectsPrevMismatch(t *testing.T) {
	cases := []struct {
		name                  string
		terms                 []uint64
		prev, prevTerm        uint64
		wantLogTerm, wantHint uint64
	}{
		{"term differs", []uint64{1, 1, 2}, 3, 3, 2, 3},
		{"term differs mid-run", []uint64{1, 1, 1, 2}, 3, 2, 1, 1},
		{"prev beyond last", []uint64{1, 1, 2}, 5, 2, 0, 4},
		{"empty log", nil, 1, 1, 0, 1},
	}
	for _, tc := range cases {
		n := followerAt(t, 3, 0, tc.terms...)
		r := step(t, n, app(3, tc.prev, tc.prevTerm, 0, Entry{Term: 3, Index: tc.prev + 1}))
		m := onlyResp(t, r)
		want := pb.Message{Type: pb.MsgAppResp, From: 1, To: 2, Term: 3, Index: tc.prev, Reject: true, LogTerm: tc.wantLogTerm, RejectHint: tc.wantHint}
		if !reflect.DeepEqual(m, want) {
			t.Fatalf("%s: resp = %+v, want %+v", tc.name, m, want)
		}
		if len(n.log) != len(tc.terms) {
			t.Fatalf("%s: log changed", tc.name)
		}
	}
}

func TestAppTruncatesConflict(t *testing.T) {
	n := followerAt(t, 3, 1, 1, 1, 2, 2)
	r := step(t, n, app(3, 2, 1, 1, Entry{Term: 3, Index: 3}, Entry{Term: 3, Index: 4}))
	m := onlyResp(t, r)
	if m.Reject || m.Index != 4 || m.Term != 3 {
		t.Fatalf("resp = %+v", m)
	}
	if got := logTerms(n); !reflect.DeepEqual(got, []uint64{1, 1, 3, 3}) {
		t.Fatalf("log terms = %v", got)
	}
	if len(r.Entries) != 2 || r.Entries[0].Index != 3 {
		t.Fatalf("Ready.Entries = %+v, want replaced suffix to persist", r.Entries)
	}
}

func TestAppStaleShorterNoTruncate(t *testing.T) {
	n := followerAt(t, 1, 0, 1, 1, 1, 1)
	r := step(t, n, app(1, 1, 1, 0, Entry{Term: 1, Index: 2}))
	m := onlyResp(t, r)
	if m.Reject || m.Index != 2 {
		t.Fatalf("resp = %+v, want success Index=prev+len=2", m)
	}
	if len(n.log) != 4 || len(r.Entries) != 0 {
		t.Fatalf("stale shorter MsgApp truncated/rewrote: log=%d entries=%d", len(n.log), len(r.Entries))
	}
}

func TestAppDuplicateIdempotent(t *testing.T) {
	n := followerAt(t, 2, 0, 1)
	msg := app(2, 1, 1, 1, Entry{Term: 2, Index: 2}, Entry{Term: 2, Index: 3})
	r1 := step(t, n, msg)
	n.Advance(r1)
	r2 := step(t, n, msg)
	if len(n.log) != 3 || len(r2.Entries) != 0 || !pb.IsEmptyHardState(r2.HardState) {
		t.Fatalf("duplicate changed state: log=%d %+v", len(n.log), r2)
	}
	m1, m2 := onlyResp(t, r1), onlyResp(t, r2)
	if !reflect.DeepEqual(m1, m2) {
		t.Fatalf("responses differ: %+v vs %+v", m1, m2)
	}
}

func TestAppNeverTruncatesCommitted(t *testing.T) {
	n := followerAt(t, 3, 2, 1, 1, 2)
	r := step(t, n, app(3, 0, 0, 3, Entry{Term: 3, Index: 1}, Entry{Term: 3, Index: 2}))
	if len(r.Messages) != 0 {
		t.Fatalf("committed-truncating MsgApp answered: %+v", r.Messages)
	}
	if got := logTerms(n); !reflect.DeepEqual(got, []uint64{1, 1, 2}) || n.hs.Commit != 2 {
		t.Fatalf("log=%v commit=%d", got, n.hs.Commit)
	}
}

func TestAppMalformedIgnored(t *testing.T) {
	bad := [][]Entry{
		{{Term: 2, Index: 3}},                      // ardışık değil (prev=1 -> 2 beklenir)
		{{Term: 2, Index: 2}, {Term: 2, Index: 4}}, // boşluk
		{{Term: 2, Index: 2}, {Term: 2, Index: 2}}, // tekrar
		{{Term: 9, Index: 2}},                      // term > m.Term
		{{Term: 0, Index: 0}},                      // sıfır indeks
	}
	for i, es := range bad {
		n := followerAt(t, 2, 0, 1, 1)
		r := step(t, n, app(2, 1, 1, 5, es...))
		if len(r.Messages) != 0 || len(n.log) != 2 || n.hs.Commit != 0 {
			t.Fatalf("case %d: not ignored: %+v log=%d commit=%d", i, r.Messages, len(n.log), n.hs.Commit)
		}
	}
}

func TestFollowerCommitMinLeaderCommitLastNew(t *testing.T) {
	n := followerAt(t, 1, 0, 1, 1, 1, 1, 1)
	step(t, n, app(1, 1, 1, 5, Entry{Term: 1, Index: 2}))
	if n.hs.Commit != 2 {
		t.Fatalf("commit = %d, want min(5, lastNew=2)", n.hs.Commit)
	}
	step(t, n, app(1, 1, 1, 1, Entry{Term: 1, Index: 2}))
	if n.hs.Commit != 2 {
		t.Fatalf("commit decreased to %d", n.hs.Commit)
	}
	step(t, n, app(1, 4, 1, 9)) // boş girdi: lastNew = prev = 4
	if n.hs.Commit != 4 {
		t.Fatalf("commit = %d, want 4", n.hs.Commit)
	}
}

func TestCandidateStepsDownOnSameTermApp(t *testing.T) {
	n := candidate(t, 1, 2, 3)
	n.Advance(n.Ready())
	r := step(t, n, app(1, 0, 0, 0, Entry{Term: 1, Index: 1}))
	if st := n.Status(); st.State != StateFollower || st.Lead != 2 || st.Term != 1 {
		t.Fatalf("Status = %+v", st)
	}
	if m := onlyResp(t, r); m.Reject || m.Index != 1 {
		t.Fatalf("resp = %+v", m)
	}
}

func TestStaleAppGetsRejectResp(t *testing.T) {
	n := followerAt(t, 5, 0, 1)
	r := step(t, n, app(3, 0, 0, 0, Entry{Term: 3, Index: 1}))
	want := pb.Message{Type: pb.MsgAppResp, From: 1, To: 2, Term: 5, Reject: true}
	if m := onlyResp(t, r); !reflect.DeepEqual(m, want) {
		t.Fatalf("resp = %+v, want %+v", m, want)
	}
	if len(n.log) != 1 || n.log[0].Term != 1 {
		t.Fatal("stale MsgApp touched the log")
	}
}

func TestAppSetsLeadAndResetsTimer(t *testing.T) {
	n := followerAt(t, 1, 0)
	tickN(n, 5)
	step(t, n, app(1, 0, 0, 0))
	if n.Status().Lead != 2 || n.electionElapsed != 0 {
		t.Fatalf("lead=%d elapsed=%d", n.Status().Lead, n.electionElapsed)
	}
}

func TestLeaderIgnoresSameTermApp(t *testing.T) {
	n := leader3(t)
	n.Advance(n.Ready())
	r := step(t, n, app(1, 0, 0, 0, Entry{Term: 1, Index: 1}))
	if !r.IsEmpty() || n.Status().State != StateLeader {
		t.Fatalf("leader reacted to same-term MsgApp: %+v", r)
	}
}
