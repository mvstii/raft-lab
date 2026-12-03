package sim

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/mvstii/raft-lab/kv"
	"github.com/mvstii/raft-lab/raft"
)

// HuntConfigs bayrak avında denenen yapılandırmalar (sırayla; ilk bulan kazanır).
// SnapChaos önce: tüm bayrakların hedefi; bulunamazsa aynı bayrak diğerleriyle denenir (Şekil 8 baskısı).
var HuntConfigs = []struct {
	Name string
	Make func(uint64) Config
}{
	{"SnapChaos", SnapChaosConfig},
	{"Figure8", Figure8Config},
	{"PersistCrash", PersistCrashConfig},
}

// HuntResult bir bayrağın avı. Found=false → "—" (hiçbir config/tohumda yakalanmadı).
// ErrSeed/Err: ilk invariant-dışı sim hatası/panic (invariant sayılmaz, avı durdurmaz).
type HuntResult struct {
	Found     bool
	Config    string
	Seed      uint64
	Invariant string
	TMs       int64
	ErrSeed   uint64
	Err       string
}

// Hunt bayrağı her config için tohum 1..maxSeeds sırayla koşar; ilk *InvariantError'da durur.
// Panic ve invariant-dışı hata Err'e yazılır. safetyOnly: yalnız güvenlik invariant'ları açık.
// ReadIndex gerektiren bayrak (read-no-quorum) KVReadHuntConfigs'te avlanır (K52).
func Hunt(bug raft.Bugs, maxSeeds int, safetyOnly bool) HuntResult {
	cfgs := HuntConfigs
	if bug.Has(raft.BugReadNoQuorum) {
		cfgs = KVReadHuntConfigs
	}
	return hunt(cfgs, func(c *Config) { c.Bugs = uint64(bug) }, maxSeeds, safetyOnly)
}

// KVReadHuntConfigs ReadIndex çağıran yapılandırmalar: ReadIndex bayrakları yalnız burada etkilidir.
var KVReadHuntConfigs = []struct {
	Name string
	Make func(uint64) Config
}{
	{"KVReadChaos", KVReadChaosConfig},
}

// KVHuntConfigs KV bayraklarının avlandığı yapılandırmalar (K42).
var KVHuntConfigs = []struct {
	Name string
	Make func(uint64) Config
}{
	{"KVChaos", KVChaosConfig},
}

// HuntBugDef birleşik -bug tablosu satırı (K42): tam olarak biri sıfırdan farklı.
type HuntBugDef struct {
	Name string
	Raft raft.Bugs
	KV   kv.Bugs
}

// HuntBugs raft bayrakları (raft.BugNames sırası) ardından KV bayrakları.
func HuntBugs() []HuntBugDef {
	var out []HuntBugDef
	for _, b := range raft.BugNames {
		out = append(out, HuntBugDef{Name: b.Name, Raft: b.Bit})
	}
	for _, b := range kv.BugNames {
		out = append(out, HuntBugDef{Name: b.Name, KV: b.Bug})
	}
	return out
}

// HuntBugByName birleşik tabloda ada göre arar.
func HuntBugByName(name string) (HuntBugDef, bool) {
	for _, b := range HuntBugs() {
		if b.Name == name {
			return b, true
		}
	}
	return HuntBugDef{}, false
}

// HuntBug birleşik tablo satırını avlar: raft bayrakları Hunt'ta, KV bayrakları KVHuntConfigs'te.
func HuntBug(b HuntBugDef, maxSeeds int, safetyOnly bool) HuntResult {
	if b.KV != 0 {
		return hunt(KVHuntConfigs, func(c *Config) { c.KVBugs = b.KV }, maxSeeds, safetyOnly)
	}
	return Hunt(b.Raft, maxSeeds, safetyOnly)
}

func hunt(cfgs []struct {
	Name string
	Make func(uint64) Config
}, apply func(*Config), maxSeeds int, safetyOnly bool) HuntResult {
	var res HuntResult
	for _, hc := range cfgs {
		for seed := uint64(1); seed <= uint64(maxSeeds); seed++ {
			cfg := hc.Make(seed)
			apply(&cfg)
			cfg.SafetyOnly = safetyOnly
			err := runRecover(cfg)
			if err == nil {
				continue
			}
			var ie *InvariantError
			if errors.As(err, &ie) {
				res.Found, res.Config, res.Seed, res.Invariant, res.TMs = true, hc.Name, seed, ie.Name, ie.TMs
				return res
			}
			if res.Err == "" {
				res.ErrSeed, res.Err = seed, err.Error()
			}
		}
	}
	return res
}

func runRecover(cfg Config) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	_, err = Run(cfg, nil)
	return err
}

// HuntRow tablo satırı: aynı bayrağın tüm-invariant ve yalnız-güvenlik avı.
type HuntRow struct {
	Bug    string
	Full   HuntResult
	Safety HuntResult
}

// FormatHuntTable sabit sıralı markdown tablo üretir (bulunamayan hücre "—").
func FormatHuntTable(rows []HuntRow) string {
	var b strings.Builder
	b.WriteString("| bayrak | config | ilk tohum | invariant | t(ms) | güvenlik config | güvenlik tohum | güvenlik invariant | hata |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|---|\n")
	for _, r := range rows {
		f, s := r.Full, r.Safety
		cells := []string{r.Bug, "—", "—", "—", "—", "—", "—", "—", "—"}
		if f.Found {
			cells[1], cells[2], cells[3], cells[4] = f.Config, strconv.FormatUint(f.Seed, 10), f.Invariant, strconv.FormatInt(f.TMs, 10)
		}
		if s.Found {
			cells[5], cells[6], cells[7] = s.Config, strconv.FormatUint(s.Seed, 10), s.Invariant
		}
		for _, h := range []HuntResult{f, s} {
			if h.Err != "" {
				cells[8] = "tohum " + strconv.FormatUint(h.ErrSeed, 10) + ": " + h.Err
				break
			}
		}
		b.WriteString("| " + strings.Join(cells, " | ") + " |\n")
	}
	return b.String()
}
