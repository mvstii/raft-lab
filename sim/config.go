package sim

import (
	"errors"

	"github.com/mvstii/raft-lab/raft"
)

// Sınırlar (taşma ve iz boyutu koruması).
const (
	maxNodes      = 15
	maxDurationMs = 86_400_000 // 24 saat
	maxDelayMs    = 60_000
)

// NetConfig ağ gecikmesi aralığı (ms, uçlar dahil).
type NetConfig struct {
	MinDelayMs, MaxDelayMs int64
}

// Faults düğüm çökme takvimi. CrashMeanMs=0 → kapalı. H2'de alan eklenerek genişler.
type Faults struct {
	CrashMeanMs int64 // iki çökme arası [1, 2*CrashMeanMs] ms
	DownMinMs   int64 // kapalı kalma süresi aralığı
	DownMaxMs   int64
	MaxDown     int // aynı anda en çok kaç düğüm kapalı
}

// Config simülasyon yapılandırması.
type Config struct {
	Seed       uint64
	Nodes      int
	DurationMs int64
	Net        NetConfig
	Faults     Faults
	// NewNode düğüm fabrikasıdır; nil ise raft.NewNode.
	NewNode func(raft.Config) (raft.Node, error)
}

// DefaultConfig 3 düğümlü, 10 sn'lik varsayılan yapılandırmayı döner.
func DefaultConfig(seed uint64) Config {
	const nodes = 3
	return Config{
		Seed:       seed,
		Nodes:      nodes,
		DurationMs: 10_000,
		Net:        NetConfig{MinDelayMs: 1, MaxDelayMs: 15},
		Faults:     Faults{CrashMeanMs: 2000, DownMinMs: 200, DownMaxMs: 1500, MaxDown: (nodes - 1) / 2},
	}
}

// Validate sınırları denetler.
func (c Config) Validate() error {
	switch {
	case c.Nodes < 1 || c.Nodes > maxNodes:
		return errors.New("sim: Nodes must be in [1,15]")
	case c.DurationMs < 1 || c.DurationMs > maxDurationMs:
		return errors.New("sim: DurationMs must be in [1,86400000]")
	case c.Net.MinDelayMs < 1 || c.Net.MinDelayMs > c.Net.MaxDelayMs || c.Net.MaxDelayMs > maxDelayMs:
		return errors.New("sim: need 1 <= MinDelayMs <= MaxDelayMs <= 60000")
	case c.Faults.CrashMeanMs < 0 || c.Faults.CrashMeanMs > maxDurationMs:
		return errors.New("sim: CrashMeanMs must be in [0,86400000]")
	case c.Faults.DownMinMs < 0 || c.Faults.DownMinMs > c.Faults.DownMaxMs || c.Faults.DownMaxMs > maxDurationMs:
		return errors.New("sim: need 0 <= DownMinMs <= DownMaxMs <= 86400000")
	case c.Faults.MaxDown < 0 || c.Faults.MaxDown >= c.Nodes:
		return errors.New("sim: MaxDown must be in [0,Nodes)")
	}
	return nil
}
