// Command raftbench gerçek raftd süreçleriyle failover süresini ve yazma
// hızını ölçer (K51). Başlattığı her süreci her çıkış yolunda öldürür ve bekler.
//
//	raftbench failover [-n 20]
//	raftbench write    [-c 1,16,64] [-d 10s] [-warmup 3s]
//	raftbench fsync    [-d 5s]          (tek süreçte boltstore.Save: disk tabanı)
//
// Ortak: -data kök dizin (içinde kendi geçici dizinini açar ve siler),
// -raftd hazır ikili (boşsa `go build` ile derlenir; modül dizininden çalıştır).
package main

import (
	"context"
	crand "crypto/rand"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/mvstii/raft-lab/cmd/internal/ctl"
	"github.com/mvstii/raft-lab/kv"
	"github.com/mvstii/raft-lab/raft"
	pb "github.com/mvstii/raft-lab/raft/raftpb"
	"github.com/mvstii/raft-lab/storage/boltstore"
	"github.com/mvstii/raft-lab/transport/grpc/wire"
)

const valueSize = 16 // K51

type options struct {
	mode          string
	n             int
	clients       []int
	d, warmup     time.Duration
	data, raftd   string
	statusTimeout time.Duration
}

func parseArgs(args []string, errw io.Writer) (options, error) {
	var o options
	if len(args) == 0 {
		return o, errors.New("usage: raftbench failover|write|fsync [flags]")
	}
	o.mode = args[0]
	fs := flag.NewFlagSet("raftbench "+o.mode, flag.ContinueOnError)
	fs.SetOutput(errw)
	fs.StringVar(&o.data, "data", "", "root for the temporary data directory (default: system temp)")
	fs.StringVar(&o.raftd, "raftd", "", "raftd binary (default: go build)")
	fs.DurationVar(&o.statusTimeout, "status-timeout", statusLimit, "per-node Status RPC timeout (raise above the RTT under netem)")
	list := ""
	switch o.mode {
	case "failover":
		fs.IntVar(&o.n, "n", 20, "leader kills")
	case "write":
		fs.StringVar(&list, "c", "1,16,64", "concurrent client counts")
		fs.DurationVar(&o.d, "d", 10*time.Second, "measured duration per client count")
		fs.DurationVar(&o.warmup, "warmup", 3*time.Second, "unmeasured warm-up")
	case "fsync":
		fs.DurationVar(&o.d, "d", 5*time.Second, "measured duration per batch size")
	default:
		return o, fmt.Errorf("unknown mode %q", o.mode)
	}
	if err := fs.Parse(args[1:]); err != nil {
		return o, err
	}
	switch {
	case fs.NArg() > 0:
		return o, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	case o.mode == "failover" && o.n < 1:
		return o, errors.New("-n must be positive")
	case o.mode != "failover" && o.d <= 0:
		return o, errors.New("-d must be positive")
	case o.statusTimeout <= 0:
		return o, errors.New("-status-timeout must be positive")
	case o.warmup < 0:
		return o, errors.New("-warmup must not be negative")
	}
	if o.mode == "write" {
		for item := range strings.SplitSeq(list, ",") {
			c, err := strconv.Atoi(strings.TrimSpace(item))
			if err != nil || c < 1 || c > 1024 {
				return o, fmt.Errorf("-c %q: want counts in 1..1024", list)
			}
			o.clients = append(o.clients, c)
		}
	}
	return o, nil
}

type summary struct {
	n             int
	p50, p99, max time.Duration
}

// summarize en yakın sıra yüzdelikleri verir (ara değerleme yok).
func summarize(s []time.Duration) summary {
	if len(s) == 0 {
		return summary{}
	}
	s = slices.Sorted(slices.Values(s))
	at := func(p int) time.Duration { return s[(p*len(s)+99)/100-1] }
	return summary{len(s), at(50), at(99), s[len(s)-1]}
}

func (s summary) String() string {
	r := func(d time.Duration) time.Duration { return d.Round(10 * time.Microsecond) }
	return fmt.Sprintf("p50=%v p99=%v max=%v", r(s.p50), r(s.p99), r(s.max))
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	go func() { <-ctx.Done(); stop() }() // ikinci Ctrl+C süreci doğrudan öldürür
	os.Exit(run(ctx, os.Args[1:], os.Stdout))
}

// run çıkış kodu: 0 ölçüm tamam, 1 hata veya iptal, 2 bayrak hatası.
func run(ctx context.Context, args []string, out io.Writer) int {
	o, err := parseArgs(args, out)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintln(out, "raftbench:", err)
		return 2
	}
	if err := bench(ctx, o, out); err != nil {
		fmt.Fprintln(out, "raftbench:", err)
		return 1
	}
	return 0
}

func bench(ctx context.Context, o options, out io.Writer) (err error) {
	if o.data != "" {
		if err := os.MkdirAll(o.data, 0o700); err != nil {
			return err
		}
	}
	tmp, err := os.MkdirTemp(o.data, "raftbench-*")
	if err != nil {
		return err
	}
	// Yalnız az önce kendi oluşturduğumuz dizin silinir.
	defer func() { err = errors.Join(err, os.RemoveAll(tmp)) }()
	fmt.Fprintf(out, "raftbench %s os=%s go=%s data=%s\n", o.mode, runtime.GOOS, runtime.Version(), tmp)
	if o.mode == "fsync" {
		return fsyncBench(ctx, tmp, o.d, out)
	}
	if o.raftd == "" {
		o.raftd = filepath.Join(tmp, "raftd.exe") // uzantı diğer sistemlerde zararsız
		b := exec.CommandContext(ctx, "go", "build", "-o", o.raftd, "github.com/mvstii/raft-lab/cmd/raftd")
		if msg, err := b.CombinedOutput(); err != nil {
			return fmt.Errorf("build raftd: %w: %s", err, msg)
		}
	}
	statusLimit = o.statusTimeout
	if o.mode == "failover" {
		return withCluster(o.raftd, filepath.Join(tmp, "failover"), out, func(c *cluster) error {
			return failover(ctx, c, o.n, out)
		})
	}
	for _, n := range o.clients { // her c taze kümede: log boyu karşılaştırılabilir kalsın
		err := withCluster(o.raftd, filepath.Join(tmp, "write"+strconv.Itoa(n)), out, func(c *cluster) error {
			return write(ctx, c, n, o.warmup, o.d, out)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// withCluster kümeyi kurar ve f nasıl dönerse dönsün (panik dahil) kapatır.
func withCluster(bin, dir string, out io.Writer, f func(*cluster) error) (err error) {
	c, err := startCluster(bin, dir)
	defer func() { err = errors.Join(err, c.close(out)) }()
	if err != nil {
		return err
	}
	if err := f(c); err != nil {
		return err
	}
	return c.healthy()
}

// randomID oturum kimliği: her koşu yeni oturum açar (V5).
func randomID() (uint64, error) {
	var b [8]byte
	if _, err := crand.Read(b[:]); err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint64(b[:]) | 1, nil
}

func put(client, seq uint64) kv.Command {
	return kv.Command{Op: kv.OpPut, Client: client, Seq: seq,
		Key: strconv.AppendUint(nil, client, 36), Val: make([]byte, valueSize)}
}

// failover: süre = lider Kill → daha yüksek terimde lider + o liderde bir Put commit.
func failover(ctx context.Context, c *cluster, n int, out io.Writer) error {
	client, err := randomID()
	if err != nil {
		return err
	}
	var total, elected []time.Duration
	seq := uint64(0)
	for i := 1; i <= n; i++ {
		err := func() error {
			m, err := c.dial()
			if err != nil {
				return err
			}
			defer m.close()
			old, err := c.converged(ctx, m)
			if err != nil {
				return err
			}
			if i == 1 {
				fmt.Fprintln(out, "cluster ready")
			}
			seq++
			pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			r, err := m[old.ID].Do(pctx, put(client, seq))
			cancel()
			if err != nil || r.Code != wire.CodeOK {
				return fmt.Errorf("put before kill: %+v %v", r, err)
			}
			// Kill anı kalp atışı evresine kilitlenmesin.
			if err := sleep(ctx, 500*time.Millisecond+rand.N(50*time.Millisecond)); err != nil {
				return err
			}

			seq++
			victim := c.cur[old.ID]
			start := time.Now()
			victim.kill()
			var seen time.Duration
			failedPuts := 0
			for {
				for _, id := range c.ids {
					if id == old.ID {
						continue
					}
					s, err := m.status(ctx, id)
					if err != nil || raft.StateType(s.State) != raft.StateLeader || s.Term <= old.Term {
						continue
					}
					if seen == 0 {
						seen = time.Since(start)
					}
					pctx, cancel := context.WithTimeout(ctx, time.Second)
					r, err := m[id].Do(pctx, put(client, seq)) // aynı client/seq (K33)
					cancel()
					if err != nil || r.Code != wire.CodeOK {
						failedPuts++
						continue
					}
					d := time.Since(start)
					total, elected = append(total, d), append(elected, seen)
					fmt.Fprintf(out, "trial %d: leader %d->%d term %d->%d seen=%v commit=%v failed_puts=%d\n",
						i, old.ID, id, old.Term, s.Term, seen.Round(time.Millisecond), d.Round(time.Millisecond), failedPuts)
					if err := victim.wait(); err != nil {
						return err
					}
					if err := c.healthy(); err != nil {
						return err
					}
					return c.start(old.ID)
				}
				if time.Since(start) > readyLimit {
					return fmt.Errorf("no commit within %v after killing node %d", readyLimit, old.ID)
				}
				if err := sleep(ctx, pollEvery); err != nil {
					return err
				}
			}
		}()
		if err != nil {
			return fmt.Errorf("trial %d: %w", i, err)
		}
	}
	// Son yeniden başlatılan düğüm de sağlam dönmeli.
	m, err := c.dial()
	if err != nil {
		return err
	}
	defer m.close()
	if _, err := c.converged(ctx, m); err != nil {
		return err
	}
	fmt.Fprintf(out, "failover n=%d kill->commit %v\n", len(total), summarize(total))
	fmt.Fprintf(out, "failover n=%d kill->leader-seen %v\n", len(elected), summarize(elected))
	return nil
}

// write: c kalıcı oturum, kapalı döngü Put. Yalnız tamamı ölçüm penceresinde kalan,
// ilk denemede onaylanan yazmalar sayılır; yeniden denenen ve başarısızlar ayrı.
func write(ctx context.Context, c *cluster, clients int, warmup, d time.Duration, out io.Writer) error {
	m, err := c.dial()
	if err != nil {
		return err
	}
	defer m.close()
	before, err := c.converged(ctx, m)
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "cluster ready")

	var sessions []*ctl.Cluster
	defer func() {
		for _, s := range sessions {
			_ = s.Close()
		}
	}()
	var ids []uint64
	for range clients {
		s, err := ctl.New(c.api)
		if err != nil {
			return err
		}
		sessions = append(sessions, s)
		id, err := randomID()
		if err != nil {
			return err
		}
		ids = append(ids, id)
	}

	from := time.Now().Add(warmup)
	to := from.Add(d)
	wctx, stop := context.WithCancel(ctx)
	defer stop()
	var (
		wg              sync.WaitGroup
		mu              sync.Mutex
		lat             []time.Duration
		retried, failed atomic.Int64
		lastErr         atomic.Value
	)
	for i, s := range sessions {
		wg.Go(func() {
			var mine []time.Duration
			defer func() {
				mu.Lock()
				defer mu.Unlock()
				lat = append(lat, mine...)
			}()
			for seq := uint64(1); wctx.Err() == nil; seq++ {
				begin := time.Now()
				if !begin.Before(to) {
					return
				}
				sent := s.Attempts()
				octx, cancel := context.WithTimeout(wctx, 10*time.Second)
				r, err := s.Do(octx, put(ids[i], seq))
				cancel()
				end := time.Now()
				switch {
				case wctx.Err() != nil || begin.Before(from):
				case err != nil || r.Code != wire.CodeOK:
					failed.Add(1)
					lastErr.Store(fmt.Sprintf("code %d: %v", r.Code, err))
				case s.Attempts()-sent > 1:
					retried.Add(1)
				case !end.After(to):
					mine = append(mine, end.Sub(begin))
				}
			}
		})
	}
	var sick error
	for sick == nil && time.Now().Before(to) {
		if sleep(ctx, min(200*time.Millisecond, time.Until(to))) != nil {
			break
		}
		sick = c.healthy()
	}
	if sick != nil || ctx.Err() != nil {
		stop()
	}
	wg.Wait()
	if err := errors.Join(sick, ctx.Err()); err != nil {
		return err
	}
	after, err := c.converged(ctx, m)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "write c=%d d=%v ok=%d rate=%.0f/s %v retried=%d failed=%d term=%d->%d commit=%d\n",
		clients, d, len(lat), float64(len(lat))/d.Seconds(), summarize(lat),
		retried.Load(), failed.Load(), before.Term, after.Term, after.Commit)
	if e := lastErr.Load(); e != nil {
		fmt.Fprintln(out, "last failure:", e)
	}
	if len(lat) == 0 {
		return errors.New("no write succeeded in the measured window")
	}
	return nil
}

// fsyncBench tek süreçte art arda Save (bbolt tx + fsync) süresini ölçer.
func fsyncBench(ctx context.Context, dir string, d time.Duration, out io.Writer) error {
	for _, batch := range []int{1, 64} {
		err := func() (err error) {
			s, err := boltstore.Open(filepath.Join(dir, fmt.Sprintf("fsync%d.db", batch)))
			if err != nil {
				return err
			}
			defer func() { err = errors.Join(err, s.Close()) }()
			var lat []time.Duration
			index := uint64(0)
			start := time.Now()
			for time.Since(start) < d {
				if err := ctx.Err(); err != nil {
					return err
				}
				ents := make([]pb.Entry, batch)
				for i := range ents {
					index++
					ents[i] = pb.Entry{Term: 1, Index: index, Data: make([]byte, 3*valueSize)}
				}
				t := time.Now()
				if err := s.Save(pb.HardState{Term: 1, Vote: 1, Commit: index - uint64(batch)}, nil, ents); err != nil {
					return err
				}
				lat = append(lat, time.Since(t))
			}
			el := time.Since(start).Seconds()
			fmt.Fprintf(out, "fsync batch=%d saves=%d rate=%.0f/s entries=%.0f/s %v\n",
				batch, len(lat), float64(len(lat))/el, float64(index)/el, summarize(lat))
			return nil
		}()
		if err != nil {
			return err
		}
	}
	return nil
}
