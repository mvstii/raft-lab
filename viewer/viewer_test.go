package viewer

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/mvstii/raft-lab/sim"
)

// -seeds: `go test ./... -seeds=N` bu pakette kullanılmasa da düşmesin.
var _ = flag.Int("seeds", 20, "kullanılmaz")

var update = flag.Bool("update", false, "örnek izi yeniden yaz")

const (
	samplePath = "testdata/leader-change.jsonl"
	sampleSeed = 10 // en küçük tohum: `raftsim -seed N -nodes 3 -duration 3s` ≥1 lider değişimi
)

// sampleConfig cmd/raftsim varsayılanıyla (-faults=kill) aynı yapılandırmadır:
// faultConfig(seed, {kill}) = ChaosConfig, iş yükü DefaultConfig, kill dışı hatalar kapalı.
func sampleConfig(seed uint64) sim.Config {
	c := sim.ChaosConfig(seed)
	c.Workload = sim.DefaultConfig(seed).Workload
	c.Faults.PartitionMeanMs, c.Faults.PartMinMs, c.Faults.PartMaxMs = 0, 0, 0
	c.Net.SpikePermille, c.Net.SpikeMaxMs = 0, 0
	c.Faults.DropPermille = 0
	c.Faults.DupPermille = 0
	c.Faults.MidDrainPermille = 0
	c.Nodes = 3
	c.Faults.MaxDown = 1
	c.DurationMs = 3000
	return c
}

func generate(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if _, err := sim.Run(sampleConfig(sampleSeed), &buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSampleMatchesSim(t *testing.T) {
	got := generate(t)
	if *update {
		if err := os.WriteFile(samplePath, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(samplePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s sim çıktısıyla bayt-eşit değil (-update ile yenileyin)", samplePath)
	}
}

func TestSampleContract(t *testing.T) {
	data, err := os.ReadFile(samplePath)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) >= 1<<20 {
		t.Fatalf("örnek çok büyük: %d bayt", len(data))
	}
	if bytes.Contains(data, []byte("\r")) {
		t.Fatal("örnekte CR var; yalnız LF")
	}
	if len(data) == 0 || data[len(data)-1] != '\n' {
		t.Fatal("örnek LF ile bitmeli")
	}
	leaders := 0
	for i, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		if !json.Valid([]byte(line)) {
			t.Fatalf("satır %d geçerli JSON değil", i+1)
		}
		var e sim.Event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("satır %d: %v", i+1, err)
		}
		if e.Kind == sim.KindState && strings.Contains(e.Note, "role=leader") {
			leaders++
		}
		if e.Kind == sim.KindViolation {
			t.Fatalf("satır %d: örnekte ihlal olmamalı", i+1)
		}
	}
	if leaders < 2 {
		t.Fatalf("lider değişimi yok: lider seçimi sayısı %d (≥2 beklenir)", leaders)
	}
}

func TestHTMLContract(t *testing.T) {
	b, err := os.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	// CSP meta zorunlu olarak "http-equiv" içerir; onu çıkardıktan sonra "http" yasak.
	h := strings.ReplaceAll(string(b), "http-equiv=", "")
	if strings.Contains(h, "\r") {
		t.Error("index.html'de CR var")
	}
	for _, bad := range []string{"http", "<script src", "<script  src", "innerHTML", "outerHTML", "insertAdjacentHTML", "eval(", "new Function"} {
		if strings.Contains(h, bad) {
			t.Errorf("index.html %q içermemeli", bad)
		}
	}
	const csp = `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'">`
	if !strings.Contains(string(b), csp) {
		t.Error("CSP meta eksik/farklı")
	}
	if !regexp.MustCompile(`(?s):root\s*\{[^}]*--[a-z-]+:`).MatchString(h) {
		t.Error(":root değişken bloğu yok")
	}
	if !strings.Contains(h, "FileReader") {
		t.Error("FileReader yok")
	}
}
