package sim

import (
	"bytes"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/mvstii/raft-lab/raft"
)

func percentile(sorted []int64, p int) int64 {
	if len(sorted) == 0 {
		return 0
	}
	return sorted[(len(sorted)-1)*p/100]
}

func TestElectionSafetyChaosSeeds(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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

// commitLatencies: lider "propose ok" -> aynı düğümde aynı (index, term) apply; arada
// o düğüm ölürse (yeniden oynatma) örnek atılır.
func commitLatencies(evs []Event) []int64 {
	type key struct{ node, index, term uint64 }
	pending := map[key]int64{}
	var out []int64
	for _, e := range evs {
		switch e.Kind {
		case KindPropose:
			if strings.HasPrefix(e.Note, "ok ") {
				pending[key{e.Node, e.Index, e.Term}] = e.TMs
			}
		case KindApply:
			k := key{e.Node, e.Index, e.Term}
			if at, ok := pending[k]; ok {
				out = append(out, e.TMs-at)
				delete(pending, k)
			}
		case KindKill:
			for k := range pending {
				if k.node == e.Node {
					delete(pending, k)
				}
			}
		}
	}
	return out
}

// logSafetyStats runLogSafety özeti: mid-drain kill notu ("mid=") sayısı, InstallSnapshot
// (KindSnapshot Note=install) toplamı ve tohum başına en az kurulum.
type logSafetyStats struct{ mids, installs, minInstalls int }

func countInstalls(evs []Event) (n int) {
	for _, e := range evs {
		if e.Kind == KindSnapshot && e.Note == "install" {
			n++
		}
	}
	return n
}

func runLogSafety(t *testing.T, name string, mk func(uint64) Config) (st logSafetyStats) {
	t.Parallel()
	st.minInstalls = -1
	var lat []int64
	for seed := uint64(1); seed <= uint64(*seeds); seed++ {
		var buf bytes.Buffer
		if _, err := Run(mk(seed), &buf); err != nil {
			t.Fatalf("%s seed %d: %v", name, seed, err)
		}
		st.mids += bytes.Count(buf.Bytes(), []byte("mid="))
		inst := countInstalls(parseKinds(t, buf.Bytes(), KindSnapshot))
		st.installs += inst
		if st.minInstalls < 0 || inst < st.minInstalls {
			st.minInstalls = inst
		}
		l := commitLatencies(parseKinds(t, buf.Bytes(), KindPropose, KindApply, KindKill))
		if len(l) == 0 {
			t.Fatalf("%s seed %d: no committed proposals observed", name, seed)
		}
		lat = append(lat, l...)
	}
	sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
	t.Logf("%s commit latency ms: p50=%d p99=%d (samples=%d, seeds=%d)", name, percentile(lat, 50), percentile(lat, 99), len(lat), *seeds)
	if len(lat) == 0 {
		t.Fatalf("%s: no committed proposals observed", name)
	}
	if p99 := percentile(lat, 99); p99 > 1000 {
		t.Fatalf("%s: commit latency p99 %d ms > 1000", name, p99)
	}
	return st
}

func TestLogSafetyChaosSeeds(t *testing.T) { runLogSafety(t, "chaos", ChaosConfig) }

// SnapChaos (K21): her tohumda en az bir InstallSnapshot kurulur (V2).
func TestSnapChaosSeeds(t *testing.T) {
	st := runLogSafety(t, "snapchaos", SnapChaosConfig)
	t.Logf("snapchaos installs: total=%d min/seed=%d (seeds=%d)", st.installs, st.minInstalls, *seeds)
	if st.minInstalls < 1 {
		t.Fatalf("snapchaos: a seed had %d InstallSnapshot, want >=1", st.minInstalls)
	}
}

func TestFigure8ChaosSeeds(t *testing.T) { runLogSafety(t, "figure8", Figure8Config) }

// TestKVChaosSeeds (K37-K39): 1..-seeds tohum KVChaosConfig; ihlalde tohum+invariant raporlanır.
// Sayaçlar: Dup/Stale uygulama, zaman aşımı, belirsiz (dönmemiş) işlem, porcupine ms p99.
func TestKVChaosSeeds(t *testing.T) { runKVSeeds(t, "KVChaos", KVChaosConfig) }

// TestKVReadChaosSeeds (K52): aynı tarama ReadIndex okumalarıyla.
func TestKVReadChaosSeeds(t *testing.T) {
	if reads := runKVSeeds(t, "KVReadChaos", KVReadChaosConfig); reads == 0 {
		t.Fatal("KVReadChaos: ReadIndex ile hiç okuma yok")
	}
}

// TestEagerChaosSeeds (K54): aynı tarama anında çoğaltmayla.
func TestEagerChaosSeeds(t *testing.T) {
	if reads := runKVSeeds(t, "EagerChaos", EagerChaosConfig); reads == 0 {
		t.Fatal("EagerChaos: ReadIndex ile hiç okuma yok")
	}
}

// runKVSeeds KV config taraması; ReadIndex ile yanıtlanan okuma sayısını döner.
func runKVSeeds(t *testing.T, name string, mk func(uint64) Config) (reads int) {
	t.Parallel()
	var dups, stales, timeouts, open, ops int
	var lin []int64
	for seed := uint64(1); seed <= uint64(*seeds); seed++ {
		var buf bytes.Buffer
		s, err := New(mk(seed), &buf)
		if err == nil {
			err = s.RunUntil(s.cfg.DurationMs)
		}
		var linMs int64
		if err == nil {
			t0 := time.Now()
			err = s.checkLinearizable(kvLinTimeout)
			linMs = time.Since(t0).Milliseconds()
		}
		if err != nil {
			_, _ = s.Close()
			var ie *InvariantError
			if errors.As(err, &ie) {
				t.Fatalf("%s seed %d: invariant %s: %v", name, seed, ie.Name, err)
			}
			t.Fatalf("%s seed %d: %v", name, seed, err)
		}
		if _, err := s.Close(); err != nil {
			t.Fatalf("%s seed %d: close: %v", name, seed, err)
		}
		lin = append(lin, linMs)
		reads += s.kvReads
		dups += s.kvDup
		stales += s.kvStale
		timeouts += bytes.Count(buf.Bytes(), []byte(`"kv_timeout"`))
		for _, h := range s.kvh {
			ops++
			if h.ret < 0 {
				open++
			}
		}
	}
	sort.Slice(lin, func(i, j int) bool { return lin[i] < lin[j] })
	t.Logf("%s seeds=%d ops=%d open=%d dup=%d stale=%d timeout=%d readindex=%d porcupine ms p50=%d p99=%d max=%d",
		name, *seeds, ops, open, dups, stales, timeouts, reads, percentile(lin, 50), percentile(lin, 99), lin[len(lin)-1])
	if ops == 0 {
		t.Fatalf("%s: hiç işlem yok", name)
	}
	return reads
}

// Hatalar durup bölünmeler iyileşince yeni öneri, sınırlı sürede tüm canlı düğümlerde uygulanır.
func TestCommitAfterHeal(t *testing.T) {
	t.Parallel()
	for seed := uint64(1); seed <= uint64(*seeds); seed++ {
		c := Figure8Config(seed)
		c.Faults.UntilMs = 4000
		s, buf := newTestSim(t, c)
		if err := s.RunUntil(7000); err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		id, _ := leaderOf(s)
		if id == 0 {
			t.Fatalf("seed %d: no leader at 7000 ms", seed)
		}
		idx, term, ok := s.nodes[id-1].Propose([]byte("heal"))
		if !ok {
			t.Fatalf("seed %d: leader %d rejected proposal", seed, id)
		}
		if err := s.drain(id); err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		if err := s.RunUntil(9000); err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		if _, err := s.Close(); err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		applied := map[uint64]bool{}
		for _, e := range parseKinds(t, buf.Bytes(), KindApply) {
			if e.Kind == KindApply && e.Index == idx && e.Term == term && e.TMs >= 7000 {
				applied[e.Node] = true
			}
		}
		for _, pid := range s.peers {
			if s.nodes[pid-1] != nil && !applied[pid] {
				t.Fatalf("seed %d: node %d did not apply idx=%d term=%d within 2000 ms of heal proposal", seed, pid, idx, term)
			}
		}
	}
}
