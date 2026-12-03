package sim

import (
	"encoding/hex"
	"testing"

	"github.com/mvstii/raft-lab/kv"
	"github.com/mvstii/raft-lab/raft"
)

func TestKVReadChaosConfig(t *testing.T) {
	c := KVReadChaosConfig(1)
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	want := KVChaosConfig(1).KV
	want.ReadIndex = true
	if c.KV != want || c.Snapshot.Every != 32 || KVChaosConfig(1).KV.ReadIndex {
		t.Fatalf("KVReadChaos = %+v", c)
	}
	off := DefaultConfig(1)
	off.KV.ReadIndex = true
	if off.Validate() == nil {
		t.Fatal("KV kapalıyken ReadIndex kabul edildi")
	}
}

// readSim 1. düğümde index'i bilinmeyen tek bekleyen okuması olan sim kurar.
func readSim(t *testing.T) *Sim {
	t.Helper()
	s, _ := newTestSim(t, KVReadChaosConfig(1))
	c := &s.kvc[0]
	c.pending, c.seq, c.att, c.op, c.key = true, 1, 1, kv.OpGet, "k0"
	s.kvh = append(s.kvh, histOp{client: 1, ret: -1})
	c.hist = len(s.kvh) - 1
	s.sm[0].reads = []readWaiter{{ctx: 1<<32 | 1, term: 3, client: 1, seq: 1, att: 1, key: "k0"}}
	return s
}

// ReadState yalnız applied >= Index olunca yanıtlanır (snapshot kurulumu applied'ı ilerletse de).
func TestKVReadWaitsForApplied(t *testing.T) {
	s := readSim(t)
	m := &s.sm[0]
	m.index = 10
	s.kvReadStates(1, []raft.ReadState{{Index: 12, Ctx: 1<<32 | 1}})
	if len(m.reads) != 1 || s.kvReads != 0 {
		t.Fatalf("applied=10 < 12 iken yanıtlandı: reads=%d served=%d", len(m.reads), s.kvReads)
	}
	m.index = 11
	s.kvReadStates(1, nil)
	if len(m.reads) != 1 || s.kvReads != 0 {
		t.Fatal("applied=11 < 12 iken yanıtlandı")
	}
	m.index = 40 // snapshot kurulumu Index'i atlar
	s.kvReadStates(1, nil)
	if len(m.reads) != 0 || s.kvReads != 1 {
		t.Fatalf("applied=40 sonrası: reads=%d served=%d", len(m.reads), s.kvReads)
	}
}

// ReadState gelmeden applied ne olursa olsun yanıt yok; bilinmeyen Ctx yok sayılır.
func TestKVReadNeedsReadState(t *testing.T) {
	s := readSim(t)
	s.sm[0].index = 100
	s.kvReadStates(1, []raft.ReadState{{Index: 1, Ctx: 2<<32 | 9}})
	if len(s.sm[0].reads) != 1 || s.kvReads != 0 {
		t.Fatalf("onaysız okuma yanıtlandı: served=%d", s.kvReads)
	}
}

// Term/rol değişimi ve düğüm ölümü bekleyen okumaları düşürür.
func TestKVReadWaitersDropped(t *testing.T) {
	for _, st := range []raft.Status{
		{State: raft.StateFollower, Term: 3},
		{State: raft.StateLeader, Term: 4},
	} {
		s := readSim(t)
		s.kvDropReads(1, st)
		if len(s.sm[0].reads) != 0 {
			t.Fatalf("%+v: okuma düşmedi", st)
		}
	}
	s := readSim(t)
	s.kvDropReads(1, raft.Status{State: raft.StateLeader, Term: 3})
	if len(s.sm[0].reads) != 1 {
		t.Fatal("aynı term liderde okuma düştü")
	}
	if err := s.Kill(1); err != nil {
		t.Fatal(err)
	}
	if len(s.sm[0].reads) != 0 {
		t.Fatal("ölümde okuma düşmedi")
	}
}

// Uçtan uca: okumalar ReadIndex'ten yanıtlanır, log'a Get girdisi yazılmaz.
func TestKVReadIndexEndToEnd(t *testing.T) {
	s, _ := newTestSim(t, KVReadChaosConfig(1))
	if err := s.RunUntil(s.cfg.DurationMs); err != nil {
		t.Fatal(err)
	}
	if err := s.checkLinearizable(kvLinTimeout); err != nil {
		t.Fatal(err)
	}
	if s.kvReads == 0 {
		t.Fatal("ReadIndex ile hiç okuma yanıtlanmadı")
	}
	for i := range s.disks {
		for _, e := range s.disks[i].entries {
			if cmd, err := kv.Decode(e.Data); err == nil && cmd.Op == kv.OpGet {
				t.Fatalf("düğüm %d: log'da Get girdisi (index %d)", i+1, e.Index)
			}
		}
	}
}

func TestGoldenHashKVReadSeed1(t *testing.T) {
	const want = "b4284cc65982816b023f66383a108a0da305c719afe4299b01b5df0e273b0187" // KVReadChaos (K52)
	r, err := Run(KVReadChaosConfig(1), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(r.Hash[:]); got != want {
		t.Fatalf("kvread seed 1 hash = %s, want %s", got, want)
	}
}
