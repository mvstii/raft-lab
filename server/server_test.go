package server

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mvstii/raft-lab/kv"
	"github.com/mvstii/raft-lab/raft"
	pb "github.com/mvstii/raft-lab/raft/raftpb"
	"github.com/mvstii/raft-lab/transport/grpc/wire"
)

func readIndexMode(c *Config) { c.ReadIndex = true }

func TestElectionAndFailover(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCluster(t, 5, nil)
		defer c.close()
		old := c.waitLeader(time.Second, 0)
		c.ok(old, put(1, 1, "k", "v"))
		term := c.status(old).Term
		c.net.isolate(old, true)
		next := c.waitLeader(2*time.Second, old)
		if got := c.status(next).Term; got <= term {
			t.Fatalf("term %d not above %d", got, term)
		}
		if v := c.ok(next, get(1, 2, "k")); string(v) != "v" {
			t.Fatalf("get = %q", v)
		}
	})
}

func TestWritesAndReads(t *testing.T) {
	for _, ri := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			c := newCluster(t, 3, func(c *Config) { c.ReadIndex = ri })
			defer c.close()
			l := c.waitLeader(time.Second, 0)
			c.ok(l, put(1, 1, "k", "a"))
			c.ok(l, kv.Command{Op: kv.OpAppend, Client: 1, Seq: 2, Key: []byte("k"), Val: []byte("b")})
			last := c.status(l).Commit
			if v := c.ok(l, get(1, 3, "k")); string(v) != "ab" {
				t.Fatalf("readindex=%v: get = %q", ri, v)
			}
			// ReadIndex'li Get loga yazılmaz; log yolu yazar.
			if grew := c.status(l).Commit > last; grew == ri {
				t.Fatalf("readindex=%v: commit grew=%v", ri, grew)
			}
			// Eski seq → Stale.
			if r, err := c.do(l, put(1, 1, "k", "x"), time.Second); err != nil || r.Code != wire.CodeStale {
				t.Fatalf("stale: %v %v", r.Code, err)
			}
			f := l%3 + 1
			for _, cmd := range []kv.Command{put(2, 1, "k", "z"), get(2, 2, "k")} {
				r, err := c.do(f, cmd, time.Second)
				if err != nil || r.Code != wire.CodeNotLeader || r.Leader != l {
					t.Fatalf("follower: %+v %v", r, err)
				}
			}
		})
	}
}

func TestSlowPeerDoesNotBlock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCluster(t, 3, nil)
		defer c.close()
		l := c.waitLeader(time.Second, 0)
		slow := l%3 + 1
		c.stores[slow-1].set(func() { c.stores[slow-1].delay = 20 * time.Second })
		// Çekirdekte çoğaltma kalp atışıyla gider (K8): yazma ≤ 2 kalp atışı sürmeli;
		// Send'de bloklanan bir sürücü yavaş eşin 20 sn'lik Save'ini beklerdi.
		for i := uint64(1); i <= 200; i++ {
			start := time.Now()
			c.ok(l, put(1, i, "k", "v"))
			if d := time.Since(start); d > 2*heartbeatTick*tickInterval {
				t.Fatalf("write %d took %v", i, d)
			}
		}
		time.Sleep(time.Second)
		c.net.mu.Lock()
		drops := c.net.drop
		c.net.mu.Unlock()
		if drops == 0 {
			t.Fatal("slow peer inbox never filled")
		}
		c.ok(l, put(1, 201, "k", "v"))
		c.stores[slow-1].set(func() { c.stores[slow-1].delay = 0 })
	})
}

// burst lideri yavaş bir Save'de tutup n isteği aynı anda bekletir.
func burst(c *cluster, l uint64, n int, cmd func(i uint64) kv.Command) {
	c.t.Helper()
	c.stores[l-1].set(func() { c.stores[l-1].delay = 5 * time.Millisecond })
	first := c.async(l, put(999, 1, "hold", "x"), time.Minute)
	synctest.Wait()
	var wg sync.WaitGroup
	for i := 1; i <= n; i++ {
		wg.Go(func() {
			if r, err := c.do(l, cmd(uint64(i)), time.Minute); err != nil || r.Code != wire.CodeOK {
				c.t.Errorf("burst %d: %v %v", i, r.Code, err)
			}
		})
	}
	wg.Wait()
	<-first
	c.stores[l-1].set(func() { c.stores[l-1].delay = 0 })
}

func TestWriteBatching(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCluster(t, 3, nil)
		defer c.close()
		l := c.waitLeader(time.Second, 0)
		d := c.stores[l-1]
		d.set(func() { d.saves, d.maxEnts, d.maxBytes = 0, 0, 0 })
		burst(c, l, 600, func(i uint64) kv.Command { return put(i, 1, "k", "v") })
		d.set(func() {
			if d.saves >= 100 || d.maxEnts < 2 || d.maxEnts > maxBatch {
				t.Errorf("saves=%d maxEnts=%d", d.saves, d.maxEnts)
			}
			d.maxBytes = 0
		})
		big := strings.Repeat("x", kv.MaxValueBytes)
		burst(c, l, 20, func(i uint64) kv.Command { return put(1000+i, 1, "big", big) })
		d.set(func() {
			if limit := maxBatchBytes + kv.MaxValueBytes + 1024; d.maxBytes > limit {
				t.Errorf("one Save carried %d bytes (limit %d)", d.maxBytes, limit)
			}
		})
	})
}

// rounds düğümün gönderdiği farklı ReadIndex turu sayısı.
func rounds(c *cluster, id uint64) int {
	var seen []uint64
	for _, m := range c.net.sentBy(id) {
		if m.Context != 0 && m.Type == pb.MsgApp && !slices.Contains(seen, m.Context) {
			seen = append(seen, m.Context)
		}
	}
	return len(seen)
}

func TestReadBatching(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCluster(t, 3, readIndexMode)
		defer c.close()
		l := c.waitLeader(time.Second, 0)
		burst(c, l, 100, func(i uint64) kv.Command { return get(i, 1, "k") })
		if n := rounds(c, l); n < 1 || n > 3 {
			t.Fatalf("100 concurrent reads used %d ReadIndex rounds", n)
		}
	})
}

func TestMinorityLeaderBoundsPending(t *testing.T) {
	for _, op := range []kv.Op{kv.OpGet, kv.OpPut} {
		synctest.Test(t, func(t *testing.T) {
			c := newCluster(t, 3, readIndexMode)
			defer c.close()
			l := c.waitLeader(time.Second, 0)
			c.net.isolate(l, true)
			limit := maxPendingReads
			if op == kv.OpPut {
				limit = maxPendingWrites
			}
			cmd := func(i int) kv.Command { return kv.Command{Op: op, Client: uint64(i) + 1, Seq: 1, Key: []byte("k")} }
			var wg sync.WaitGroup
			var mu sync.Mutex
			over, late := 0, 0
			for i := range limit + 10 {
				wg.Go(func() {
					_, err := c.do(l, cmd(i), time.Second)
					mu.Lock()
					defer mu.Unlock()
					switch {
					case errors.Is(err, ErrOverloaded):
						over++
					case errors.Is(err, context.DeadlineExceeded):
						late++
					}
				})
			}
			wg.Wait()
			if over != 10 || late != limit {
				t.Fatalf("op %d: overloaded=%d deadline=%d", op, over, late)
			}
			// İptal edilen waiter'lar düşer: yeni istek yine kabul edilir.
			time.Sleep(50 * time.Millisecond)
			for i := range 40 {
				if _, err := c.do(l, cmd(i), 20*time.Millisecond); !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("op %d after cancel: %v", op, err)
				}
			}
			if n := rounds(c, l); n > maxReadRounds {
				t.Fatalf("%d unconfirmed ReadIndex rounds in core", n)
			}
		})
	}
}

func TestTermChangeDropsWaiters(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCluster(t, 3, readIndexMode)
		defer c.close()
		old := c.waitLeader(time.Second, 0)
		c.net.isolate(old, true)
		w := c.async(old, put(1, 1, "k", "lost"), time.Minute)
		r := c.async(old, get(2, 1, "k"), time.Minute)
		next := c.waitLeader(2*time.Second, old)
		c.ok(next, put(3, 1, "k", "new"))
		select {
		case <-w:
			t.Fatal("write returned while isolated")
		case <-r:
			t.Fatal("read returned while isolated")
		default:
		}
		c.net.isolate(old, false)
		for _, ch := range []<-chan result2{w, r} {
			if got := <-ch; got.err != nil || got.r.Code != wire.CodeNotLeader {
				t.Fatalf("dropped waiter: %+v %v", got.r, got.err)
			}
		}
	})
}

func TestRejectsBadInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCluster(t, 3, nil)
		defer c.close()
		l := c.waitLeader(time.Second, 0)
		f := l%3 + 1
		term := c.status(f).Term
		high := term + 100
		bad := []pb.Message{
			{Type: pb.MsgVote, From: 7, To: f, Term: high},
			{Type: pb.MsgVote, From: f, To: f, Term: high},
			{Type: pb.MsgVote, From: l, To: l, Term: high},
			{Type: pb.MsgNone, From: l, To: f, Term: high},
			{Type: pb.MsgHup, From: l, To: f, Term: high},
			{Type: pb.MessageType(77), From: l, To: f, Term: high},
			{Type: pb.MsgVote, From: l, To: f, Term: ^uint64(0)},
			{Type: pb.MsgApp, From: l, To: f, Term: high, Index: ^uint64(0)},
			{Type: pb.MsgSnap, From: l, To: f, Term: high},
			{Type: pb.MsgSnap, From: l, To: f, Term: high,
				Snapshot: &pb.Snapshot{Metadata: pb.SnapshotMetadata{Index: 1000, Term: 1}, Data: []byte("junk")}},
			{Type: pb.MsgSnap, From: l, To: f, Term: high,
				Snapshot: &pb.Snapshot{Metadata: pb.SnapshotMetadata{Index: ^uint64(0), Term: 1}, Data: kv.New().Marshal()}},
			{Type: pb.MsgApp, From: l, To: f, Term: high, Context: ^uint64(0)},
			{Type: pb.MsgApp, From: l, To: f, Term: high, Entries: []pb.Entry{{Term: ^uint64(0), Index: 1}}},
			{Type: pb.MsgApp, From: l, To: f, Term: high, Entries: []pb.Entry{{Term: 1, Index: 1}, {Term: 1, Index: ^uint64(0)}}},
		}
		for _, m := range bad {
			c.net.inject(f, m)
		}
		synctest.Wait()
		if got := c.status(f).Term; got != term {
			t.Fatalf("bad message changed term %d → %d", term, got)
		}
		if got := c.srv[f-1].Dropped(); got != uint64(len(bad)) {
			t.Fatalf("dropped = %d want %d", got, len(bad))
		}
		long := make([]byte, kv.MaxKeyBytes+1)
		for _, cmd := range []kv.Command{
			{Op: 0, Client: 1, Seq: 1}, {Op: 9, Client: 1, Seq: 1}, {Op: kv.OpPut, Seq: 1},
			{Op: kv.OpGet, Client: 1}, {Op: kv.OpPut, Client: 1, Seq: 1, Key: long},
		} {
			if r, err := c.do(l, cmd, time.Second); err != nil || r.Code != wire.CodeBadRequest {
				t.Fatalf("%+v: %v %v", cmd.Op, r.Code, err)
			}
		}
		c.ok(l, put(1, 1, "k", "v"))
	})
}

func TestSaveFailureStopsDriver(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCluster(t, 3, nil)
		l := c.waitLeader(time.Second, 0)
		c.ok(l, put(1, 1, "k", "v"))
		d, s := c.stores[l-1], c.srv[l-1]
		applied := c.status(l).Applied
		d.set(func() { d.fail, d.onFail = true, func() int { return len(c.net.sentBy(l)) } })
		r, err := c.do(l, put(1, 2, "k", "w"), time.Second)
		if err != nil || r.Code != wire.CodeStopped {
			t.Fatalf("pending write: %v %v", r.Code, err)
		}
		<-s.Done()
		if !errors.Is(s.Err(), errDisk) {
			t.Fatalf("Err = %v", s.Err())
		}
		time.Sleep(100 * time.Millisecond)
		d.set(func() {
			if got := len(c.net.sentBy(l)); got != d.sentAtFail {
				t.Errorf("sent %d messages after failed Save", got-d.sentAtFail)
			}
		})
		if s.applied != applied {
			t.Fatalf("applied moved %d → %d", applied, s.applied)
		}
		for range 2 {
			if err := s.Close(); !errors.Is(err, errDisk) {
				t.Fatalf("Close = %v", err)
			}
		}
		for _, id := range c.peers {
			if id != l {
				c.srv[id-1].Close()
			}
		}
	})
}

type closerFunc func() error

func (f closerFunc) Close() error { return f() }

func TestClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCluster(t, 3, readIndexMode)
		l := c.waitLeader(time.Second, 0)
		c.net.isolate(l, true)
		ev := &events{}
		s := c.srv[l-1]
		c.net.ends[l].ev, c.stores[l-1].ev = ev, ev
		apiErr := errors.New("api close")
		w := c.async(l, put(1, 1, "k", "v"), time.Minute)
		r := c.async(l, get(2, 1, "k"), time.Minute)
		synctest.Wait()
		s.Attach(closerFunc(func() error {
			select {
			case <-s.Done():
				t.Error("driver stopped before API")
			default:
			}
			ev.add("api")
			return apiErr
		}))
		for range 2 {
			if err := s.Close(); !errors.Is(err, apiErr) {
				t.Fatalf("Close = %v", err)
			}
		}
		if want := []string{"api", "transport", "store"}; !slices.Equal(ev.log, want) {
			t.Fatalf("order = %v", ev.log)
		}
		for _, ch := range []<-chan result2{w, r} {
			if got := <-ch; got.err != nil || got.r.Code != wire.CodeStopped {
				t.Fatalf("pending: %+v %v", got.r, got.err)
			}
		}
		if got, err := c.do(l, put(1, 2, "k", "v"), time.Second); err != nil || got.Code != wire.CodeStopped {
			t.Fatalf("after close: %v %v", got.Code, err)
		}
		if _, err := s.Status(context.Background()); !errors.Is(err, ErrStopped) {
			t.Fatalf("status after close: %v", err)
		}
		c.net.mu.Lock()
		c.net.deliver(pb.Message{Type: pb.MsgApp, To: l}) // kapalıya gelen düşer
		c.net.mu.Unlock()
		for _, id := range c.peers {
			if id != l {
				c.srv[id-1].Close()
			}
		}
	})
}

func TestSnapshotCatchUpAndRestart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newCluster(t, 3, func(c *Config) { c.SnapshotEvery = 5; c.ReadIndex = true })
		defer c.close()
		l := c.waitLeader(time.Second, 0)
		f := l%3 + 1
		c.net.isolate(f, true)
		for i := uint64(1); i <= 30; i++ {
			c.ok(l, put(1, i, "k"+strings.Repeat("x", int(i%3)), "v"))
		}
		c.net.isolate(f, false)
		// Yalıtılan düğüm terim büyütmüş olabilir: yeniden seçim sonrası yakalama.
		time.Sleep(3 * time.Second)
		l = c.waitLeader(time.Second, 0)
		c.ok(l, put(1, 31, "k", "last"))
		time.Sleep(200 * time.Millisecond)
		if a, b := c.status(f).Applied, c.status(l).Applied; a != b {
			t.Fatalf("follower applied %d, leader %d", a, b)
		}
		if !slices.ContainsFunc(c.net.sentBy(l), func(m pb.Message) bool { return m.Type == pb.MsgSnap }) &&
			!slices.ContainsFunc(c.net.sentBy(f), func(m pb.Message) bool { return m.Type == pb.MsgSnap }) {
			t.Fatal("no MsgSnap was sent")
		}
		for _, id := range c.peers {
			c.srv[id-1].Close()
		}
		for _, id := range c.peers {
			if c.stores[id-1].st.Snapshot.Metadata.Index == 0 {
				t.Fatalf("node %d never compacted", id)
			}
			c.start(id)
		}
		l = c.waitLeader(2*time.Second, 0)
		if v := c.ok(l, get(9, 1, "k")); string(v) != "last" {
			t.Fatalf("after restart get = %q", v)
		}
	})
}

// scriptNode applied < ReadState.Index durumunu kurar; gerçek çekirdek tek sürücüde
// bunu üretmez (Committed, ReadStates ile aynı Ready'de gelir).
type scriptNode struct {
	mu    sync.Mutex
	st    raft.Status
	queue []raft.Ready
	ctx   uint64
}

func (n *scriptNode) Step(pb.Message) error                 { return nil }
func (n *scriptNode) Tick()                                 {}
func (n *scriptNode) Propose([]byte) (uint64, uint64, bool) { return 0, 0, false }
func (n *scriptNode) Compact(uint64, []byte) error          { return nil }
func (n *scriptNode) Status() raft.Status {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.st
}
func (n *scriptNode) ReadIndex(ctx uint64) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.ctx = ctx
	return true
}
func (n *scriptNode) Ready() raft.Ready {
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.queue) == 0 {
		return raft.Ready{}
	}
	return n.queue[0]
}
func (n *scriptNode) Advance(raft.Ready) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.queue = n.queue[1:]
}
func (n *scriptNode) push(r raft.Ready) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.queue = append(n.queue, r)
}

func entries(from, to uint64) []pb.Entry {
	var es []pb.Entry
	for i := from; i <= to; i++ {
		cmd, err := kv.Encode(put(1, i, "k", "v"+strings.Repeat("!", int(i))))
		if err != nil {
			panic(err)
		}
		es = append(es, pb.Entry{Term: 1, Index: i, Data: cmd})
	}
	return es
}

func TestReadWaitsForApplied(t *testing.T) {
	sm := kv.New()
	for _, e := range entries(1, 12) {
		sm.Apply(e.Index, e.Data)
	}
	want := string(sm.Peek([]byte("k")))
	for name, catchUp := range map[string]raft.Ready{
		"entries":  {Committed: entries(11, 12)},
		"snapshot": {Snapshot: &pb.Snapshot{Metadata: pb.SnapshotMetadata{Index: 12, Term: 1}, Data: sm.Marshal()}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				n := &scriptNode{st: raft.Status{ID: 1, Term: 1, Lead: 1, State: raft.StateLeader}}
				net := &fakeNet{}
				s := start(Config{ID: 1, Peers: []uint64{1}, Store: &memStore{}, Transport: net.endpoint(1), ReadIndex: true},
					n, kv.New(), 0, 0)
				defer s.Close()
				c := &cluster{t: t, net: net, srv: []*Server{s}}
				ch := c.async(1, get(5, 1, "k"), time.Minute)
				synctest.Wait()
				n.push(raft.Ready{Committed: entries(1, 10), ReadStates: []raft.ReadState{{Index: 12, Ctx: n.ctx}}})
				time.Sleep(100 * time.Millisecond)
				select {
				case got := <-ch:
					t.Fatalf("answered at applied=10: %q", got.r.Value)
				default:
				}
				n.push(catchUp)
				if got := <-ch; got.err != nil || got.r.Code != wire.CodeOK || string(got.r.Value) != want {
					t.Fatalf("read: %v %q %v", got.r.Code, got.r.Value, got.err)
				}
				// Terim değişir: bekleyen okuma düşer; eski ctx'li geç ReadState yok sayılır.
				ch = c.async(1, get(5, 2, "k"), time.Minute)
				synctest.Wait()
				old := n.ctx
				n.mu.Lock()
				n.st = raft.Status{ID: 1, Term: 2, State: raft.StateFollower}
				n.mu.Unlock()
				if got := <-ch; got.r.Code != wire.CodeNotLeader {
					t.Fatalf("after term change: %v", got.r.Code)
				}
				n.push(raft.Ready{ReadStates: []raft.ReadState{{Index: 12, Ctx: old}}})
				time.Sleep(50 * time.Millisecond)
				select {
				case <-s.Done():
					t.Fatalf("driver died: %v", s.Err())
				default:
				}
			})
		})
	}
}
