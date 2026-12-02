package sim

import (
	"encoding/hex"
	"errors"
	"testing"

	"github.com/mvstii/raft-lab/raft"
)

// Bugs=0 → doğru Raft: hash, bayrak alanı eklenmeden önceki (adım 10) değerlerle aynı (V4).
func TestBugsZeroHashUnchanged(t *testing.T) {
	cases := []struct {
		name string
		mk   func(uint64) Config
		want string
	}{
		{"default", DefaultConfig, "89f89bda0d46eef8c57f4e224a60e2b0e2562f0de72fc70fed1f0de0896486e3"},
		{"chaos", ChaosConfig, "71ce75c571995b4aeb6fc17473ba8862a1f595dc52b52711f901c7a45adde296"},
		{"snapchaos", SnapChaosConfig, "818bdb50121439b92f1a0e4f3ad1010f5f64b0ee9786c05643e5dd2417967d6d"},
	}
	for _, c := range cases {
		cfg := c.mk(1)
		cfg.Bugs = 0
		r, err := Run(cfg, nil)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := hex.EncodeToString(r.Hash[:]); got != c.want {
			t.Fatalf("%s: hash = %s, want %s", c.name, got, c.want)
		}
	}
}

// Her bayrak SnapChaosConfig'te SPEC tablosundaki invariant'lardan biriyle yakalanır.
// commit-old-term: 30000 tohumda (adım 11 taraması) hiçbir invariant yakalamadı; eşdeğer mutant:
// K7 (lider no-op) + "ack = ekleme sonu" ile becomeLeader next'i no-op'tan önceki lastIndex+1'e kurar,
// no-op aynı MsgApp'te gider, takipçi ack'i ≥ no-op olur; bayrak yalnız "eski girdi çoğunlukta, no-op
// değil" durumunda fark yaratır, bu sim'de erişilemez (kanıt: çekirdekte TestBugCommitOldTerm +
// TestFigure8/d). Burada yalnız "yakalanırsa beklenen ad" denetlenir, bulunamadığı loglanır (hunt "—").
func TestBugsCaughtBySim(t *testing.T) {
	cases := []struct {
		bug     raft.Bugs
		allowed []string
		must    bool
	}{
		{raft.BugCommitOldTerm, []string{"LeaderCompleteness", "StateMachineSafety"}, false},
		{raft.BugVoteNotPersisted, []string{"PersistBeforeSend", "ElectionSafety"}, true},
		{raft.BugVoteNoUpToDate, []string{"LeaderCompleteness"}, true},
		{raft.BugStaleSnapshot, []string{"SnapshotMonotonic", "CommitMonotonic"}, true},
		{raft.BugSnapIndexShift, []string{"PersistBeforeSend", "StateMachineSafety"}, true},
	}
	for _, c := range cases {
		name := ""
		for _, b := range raft.BugNames {
			if b.Bit == c.bug {
				name = b.Name
			}
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for seed := uint64(1); seed <= 100; seed++ {
				cfg := SnapChaosConfig(seed)
				cfg.Bugs = uint64(c.bug)
				_, err := Run(cfg, nil)
				if err == nil {
					continue
				}
				var ie *InvariantError
				if !errors.As(err, &ie) {
					t.Fatalf("seed %d: non-invariant error (panic/sim hatası): %v", seed, err)
				}
				for _, a := range c.allowed {
					if ie.Name == a {
						t.Logf("%s first caught: seed %d by %s at t=%d", name, seed, ie.Name, ie.TMs)
						return
					}
				}
				t.Fatalf("seed %d: caught by %s, want one of %v", seed, ie.Name, c.allowed)
			}
			if c.must {
				t.Fatalf("%s not caught within 100 seeds", name)
			}
			t.Logf("%s: not caught within 100 seeds", name)
		})
	}
}
