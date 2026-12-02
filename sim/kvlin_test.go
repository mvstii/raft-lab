package sim

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/anishathalye/porcupine"
	"github.com/mvstii/raft-lab/kv"
)

func histPut(client uint64, key, val string, call, ret int64) histOp {
	return histOp{client: client, in: histInput{op: uint8(kv.OpPut), key: key, val: val}, call: call, ret: ret}
}

func histApp(client uint64, key, val string, call, ret int64) histOp {
	return histOp{client: client, in: histInput{op: uint8(kv.OpAppend), key: key, val: val}, call: call, ret: ret}
}

func histGet(client uint64, key, got string, call, ret int64) histOp {
	return histOp{client: client, in: histInput{op: uint8(kv.OpGet), key: key}, out: histOutput{val: got}, call: call, ret: ret}
}

func linSim(t *testing.T, h ...histOp) *Sim {
	t.Helper()
	s, _ := newTestSim(t, kvManualCfg(1))
	s.kvh = h
	return s
}

// Elle bozulmuş geçmiş: Put A döndükten sonra Get B görür → Illegal → InvariantError + KindViolation.
func TestLinearizabilityIllegalHistory(t *testing.T) {
	s, buf := newTestSim(t, kvManualCfg(1))
	s.kvh = []histOp{histPut(1, "k0", "A", 1, 2), histGet(1, "k0", "B", 3, 4)}
	err := s.checkLinearizable(5 * time.Second)
	wantInvariant(t, err, "Linearizability")
	evs := closeKinds(t, s, buf, KindViolation)
	if len(evs) != 1 || !strings.HasPrefix(evs[0].Note, "Linearizability:") {
		t.Fatalf("violation olayı: %+v", evs)
	}
}

// Anahtar başına bölme: farklı anahtarlar birbirinin durumunu görmez.
func TestLinearizabilityPerKey(t *testing.T) {
	s := linSim(t,
		histPut(1, "k0", "A", 1, 2),
		histGet(2, "k1", "", 3, 4), // k1'e hiç yazılmadı
		histGet(2, "k0", "A", 5, 6),
	)
	if err := s.checkLinearizable(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	s = linSim(t, histPut(1, "k0", "A", 1, 2), histGet(2, "k1", "A", 3, 4))
	wantInvariant(t, s.checkLinearizable(5*time.Second), "Linearizability")
}

// V2: dönmeyen Put/Append Return=MaxInt64 (etkisi görünebilir de görünmeyebilir de);
// dönmeyen Get atılır (uydurma çıktısı denetlenmez).
func TestLinearizabilityOpenOps(t *testing.T) {
	for _, seen := range []string{"A", "AX"} {
		s := linSim(t,
			histPut(1, "k0", "A", 1, 2),
			histApp(2, "k0", "X", 3, -1),
			histGet(3, "k0", seen, 4, 5),
			histGet(4, "k0", "uydurma", 6, -1), // atılır
		)
		if err := s.checkLinearizable(5 * time.Second); err != nil {
			t.Fatalf("görülen %q: %v", seen, err)
		}
	}
	// dönmeyen Append hiçbir koşulda "AY" üretemez
	s := linSim(t, histPut(1, "k0", "A", 1, 2), histApp(2, "k0", "X", 3, -1), histGet(3, "k0", "AY", 4, 5))
	wantInvariant(t, s.checkLinearizable(5*time.Second), "Linearizability")
}

// Reddedilen (ErrStateFull) işlem yanıt almaz → geçmişte açık kalır; model onu "belki etkili"
// sayar ve sonuca bağlamaz: sonradan hiç görünmemesi Illegal değildir.
func TestLinearizabilityRejectedOpIsNoEffect(t *testing.T) {
	s := linSim(t,
		histPut(1, "k0", "A", 1, 2),
		histApp(2, "k0", "X", 3, -1), // ErrStateFull: yanıt yok
		histGet(1, "k0", "A", 4, 5),
		histGet(1, "k0", "A", 6, 7),
	)
	if err := s.checkLinearizable(5 * time.Second); err != nil {
		t.Fatal(err)
	}
}

// Unknown (porcupine timeout) başarı sayılmaz; InvariantError değil, ayrı hata.
func TestLinearizabilityUnknownIsError(t *testing.T) {
	err := linResultErr(porcupine.Unknown, 7)
	if err == nil || !strings.Contains(err.Error(), "porcupine timeout") {
		t.Fatalf("err = %v", err)
	}
	var ie *InvariantError
	if errors.As(err, &ie) {
		t.Fatal("timeout InvariantError olmamalı")
	}
	if linResultErr(porcupine.Ok, 7) != nil {
		t.Fatal("Ok hata verdi")
	}
}

// kvLocalReadSeed: kv-local-read'in KVChaos'ta Linearizability ihlali ürettiği ilk tohum
// (300 tohumda 33 isabet; ilk: 1, 16, 31, 35, 45).
const kvLocalReadSeed = uint64(1)

// TestKVLocalReadIllegalEndToEnd: Run içinde Illegal yolu uçtan uca (K39): kv-local-read açıkken
// Run, tüm koşuyu geçip son aşamada *InvariantError{Linearizability} döner ve iz KindViolation taşır.
// Sabit tohum kvLocalReadSeed (taramayla bulundu); tohum bulunamazsa test kök nedeni arar, gizlemez.
func TestKVLocalReadIllegalEndToEnd(t *testing.T) {
	cfg := KVChaosConfig(kvLocalReadSeed)
	cfg.KVBugs = kv.BugLocalRead
	var buf bytes.Buffer
	_, err := Run(cfg, &buf)
	wantInvariant(t, err, "Linearizability")
	v := parseKinds(t, buf.Bytes(), KindViolation)
	if len(v) != 1 || !strings.HasPrefix(v[0].Note, "Linearizability:") {
		t.Fatalf("violation olayları: %+v", v)
	}
	// Bayraksız aynı tohum doğrusal.
	if _, err := Run(KVChaosConfig(kvLocalReadSeed), nil); err != nil {
		t.Fatalf("bayraksız: %v", err)
	}
}

// Üretim bağlantısı: Run sonu KV geçmişini doğrular (R4: waiter eşleştirmesinin uçtan uca kanıtı).
func TestKVChaosHistoryLinearizable(t *testing.T) {
	n := uint64(30)
	if testing.Short() {
		n = 5
	}
	start := time.Now()
	for seed := uint64(1); seed <= n; seed++ {
		if _, err := Run(KVChaosConfig(seed), nil); err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
	}
	t.Logf("%d tohum Run (porcupine dahil): %v", n, time.Since(start))
}
