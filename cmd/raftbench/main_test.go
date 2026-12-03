package main

import (
	"context"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPercentile(t *testing.T) {
	var s []time.Duration
	for i := 100; i >= 1; i-- {
		s = append(s, time.Duration(i))
	}
	got := summarize(s)
	if got.n != 100 || got.p50 != 50 || got.p99 != 99 || got.max != 100 {
		t.Fatalf("%+v", got)
	}
	if s[0] != 100 {
		t.Fatal("summarize mutated input")
	}
	// En yakın sıra: 20 örnekte p99 = en büyük.
	if got = summarize(s[:20]); got.p99 != got.max || got.p50 != 90 {
		t.Fatalf("n=20: %+v", got)
	}
	if got = summarize(nil); got != (summary{}) {
		t.Fatalf("empty: %+v", got)
	}
}

func TestParse(t *testing.T) {
	o, err := parseArgs([]string{"write", "-c", "1,16,64", "-d", "2s"}, io.Discard)
	if err != nil || o.mode != "write" || !slices.Equal(o.clients, []int{1, 16, 64}) || o.d != 2*time.Second {
		t.Fatalf("%+v %v", o, err)
	}
	o, err = parseArgs([]string{"failover"}, io.Discard)
	if err != nil || o.n != 20 || o.statusTimeout != 100*time.Millisecond {
		t.Fatalf("%+v %v", o, err)
	}
	// Netem altında RTT ~100 ms: Status sınırı ayarlanabilir olmalı.
	o, err = parseArgs([]string{"write", "-status-timeout", "1s"}, io.Discard)
	if err != nil || o.statusTimeout != time.Second {
		t.Fatalf("%+v %v", o, err)
	}
	for _, args := range [][]string{
		{"failover", "-status-timeout", "0s"},
		nil, {"bogus"}, {"write", "-c", "0"}, {"write", "-c", "x"}, {"write", "-c", ""},
		{"write", "-d", "0s"}, {"failover", "-n", "0"}, {"failover", "extra"},
	} {
		if _, err := parseArgs(args, io.Discard); err == nil {
			t.Errorf("%q: no error", args)
		}
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// runBench raftbench'i süreç içinde koşar; raftd'ler gerçek alt süreçtir.
func runBench(t *testing.T, ctx context.Context, args ...string) (int, string) {
	t.Helper()
	root := t.TempDir()
	var out syncBuffer
	code := run(ctx, append(args, "-data", root), &out)
	left, err := os.ReadDir(root)
	if err != nil || len(left) != 0 {
		t.Errorf("own temp dir not removed: %v %v\n%s", left, err, out.String())
	}
	return code, out.String()
}

func TestSmoke(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"failover", "-n", "1"}, []string{"failover n=1 ", "children: started=6 exited=6"}},
		{[]string{"write", "-c", "2", "-d", "1s", "-warmup", "500ms"}, []string{"write c=2 ", "children: started=5 exited=5"}},
		{[]string{"fsync", "-d", "200ms"}, []string{"fsync batch=1 ", "fsync batch=64 "}},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		code, out := runBench(t, ctx, tc.args...)
		cancel()
		if code != 0 {
			t.Fatalf("%v: exit %d:\n%s", tc.args, code, out)
		}
		for _, w := range tc.want {
			if !strings.Contains(out, w) {
				t.Errorf("%v: missing %q:\n%s", tc.args, w, out)
			}
		}
	}
}

// Ctrl+C (ctx iptali) ölçümün ortasında: tüm çocuklar kapanır, kod 1.
func TestCancelStopsChildren(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	root := t.TempDir()
	var out syncBuffer
	done := make(chan int, 1)
	go func() {
		done <- run(ctx, []string{"write", "-c", "1", "-d", "10m", "-data", root}, &out)
	}()
	deadline := time.Now().Add(60 * time.Second)
	for !strings.Contains(out.String(), "cluster ready") {
		if time.Now().After(deadline) {
			t.Fatalf("not ready:\n%s", out.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case code := <-done:
		if code != 1 || !strings.Contains(out.String(), "children: started=5 exited=5") {
			t.Fatalf("exit %d:\n%s", code, out.String())
		}
	case <-time.After(30 * time.Second):
		t.Fatalf("cancel hung:\n%s", out.String())
	}
	if left, err := os.ReadDir(root); err != nil || len(left) != 0 {
		t.Fatalf("own temp dir not removed: %v %v", left, err)
	}
}
