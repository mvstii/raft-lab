// Command raftsim: tohumlu deterministik Raft simülasyonunu çalıştırır.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/mvstii/raft-lab/sim"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

// run çıkış kodunu döner: 0 başarı, 1 çalışma/dosya hatası, 2 bayrak hatası.
func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("raftsim", flag.ContinueOnError)
	fs.SetOutput(stderr)
	seed := fs.Uint64("seed", 1, "rastgele tohum")
	nodes := fs.Int("nodes", 3, "düğüm sayısı (1-15)")
	duration := fs.Duration("duration", 10*time.Second, "simüle edilecek süre (ms'nin katı)")
	faults := fs.String("faults", "kill", "hatalar (virgüllü): kill,part,delay,drop,dup,mid | all | none")
	tracePath := fs.String("trace", "", "JSONL iz dosyası (boş: yazma)")
	hunt := fs.Int("hunt", 0, "hata avı: bayrak başına denenecek tohum sayısı (1..N; 0: kapalı)")
	bug := fs.String("bug", "all", "hata avı bayrağı: all | "+bugList())
	safetyOnly := fs.Bool("safety-only", false, "hata avında yalnız-güvenlik sütunu (tüm-invariant avı atlanır)")
	kvMode := fs.Bool("kv", false, "KVChaos tek koşu (KV istemcileri + doğrusallık denetimi); -faults ile birlikte kullanılamaz")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "raftsim: beklenmeyen argüman %q\n", fs.Arg(0))
		return 2
	}
	if *hunt != 0 {
		return runHunt(*hunt, *bug, *safetyOnly, stdout, stderr)
	}
	if *duration <= 0 || *duration%time.Millisecond != 0 {
		fmt.Fprintln(stderr, "raftsim: -duration pozitif ve ms katı olmalı")
		return 2
	}
	var cfg sim.Config
	if *kvMode {
		faultsSet := false
		fs.Visit(func(f *flag.Flag) { faultsSet = faultsSet || f.Name == "faults" })
		if faultsSet {
			fmt.Fprintln(stderr, "raftsim: -kv ile -faults birlikte kullanılamaz (KVChaos hata kümesi sabit)")
			return 2
		}
		cfg = sim.KVChaosConfig(*seed)
		cfg.Nodes = *nodes
		cfg.Faults.MaxDown = (*nodes - 1) / 2
	} else {
		sel, err := parseFaults(*faults)
		if err != nil {
			fmt.Fprintln(stderr, "raftsim:", err)
			return 2
		}
		cfg = faultConfig(*seed, sel)
		cfg.Nodes = *nodes
		cfg.Faults.MaxDown = (*nodes - 1) / 2
		if !sel["kill"] {
			cfg.Faults.MaxDown = 0
		}
	}
	cfg.DurationMs = duration.Milliseconds()
	if err := cfg.Validate(); err != nil {
		fmt.Fprintln(stderr, "raftsim:", err)
		return 2
	}

	var w io.Writer
	var f *os.File
	if *tracePath != "" {
		var err error
		if f, err = os.Create(*tracePath); err != nil {
			fmt.Fprintln(stderr, "raftsim:", err)
			return 1
		}
		w = f
	}
	res, err := sim.Run(cfg, w)
	if f != nil {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "raftsim:", err)
		return 1
	}
	fmt.Fprintf(stdout, "seed=%d nodes=%d sim=%s events=%d hash=%s leader_ms=%d\n", *seed, *nodes, duration.String(), res.Events, res.Short(), res.LeaderMs)
	return 0
}

// parseFaults virgüllü hata listesini kümeye çevirir; bilinmeyen/boş öğe hatadır.
func parseFaults(s string) (map[string]bool, error) {
	sel := map[string]bool{}
	switch s {
	case "all":
		s = "kill,part,delay,drop,dup,mid"
	case "none":
		return sel, nil
	}
	for _, f := range strings.Split(s, ",") {
		switch f {
		case "kill", "part", "delay", "drop", "dup", "mid":
			sel[f] = true
		default:
			return nil, fmt.Errorf("bilinmeyen hata %q (kill,part,delay,drop,dup,mid,all,none)", f)
		}
	}
	return sel, nil
}

// faultConfig ChaosConfig'in seçilmeyen hatalarını kapatır; yalnız "kill" = DefaultConfig.
func faultConfig(seed uint64, sel map[string]bool) sim.Config {
	c := sim.ChaosConfig(seed)
	c.Workload = sim.DefaultConfig(seed).Workload // iş yükü hata değil: seçimden bağımsız varsayılan
	if !sel["kill"] {
		c.Faults.CrashMeanMs, c.Faults.DownMinMs, c.Faults.DownMaxMs = 0, 0, 0
	}
	if !sel["part"] {
		c.Faults.PartitionMeanMs, c.Faults.PartMinMs, c.Faults.PartMaxMs = 0, 0, 0
	}
	if !sel["delay"] {
		c.Net.SpikePermille, c.Net.SpikeMaxMs = 0, 0
	}
	if !sel["drop"] {
		c.Faults.DropPermille = 0
	}
	if !sel["dup"] {
		c.Faults.DupPermille = 0
	}
	c.Faults.MidDrainPermille = 0 // ChaosConfig'te yok; yalnız mid+kill seçiliyse PersistCrash değeri
	if sel["mid"] && sel["kill"] {
		c.Faults.MidDrainPermille = sim.PersistCrashConfig(seed).Faults.MidDrainPermille
	}
	return c
}

func bugList() string {
	var n []string
	for _, b := range sim.HuntBugs() {
		n = append(n, b.Name)
	}
	return strings.Join(n, " | ")
}

// runHunt bayrakları paralel avlar (goroutine yalnız burada); çıktı bayrak tablosu sırasındadır.
// Tablo iki sütun grubu taşır: tüm invariant'lar ve yalnız-güvenlik. -safety-only yalnız
// tüm-invariant avını atlar (yalnız-güvenlik sütunu).
func runHunt(seeds int, bug string, safetyOnly bool, stdout, stderr io.Writer) int {
	if seeds < 1 {
		fmt.Fprintln(stderr, "raftsim: -hunt >= 1 olmalı")
		return 2
	}
	rows := []sim.HuntRow{}
	for _, b := range sim.HuntBugs() {
		if bug == "all" || bug == b.Name {
			rows = append(rows, sim.HuntRow{Bug: b.Name})
		}
	}
	if len(rows) == 0 {
		fmt.Fprintf(stderr, "raftsim: bilinmeyen -bug %q (all | %s)\n", bug, bugList())
		return 2
	}
	var wg sync.WaitGroup
	for i := range rows {
		def, _ := sim.HuntBugByName(rows[i].Bug)
		if !safetyOnly {
			wg.Add(1)
			go func() { defer wg.Done(); rows[i].Full = sim.HuntBug(def, seeds, false) }()
		}
		wg.Add(1)
		go func() { defer wg.Done(); rows[i].Safety = sim.HuntBug(def, seeds, true) }()
	}
	wg.Wait()
	fmt.Fprint(stdout, sim.FormatHuntTable(rows))
	return 0
}
