package sim

import "testing"

// regressSeeds: bulunan her hatalı tohum buraya eklenir; asla silinmez.
var regressSeeds = []uint64{}

func TestRegressSeeds(t *testing.T) {
	for _, seed := range regressSeeds {
		a, err := Run(DefaultConfig(seed), nil)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		b, err := Run(DefaultConfig(seed), nil)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		if a != b {
			t.Fatalf("seed %d not deterministic", seed)
		}
	}
}
