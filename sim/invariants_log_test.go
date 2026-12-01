package sim

import (
	"testing"

	"github.com/mvstii/raft-lab/raft"
)

// put diske girdileri (term, veri) olarak from indeksinden yazar ve commit'i ayarlar.
func put(t *testing.T, d *memDisk, from, commit uint64, terms []uint64, data ...string) {
	t.Helper()
	r := raft.Ready{HardState: raft.HardState{Term: 1, Commit: commit}}
	for i, tm := range terms {
		r.Entries = append(r.Entries, raft.Entry{Term: tm, Index: from + uint64(i), Data: []byte(data[i])})
	}
	d.apply(r.HardState, r.Entries) // bilerek doğrulamasız: bozuk durum kurar
}

func wantName(t *testing.T, got, detail, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("got %q (%s), want %q", got, detail, want)
	}
}

func TestLogMatchingDetects(t *testing.T) {
	v, disks := newInvariants(2), make([]memDisk, 2)
	put(t, &disks[0], 1, 0, []uint64{1}, "a")
	put(t, &disks[1], 1, 0, []uint64{1}, "a")
	n, d := v.afterSave(2, disks, 0, 1, 1)
	wantName(t, n, d, "")
	put(t, &disks[1], 1, 0, []uint64{1}, "b") // aynı (indeks, term), farklı veri
	n, d = v.afterSave(2, disks, 0, 1, 1)
	wantName(t, n, d, "LogMatching")
}

func TestStateMachineSafetyCommitDetects(t *testing.T) {
	v, disks := newInvariants(2), make([]memDisk, 2)
	put(t, &disks[0], 1, 1, []uint64{1}, "a")
	n, d := v.afterSave(1, disks, 0, 1, 1)
	wantName(t, n, d, "")
	put(t, &disks[1], 1, 1, []uint64{2}, "x")
	n, d = v.afterSave(2, disks, 0, 2, 1)
	wantName(t, n, d, "StateMachineSafety")
}

func TestStateMachineSafetyApplyDetects(t *testing.T) {
	v := newInvariants(2)
	n, d := v.onApply(1, raft.Entry{Term: 1, Index: 1, Data: []byte("a")})
	wantName(t, n, d, "")
	n, d = v.onApply(2, raft.Entry{Term: 1, Index: 1, Data: []byte("b")})
	wantName(t, n, d, "StateMachineSafety")
}

func TestLeaderCompletenessDetects(t *testing.T) {
	v, disks := newInvariants(2), make([]memDisk, 2)
	put(t, &disks[0], 1, 1, []uint64{1}, "a")
	n, d := v.afterSave(1, disks, 0, 1, 1) // committedAt = 1
	wantName(t, n, d, "")
	n, d = v.leaderComplete(2, &disks[1], 1, 0) // aynı term: kapsam dışı
	wantName(t, n, d, "")
	n, d = v.leaderComplete(2, &disks[1], 2, 0)
	wantName(t, n, d, "LeaderCompleteness")
	put(t, &disks[1], 1, 0, []uint64{1}, "a")
	n, d = v.leaderComplete(2, &disks[1], 2, 0)
	wantName(t, n, d, "")
}

func TestCommitMonotonicDetects(t *testing.T) {
	v, disks := newInvariants(1), make([]memDisk, 1)
	put(t, &disks[0], 1, 2, []uint64{1, 1}, "a", "b")
	n, d := v.afterSave(1, disks, 0, 1, 1)
	wantName(t, n, d, "")
	put(t, &disks[0], 3, 1, nil)
	n, d = v.afterSave(1, disks, 2, 1, 0)
	wantName(t, n, d, "CommitMonotonic")
}

func TestCommitBeyondLogDetects(t *testing.T) {
	v, disks := newInvariants(1), make([]memDisk, 1)
	put(t, &disks[0], 1, 3, []uint64{1}, "a")
	n, d := v.afterSave(1, disks, 0, 1, 1)
	wantName(t, n, d, "CommitMonotonic")
}

func TestApplyOrderDetects(t *testing.T) {
	v := newInvariants(1)
	n, d := v.onApply(1, raft.Entry{Term: 1, Index: 2})
	wantName(t, n, d, "ApplyOrder")
	v = newInvariants(1)
	if n, d = v.onApply(1, raft.Entry{Term: 1, Index: 1}); n != "" {
		t.Fatal(d)
	}
	n, d = v.onApply(1, raft.Entry{Term: 1, Index: 1}) // çift uygulama
	wantName(t, n, d, "ApplyOrder")
	v.resetApply(1) // yeni enkarnasyon baştan oynatır
	n, d = v.onApply(1, raft.Entry{Term: 1, Index: 1})
	wantName(t, n, d, "")
}

func TestLeadConsistencyDetects(t *testing.T) {
	v := newInvariants(3)
	n, d := v.check(1, raft.Status{ID: 1, Term: 2, State: raft.StateLeader})
	wantName(t, n, d, "")
	n, d = v.check(2, raft.Status{ID: 2, Term: 2, State: raft.StateFollower, Lead: 1})
	wantName(t, n, d, "")
	n, d = v.check(3, raft.Status{ID: 3, Term: 2, State: raft.StateFollower, Lead: 2})
	wantName(t, n, d, "LeadConsistency")
}

func TestLeadConsistencyUnrecordedDetects(t *testing.T) {
	st := raft.Status{ID: 2, Term: 2, State: raft.StateFollower, Lead: 1}
	v := newInvariants(3)
	n, d := v.check(2, st)
	wantName(t, n, d, "LeadConsistency")
	v = newInvariants(3)
	v.allowUnrecordedLead = true
	n, d = v.check(2, st)
	wantName(t, n, d, "")
}

// Geç commit: term-2 lider seçildikten sonra eski term'de commit edilen yeni kayıt (from) denetlenir.
func TestLeaderCompletenessLateCommitDetects(t *testing.T) {
	v, disks := newInvariants(2), make([]memDisk, 2)
	put(t, &disks[1], 1, 0, []uint64{1}, "a")
	put(t, &disks[0], 1, 1, []uint64{1}, "a")
	n, d := v.afterSave(1, disks, 0, 1, 1)
	wantName(t, n, d, "")
	put(t, &disks[0], 2, 2, []uint64{1}, "b") // eski lider (term 1) idx2'yi geç commit eder
	n, d = v.afterSave(1, disks, 1, 1, 2)
	wantName(t, n, d, "")
	n, d = v.leaderComplete(2, &disks[1], 2, 1) // yalnız yeni kayıt: lider 2'de idx2 yok
	wantName(t, n, d, "LeaderCompleteness")
}

func TestLeaderCompletenessDataDetects(t *testing.T) {
	v, disks := newInvariants(2), make([]memDisk, 2)
	put(t, &disks[0], 1, 1, []uint64{1}, "a")
	n, d := v.afterSave(1, disks, 0, 1, 1)
	wantName(t, n, d, "")
	put(t, &disks[1], 1, 0, []uint64{1}, "z") // aynı term, farklı veri
	n, d = v.leaderComplete(2, &disks[1], 2, 0)
	wantName(t, n, d, "LeaderCompleteness")
}
