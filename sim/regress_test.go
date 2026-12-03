package sim

import (
	"errors"
	"testing"

	"github.com/mvstii/raft-lab/kv"
	"github.com/mvstii/raft-lab/raft"
)

// regressSeeds: bulunan her hatalı tohum buraya eklenir; asla silinmez.
// Her tohum hem DefaultConfig hem ChaosConfig ile koşar. H2 1000 tohumluk koşuda ihlal çıkmadı.
var regressSeeds = []uint64{}

func TestRegressSeeds(t *testing.T) {
	for _, seed := range regressSeeds {
		for _, mk := range []func(uint64) Config{DefaultConfig, ChaosConfig} {
			a, err := Run(mk(seed), nil)
			if err != nil {
				t.Fatalf("seed %d: %v", seed, err)
			}
			b, err := Run(mk(seed), nil)
			if err != nil {
				t.Fatalf("seed %d: %v", seed, err)
			}
			if a != b {
				t.Fatalf("seed %d not deterministic", seed)
			}
		}
	}
}

// bugSeeds: hunt'ın (SnapChaos, 2000 tohum taraması) bulduğu bayrak/tohum/invariant üçlüleri.
// Gate'te her biri koşar; beklenen invariant adı eşleşmeli. commit-old-term hiçbir config'te bulunamadı.
var bugSeeds = []struct {
	bug        raft.Bugs
	seed       uint64
	invariant  string
	safetyOnly bool
}{
	{raft.BugVoteNotPersisted, 1, "PersistBeforeSend", false},
	{raft.BugVoteNoUpToDate, 1, "LeaderCompleteness", false},
	{raft.BugStaleSnapshot, 1, "CommitMonotonic", false},
	{raft.BugSnapIndexShift, 1, "PersistBeforeSend", false},
	{raft.BugVoteNoUpToDate, 1, "LeaderCompleteness", true},
	{raft.BugStaleSnapshot, 1, "SnapshotConsistency", true},
}

// kvBugSeeds: hunt'ın (KVChaos, 300 tohum) bulduğu KV bayrağı/tohum/invariant üçlüleri (K42).
var kvBugSeeds = []struct {
	bug        kv.Bugs
	seed       uint64
	invariant  string
	safetyOnly bool
}{
	{kv.BugNoDedup, 1, "DedupOnce", false},
	{kv.BugNoDedup, 1, "DedupOnce", true},
	{kv.BugLocalRead, 1, "Linearizability", false},
	{kv.BugLocalRead, 1, "Linearizability", true},
}

// ReadIndex bayrağı (K52): hunt'ın KVReadChaos'ta bulduğu ilk tohum; aynı tohum bayraksız temiz.
func TestReadBugSeedRegress(t *testing.T) {
	for _, safetyOnly := range []bool{false, true} {
		cfg := KVReadChaosConfig(5)
		cfg.Bugs, cfg.SafetyOnly = uint64(raft.BugReadNoQuorum), safetyOnly
		_, err := Run(cfg, nil)
		var ie *InvariantError
		if !errors.As(err, &ie) || ie.Name != "Linearizability" {
			t.Fatalf("read-no-quorum seed 5 safetyOnly=%v: err=%v, want Linearizability", safetyOnly, err)
		}
	}
	if _, err := Run(KVReadChaosConfig(5), nil); err != nil {
		t.Fatalf("bayraksız seed 5: %v", err)
	}
}

func TestKVBugSeedsRegress(t *testing.T) {
	for _, c := range kvBugSeeds {
		cfg := KVChaosConfig(c.seed)
		cfg.KVBugs, cfg.SafetyOnly = c.bug, c.safetyOnly
		_, err := Run(cfg, nil)
		var ie *InvariantError
		if !errors.As(err, &ie) || ie.Name != c.invariant {
			t.Fatalf("kv bug %d seed %d safetyOnly=%v: err=%v, want %s", c.bug, c.seed, c.safetyOnly, err, c.invariant)
		}
	}
}

func TestBugSeedsRegress(t *testing.T) {
	for _, c := range bugSeeds {
		cfg := SnapChaosConfig(c.seed)
		cfg.Bugs, cfg.SafetyOnly = uint64(c.bug), c.safetyOnly
		_, err := Run(cfg, nil)
		var ie *InvariantError
		if !errors.As(err, &ie) || ie.Name != c.invariant {
			t.Fatalf("bug %d seed %d safetyOnly=%v: err=%v, want %s", c.bug, c.seed, c.safetyOnly, err, c.invariant)
		}
	}
}
