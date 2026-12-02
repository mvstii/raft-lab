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
	// SpikePermille: gecikmenin [MaxDelayMs, SpikeMaxMs] aralığına sıçrama olasılığı (‰).
	SpikePermille int64
	SpikeMaxMs    int64
}

// Faults düğüm çökme takvimi. CrashMeanMs=0 → kapalı. H2'de alan eklenerek genişler.
type Faults struct {
	CrashMeanMs int64 // iki çökme arası [1, 2*CrashMeanMs] ms
	DownMinMs   int64 // kapalı kalma süresi aralığı
	DownMaxMs   int64
	MaxDown     int // aynı anda en çok kaç düğüm kapalı

	PartitionMeanMs int64 // iki bölünme arası [1, 2*mean] ms; 0 → kapalı
	PartMinMs       int64 // bölünme süresi aralığı
	PartMaxMs       int64
	DropPermille    int64 // mesaj düşürme olasılığı (‰)
	DupPermille     int64 // mesaj kopyalama olasılığı (‰)
	UntilMs         int64 // >0: bu andan sonra yeni hata yok, bölünme biter (0 → hiç durma)

	// MidDrainPermille: bir çökmenin "silahlı" olup düğümü kalıcı kısmı dolu ilk Ready
	// sırasında (Save/gönderim ortasında) öldürme olasılığı (‰). 0 → kapalı, akış çekilmez.
	MidDrainPermille int64
}

// Workload istemci önerisi (Propose) takvimi. ProposeMeanMs=0 → kapalı.
// UntilMs: 0 → koşunun tamamı boyunca öner; >0 → bu andan (ms) sonra yeni öneri yok.
type Workload struct {
	ProposeMeanMs int64 // iki öneri arası [1, 2*mean] ms (ortalama ≈ mean)
	UntilMs       int64
}

// SnapConfig snapshot tetikleme ayarı. Every: applied-snapIndex >= Every ise Compact (0 → kapalı).
type SnapConfig struct {
	Every uint64
}

// Config simülasyon yapılandırması.
type Config struct {
	Seed       uint64
	Nodes      int
	DurationMs int64
	Net        NetConfig
	Faults     Faults
	Workload   Workload
	// Snapshot sürücü tetikli log kırpma (K21); Every=0 → kapalı (altın hash aynı).
	Snapshot SnapConfig
	// Bugs raft.Bugs bit maskesi (K30); 0 → doğru Raft. newIncarnation raft.Config.Bugs'a iletir.
	Bugs uint64
	// SafetyOnly yalnız hunt: I2/I3/I8/I10/I12/CommitMonotonic kapalı (K30).
	SafetyOnly bool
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
		Workload:   Workload{ProposeMeanMs: 50},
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
	case c.Net.SpikePermille < 0 || c.Net.SpikePermille > 1000:
		return errors.New("sim: SpikePermille must be in [0,1000]")
	case c.Net.SpikePermille > 0 && (c.Net.SpikeMaxMs < c.Net.MaxDelayMs || c.Net.SpikeMaxMs > maxDelayMs):
		return errors.New("sim: need MaxDelayMs <= SpikeMaxMs <= 60000 when SpikePermille > 0")
	case c.Faults.DropPermille < 0 || c.Faults.DropPermille > 1000 || c.Faults.DupPermille < 0 || c.Faults.DupPermille > 1000:
		return errors.New("sim: Drop/DupPermille must be in [0,1000]")
	case c.Faults.PartitionMeanMs < 0 || c.Faults.PartitionMeanMs > maxDurationMs:
		return errors.New("sim: PartitionMeanMs must be in [0,86400000]")
	case c.Faults.PartitionMeanMs > 0 && (c.Faults.PartMinMs < 1 || c.Faults.PartMinMs > c.Faults.PartMaxMs || c.Faults.PartMaxMs > maxDurationMs):
		return errors.New("sim: need 1 <= PartMinMs <= PartMaxMs <= 86400000 when PartitionMeanMs > 0")
	case c.Faults.UntilMs < 0 || c.Faults.UntilMs > c.DurationMs:
		return errors.New("sim: UntilMs must be in [0,DurationMs]")
	case c.Workload.ProposeMeanMs < 0 || c.Workload.ProposeMeanMs > maxDurationMs:
		return errors.New("sim: ProposeMeanMs must be in [0,86400000]")
	case c.Workload.UntilMs < 0 || c.Workload.UntilMs > c.DurationMs:
		return errors.New("sim: Workload.UntilMs must be in [0,DurationMs]")
	case c.Faults.MaxDown < 0 || c.Faults.MaxDown >= c.Nodes:
		return errors.New("sim: MaxDown must be in [0,Nodes)")
	case c.Faults.MidDrainPermille < 0 || c.Faults.MidDrainPermille > 1000:
		return errors.New("sim: MidDrainPermille must be in [0,1000]")
	case c.Snapshot.Every > 1_000_000:
		return errors.New("sim: Snapshot.Every must be in [0,1000000]")
	}
	return nil
}

// ChaosConfig 5 düğümlü, tüm H2 hatalarının açık olduğu yapılandırmayı döner.
func ChaosConfig(seed uint64) Config {
	const nodes = 5
	return Config{
		Seed:       seed,
		Nodes:      nodes,
		DurationMs: 10_000,
		Net:        NetConfig{MinDelayMs: 1, MaxDelayMs: 15, SpikePermille: 50, SpikeMaxMs: 200},
		Faults: Faults{
			CrashMeanMs: 2000, DownMinMs: 200, DownMaxMs: 1500, MaxDown: 2,
			PartitionMeanMs: 3000, PartMinMs: 200, PartMaxMs: 2000,
			DropPermille: 50, DupPermille: 20,
		},
		Workload: Workload{ProposeMeanMs: 20},
	}
}

// Figure8Config Şekil 8 türü çökme/bölünme baskısı: 5 düğüm, ~300 ms'de bir çökme,
// 50-500 ms kapalı kalma, bölünme ve iş yükü açık.
func Figure8Config(seed uint64) Config {
	c := ChaosConfig(seed)
	c.Faults.CrashMeanMs = 300
	c.Faults.DownMinMs, c.Faults.DownMaxMs = 50, 500
	c.Faults.MaxDown = 2
	return c
}

// PersistCrashConfig Figure8Config + ara-drain çökmesi (K16): çökmelerin yarısı Save/gönderim ortasında.
func PersistCrashConfig(seed uint64) Config {
	c := Figure8Config(seed)
	c.Faults.MidDrainPermille = 500
	return c
}

// SnapChaosConfig PersistCrashConfig + snapshot her 32 uygulanan girdide (K21).
func SnapChaosConfig(seed uint64) Config {
	c := PersistCrashConfig(seed)
	c.Snapshot.Every = 32
	return c
}
