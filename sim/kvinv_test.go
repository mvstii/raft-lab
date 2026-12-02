package sim

import (
	"testing"

	"github.com/mvstii/raft-lab/kv"
	"github.com/mvstii/raft-lab/raft"
)

// I14: aynı index'i farklı Digest ile uygulayan ikinci düğüm yakalanır.
func TestKVApplyConsistencyDetectsBadDigest(t *testing.T) {
	s, _ := newTestSim(t, kvManualCfg(1))
	e := raft.Entry{Index: 3, Term: 1, Data: kvCmd(t, kv.OpPut, 1, 1, "k0", "A")}
	if err := s.kvApply(1, e); err != nil {
		t.Fatal(err)
	}
	// düğüm 2'nin zinciri elle bozulur (başka bir komut uygulanmış gibi)
	s.sm[1].store.Apply(1, kvCmd(t, kv.OpPut, 9, 1, "k1", "Z"))
	wantInvariant(t, s.kvApply(2, e), "KVApplyConsistency")
}

// I14: sağlam düğümler aynı index'te aynı özeti verir; dönüş tekrarı (yeni enkarnasyon) da eşleşir.
func TestKVApplyConsistencyHealthyAndReplay(t *testing.T) {
	s, _ := newTestSim(t, kvManualCfg(1))
	e := raft.Entry{Index: 1, Term: 1, Data: kvCmd(t, kv.OpPut, 1, 1, "k0", "A")}
	for _, id := range []uint64{1, 2, 3, 1} {
		if id == 1 && s.sm[0].store.Digest() != 0 {
			s.sm[0].store = kv.New() // yeniden oynatma
		}
		if err := s.kvApply(id, e); err != nil {
			t.Fatalf("node %d: %v", id, err)
		}
	}
}

// I14: install yükünün Digest'i, o indeksteki kayıtla eşleşmeli.
func TestKVApplyConsistencyInstallDigest(t *testing.T) {
	s, _ := newTestSim(t, kvManualCfg(1))
	e := raft.Entry{Index: 1, Term: 1, Data: kvCmd(t, kv.OpPut, 1, 1, "k0", "A")}
	if err := s.kvApply(1, e); err != nil {
		t.Fatal(err)
	}
	good := s.sm[0].store.Marshal()
	if err := s.kvInstall(2, good, 1); err != nil {
		t.Fatal(err)
	}
	bad := kv.New()
	bad.Apply(1, kvCmd(t, kv.OpPut, 1, 1, "k0", "B"))
	wantInvariant(t, s.kvInstall(3, bad.Marshal(), 1), "KVApplyConsistency")
}

// I15: kv-no-dedup açıkken aynı (client, seq) iki farklı index'te etkili uygulanır → yakalanır.
func TestKVDedupOnceCatchesNoDedup(t *testing.T) {
	cfg := kvManualCfg(1)
	cfg.KVBugs = kv.BugNoDedup
	s, _ := newTestSim(t, cfg)
	put := kvCmd(t, kv.OpPut, 1, 1, "k0", "A")
	if err := s.kvApply(1, raft.Entry{Index: 3, Term: 1, Data: put}); err != nil {
		t.Fatal(err)
	}
	wantInvariant(t, s.kvApply(1, raft.Entry{Index: 4, Term: 1, Data: put}), "DedupOnce")
}

// I15: doğru KV'de yeniden deneme Dup olur; farklı düğümler aynı index'i etkili uygulayabilir.
func TestKVDedupOnceHealthy(t *testing.T) {
	s, _ := newTestSim(t, kvManualCfg(1))
	put := kvCmd(t, kv.OpPut, 1, 1, "k0", "A")
	for _, id := range []uint64{1, 2} {
		if err := s.kvApply(id, raft.Entry{Index: 3, Term: 1, Data: put}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.kvApply(1, raft.Entry{Index: 4, Term: 1, Data: put}); err != nil {
		t.Fatal(err)
	}
	// sonraki seq geçerli; eski seq Stale (etkisiz)
	if err := s.kvApply(1, raft.Entry{Index: 5, Term: 1, Data: kvCmd(t, kv.OpPut, 1, 2, "k0", "B")}); err != nil {
		t.Fatal(err)
	}
	if err := s.kvApply(1, raft.Entry{Index: 6, Term: 1, Data: put}); err != nil {
		t.Fatal(err)
	}
}

// I15 snapshot sonrası: oturum tablosu yükte yoksa (kv-no-dedup) yeniden deneme etkili olur.
func TestKVDedupOnceAfterInstallMissingSession(t *testing.T) {
	cfg := kvManualCfg(1)
	cfg.KVBugs = kv.BugNoDedup
	s, _ := newTestSim(t, cfg)
	put := kvCmd(t, kv.OpPut, 1, 1, "k0", "A")
	if err := s.kvApply(1, raft.Entry{Index: 1, Term: 1, Data: put}); err != nil {
		t.Fatal(err)
	}
	wantInvariant(t, s.kvApply(2, raft.Entry{Index: 2, Term: 1, Data: put}), "DedupOnce")
}
