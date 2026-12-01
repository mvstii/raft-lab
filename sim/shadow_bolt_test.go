package sim

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/mvstii/raft-lab/storage"
	"github.com/mvstii/raft-lab/storage/boltstore"
)

// TestSimBoltShadow bolt deposunu memDisk'in gölgesi olarak çalıştırır: her
// revive'da bolt.Load == memDisk. NoSync yalnız burada (hız).
func TestSimBoltShadow(t *testing.T) {
	if testing.Short() {
		t.Skip("short")
	}
	for seed := uint64(1); seed <= 3; seed++ {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			cfg := ChaosConfig(seed)
			s, err := New(cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			for i := 0; i < cfg.Nodes; i++ {
				b, err := boltstore.OpenNoSync(filepath.Join(dir, fmt.Sprintf("n%d.db", i+1)))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = b.Close() })
				s.shadow = append(s.shadow, storage.Store(b))
			}
			if err := s.RunUntil(cfg.DurationMs); err != nil {
				t.Fatal(err)
			}
			if s.shadowN == 0 {
				t.Fatal("no revive: shadow store never compared")
			}
			for id := uint64(1); id <= uint64(cfg.Nodes); id++ { // son durum: her düğüm
				if err := s.shadowCheck(id); err != nil {
					t.Fatalf("node %d: %v", id, err)
				}
			}
			if _, err := s.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}
