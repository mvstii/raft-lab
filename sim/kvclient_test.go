package sim

import (
	"bytes"
	"strconv"
	"strings"
	"testing"

	"github.com/mvstii/raft-lab/raft"
)

// kvManualCfg: istemci işlemleri elle başlatılır (ilk otomatik işlem koşunun çok ötesinde).
func kvManualCfg(seed uint64) Config {
	c := noCrash(seed)
	c.Workload = Workload{}
	c.KV = KVConfig{Clients: 1, Keys: 2, OpMeanMs: 1_000_000, TimeoutMs: 400, RetryMs: 50}
	return c
}

func mustLeader(t *testing.T, s *Sim) uint64 {
	t.Helper()
	for _, id := range s.peers {
		if n := s.nodes[id-1]; n != nil && n.Status().State == raft.StateLeader {
			return id
		}
	}
	t.Fatal("lider yok")
	return 0
}

func closeKinds(t *testing.T, s *Sim, buf *bytes.Buffer, kinds ...string) []Event {
	t.Helper()
	if _, err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return parseKinds(t, buf.Bytes(), kinds...)
}

func TestKVStartNote(t *testing.T) {
	s, buf := newTestSim(t, kvManualCfg(1))
	evs := closeKinds(t, s, buf, KindStart)
	if len(evs) != 1 || !strings.HasPrefix(evs[0].Note, "v=3 kv=1 nodes=") {
		t.Fatalf("start = %+v", evs)
	}
	s2, buf2 := newTestSim(t, noCrash(1))
	evs = closeKinds(t, s2, buf2, KindStart)
	if !strings.HasPrefix(evs[0].Note, "v=2 nodes=") {
		t.Fatalf("KV kapalı start = %q", evs[0].Note)
	}
}

// Bilinen lider yoksa/yanlışsa istemci lider olduğunu bildiği düğüme yönlenir (K37).
func TestKVRedirectToLeader(t *testing.T) {
	s, buf := newTestSim(t, kvManualCfg(1))
	if err := s.RunUntil(1500); err != nil {
		t.Fatal(err)
	}
	lead := mustLeader(t, s)
	follower := lead%3 + 1
	c := &s.kvc[0]
	c.hint = follower
	if err := s.kvOp(c); err != nil {
		t.Fatal(err)
	}
	evs := closeKinds(t, s, buf, KindKVCall)
	if len(evs) != 1 || evs[0].Node != lead || !strings.HasPrefix(evs[0].Note, "c1#1 ") {
		t.Fatalf("call = %+v, lead = %d", evs, lead)
	}
	if len(s.kvh) != 1 || s.kvh[0].ret != -1 || s.kvh[0].client != 1 {
		t.Fatalf("hist = %+v", s.kvh)
	}
}

// Lider yok (çoğunluk ölü): her deneme reddedilir, yeniden deneme AYNI seq ile.
func TestKVNoLeaderRetrySameSeq(t *testing.T) {
	s, buf := newTestSim(t, kvManualCfg(1))
	for _, id := range []uint64{2, 3} {
		if err := s.Kill(id); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.kvOp(&s.kvc[0]); err != nil {
		t.Fatal(err)
	}
	if err := s.RunUntil(1000); err != nil {
		t.Fatal(err)
	}
	evs := closeKinds(t, s, buf, KindKVCall, KindKVFail, KindKVRet)
	if count(evs, KindKVCall) < 5 || count(evs, KindKVFail) < 4 || count(evs, KindKVRet) != 0 {
		t.Fatalf("call=%d fail=%d ret=%d", count(evs, KindKVCall), count(evs, KindKVFail), count(evs, KindKVRet))
	}
	for _, e := range evs {
		if !strings.HasPrefix(e.Note, "c1#1 ") {
			t.Fatalf("seq değişti: %+v", e)
		}
	}
	if len(s.kvh) != 1 {
		t.Fatalf("yeniden deneme yeni işlem açtı: %d", len(s.kvh))
	}
}

// Lider commit edemez (çoğunluk ölü): zaman aşımı, aynı seq, deneme sayacı artar.
func TestKVTimeoutSameSeq(t *testing.T) {
	s, buf := newTestSim(t, kvManualCfg(1))
	if err := s.RunUntil(1500); err != nil {
		t.Fatal(err)
	}
	lead := mustLeader(t, s)
	for _, id := range s.peers {
		if id != lead {
			if err := s.Kill(id); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := s.kvOp(&s.kvc[0]); err != nil {
		t.Fatal(err)
	}
	if err := s.RunUntil(3000); err != nil {
		t.Fatal(err)
	}
	evs := closeKinds(t, s, buf, KindKVCall, KindKVTimeout, KindKVRet)
	if count(evs, KindKVTimeout) < 2 || count(evs, KindKVRet) != 0 {
		t.Fatalf("timeout=%d ret=%d", count(evs, KindKVTimeout), count(evs, KindKVRet))
	}
	calls := 0
	for _, e := range evs {
		if !strings.HasPrefix(e.Note, "c1#1 ") {
			t.Fatalf("seq değişti: %+v", e)
		}
		if e.Kind == KindKVCall {
			calls++
			if calls > 1 && !strings.HasSuffix(e.Note, " try="+strconv.Itoa(calls)) {
				t.Fatalf("try sayacı: %+v (call #%d)", e, calls)
			}
		}
	}
	if calls != count(evs, KindKVTimeout)+1 {
		t.Fatalf("calls=%d timeouts=%d", calls, count(evs, KindKVTimeout))
	}
}
