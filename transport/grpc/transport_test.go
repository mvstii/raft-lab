package grpc

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"runtime"
	"testing"
	"time"

	ggrpc "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/mem"
	"google.golang.org/grpc/status"

	"github.com/mvstii/raft-lab/kv"
	pb "github.com/mvstii/raft-lab/raft/raftpb"
	"github.com/mvstii/raft-lab/transport/grpc/wire"
)

// wait yalnız test takılmasın diye üst sınırdır; testler koşul bekler.
const wait = 20 * time.Second

func newT(t *testing.T, id uint64, listen string) *Transport {
	t.Helper()
	tr, err := New(Config{ID: id, Listen: listen})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tr.Close() })
	return tr
}

func link(t *testing.T, trs ...*Transport) {
	t.Helper()
	for i, a := range trs {
		for j, b := range trs {
			if i != j {
				if err := a.AddPeer(uint64(j+1), b.Addr()); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

func recv(t *testing.T, tr *Transport) pb.Message {
	t.Helper()
	select {
	case m, ok := <-tr.Recv():
		if !ok {
			t.Fatal("recv closed")
		}
		return m
	case <-time.After(wait):
		t.Fatal("recv timeout")
	}
	return pb.Message{}
}

// sendUntil m ulaşana dek yeniden gönderir (taşıyıcı en-iyi-çabadır).
func sendUntil(t *testing.T, from, to *Transport, m pb.Message) pb.Message {
	t.Helper()
	deadline := time.After(wait)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		if err := from.Send([]pb.Message{m}); err != nil {
			t.Fatal(err)
		}
		for waiting := true; waiting; {
			select {
			case got := <-to.Recv():
				if got.From == m.From && got.Term == m.Term {
					return got
				}
			case <-tick.C:
				waiting = false
			case <-deadline:
				t.Fatalf("message %d->%d term %d never arrived", m.From, m.To, m.Term)
			}
		}
	}
}

func msg(from, to, term uint64) pb.Message {
	return pb.Message{Type: pb.MsgApp, From: from, To: to, Term: term}
}

func TestThreeNodesExchange(t *testing.T) {
	trs := []*Transport{newT(t, 1, ""), newT(t, 2, ""), newT(t, 3, "")}
	link(t, trs...)
	for i, a := range trs {
		for j, b := range trs {
			if i == j {
				continue
			}
			m := msg(uint64(i+1), uint64(j+1), uint64(10*i+j+1))
			m.Context = 7
			m.Entries = []pb.Entry{{Term: 1, Index: 2, Data: []byte("x")}}
			m.Snapshot = &pb.Snapshot{Metadata: pb.SnapshotMetadata{Index: 3, Term: 1}, Data: []byte("s")}
			if got := sendUntil(t, a, b, m); !reflect.DeepEqual(got, m) {
				t.Fatalf("got %+v want %+v", got, m)
			}
		}
	}
}

func TestPeerRestartReconnects(t *testing.T) {
	a, b := newT(t, 1, ""), newT(t, 2, "")
	link(t, a, b)
	sendUntil(t, a, b, msg(1, 2, 1))
	addr := b.Addr()
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	// Kopukken gönderim hata değildir; sayaç artana dek gönder.
	until(t, "disconnect drop", func() bool {
		if err := a.Send([]pb.Message{msg(1, 2, 2)}); err != nil {
			t.Fatal(err)
		}
		return a.Stats().Disconnected > 0
	})
	var b2 *Transport
	until(t, "rebind", func() bool {
		var err error
		b2, err = New(Config{ID: 2, Listen: addr})
		return err == nil
	})
	t.Cleanup(func() { b2.Close() })
	sendUntil(t, a, b2, msg(1, 2, 3))
}

func until(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(wait)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timeout: " + what)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestSendNeverBlocks(t *testing.T) {
	dead := newT(t, 2, "")
	deadAddr := dead.Addr()
	dead.Close()
	stalled := newT(t, 3, "") // Recv hiç okunmaz
	a, err := New(Config{ID: 1, Peers: map[uint64]string{2: deadAddr, 3: stalled.Addr()}})
	if err != nil {
		t.Fatal(err)
	}
	big := msg(1, 3, 1)
	big.Entries = []pb.Entry{{Data: make([]byte, 1<<20)}}
	done := make(chan error, 1)
	go func() {
		full := func() bool { return len(stalled.Recv()) == cap(stalled.Recv()) }
		for s := a.Stats(); !full() || s.QueueFull == 0 || s.Disconnected == 0; s = a.Stats() {
			if err := a.Send([]pb.Message{msg(1, 2, 1), big, msg(1, 99, 1)}); err != nil {
				done <- err
				return
			}
			time.Sleep(time.Millisecond) // tek CPU'da göndericiler aç kalmasın
		}
		done <- nil
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(wait):
		t.Fatal("Send blocked or queue never filled")
	}
	// Geri basınç altında (gönderici ve akış işleyicisi bloklu) kapanış takılmaz.
	closed := make(chan struct{})
	go func() { a.Close(); stalled.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(wait):
		t.Fatal("Close hung")
	}
}

func TestRecvByteLimit(t *testing.T) {
	a, b := newT(t, 1, ""), newT(t, 2, "")
	b.rmu.Lock()
	b.recvLimit = 1 << 20
	b.rmu.Unlock()
	link(t, a, b)
	send := func(term uint64, size int) {
		m := msg(1, 2, term)
		m.Entries = []pb.Entry{{Data: make([]byte, size)}}
		if err := a.Send([]pb.Message{m}); err != nil {
			t.Fatal(err)
		}
	}
	held := func(n int) { // tampon n iletiye ulaşır ve orada kalır
		t.Helper()
		until(t, "buffered", func() bool { return len(b.Recv()) >= n })
		time.Sleep(200 * time.Millisecond)
		if got := len(b.Recv()); got != n {
			t.Fatalf("buffered %d messages, want %d", got, n)
		}
	}
	for term := range uint64(8) {
		send(term+1, 300<<10)
	}
	held(3)
	for term := range uint64(8) { // geri basınç düşürmez, sırayı korur
		if got := recv(t, b).Term; got != term+1 {
			t.Fatalf("term %d, want %d", got, term+1)
		}
	}
	send(9, 2<<20) // sınırdan büyük ileti boş tampona girer
	send(10, 1)
	held(1)
	for _, want := range []uint64{9, 10} {
		if got := recv(t, b).Term; got != want {
			t.Fatalf("term %d, want %d", got, want)
		}
	}
	send(11, 2<<20)
	send(12, 1)
	held(1)
	closed := make(chan struct{})
	go func() { b.Close(); close(closed) }() // bayt sınırında bekleyen işleyici kapanışı tutmaz
	select {
	case <-closed:
	case <-time.After(wait):
		t.Fatal("Close hung")
	}
	for range b.Recv() {
	}
}

func TestQueueLimits(t *testing.T) {
	newPeer := func() *peer { return &peer{ready: make(chan struct{}, 1)} }
	p := newPeer()
	for i := range 1024 {
		if !p.push(msg(1, 2, 1)) {
			t.Fatalf("message %d dropped", i)
		}
	}
	if p.push(msg(1, 2, 1)) {
		t.Fatal("1025th message accepted")
	}

	p = newPeer()
	big := pb.Message{Entries: []pb.Entry{{Data: make([]byte, 1<<20)}}}
	n := 0
	for n <= 128 && p.push(big) {
		n++
	}
	if n != 127 { // 128 MiB, ek yük dahil
		t.Fatalf("byte limit: accepted %d", n)
	}
	p.pop()
	if !p.push(big) {
		t.Fatal("bytes not released on pop")
	}

	p = newPeer()
	snap := pb.Message{Type: pb.MsgSnap, Snapshot: &pb.Snapshot{}}
	if !p.push(snap) || p.push(snap) || !p.push(msg(1, 2, 1)) {
		t.Fatal("want exactly one queued MsgSnap")
	}
	p.pop()
	if !p.push(snap) {
		t.Fatal("snapshot slot not released")
	}
}

// rawStream taşıyıcının gönderici yolunu atlayıp eş sunucusuna doğrudan akış açar.
func rawStream(t *testing.T, addr string, c ggrpc.CallOption) ggrpc.ClientStream {
	t.Helper()
	conn, err := ggrpc.NewClient("passthrough:///"+addr, ggrpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	t.Cleanup(cancel)
	s, err := conn.NewStream(ctx, &streamDesc, streamMethod, c)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// finish akışı kapatır ve sunucunun son durumunu döner.
func finish(t *testing.T, s ggrpc.ClientStream) error {
	t.Helper()
	s.CloseSend()
	return s.RecvMsg(&ack{})
}

func TestInboundPinsFromAndDropsMisrouted(t *testing.T) {
	a := newT(t, 1, "")
	s := rawStream(t, a.Addr(), ggrpc.ForceCodecV2(codec{}))
	for _, m := range []pb.Message{msg(2, 1, 1), msg(3, 1, 2), msg(2, 9, 3), msg(2, 1, 4)} {
		if err := s.SendMsg(&m); err != nil {
			t.Fatal(err)
		}
	}
	if err := finish(t, s); err != nil {
		t.Fatal(err)
	}
	if x, y := recv(t, a).Term, recv(t, a).Term; x != 1 || y != 4 {
		t.Fatalf("terms %d,%d", x, y)
	}
	if n := a.Stats().Rejected; n != 2 {
		t.Fatalf("rejected %d", n)
	}
}

func TestPeerSizeLimit(t *testing.T) {
	a := newT(t, 1, "")
	sized := func(n int) *pb.Message {
		m := msg(2, 1, 1)
		m.Entries = []pb.Entry{{Data: make([]byte, n)}}
		return &m
	}
	s := rawStream(t, a.Addr(), ggrpc.ForceCodecV2(codec{}))
	_ = s.SendMsg(sized(73 << 20)) // hata RecvMsg'den okunur
	if err := finish(t, s); status.Code(err) != codes.ResourceExhausted {
		t.Fatalf("73 MiB: %v", err)
	}
	// Süreç ayakta; MaxSnapshotData boyunda snapshot uçtan uca geçer.
	b := newT(t, 2, "")
	if err := b.AddPeer(1, a.Addr()); err != nil {
		t.Fatal(err)
	}
	m := msg(2, 1, 5)
	m.Type = pb.MsgSnap
	m.Snapshot = &pb.Snapshot{Data: bytes.Repeat([]byte{1}, pb.MaxSnapshotData)}
	if got := sendUntil(t, b, a, m); len(got.Snapshot.Data) != pb.MaxSnapshotData {
		t.Fatalf("snapshot %d", len(got.Snapshot.Data))
	}
}

type rawCodec struct{ codec }

func (rawCodec) Marshal(v any) (mem.BufferSlice, error) {
	return mem.BufferSlice{mem.SliceBuffer(v.([]byte))}, nil
}

func TestMalformedWireDropsStream(t *testing.T) {
	a := newT(t, 1, "")
	s := rawStream(t, a.Addr(), ggrpc.ForceCodecV2(rawCodec{}))
	if err := s.SendMsg([]byte{0xff, 0xff}); err != nil {
		t.Fatal(err)
	}
	s.CloseSend()
	if err := s.RecvMsg(&ack{}); err == nil {
		t.Fatal("malformed message accepted")
	}
	b := newT(t, 2, "")
	if err := b.AddPeer(1, a.Addr()); err != nil {
		t.Fatal(err)
	}
	sendUntil(t, b, a, msg(2, 1, 1))
}

type fakeHandler struct{ value []byte }

func (h fakeHandler) Do(_ context.Context, c kv.Command) (wire.Response, error) {
	if string(c.Key) == "big" {
		return wire.Response{Code: wire.CodeOK, Value: h.value, Leader: ^uint64(0)}, nil
	}
	return wire.Response{Code: wire.CodeNotLeader, Value: c.Val, Leader: 3}, nil
}

func (fakeHandler) Status(context.Context) (wire.Status, error) {
	return wire.Status{ID: 1, Term: 2, Lead: 3, Commit: 4, Applied: 4}, nil
}

func TestAPI(t *testing.T) {
	h := fakeHandler{value: bytes.Repeat([]byte{7}, kv.MaxStateBytes)}
	srv, err := ServeAPI("", false, h)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	c, err := Dial(srv.Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()

	r, err := c.Do(ctx, kv.Command{Op: 1, Key: []byte("k"), Val: make([]byte, kv.MaxValueBytes)})
	if err != nil || r.Code != wire.CodeNotLeader || r.Leader != 3 || len(r.Value) != kv.MaxValueBytes {
		t.Fatalf("do: %v %v %d", err, r.Code, len(r.Value))
	}
	if st, err := c.Status(ctx); err != nil || st != (wire.Status{ID: 1, Term: 2, Lead: 3, Commit: 4, Applied: 4}) {
		t.Fatalf("status: %+v %v", st, err)
	}
	if r, err = c.Do(ctx, kv.Command{Op: 2, Key: []byte("big")}); err != nil || !bytes.Equal(r.Value, h.value) {
		t.Fatalf("max value get: %v %d", err, len(r.Value))
	}
	if _, err = c.Do(ctx, kv.Command{Op: 1, Key: []byte("k"), Val: make([]byte, 3<<20)}); status.Code(err) != codes.ResourceExhausted {
		t.Fatalf("3 MiB request: %v", err)
	}
	if _, err = c.Status(ctx); err != nil {
		t.Fatalf("after reject: %v", err)
	}

	// Ayrım: eş portunda KV yok, KV portunda Raft yok (72 MiB sınırı KV'ye açılmaz).
	peerSide, err := Dial(newT(t, 1, "").Addr())
	if err != nil {
		t.Fatal(err)
	}
	defer peerSide.Close()
	if _, err = peerSide.Status(ctx); status.Code(err) != codes.Unimplemented {
		t.Fatalf("KV on peer port: %v", err)
	}
	s := rawStream(t, srv.Addr(), ggrpc.ForceCodecV2(codec{}))
	if err := finish(t, s); status.Code(err) != codes.Unimplemented {
		t.Fatalf("Raft on API port: %v", err)
	}
	if first, second := srv.Close(), srv.Close(); first != second {
		t.Fatalf("api close: %v %v", first, second)
	}
}

func TestListenGuard(t *testing.T) {
	for _, addr := range []string{"0.0.0.0:0", ":0", "[::]:0", "10.0.0.1:1", "example.com:1", "nonsense"} {
		if checkListen(addr, false) == nil {
			t.Errorf("%q allowed", addr)
		}
		if _, err := New(Config{ID: 1, Listen: addr}); err == nil {
			t.Errorf("New(%q) allowed", addr)
		}
		if _, err := ServeAPI(addr, false, fakeHandler{}); err == nil {
			t.Errorf("ServeAPI(%q) allowed", addr)
		}
	}
	for _, addr := range []string{"127.0.0.1:0", "[::1]:0", "localhost:0"} {
		if err := checkListen(addr, false); err != nil {
			t.Errorf("%q: %v", addr, err)
		}
	}
	if err := checkListen("0.0.0.0:0", true); err != nil {
		t.Error(err)
	}
}

func TestClose(t *testing.T) {
	a, b := newT(t, 1, ""), newT(t, 2, "")
	link(t, a, b)
	sendUntil(t, a, b, msg(1, 2, 1))
	if first, second := b.Close(), b.Close(); first != nil || second != nil {
		t.Fatal(first, second)
	}
	for range b.Recv() { // kapanana dek tampon boşalır
	}
	if err := b.Send([]pb.Message{msg(2, 1, 1)}); !errors.Is(err, ErrClosed) {
		t.Fatalf("send after close: %v", err)
	}
	if err := b.AddPeer(3, a.Addr()); !errors.Is(err, ErrClosed) {
		t.Fatalf("add peer after close: %v", err)
	}
}

func TestNoGoroutineLeak(t *testing.T) {
	cycle := func() {
		trs := []*Transport{newT(t, 1, ""), newT(t, 2, ""), newT(t, 3, "")}
		link(t, trs...)
		sendUntil(t, trs[0], trs[1], msg(1, 2, 1))
		sendUntil(t, trs[2], trs[0], msg(3, 1, 1))
		srv, err := ServeAPI("", false, fakeHandler{})
		if err != nil {
			t.Fatal(err)
		}
		c, err := Dial(srv.Addr())
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		defer cancel()
		if _, err := c.Status(ctx); err != nil {
			t.Fatal(err)
		}
		c.Close()
		srv.Close()
		for _, tr := range trs {
			tr.Close()
		}
	}
	cycle() // kütüphanenin tembel kalıcı goroutine'leri tabana girsin
	before := runtime.NumGoroutine()
	cycle()
	deadline := time.Now().Add(wait)
	for runtime.NumGoroutine() > before {
		if time.Now().After(deadline) {
			buf := make([]byte, 1<<20)
			t.Fatalf("goroutines %d > %d\n%s", runtime.NumGoroutine(), before, buf[:runtime.Stack(buf, true)])
		}
		time.Sleep(5 * time.Millisecond)
	}
}
