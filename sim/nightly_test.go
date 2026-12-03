package sim

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mvstii/raft-lab/raft"
)

// nightlyMaxRecords ihlal kaydı üst sınırı; sonrası yalnız sayılır (test durmaz).
const nightlyMaxRecords = 20

type nightlyCfg struct {
	name string
	make func(uint64) Config
}

var nightlyConfigs = []nightlyCfg{
	{"Chaos", ChaosConfig},
	{"Figure8", Figure8Config},
	{"PersistCrash", PersistCrashConfig},
	{"SnapChaos", SnapChaosConfig},
	{"KVChaos", KVChaosConfig},
	{"KVReadChaos", KVReadChaosConfig},
	{"EagerChaos", EagerChaosConfig},
}

type nightlyFail struct {
	cfg  string
	seed uint64
	msg  string // invariant adı veya "error: ..."
}

// nightlySweep from..from+n-1 tohumlarını her config ile koşar. İhlalde durmaz; ilk
// nightlyMaxRecords kaydı döner. out boş değilse fail.txt (config, tohum, invariant) ve ilk
// ihlalin iz JSONL'i out altına yazılır. Dönen sayı toplam ihlal sayısıdır.
func nightlySweep(cfgs []nightlyCfg, bugs uint64, from uint64, n int, out string) ([]nightlyFail, int, error) {
	var recs []nightlyFail
	total := 0
	for seed := from; seed < from+uint64(n); seed++ {
		for _, c := range cfgs {
			cfg := c.make(seed)
			cfg.Bugs = bugs
			err := runRecover(cfg)
			if err == nil {
				continue
			}
			total++
			f := nightlyFail{cfg: c.name, seed: seed, msg: "error: " + err.Error()}
			var ie *InvariantError
			if errors.As(err, &ie) {
				f.msg = ie.Name
			}
			if len(recs) >= nightlyMaxRecords {
				continue
			}
			if out != "" && len(recs) == 0 {
				if err := writeNightlyTrace(out, c.name, cfg); err != nil {
					return recs, total, err
				}
			}
			recs = append(recs, f)
		}
	}
	if out != "" && len(recs) > 0 {
		var b strings.Builder
		for _, f := range recs {
			// Ize ve dosyaya Data/ayrıntı yazılmaz: yalnız config, tohum, invariant adı.
			fmt.Fprintf(&b, "%s\t%d\t%s\n", f.cfg, f.seed, firstLine(f.msg))
		}
		if err := os.WriteFile(filepath.Join(out, "fail.txt"), []byte(b.String()), 0o644); err != nil {
			return recs, total, err
		}
	}
	return recs, total, nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}

func writeNightlyTrace(out, name string, cfg Config) error {
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	f, err := os.Create(filepath.Join(out, fmt.Sprintf("trace-%s-%d.jsonl", name, cfg.Seed)))
	if err != nil {
		return err
	}
	_ = runRecoverTrace(cfg, f)
	return f.Close()
}

func runRecoverTrace(cfg Config, w *os.File) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	_, err = Run(cfg, w)
	return err
}

func nightlyByName(t *testing.T, name string) []nightlyCfg {
	t.Helper()
	for _, c := range nightlyConfigs {
		if c.name == name {
			return []nightlyCfg{c}
		}
	}
	t.Fatalf("nightly config yok: %s", name)
	return nil
}

func TestNightlySweepRecords(t *testing.T) {
	out := t.TempDir()
	snap := nightlyByName(t, "SnapChaos")
	// Temiz config: kayıt yok, dosya yok.
	recs, total, err := nightlySweep(snap, 0, 1, 2, out)
	if err != nil || len(recs) != 0 || total != 0 {
		t.Fatalf("temiz: recs=%v total=%d err=%v", recs, total, err)
	}
	if _, err := os.Stat(filepath.Join(out, "fail.txt")); err == nil {
		t.Fatal("temiz koşuda fail.txt yazılmamalı")
	}
	// Bayraklı: her tohumda ihlal; test durmaz, kayıt üst sınırı 20.
	recs, total, err = nightlySweep(snap, uint64(raft.BugVoteNotPersisted), 1, 25, out)
	if err != nil {
		t.Fatal(err)
	}
	if total != 25 || len(recs) != nightlyMaxRecords {
		t.Fatalf("total=%d recs=%d", total, len(recs))
	}
	b, err := os.ReadFile(filepath.Join(out, "fail.txt"))
	if err != nil || !strings.HasPrefix(string(b), "SnapChaos\t1\tPersistBeforeSend\n") || strings.Count(string(b), "\n") != nightlyMaxRecords {
		t.Fatalf("fail.txt: %q err=%v", b, err)
	}
	if st, err := os.Stat(filepath.Join(out, "trace-SnapChaos-1.jsonl")); err != nil || st.Size() == 0 {
		t.Fatalf("iz dosyası: %v", err)
	}
}

// TestNightly: -nightly yoksa atlanır. -seed-from ve -seeds ile 7 config taraması;
// NIGHTLY_OUT altına fail.txt + ilk ihlalin izi yazılır; ihlal varsa test başarısız olur.
// Config'ler: Chaos, Figure8, PersistCrash, SnapChaos, KVChaos, KVReadChaos, EagerChaos (porcupine Unknown = hata).
func TestNightly(t *testing.T) {
	if !*nightly {
		t.Skip("-nightly yok")
	}
	out := os.Getenv("NIGHTLY_OUT")
	start := time.Now()
	recs, total, err := nightlySweep(nightlyConfigs, 0, *seedFrom, *seeds, out)
	t.Logf("nightly: seeds %d..%d x %d config, süre %s, ihlal %d", *seedFrom, *seedFrom+uint64(*seeds)-1, len(nightlyConfigs), time.Since(start).Round(time.Second), total)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range recs {
		t.Errorf("%s seed %d: %s", f.cfg, f.seed, firstLine(f.msg))
	}
}
