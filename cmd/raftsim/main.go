// Command raftsim: tohumlu deterministik Raft simülasyonunu çalıştırır.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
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
	tracePath := fs.String("trace", "", "JSONL iz dosyası (boş: yazma)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "raftsim: beklenmeyen argüman %q\n", fs.Arg(0))
		return 2
	}
	if *duration <= 0 || *duration%time.Millisecond != 0 {
		fmt.Fprintln(stderr, "raftsim: -duration pozitif ve ms katı olmalı")
		return 2
	}
	cfg := sim.DefaultConfig(*seed)
	cfg.Nodes = *nodes
	cfg.Faults.MaxDown = (*nodes - 1) / 2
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
	fmt.Fprintf(stdout, "seed=%d nodes=%d sim=%s events=%d hash=%s\n", *seed, *nodes, duration.String(), res.Events, res.Short())
	return 0
}
