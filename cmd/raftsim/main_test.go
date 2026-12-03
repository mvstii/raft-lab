package main

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/mvstii/raft-lab/sim"
)

// -seeds: `go test ./... -seeds=N` bu pakette kullanılmasa da düşmesin.
var _ = flag.Int("seeds", 20, "kullanılmaz")

var outRe = regexp.MustCompile(`^seed=1 nodes=3 sim=10s events=\d+ hash=[0-9a-f]{6} leader_ms=-?\d+\n$`)

func TestRunOutputFormat(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"-seed", "1"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if !outRe.MatchString(out.String()) {
		t.Fatalf("bad output %q", out.String())
	}
}

func TestRunDeterministic(t *testing.T) {
	dir := t.TempDir()
	var outs [2]string
	var files [2][]byte
	for i := range outs {
		p := filepath.Join(dir, "t"+string(rune('a'+i))+".jsonl")
		var out, errb bytes.Buffer
		if code := run([]string{"-seed", "7", "-trace", p}, &out, &errb); code != 0 {
			t.Fatalf("exit %d: %s", code, errb.String())
		}
		outs[i] = out.String()
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		files[i] = b
	}
	if outs[0] != outs[1] {
		t.Fatalf("stdout differs: %q vs %q", outs[0], outs[1])
	}
	if !bytes.Equal(files[0], files[1]) || len(files[0]) == 0 {
		t.Fatal("trace files differ or empty")
	}
	if bytes.Contains(files[0], []byte{'\r'}) {
		t.Fatal("CR in trace file")
	}
}

func TestRunKVDeterministic(t *testing.T) {
	dir := t.TempDir()
	var outs [2]string
	var files [2][]byte
	for i := range outs {
		p := filepath.Join(dir, "kv"+string(rune('a'+i))+".jsonl")
		var out, errb bytes.Buffer
		if code := run([]string{"-kv", "-seed", "3", "-duration", "3s", "-trace", p}, &out, &errb); code != 0 {
			t.Fatalf("exit %d: %s", code, errb.String())
		}
		outs[i] = out.String()
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		files[i] = b
	}
	if !strings.HasPrefix(outs[0], "seed=3 nodes=3 sim=3s events=") || outs[0] != outs[1] || !bytes.Equal(files[0], files[1]) || len(files[0]) == 0 {
		t.Fatalf("kv run not deterministic/well-formed: %q vs %q", outs[0], outs[1])
	}
	var o, e bytes.Buffer
	if code := run([]string{"-seed", "3", "-duration", "3s"}, &o, &e); code != 0 || o.String() == outs[0] {
		t.Fatalf("-kv must differ from plain run: code=%d", code)
	}
}

func TestRunKVRejectsFaults(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"-kv", "-faults", "all"}, &out, &errb); code != 2 {
		t.Fatalf("exit %d, want 2", code)
	}
}

func TestRunDifferentSeed(t *testing.T) {
	var a, b, e bytes.Buffer
	run([]string{"-seed", "1"}, &a, &e)
	run([]string{"-seed", "2"}, &b, &e)
	if a.String() == b.String() {
		t.Fatalf("seed 1 and 2 give same line %q", a.String())
	}
}

func TestRunBadFlags(t *testing.T) {
	cases := [][]string{
		{"-bogus"},
		{"-seed", "-1"},
		{"-seed", "x"},
		{"-duration", "1500us"},
		{"-duration", "0"},
		{"-duration", "-5s"},
		{"-nodes", "0"},
		{"-nodes", "16"},
		{"-duration", "25h"},
		{"-faults", "bogus"},
		{"-faults", "kill,,drop"},
		{"-faults", "kill,nope"},
		{"-faults", ""},
		{"extra"},
	}
	for _, args := range cases {
		var out, errb bytes.Buffer
		if code := run(args, &out, &errb); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
		if out.Len() != 0 {
			t.Errorf("%v: stdout not empty", args)
		}
	}
}

func TestRunTraceUnwritable(t *testing.T) {
	p := filepath.Join(t.TempDir(), "no-such-dir", "t.jsonl")
	var out, errb bytes.Buffer
	if code := run([]string{"-trace", p}, &out, &errb); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if out.Len() != 0 {
		t.Fatal("stdout must be empty on failure")
	}
}

func TestRunSmallCluster(t *testing.T) {
	for _, n := range []string{"1", "2", "5"} {
		var out, errb bytes.Buffer
		if code := run([]string{"-nodes", n}, &out, &errb); code != 0 {
			t.Fatalf("nodes=%s exit %d: %s", n, code, errb.String())
		}
	}
}

func TestRunFaultsFlag(t *testing.T) {
	line := func(args ...string) string {
		var out, errb bytes.Buffer
		if code := run(args, &out, &errb); code != 0 {
			t.Fatalf("%v: exit %d: %s", args, code, errb.String())
		}
		return out.String()
	}
	def := line("-seed", "3")
	all := line("-seed", "3", "-nodes", "5", "-faults", "all")
	if all != line("-seed", "3", "-nodes", "5", "-faults", "kill,part,delay,drop,dup,mid") {
		t.Fatal("all != full list")
	}
	if all != line("-seed", "3", "-nodes", "5", "-faults", "all") {
		t.Fatal("not deterministic")
	}
	if none := line("-seed", "3", "-faults", "none"); none == def {
		t.Fatal("none must differ from kill")
	}
	for _, f := range []string{"part", "delay", "drop", "dup"} {
		line("-seed", "3", "-nodes", "5", "-faults", f)
	}
}

// "kill" seçimi, run()'ın uyguladığı düğüm/süre geçersiz kılmalarıyla DefaultConfig'e eşit olmalı.
func TestFaultConfigKillEqualsDefault(t *testing.T) {
	want := sim.DefaultConfig(3)
	got := faultConfig(3, map[string]bool{"kill": true})
	got.Nodes = want.Nodes
	got.Faults.MaxDown = (want.Nodes - 1) / 2
	got.DurationMs = want.DurationMs
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("faultConfig(kill) = %+v, want %+v", got, want)
	}
}

// "mid" yalnız "kill" ile birlikte etkin; "all" ara-drain çökmesini gerçekten açar.
func TestFaultConfigMidEnables(t *testing.T) {
	want := sim.PersistCrashConfig(3).Faults.MidDrainPermille
	if want == 0 {
		t.Fatal("PersistCrashConfig MidDrainPermille = 0")
	}
	for _, c := range []struct {
		sel  map[string]bool
		want int64
	}{
		{map[string]bool{"kill": true, "mid": true}, want},
		{map[string]bool{"mid": true}, 0},
		{map[string]bool{"kill": true}, 0},
	} {
		if got := faultConfig(3, c.sel).Faults.MidDrainPermille; got != c.want {
			t.Fatalf("faultConfig(%v).MidDrainPermille = %d, want %d", c.sel, got, c.want)
		}
	}
}

func TestHuntUnknownBugExits2(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"-hunt", "5", "-bug", "yok"}, &out, &errb); code != 2 {
		t.Fatalf("exit %d, want 2", code)
	}
	if code := run([]string{"-hunt", "-1", "-bug", "all"}, &out, &errb); code != 2 {
		t.Fatalf("hunt=-1: exit %d, want 2", code)
	}
}

func TestHuntTableDeterministic(t *testing.T) {
	var a, b, e bytes.Buffer
	args := []string{"-hunt", "3", "-bug", "vote-not-persisted", "-safety-only"}
	if code := run(args, &a, &e); code != 0 {
		t.Fatalf("exit %d: %s", code, e.String())
	}
	if code := run(args, &b, &e); code != 0 || a.String() != b.String() {
		t.Fatalf("farklı çıktı:\n%s\n%s", a.String(), b.String())
	}
	if !regexp.MustCompile(`(?m)^\| vote-not-persisted \| `).MatchString(a.String()) || !bytes.HasPrefix(a.Bytes(), []byte("| bayrak | config |")) {
		t.Fatalf("tablo:\n%s", a.String())
	}
}

func TestHuntAllRowsInFixedOrder(t *testing.T) {
	var out, e bytes.Buffer
	if code := run([]string{"-hunt", "1", "-bug", "all"}, &out, &e); code != 0 {
		t.Fatalf("exit %d: %s", code, e.String())
	}
	lines := bytes.Split(bytes.TrimSpace(out.Bytes()), []byte("\n"))
	if len(lines) != 2+6+2 {
		t.Fatalf("satır sayısı %d:\n%s", len(lines), out.String())
	}
	for _, name := range []string{"read-no-quorum", "kv-no-dedup", "kv-local-read"} {
		if !bytes.Contains(out.Bytes(), []byte("| "+name+" | ")) {
			t.Fatalf("%s satırı yok:\n%s", name, out.String())
		}
	}
}

func TestHuntKVBugSelectable(t *testing.T) {
	var out, e bytes.Buffer
	if code := run([]string{"-hunt", "100", "-bug", "kv-local-read", "-safety-only"}, &out, &e); code != 0 {
		t.Fatalf("exit %d: %s", code, e.String())
	}
	if !bytes.Contains(out.Bytes(), []byte("| kv-local-read | — | — | — | — | KVChaos |")) || !bytes.Contains(out.Bytes(), []byte("| Linearizability |")) {
		t.Fatalf("tablo:\n%s", out.String())
	}
}
