package sim

import (
	"bytes"
	"encoding/hex"
	"math"
	"testing"
	"time"

	"github.com/anishathalye/porcupine"
	"github.com/mvstii/raft-lab/kv"
	"github.com/mvstii/raft-lab/kv/kvmodel"
	"github.com/mvstii/raft-lab/raft"
)

func kvCmd(t *testing.T, op kv.Op, client, seq uint64, key, val string) []byte {
	t.Helper()
	b, err := kv.Encode(kv.Command{Op: op, Client: client, Seq: seq, Key: []byte(key), Val: []byte(val)})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func kvFlowCfg(seed uint64) Config {
	c := noCrash(seed)
	c.Workload = Workload{}
	c.KV = KVConfig{Clients: 1, Keys: 2, OpMeanMs: 20, TimeoutMs: 400, RetryMs: 50, GetPermille: 300, AppendPermille: 300}
	return c
}

// pendingClient: istemci 1'i elle "seq=1, bekleyen, deneme att" durumuna sokar (kvOp çağırmadan).
func pendingClient(s *Sim, att uint64) *kvClient {
	c := &s.kvc[0]
	c.pending, c.seq, c.att, c.op, c.key = true, 1, att, kv.OpPut, "k0"
	s.kvh = append(s.kvh, histOp{client: 1, ret: -1})
	c.hist = len(s.kvh) - 1
	return c
}

func queuedReplies(s *Sim) (n int) {
	for _, e := range s.q {
		if e.kind == evKVRet {
			n++
		}
	}
	return n
}

func TestKVNoChaosAllOpsReturn(t *testing.T) {
	s, buf := newTestSim(t, kvFlowCfg(1))
	if err := s.RunUntil(5000); err != nil {
		t.Fatal(err)
	}
	evs := closeKinds(t, s, buf, KindKVCall, KindKVRet, KindKVTimeout)
	if count(evs, KindKVRet) < 20 || count(evs, KindKVTimeout) != 0 {
		t.Fatalf("ret=%d timeout=%d", count(evs, KindKVRet), count(evs, KindKVTimeout))
	}
	open := 0
	for i, h := range s.kvh {
		if h.ret < 0 {
			open++
		} else if h.ret <= h.call {
			t.Fatalf("op %d: ret %d <= call %d", i, h.ret, h.call)
		}
	}
	if open > 1 {
		t.Fatalf("%d açık işlem", open)
	}
	// değer okuma doğruluğu: sıralı tek istemcide Get son yazılan durumu görür
	state := map[string]string{}
	for _, h := range s.kvh {
		if h.ret < 0 {
			continue
		}
		switch h.in.op {
		case uint8(kv.OpPut):
			state[h.in.key] = h.in.val
		case uint8(kv.OpAppend):
			state[h.in.key] += h.in.val
		case uint8(kv.OpGet):
			if h.out.val != state[h.in.key] {
				t.Fatalf("get %s = %q, want %q", h.in.key, h.out.val, state[h.in.key])
			}
		}
	}
}

// Term farklı → kv_fail (+yeniden deneme planı), yanıt yok; term aynı → yanıt planlanır.
func TestKVWaiterTermMismatchAndMatch(t *testing.T) {
	cfg := kvManualCfg(1)
	s, buf := newTestSim(t, cfg)
	cmd := kvCmd(t, kv.OpPut, 1, 1, "k0", "c1s1;")
	pendingClient(s, 7)
	s.sm[0].addWaiter(waiter{idx: 5, term: 3, client: 1, seq: 1, att: 7})
	if err := s.kvApply(1, raft.Entry{Index: 5, Term: 4, Data: cmd}); err != nil {
		t.Fatal(err)
	}
	if queuedReplies(s) != 0 || len(s.sm[0].waiters) != 0 {
		t.Fatalf("terim farklı: yanıt=%d waiters=%d", queuedReplies(s), len(s.sm[0].waiters))
	}
	// aynı (idx, term) → yanıt
	s.sm[0].addWaiter(waiter{idx: 6, term: 4, client: 1, seq: 1, att: 7})
	if err := s.kvApply(1, raft.Entry{Index: 6, Term: 4, Data: cmd}); err != nil {
		t.Fatal(err)
	}
	if queuedReplies(s) != 1 {
		t.Fatalf("eşleşme: yanıt=%d", queuedReplies(s))
	}
	evs := closeKinds(t, s, buf, KindKVFail)
	if len(evs) != 1 || evs[0].Index != 5 {
		t.Fatalf("kv_fail = %+v", evs)
	}
}

// Aynı index, farklı term iki waiter (eski lider terimi 3, yeniden lider terim 5): yalnız term 5 eşleşir;
// eski deneme (att geçersiz) sessizce düşer, istemciyi yeniden denemeye itmez.
func TestKVWaiterSameIndexDifferentTerm(t *testing.T) {
	s, buf := newTestSim(t, kvManualCfg(1))
	cmd := kvCmd(t, kv.OpPut, 1, 1, "k0", "c1s1;")
	pendingClient(s, 9)
	s.sm[0].addWaiter(waiter{idx: 10, term: 3, client: 1, seq: 1, att: 4}) // eski deneme
	s.sm[0].addWaiter(waiter{idx: 10, term: 5, client: 1, seq: 1, att: 9})
	if err := s.kvApply(1, raft.Entry{Index: 10, Term: 5, Data: cmd}); err != nil {
		t.Fatal(err)
	}
	if queuedReplies(s) != 1 || len(s.sm[0].waiters) != 0 {
		t.Fatalf("yanıt=%d waiters=%d", queuedReplies(s), len(s.sm[0].waiters))
	}
	if evs := closeKinds(t, s, buf, KindKVFail); len(evs) != 0 {
		t.Fatalf("eski deneme kv_fail üretti: %+v", evs)
	}
}

// Lider değişimi: idx10 (term 3) ezilir, idx10'a başka girdi (term 4, başka istemci) gelir → kv_fail,
// ardından aynı seq yeni idx12'de uygulanır → yanıt; durum bir kez değişti.
func TestKVLeaderChangeOverwriteThenRetry(t *testing.T) {
	cfg := kvManualCfg(1)
	cfg.KV.Clients = 2
	s, buf := newTestSim(t, cfg)
	mine := kvCmd(t, kv.OpAppend, 1, 1, "k0", "c1s1;")
	other := kvCmd(t, kv.OpAppend, 2, 1, "k0", "c2s1;")
	pendingClient(s, 3)
	s.sm[0].addWaiter(waiter{idx: 10, term: 3, client: 1, seq: 1, att: 3})
	if err := s.kvApply(1, raft.Entry{Index: 10, Term: 4, Data: other}); err != nil {
		t.Fatal(err)
	}
	if queuedReplies(s) != 0 {
		t.Fatal("ezilen girdi için yanıt")
	}
	s.sm[0].addWaiter(waiter{idx: 12, term: 4, client: 1, seq: 1, att: 3})
	if err := s.kvApply(1, raft.Entry{Index: 12, Term: 4, Data: mine}); err != nil {
		t.Fatal(err)
	}
	if queuedReplies(s) != 1 {
		t.Fatal("yeniden deneme yanıtlanmadı")
	}
	if got := string(s.sm[0].store.Marshal()); !bytes.Contains([]byte(got), []byte("c2s1;c1s1;")) {
		t.Fatalf("durum: %q", got)
	}
	_ = closeKinds(t, s, buf)
}

// Yinelenen yanıt: aynı seq'e iki yanıt → tek kv_ret, tek geçmiş ret; sonraki işlem açılınca eski seq yok sayılır.
func TestKVDuplicateReplyIgnored(t *testing.T) {
	s, buf := newTestSim(t, kvManualCfg(1))
	c := pendingClient(s, 1)
	r := &kvReply{client: 1, seq: 1, node: 2, index: 7}
	s.kvDeliver(r)
	first := s.kvh[c.hist].ret
	s.kvDeliver(r)
	if s.kvh[c.hist].ret != first || c.pending {
		t.Fatal("ikinci yanıt işlendi")
	}
	c.pending, c.seq = true, 2 // yeni işlem bekliyor; seq=1 yanıtı geç geldi
	s.kvDeliver(r)
	if !c.pending {
		t.Fatal("eski seq yanıtı yeni işlemi tamamladı")
	}
	if evs := closeKinds(t, s, buf, KindKVRet); len(evs) != 1 {
		t.Fatalf("kv_ret = %d", len(evs))
	}
}

// Yinelenen komut (yeniden deneme): ikinci kopya Dup → önbellek sonucu, durum bir kez değişir.
func TestKVRetryDupReplyCachedValue(t *testing.T) {
	s, buf := newTestSim(t, kvManualCfg(1))
	put := kvCmd(t, kv.OpPut, 1, 1, "k0", "A")
	pendingClient(s, 2)
	if err := s.kvApply(1, raft.Entry{Index: 3, Term: 1, Data: put}); err != nil {
		t.Fatal(err)
	}
	s.sm[0].addWaiter(waiter{idx: 4, term: 1, client: 1, seq: 1, att: 2})
	if err := s.kvApply(1, raft.Entry{Index: 4, Term: 1, Data: put}); err != nil {
		t.Fatal(err)
	}
	if queuedReplies(s) != 1 {
		t.Fatal("Dup yanıtlanmadı")
	}
	append2 := kvCmd(t, kv.OpAppend, 1, 1, "k0", "A") // aynı seq: Dup, durum değişmez
	if err := s.kvApply(1, raft.Entry{Index: 5, Term: 1, Data: append2}); err != nil {
		t.Fatal(err)
	}
	st := s.sm[0].store.Apply(6, kvCmd(t, kv.OpGet, 2, 1, "k0", ""))
	if string(st.Value) != "A" {
		t.Fatalf("durum bir kereden fazla değişti: %q", st.Value)
	}
	_ = closeKinds(t, s, buf)
}

// Stale (istemci sonraki seq'e geçti): yanıt yok.
func TestKVStaleNoReply(t *testing.T) {
	s, buf := newTestSim(t, kvManualCfg(1))
	pendingClient(s, 2)
	_ = s.sm[0].store.Apply(1, kvCmd(t, kv.OpPut, 1, 2, "k0", "B"))
	s.sm[0].addWaiter(waiter{idx: 2, term: 1, client: 1, seq: 1, att: 2})
	if err := s.kvApply(1, raft.Entry{Index: 2, Term: 1, Data: kvCmd(t, kv.OpPut, 1, 1, "k0", "A")}); err != nil {
		t.Fatal(err)
	}
	if queuedReplies(s) != 0 {
		t.Fatal("Stale yanıtlandı")
	}
	_ = closeKinds(t, s, buf)
}

// Kill: bekleyen kayıtlar silinir; revive sonrası eski enkarnasyonun waiter'ı yanıt üretmez.
func TestKVKillClearsWaiters(t *testing.T) {
	s, buf := newTestSim(t, kvManualCfg(1))
	s.sm[1].addWaiter(waiter{idx: 5, term: 1, client: 1, seq: 1, att: 1})
	if err := s.Kill(2); err != nil {
		t.Fatal(err)
	}
	if len(s.sm[1].waiters) != 0 {
		t.Fatal("kill sonrası waiter kaldı")
	}
	if err := s.Revive(2); err != nil {
		t.Fatal(err)
	}
	if len(s.sm[1].waiters) != 0 || s.sm[1].store == nil {
		t.Fatal("revive: waiter/store")
	}
	_ = closeKinds(t, s, buf)
}

// Snapshot yükü KV içerir; revive/install sonrası store, aynı indeksteki diğer düğümle özdeş.
func TestKVReviveFromSnapshot(t *testing.T) {
	c := kvFlowCfg(3)
	c.KV.Clients = 3
	c.KV.OpMeanMs = 10
	c.Snapshot.Every = 8
	s, _ := newTestSim(t, c)
	if err := s.RunUntil(2500); err != nil {
		t.Fatal(err)
	}
	if s.disks[1].snap.Metadata.Index == 0 {
		t.Fatal("snapshot alınmadı")
	}
	if err := s.Kill(2); err != nil {
		t.Fatal(err)
	}
	if err := s.RunUntil(3500); err != nil {
		t.Fatal(err)
	}
	if err := s.Revive(2); err != nil {
		t.Fatal(err)
	}
	if err := s.RunUntil(6000); err != nil {
		t.Fatal(err)
	}
	for i := range s.sm {
		for j := range s.sm {
			a, b := &s.sm[i], &s.sm[j]
			if a.index == b.index && a.index > 0 && !bytes.Equal(a.store.Marshal(), b.store.Marshal()) {
				t.Fatalf("düğüm %d/%d aynı indeks %d farklı KV durumu", i+1, j+1, a.index)
			}
		}
	}
	// yük/config uyuşmazlığı: KV kapalı config KV'li diski reddeder
	off := noCrash(3)
	d := s.disks[0]
	s2, err := New(off, nil)
	if err != nil {
		t.Fatal(err)
	}
	s2.disks[0] = d
	if err := s2.Kill(1); err != nil {
		t.Fatal(err)
	}
	if err := s2.Revive(1); err == nil {
		t.Fatal("KV yüklü snapshot KV kapalı config'te kabul edildi")
	}
}

func TestKVOffHashUnchanged(t *testing.T) {
	s, _ := newTestSim(t, SnapChaosConfig(1))
	if err := s.RunUntil(2000); err != nil {
		t.Fatal(err)
	}
	for i := range s.sm {
		if s.sm[i].store != nil || s.sm[i].waiters != nil {
			t.Fatal("KV kapalı: store/waiters oluştu")
		}
	}
	if s.kvc != nil || s.kvh != nil {
		t.Fatal("KV kapalı: istemci/geçmiş oluştu")
	}
}

// Waiter eşleştirmesinin uçtan uca kanıtı (R4): KVChaos geçmişi porcupine'de doğrusal.
// Üretim bağlantısı (Run sonu) adım 11'dedir; bu test geçmişi kendisi dönüştürür.
func TestKVChaosHistoryLinearizable(t *testing.T) {
	n := uint64(30)
	if testing.Short() {
		n = 5
	}
	rets := 0
	for seed := uint64(1); seed <= n; seed++ {
		s, err := New(KVChaosConfig(seed), nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.RunUntil(s.cfg.DurationMs); err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		if _, err := s.Close(); err != nil {
			t.Fatal(err)
		}
		var ops []porcupine.Operation
		for _, h := range s.kvh {
			ret := h.ret
			if ret < 0 {
				if h.in.op == uint8(kv.OpGet) {
					continue // V2: dönmemiş Get atılır
				}
				ret = math.MaxInt64
			} else {
				rets++
			}
			ops = append(ops, porcupine.Operation{
				ClientId: int(h.client), Call: h.call, Return: ret,
				Input:  kvmodel.Input{Op: h.in.op, Key: h.in.key, Value: h.in.val},
				Output: kvmodel.Output{Value: h.out.val},
			})
		}
		if r := porcupine.CheckOperationsTimeout(kvmodel.Model(), ops, 10*time.Second); r != porcupine.Ok {
			t.Fatalf("seed %d: porcupine = %v (ops=%d)", seed, r, len(ops))
		}
	}
	if rets == 0 {
		t.Fatal("hiç işlem dönmedi")
	}
}

func TestGoldenHashKVSeed1(t *testing.T) {
	const want = "346c98510b102ab3c35dc7511a4740f000503d43355cc4f0d17050c6bde5f883" // v=3 kv=1 (K40/K41)
	r, err := Run(KVChaosConfig(1), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(r.Hash[:]); got != want {
		t.Fatalf("kv seed 1 hash = %s, want %s", got, want)
	}
}
