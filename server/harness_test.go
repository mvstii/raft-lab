package server

import (
	"context"
	"errors"
	"math/rand/v2"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mvstii/raft-lab/kv"
	"github.com/mvstii/raft-lab/raft"
	pb "github.com/mvstii/raft-lab/raft/raftpb"
	"github.com/mvstii/raft-lab/storage"
	grpcx "github.com/mvstii/raft-lab/transport/grpc"
	"github.com/mvstii/raft-lab/transport/grpc/wire"
)

var _ grpcx.Handler = (*Server)(nil)

// events kapanış sırası günlüğü.
type events struct {
	mu  sync.Mutex
	log []string
}

func (e *events) add(s string) {
	if e == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.log = append(e.log, s)
}

// fakeNet bellek içi ağ (K50): gönderim asla bloklanmaz, dolu alıcıya giden düşer.
type fakeNet struct {
	mu   sync.Mutex
	ends [8]*fakeEnd // indeks = id
	cut  [8]bool     // yalıtılmış düğüm
	sent [8][]pb.Message
	drop int
}

type fakeEnd struct {
	net    *fakeNet
	id     uint64
	in     chan pb.Message
	closed bool
	ev     *events
}

func (n *fakeNet) endpoint(id uint64) *fakeEnd {
	n.mu.Lock()
	defer n.mu.Unlock()
	e := &fakeEnd{net: n, id: id, in: make(chan pb.Message, 64)}
	n.ends[id] = e
	return e
}

func (n *fakeNet) isolate(id uint64, v bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.cut[id] = v
}

func (n *fakeNet) deliver(m pb.Message) {
	if m.To >= uint64(len(n.ends)) || n.cut[m.To] {
		return
	}
	if e := n.ends[m.To]; e != nil && !e.closed {
		select {
		case e.in <- m:
		default:
			n.drop++
		}
	}
}

// inject sahte iletiyi doğrudan id'nin alma kanalına koyar.
func (n *fakeNet) inject(id uint64, m pb.Message) {
	n.mu.Lock()
	e := n.ends[id]
	n.mu.Unlock()
	e.in <- m
}

func (n *fakeNet) sentBy(id uint64) []pb.Message {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.sent[id])
}

func (e *fakeEnd) Send(msgs []pb.Message) error {
	n := e.net
	n.mu.Lock()
	defer n.mu.Unlock()
	if e.closed {
		return errors.New("fake: closed")
	}
	for _, m := range msgs {
		n.sent[e.id] = append(n.sent[e.id], m)
		if !n.cut[e.id] {
			n.deliver(m)
		}
	}
	return nil
}

func (e *fakeEnd) Recv() <-chan pb.Message { return e.in }

func (e *fakeEnd) Close() error {
	e.net.mu.Lock()
	defer e.net.mu.Unlock()
	if !e.closed {
		e.closed = true
		close(e.in)
		e.ev.add("transport")
	}
	return nil
}

var errDisk = errors.New("fake: disk failure")

// memStore sürücü testleri için bellek içi depo; yeniden açılabilir (Close veri silmez).
type memStore struct {
	mu                sync.Mutex
	st                storage.State
	delay             time.Duration
	fail              bool
	saves             int
	maxBytes, maxEnts int
	sentAtFail        int
	onFail            func() int
	ev                *events
}

func (d *memStore) Save(hs pb.HardState, snap *pb.Snapshot, ents []pb.Entry) error {
	d.mu.Lock()
	delay := d.delay
	d.mu.Unlock()
	if delay > 0 {
		time.Sleep(delay) // synctest: sanal
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.fail {
		if d.onFail != nil {
			d.sentAtFail = d.onFail()
		}
		return errDisk
	}
	d.saves++
	size := 0
	for _, e := range ents {
		size += len(e.Data)
	}
	d.maxBytes, d.maxEnts = max(d.maxBytes, size), max(d.maxEnts, len(ents))
	if snap != nil && snap.Metadata.Index > d.st.Snapshot.Metadata.Index {
		base := d.st.Snapshot.Metadata.Index
		i := snap.Metadata.Index
		if i-base <= uint64(len(d.st.Entries)) && d.st.Entries[i-base-1].Term == snap.Metadata.Term {
			d.st.Entries = slices.Clone(d.st.Entries[i-base:])
		} else {
			d.st.Entries = nil
		}
		d.st.Snapshot = *snap
	}
	if !pb.IsEmptyHardState(hs) {
		d.st.HardState = hs
	}
	if len(ents) > 0 {
		keep := ents[0].Index - d.st.Snapshot.Metadata.Index - 1
		d.st.Entries = append(slices.Clone(d.st.Entries[:keep]), ents...)
	}
	return nil
}

func (d *memStore) Load() (storage.State, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.st
	s.Entries = slices.Clone(s.Entries)
	return s, nil
}

func (d *memStore) Close() error { d.ev.add("store"); return nil }

func (d *memStore) set(f func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	f()
}

type cluster struct {
	t      *testing.T
	net    *fakeNet
	peers  []uint64
	stores []*memStore
	srv    []*Server
	mod    func(*Config)
}

func newCluster(t *testing.T, n int, mod func(*Config)) *cluster {
	t.Helper()
	c := &cluster{t: t, net: &fakeNet{}, mod: mod}
	for i := 1; i <= n; i++ {
		c.peers = append(c.peers, uint64(i))
		c.stores = append(c.stores, &memStore{})
		c.srv = append(c.srv, nil)
	}
	for _, id := range c.peers {
		c.start(id)
	}
	return c
}

func (c *cluster) start(id uint64) {
	c.t.Helper()
	cfg := Config{ID: id, Peers: c.peers, Store: c.stores[id-1], Transport: c.net.endpoint(id),
		Rand: rand.New(rand.NewPCG(7, id))}
	if c.mod != nil {
		c.mod(&cfg)
	}
	s, err := Start(cfg)
	if err != nil {
		c.t.Fatalf("start %d: %v", id, err)
	}
	c.srv[id-1] = s
}

func (c *cluster) close() {
	for _, s := range c.srv {
		if err := s.Close(); err != nil {
			c.t.Errorf("close: %v", err)
		}
	}
}

// status sürücüler durulduktan sonraki durumu okur (yalnız test goroutine'inden).
func (c *cluster) status(id uint64) wire.Status {
	c.t.Helper()
	synctest.Wait()
	st, err := c.srv[id-1].Status(context.Background())
	if err != nil {
		c.t.Fatalf("status %d: %v", id, err)
	}
	return st
}

// waitLeader exclude dışında bir lider bekler; sanal within içinde yoksa test düşer.
func (c *cluster) waitLeader(within time.Duration, exclude uint64) uint64 {
	c.t.Helper()
	for start := time.Now(); time.Since(start) < within; time.Sleep(10 * time.Millisecond) {
		for _, id := range c.peers {
			if st := c.status(id); id != exclude && st.State == uint32(raft.StateLeader) && st.Commit > 0 {
				return id
			}
		}
	}
	c.t.Fatalf("no leader within %v", within)
	return 0
}

func (c *cluster) do(id uint64, cmd kv.Command, timeout time.Duration) (wire.Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return c.srv[id-1].Do(ctx, cmd)
}

func (c *cluster) ok(id uint64, cmd kv.Command) []byte {
	c.t.Helper()
	r, err := c.do(id, cmd, time.Second)
	if err != nil || r.Code != wire.CodeOK {
		c.t.Fatalf("do node %d op %d: code=%d err=%v", id, cmd.Op, r.Code, err)
	}
	return r.Value
}

type result2 struct {
	r   wire.Response
	err error
}

func (c *cluster) async(id uint64, cmd kv.Command, timeout time.Duration) <-chan result2 {
	ch := make(chan result2, 1)
	go func() {
		r, err := c.do(id, cmd, timeout)
		ch <- result2{r, err}
	}()
	return ch
}

func put(client, seq uint64, k, v string) kv.Command {
	return kv.Command{Op: kv.OpPut, Client: client, Seq: seq, Key: []byte(k), Val: []byte(v)}
}

func get(client, seq uint64, k string) kv.Command {
	return kv.Command{Op: kv.OpGet, Client: client, Seq: seq, Key: []byte(k)}
}
