package sim

import (
	"bytes"
	"sort"
	"strings"
	"testing"

	"github.com/mvstii/raft-lab/raft"
)

func percentile(sorted []int64, p int) int64 {
	if len(sorted) == 0 {
		return 0
	}
	return sorted[(len(sorted)-1)*p/100]
}

func TestElectionSafetyChaosSeeds(t *testing.T) {
	for seed := uint64(1); seed <= uint64(*seeds); seed++ {
		if _, err := Run(ChaosConfig(seed), nil); err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
	}
	// 2 düğüm: çoğunluk 2; lider olmayabilir ama güvenlik bozulmaz.
	for seed := uint64(1); seed <= uint64(*seeds); seed++ {
		c := ChaosConfig(seed)
		c.Nodes = 2
		c.Faults.MaxDown = 1
		if _, err := Run(c, nil); err != nil {
			t.Fatalf("2 nodes seed %d: %v", seed, err)
		}
	}
}

func noFaults(seed uint64) Config {
	c := ChaosConfig(seed)
	c.Net.SpikePermille, c.Net.SpikeMaxMs = 0, 0
	c.Faults = Faults{}
	return c
}

func firstLeaderMs(evs []Event) int64 {
	for _, e := range evs {
		if e.Kind == KindState && strings.HasPrefix(e.Note, "role=leader") {
			return e.TMs
		}
	}
	return -1
}

func TestLivenessNoFaults(t *testing.T) {
	var sum int64
	var all []int64
	for seed := uint64(1); seed <= uint64(*seeds); seed++ {
		c := noFaults(seed)
		c.DurationMs = 4000
		var buf bytes.Buffer
		if _, err := Run(c, &buf); err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		ms := firstLeaderMs(parseTrace(t, buf.Bytes()))
		if ms < 0 || ms > 3000 {
			t.Fatalf("seed %d: first leader at %d ms, want <=3000", seed, ms)
		}
		sum += ms
		all = append(all, ms)
	}
	sort.Slice(all, func(i, j int) bool { return all[i] < all[j] })
	avg := sum / int64(len(all))
	t.Logf("first leader ms: avg=%d p50=%d p99=%d (seeds=%d)", avg, percentile(all, 50), percentile(all, 99), len(all))
	if avg > 1000 {
		t.Fatalf("average first leader %d ms > 1000", avg)
	}
}

func TestLivenessAfterHeal(t *testing.T) {
	for seed := uint64(1); seed <= uint64(*seeds); seed++ {
		c := ChaosConfig(seed)
		c.Faults.UntilMs = 6000
		s, _ := newTestSim(t, c)
		if err := s.RunUntil(10_000); err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		var st []raft.Status
		for _, id := range s.peers {
			if n := s.nodes[id-1]; n != nil {
				st = append(st, n.Status())
			}
		}
		if len(st) != c.Nodes {
			t.Fatalf("seed %d: %d/%d nodes alive at 10s", seed, len(st), c.Nodes)
		}
		leaders := 0
		for _, x := range st {
			if x.Term != st[0].Term || x.Lead != st[0].Lead || x.Lead == 0 {
				t.Fatalf("seed %d: no agreement at t=10000: %+v", seed, st)
			}
			if x.State == raft.StateLeader {
				leaders++
			}
		}
		if leaders != 1 {
			t.Fatalf("seed %d: %d leaders at t=10000: %+v", seed, leaders, st)
		}
	}
}

func leaderOf(s *Sim) (id uint64, term uint64) {
	for _, pid := range s.peers {
		if n := s.nodes[pid-1]; n != nil {
			if st := n.Status(); st.State == raft.StateLeader && st.Term >= term {
				id, term = pid, st.Term
			}
		}
	}
	return id, term
}

func TestFailoverLatency(t *testing.T) {
	var all []int64
	var sum int64
	for seed := uint64(1); seed <= uint64(*seeds); seed++ {
		s, _ := newTestSim(t, noFaults(seed))
		if err := s.RunUntil(2000); err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		old, oldTerm := leaderOf(s)
		if old == 0 {
			t.Fatalf("seed %d: no leader at 2000 ms", seed)
		}
		if err := s.Kill(old); err != nil {
			t.Fatal(err)
		}
		killAt := s.Now()
		found := int64(-1)
		for step := int64(10); step <= 3000; step += 10 {
			if err := s.RunUntil(killAt + step); err != nil {
				t.Fatalf("seed %d: %v", seed, err)
			}
			if id, term := leaderOf(s); id != 0 && term > oldTerm {
				found = step
				break
			}
		}
		if found < 0 {
			t.Fatalf("seed %d: no new leader within 3000 ms", seed)
		}
		sum += found
		all = append(all, found)
	}
	sort.Slice(all, func(i, j int) bool { return all[i] < all[j] })
	avg := sum / int64(len(all))
	t.Logf("failover ms: avg=%d p50=%d p99=%d (seeds=%d)", avg, percentile(all, 50), percentile(all, 99), len(all))
	if avg >= 1000 {
		t.Fatalf("average failover %d ms >= 1000", avg)
	}
}
