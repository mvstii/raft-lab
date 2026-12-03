package sim

import (
	"strings"
	"testing"

	"github.com/mvstii/raft-lab/kv"
	"github.com/mvstii/raft-lab/raft"
	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

// SafetyOnly: kapalı listedeki invariant'lar (I2/I3/I8/I10/I12/CommitMonotonic) sessiz kalır,
// açık olanlar (ElectionSafety, LogMatching, ...) çalışmaya devam eder.
func TestSafetyOnlyClosesListedInvariants(t *testing.T) {
	for _, only := range []bool{false, true} {
		v := newInvariants(2)
		v.safetyOnly = only
		v.allowUnrecordedLead = true
		want := func(got, name string) {
			t.Helper()
			if only {
				name = ""
			}
			if got != name {
				t.Fatalf("safetyOnly=%v: got %q want %q", only, got, name)
			}
		}
		// I2 TermMonotonic
		v.check(1, raft.Status{Term: 5})
		n, _ := v.check(1, raft.Status{Term: 4})
		want(n, "TermMonotonic")
		// I3 VoteOnce
		v.check(2, raft.Status{Term: 3, Vote: 1})
		n, _ = v.check(2, raft.Status{Term: 3, Vote: 2})
		want(n, "VoteOnce")
		// I8 ApplyOrder
		n, _ = v.onApply(1, raft.Entry{Index: 7, Term: 1})
		want(n, "ApplyOrder")
		// I10 PersistBeforeSend
		var d memDisk
		if det := v.persistBeforeSend(&d, pb.Message{Type: pb.MsgApp, Term: 9}); (det != "") == only {
			t.Fatalf("safetyOnly=%v: persistBeforeSend detail %q", only, det)
		}
		// I12 SnapshotMonotonic
		v.diskSnap[0] = 10
		n, _ = v.beforeSave(1, &pb.Snapshot{Metadata: pb.SnapshotMetadata{Index: 5, Term: 1}})
		want(n, "SnapshotMonotonic")
	}
}

func TestSafetyOnlyKeepsSafetyInvariants(t *testing.T) {
	v := newInvariants(2)
	v.safetyOnly = true
	if n, d := v.check(1, raft.Status{Term: 2, State: raft.StateLeader, Lead: 1}); n != "" {
		t.Fatal(n, d)
	}
	if n, _ := v.check(2, raft.Status{Term: 2, State: raft.StateLeader, Lead: 2}); n != "ElectionSafety" {
		t.Fatalf("ElectionSafety kapalı: %q", n)
	}
	// CommitMonotonic kapalı: Commit > last olsa da açık invariant'larda sahte ihlal çıkmaz.
	disks := make([]memDisk, 2)
	put(t, &disks[0], 1, 3, []uint64{1, 1, 1}, "a", "b", "c")
	disks[0].hs.Commit = 9
	if n, d := v.afterSave(1, disks, 0, 1, 1); n == "CommitMonotonic" {
		t.Fatalf("CommitMonotonic kapalı olmalı: %s", d)
	}
}

func TestHuntUnknownAndZeroSeeds(t *testing.T) {
	r := Hunt(raft.BugVoteNoUpToDate, 0, false)
	if r.Found || r.Seed != 0 {
		t.Fatalf("0 tohum: %+v", r)
	}
}

// Hunt bulduğunda config adını ve beklenen invariant adlarını döner; sonuç belirlenimci.
func TestHuntDeterministicAndNamed(t *testing.T) {
	a := Hunt(raft.BugVoteNotPersisted, 100, false)
	b := Hunt(raft.BugVoteNotPersisted, 100, false)
	if a != b {
		t.Fatalf("hunt belirlenimci değil: %+v vs %+v", a, b)
	}
	if !a.Found || a.Config == "" || a.Seed == 0 || a.Invariant == "" {
		t.Fatalf("vote-not-persisted bulunamadı: %+v", a)
	}
	if a.Config != HuntConfigs[0].Name {
		t.Logf("config %s", a.Config)
	}
}

func TestHuntFindsAll(t *testing.T) {
	if testing.Short() {
		t.Skip("-short")
	}
	for _, b := range raft.BugNames {
		t.Run(b.Name, func(t *testing.T) {
			t.Parallel()
			r := Hunt(b.Bit, 300, false)
			if b.Bit == raft.BugReadNoQuorum {
				// HuntConfigs ReadIndex çağırmaz: bayrak burada etkisiz olmalı (avı KVReadChaos'ta, K52).
				if r.Found || r.Err != "" {
					t.Fatalf("%s ReadIndex'siz config'te etkili: %+v", b.Name, r)
				}
				return
			}
			if !r.Found {
				if b.Bit == raft.BugCommitOldTerm || b.Bit == raft.BugStaleSnapshot {
					t.Logf("%s bulunamadı (tabloda \"—\"): %+v", b.Name, r)
					return
				}
				t.Fatalf("%s 300 tohumda bulunamadı: %+v", b.Name, r)
			}
			t.Logf("%s: %+v", b.Name, r)
		})
	}
}

// Birleşik tablo: raft bayrakları (sıra korunur) + KV bayrakları; ad tekil.
func TestHuntBugsUnifiedTable(t *testing.T) {
	bs := HuntBugs()
	if len(bs) != len(raft.BugNames)+len(kv.BugNames) {
		t.Fatalf("len=%d", len(bs))
	}
	seen := map[string]bool{}
	for i, b := range bs {
		if seen[b.Name] || (b.Raft == 0) == (b.KV == 0) {
			t.Fatalf("bad entry %+v", b)
		}
		seen[b.Name] = true
		if i < len(raft.BugNames) && b.Name != raft.BugNames[i].Name {
			t.Fatalf("raft sırası bozuk: %d %s", i, b.Name)
		}
	}
	if b, ok := HuntBugByName("kv-local-read"); !ok || b.KV != kv.BugLocalRead {
		t.Fatal("kv-local-read yok")
	}
	if _, ok := HuntBugByName("vote-no-uptodate"); !ok {
		t.Fatal("raft bayrağı yok")
	}
}

// KV bayrakları KVChaos'ta avlanır; beklenen yakalayan invariant (SPEC bayrak tablosu).
func TestHuntKVBugs(t *testing.T) {
	r := HuntBug(HuntBugDef{Name: "kv-local-read", KV: kv.BugLocalRead}, 100, false)
	if !r.Found || r.Config != "KVChaos" || r.Invariant != "Linearizability" {
		t.Fatalf("kv-local-read: %+v", r)
	}
	r = HuntBug(HuntBugDef{Name: "kv-no-dedup", KV: kv.BugNoDedup}, 100, false)
	if !r.Found || r.Config != "KVChaos" || r.Invariant != "DedupOnce" {
		t.Fatalf("kv-no-dedup: %+v", r)
	}
	if r.Err != "" {
		t.Fatalf("hata: %s", r.Err)
	}
}

func TestHuntTableFormat(t *testing.T) {
	rows := []HuntRow{{Bug: "x", Full: HuntResult{}, Safety: HuntResult{Found: true, Config: "SnapChaos", Seed: 3, Invariant: "ElectionSafety", TMs: 5}}}
	s := FormatHuntTable(rows)
	if !strings.HasPrefix(s, "| bayrak | config |") || !strings.Contains(s, "| x | — | — | — | — | SnapChaos | 3 | ElectionSafety |") {
		t.Fatalf("tablo:\n%s", s)
	}
}
