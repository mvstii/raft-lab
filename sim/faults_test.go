package sim

import (
	"bytes"
	"container/heap"
	"strconv"
	"strings"
	"testing"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

func partCfg(seed uint64) Config {
	c := noCrash(seed)
	c.Nodes = 5
	c.DurationMs = 6000
	c.Faults.PartitionMeanMs = 300
	c.Faults.PartMinMs = 500
	c.Faults.PartMaxMs = 1000
	return c
}

func TestPartitionDropsCrossTraffic(t *testing.T) {
	var buf bytes.Buffer
	if _, err := Run(partCfg(3), &buf); err != nil {
		t.Fatal(err)
	}
	evs := parseTrace(t, buf.Bytes())
	var side map[uint64]bool // test içi; yalnız arama, yineleme yok
	drops, parts, heals := 0, 0, 0
	for _, e := range evs {
		switch e.Kind {
		case KindPartition:
			parts++
			if side != nil {
				t.Fatal("two active partitions")
			}
			side = map[uint64]bool{}
			list := strings.TrimPrefix(e.Note, "minority=")
			ids := strings.Split(list, ",")
			if len(ids) < 1 || len(ids) > 2 {
				t.Fatalf("minority size out of [1,N/2]: %q", e.Note)
			}
			for _, f := range ids {
				id, err := strconv.ParseUint(f, 10, 64)
				if err != nil {
					t.Fatal(err)
				}
				side[id] = true
			}
		case KindHeal:
			heals++
			side = nil
		case KindDeliver:
			if side != nil && side[e.From] != side[e.To] {
				t.Fatalf("cross-partition delivery %+v", e)
			}
		case KindDrop:
			if e.Note == "partition" {
				drops++
				if side == nil || side[e.From] == side[e.To] {
					t.Fatalf("partition drop without cross traffic %+v", e)
				}
			}
		}
	}
	if parts < 2 || heals < 1 || drops == 0 {
		t.Fatalf("partitions=%d heals=%d drops=%d", parts, heals, drops)
	}
}

func lossCfg(seed uint64, drop, dup int64) Config {
	c := noCrash(seed)
	c.Nodes = 5
	c.DurationMs = 3000
	c.Faults.DropPermille = drop
	c.Faults.DupPermille = dup
	return c
}

func TestDropAndDupDeterministic(t *testing.T) {
	c := lossCfg(5, 300, 300)
	a, err := Run(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Run(c, nil)
	if err != nil || a != b {
		t.Fatalf("not deterministic: %v %+v %+v", err, a, b)
	}
	var buf bytes.Buffer
	if _, err := Run(c, &buf); err != nil {
		t.Fatal(err)
	}
	evs := parseTrace(t, buf.Bytes())
	loss, dup := 0, 0
	for _, e := range evs {
		if e.Kind == KindDrop && e.Note == "loss" {
			loss++
		}
		if e.Kind == KindSend && strings.HasPrefix(e.Note, "dup=") {
			dup++
		}
	}
	if loss == 0 || dup == 0 {
		t.Fatalf("loss=%d dup=%d, want both > 0", loss, dup)
	}
	// permille 0 → hata yok
	var plain bytes.Buffer
	if _, err := Run(lossCfg(5, 0, 0), &plain); err != nil {
		t.Fatal(err)
	}
	pe := parseTrace(t, plain.Bytes())
	for _, e := range pe {
		if e.Note == "loss" || e.Note == "dup" {
			t.Fatalf("fault event with faults off: %+v", e)
		}
	}
}

func killSchedule(t *testing.T, c Config) []Event {
	t.Helper()
	var buf bytes.Buffer
	if _, err := Run(c, &buf); err != nil {
		t.Fatal(err)
	}
	var out []Event
	for _, e := range parseTrace(t, buf.Bytes()) {
		if e.Kind == KindKill || e.Kind == KindRevive {
			out = append(out, e)
		}
	}
	return out
}

func TestFaultStreamsIndependent(t *testing.T) {
	base := DefaultConfig(9)
	base.Nodes = 5
	base.Faults.MaxDown = 2
	base.DurationMs = 20_000
	want := killSchedule(t, base)
	if len(want) == 0 {
		t.Fatal("no kills in base config")
	}
	for name, mod := range map[string]func(*Config){
		"drop":  func(c *Config) { c.Faults.DropPermille = 300 },
		"dup":   func(c *Config) { c.Faults.DupPermille = 300 },
		"part":  func(c *Config) { c.Faults.PartitionMeanMs = 500; c.Faults.PartMinMs = 100; c.Faults.PartMaxMs = 800 },
		"spike": func(c *Config) { c.Net.SpikePermille = 300; c.Net.SpikeMaxMs = 200 },
	} {
		c := base
		mod(&c)
		got := killSchedule(t, c)
		if len(got) != len(want) {
			t.Fatalf("%s: kill schedule length %d vs %d", name, len(got), len(want))
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("%s: kill schedule differs at %d: %+v vs %+v", name, i, got[i], want[i])
			}
		}
	}
}

func TestReorderHappens(t *testing.T) {
	s, _ := newTestSim(t, noCrash(1))
	for i := uint64(1); i <= 200; i++ {
		s.route(pb.Message{Type: pb.MsgHeartbeat, From: 1, To: 2, Term: 1, Index: i}, 0)
	}
	var order []uint64
	for len(s.q) > 0 {
		e := popEvent(s)
		if e.kind == evDeliver {
			order = append(order, e.msg.Index)
		}
	}
	if len(order) != 200 {
		t.Fatalf("got %d deliveries", len(order))
	}
	inversions := 0
	for i := 1; i < len(order); i++ {
		if order[i] < order[i-1] {
			inversions++
		}
	}
	if inversions == 0 {
		t.Fatal("no reordering observed")
	}
}

func TestSpikeDelays(t *testing.T) {
	c := noCrash(1)
	c.Net.SpikePermille = 1000
	c.Net.SpikeMaxMs = 200
	s, _ := newTestSim(t, c)
	for i := uint64(1); i <= 100; i++ {
		s.route(pb.Message{Type: pb.MsgHeartbeat, From: 1, To: 2, Term: 1, Index: i}, 0)
	}
	maxAt := int64(0)
	for len(s.q) > 0 {
		e := popEvent(s)
		if e.kind == evDeliver {
			if e.at > 200 || e.at < c.Net.MaxDelayMs {
				t.Fatalf("spike delay %d out of [%d,200]", e.at, c.Net.MaxDelayMs)
			}
			if e.at > maxAt {
				maxAt = e.at
			}
		}
	}
	if maxAt <= c.Net.MaxDelayMs {
		t.Fatalf("no spike above base max: %d", maxAt)
	}
}

func popEvent(s *Sim) event { return heap.Pop(&s.q).(event) }
