package sim

import "testing"

// regressSeeds: bulunan her hatalı tohum buraya eklenir; asla silinmez.
// Her tohum hem DefaultConfig hem ChaosConfig ile koşar. H2 1000 tohumluk koşuda ihlal çıkmadı.
var regressSeeds = []uint64{}

func TestRegressSeeds(t *testing.T) {
	for _, seed := range regressSeeds {
		for _, mk := range []func(uint64) Config{DefaultConfig, ChaosConfig} {
			a, err := Run(mk(seed), nil)
			if err != nil {
				t.Fatalf("seed %d: %v", seed, err)
			}
			b, err := Run(mk(seed), nil)
			if err != nil {
				t.Fatalf("seed %d: %v", seed, err)
			}
			if a != b {
				t.Fatalf("seed %d not deterministic", seed)
			}
		}
	}
}
