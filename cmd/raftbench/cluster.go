package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mvstii/raft-lab/raft"
	grpcx "github.com/mvstii/raft-lab/transport/grpc"
	"github.com/mvstii/raft-lab/transport/grpc/wire"
)

const (
	nodes      = 5
	pollEvery  = 10 * time.Millisecond // K51
	exitLimit  = 10 * time.Second
	readyLimit = 30 * time.Second
)

// statusLimit Status RPC sınırıdır; -status-timeout ile değişir.
var statusLimit = 100 * time.Millisecond

type logBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *logBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// child tek bir raftd sürecidir; Wait'i kendi goroutine'i çağırır ve done'ı kapatır.
type child struct {
	id      uint64
	cmd     *exec.Cmd
	log     logBuffer
	done    chan struct{}
	waitErr error // done kapandıktan sonra okunur
	killed  atomic.Bool
}

func (p *child) exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

// kill süreci öldürür (Windows TerminateProcess); beklemez.
func (p *child) kill() {
	p.killed.Store(true)
	_ = p.cmd.Process.Kill() // zaten çıkmışsa hata önemsiz: sonucu wait belirler
}

func (p *child) wait() error {
	select {
	case <-p.done:
		return nil
	case <-time.After(exitLimit):
		return fmt.Errorf("node %d (pid %d) did not exit", p.id, p.cmd.Process.Pid)
	}
}

// cluster raftbench'in başlattığı raftd süreçleridir. Tek goroutine'den yönetilir.
type cluster struct {
	bin  string
	ids  []uint64
	args map[uint64][]string
	api  map[uint64]string
	cur  map[uint64]*child
	all  []*child // yeniden başlatılanlar dahil hepsi
}

// freeAddrs n boş loopback adresi seçer (kapatıp yeniden bağlanma arasında küçük yarış payı).
func freeAddrs(n int) ([]string, error) {
	var out []string
	for range n {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return nil, err
		}
		defer l.Close()
		out = append(out, l.Addr().String())
	}
	return out, nil
}

// startCluster hata dönse de nil olmayan cluster verir: çağıran her yolda close eder.
func startCluster(bin, dir string) (*cluster, error) {
	c := &cluster{bin: bin, args: map[uint64][]string{}, api: map[uint64]string{}, cur: map[uint64]*child{}}
	addrs, err := freeAddrs(2 * nodes)
	if err != nil {
		return c, err
	}
	var peers []string
	for i := range nodes {
		peers = append(peers, fmt.Sprintf("%d=%s", i+1, addrs[i]))
	}
	for i := range nodes {
		id := uint64(i + 1)
		s := strconv.FormatUint(id, 10)
		c.ids = append(c.ids, id)
		c.api[id] = addrs[nodes+i]
		c.args[id] = []string{"-id", s, "-peers", strings.Join(peers, ","), "-listen", addrs[i],
			"-api", addrs[nodes+i], "-data", filepath.Join(dir, "node"+s)}
		if err := c.start(id); err != nil {
			return c, err
		}
	}
	return c, nil
}

func (c *cluster) start(id uint64) error {
	p := &child{id: id, cmd: exec.Command(c.bin, c.args[id]...), done: make(chan struct{})}
	p.cmd.Stderr = &p.log
	if err := p.cmd.Start(); err != nil {
		return fmt.Errorf("start node %d: %w", id, err)
	}
	go func() {
		p.waitErr = p.cmd.Wait()
		close(p.done)
	}()
	c.cur[id] = p
	c.all = append(c.all, p)
	return nil
}

// healthy beklenmeyen çıkış, panik veya sürücü hatası arar (ölçüm geçersiz olur).
func (c *cluster) healthy() error {
	for _, p := range c.all {
		died := p.exited() && !p.killed.Load()
		log := p.log.String()
		bad := died
		for _, mark := range []string{"panic:", "fatal error:", "exit with error", "start: "} {
			bad = bad || strings.Contains(log, mark)
		}
		if bad {
			if len(log) > 4000 {
				log = log[len(log)-4000:]
			}
			var werr error
			if died {
				werr = p.waitErr
			}
			return fmt.Errorf("node %d unhealthy (exited=%t %v):\n%s", p.id, died, werr, log)
		}
	}
	return nil
}

// close tüm çocukları öldürür, her birini Wait ile bekler ve sonucu bildirir.
func (c *cluster) close(out io.Writer) error {
	for _, p := range c.all {
		p.kill()
	}
	var errs []error
	n := 0
	for _, p := range c.all {
		if err := p.wait(); err != nil {
			errs = append(errs, err)
		} else {
			n++
		}
	}
	fmt.Fprintf(out, "children: started=%d exited=%d (each reaped by Wait)\n", len(c.all), n)
	return errors.Join(errs...)
}

// conns düğüm başına taze bir API istemcisidir (eski bağlantının geri çekilmesi ölçüme girmez).
type conns map[uint64]*grpcx.Client

func (c *cluster) dial() (conns, error) {
	m := conns{}
	for _, id := range c.ids {
		cl, err := grpcx.Dial(c.api[id])
		if err != nil {
			m.close()
			return nil, err
		}
		m[id] = cl
	}
	return m, nil
}

func (m conns) close() {
	for _, cl := range m {
		_ = cl.Close()
	}
}

func (m conns) status(ctx context.Context, id uint64) (wire.Status, error) {
	ctx, cancel := context.WithTimeout(ctx, statusLimit)
	defer cancel()
	return m[id].Status(ctx)
}

// converged tüm düğümler aynı terimde aynı lideri görene ve liderin commit'ine
// yetişene dek bekler; liderin durumunu döndürür.
func (c *cluster) converged(ctx context.Context, m conns) (wire.Status, error) {
	deadline := time.Now().Add(readyLimit)
	for {
		var all []wire.Status
		var lead wire.Status
		for _, id := range c.ids {
			s, err := m.status(ctx, id)
			if err != nil {
				break
			}
			all = append(all, s)
			if raft.StateType(s.State) == raft.StateLeader && s.Term >= lead.Term {
				lead = s
			}
		}
		ok := len(all) == len(c.ids) && lead.ID != 0 && lead.Commit > 0
		for _, s := range all {
			ok = ok && s.Term == lead.Term && s.Lead == lead.ID && s.Applied >= lead.Commit
		}
		if ok {
			return lead, nil
		}
		if err := c.healthy(); err != nil {
			return wire.Status{}, err
		}
		if time.Now().After(deadline) {
			return wire.Status{}, fmt.Errorf("cluster not converged within %v: %+v", readyLimit, all)
		}
		if err := sleep(ctx, pollEvery); err != nil {
			return wire.Status{}, err
		}
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}
