package sim

import (
	"bytes"
	"encoding/hex"
	"testing"
)

func TestEagerChaosConfig(t *testing.T) {
	c := EagerChaosConfig(1)
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if !c.EagerAppend || !c.KV.ReadIndex || c.KV != KVReadChaosConfig(1).KV || c.Snapshot.Every != 32 || KVReadChaosConfig(1).EagerAppend {
		t.Fatalf("EagerChaos = %+v", c)
	}
}

// Bayrak çekirdeğe ulaşır: hatasız ağda salt yazma yükünde belirgin çok istemci işlemi
// biter (hatalar açıkken zaman aşımları, okumalar açıkken ReadIndex turları farkı örter).
func TestEagerChaosCompletesMoreOps(t *testing.T) {
	done := func(c Config) (n int) {
		// Sim kalp atışı 10 ms: fark yalnız RTT bunun altındayken ve istemciler sık yazarken görünür.
		c.Faults = Faults{}
		c.Net = NetConfig{MinDelayMs: 1, MaxDelayMs: 1}
		c.DurationMs = 2000
		c.KV.GetPermille, c.KV.OpMeanMs = 0, 1
		s, _ := newTestSim(t, c)
		if err := s.RunUntil(s.cfg.DurationMs); err != nil {
			t.Fatal(err)
		}
		if err := s.checkLinearizable(kvLinTimeout); err != nil {
			t.Fatal(err)
		}
		for _, h := range s.kvh {
			if h.ret >= 0 {
				n++
			}
		}
		return n
	}
	eager, base := done(EagerChaosConfig(1)), done(KVReadChaosConfig(1))
	if eager <= base*5/4 {
		t.Fatalf("EagerChaos %d işlem, KVReadChaos %d", eager, base)
	}
}

func TestGoldenHashEagerSeed1(t *testing.T) {
	const want = "db21f370d1ff3a3528a0dc4344ba225728607e2d9ef9c08a120e8c7f670d1ada" // EagerChaos (K54)
	var buf bytes.Buffer
	r, err := Run(EagerChaosConfig(1), &buf)
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(r.Hash[:]); got != want {
		t.Fatalf("eager seed 1 hash = %s, want %s", got, want)
	}
}
