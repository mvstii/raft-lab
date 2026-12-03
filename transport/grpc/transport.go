package grpc

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"sync"
	"sync/atomic"
	"time"

	ggrpc "google.golang.org/grpc"
	"google.golang.org/grpc/backoff"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/status"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
	"github.com/mvstii/raft-lab/transport"
)

// Sınırlar (K48, K49).
const (
	maxPeerRecv   = pb.MaxSnapshotData + 8<<20 // 72 MiB
	maxStreams    = 64
	maxQueueMsgs  = 1024
	maxQueueBytes = 128 << 20
	recvBuffer    = 64
	maxRecvBytes  = 128 << 20 // alma tamponunda bekleyen toplam
	minBackoff    = 50 * time.Millisecond
	maxBackoff    = time.Second
)

const defaultListen = "127.0.0.1:0"

var (
	// ErrClosed kapalı taşıyıcıda işlem.
	ErrClosed = errors.New("grpc: transport closed")
	// ErrRemoteListen açık izin olmadan loopback dışı dinleme adresi.
	ErrRemoteListen = errors.New("grpc: non-loopback listen address needs AllowRemote")
)

const (
	raftService  = "raftlab.wire.Raft"
	streamMethod = "/" + raftService + "/Stream"
)

var streamDesc = ggrpc.StreamDesc{StreamName: "Stream", ClientStreams: true}

// Config eş taşıyıcısının ayarıdır.
type Config struct {
	ID          uint64
	Listen      string            // boş → 127.0.0.1:0
	Peers       map[uint64]string // eş adresleri; kendi ID'si yok sayılır. AddPeer ile de eklenir.
	AllowRemote bool              // loopback dışı dinlemeye açık rıza (TLS/kimlik yok)
}

// Stats düşürülen ileti sayaçlarıdır.
type Stats struct {
	QueueFull    uint64 // gönderim kuyruğu dolu (veya kuyrukta zaten MsgSnap var)
	Disconnected uint64 // eş bağlantısı kopuk ya da akış hatası
	Rejected     uint64 // bilinmeyen hedef, akışın From'undan farklı gönderen, To != self
}

// Transport gRPC üzerinde transport.Transport gerçeklemesidir.
type Transport struct {
	id     uint64
	addr   string
	srv    *ggrpc.Server
	recv   chan pb.Message
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup // Serve, göndericiler, akış işleyicileri

	rejected atomic.Uint64

	rmu       sync.Mutex // recv'e yazanları sıraya sokar
	recvLimit int        // bayt sınırı; testler küçültür
	held      int        // sizes toplamı
	sizes     []int      // recv'deki iletilerin boyları, kanal sırasıyla

	mu       sync.RWMutex
	peers    map[uint64]*peer
	closed   bool
	serveErr error

	once     sync.Once
	closeErr error
}

var _ transport.Transport = (*Transport)(nil)

// New dinlemeye başlar ve bilinen eşlerin göndericilerini kurar.
func New(cfg Config) (*Transport, error) {
	if cfg.ID == 0 {
		return nil, errors.New("grpc: zero node id")
	}
	ln, err := listen(cfg.Listen, cfg.AllowRemote)
	if err != nil {
		return nil, err
	}
	t := &Transport{id: cfg.ID, addr: ln.Addr().String(), srv: newServer(maxPeerRecv),
		recv: make(chan pb.Message, recvBuffer), recvLimit: maxRecvBytes, peers: map[uint64]*peer{}}
	t.ctx, t.cancel = context.WithCancel(context.Background())
	desc := streamDesc
	desc.Handler = t.receive
	t.srv.RegisterService(&ggrpc.ServiceDesc{ServiceName: raftService, HandlerType: (*any)(nil),
		Streams: []ggrpc.StreamDesc{desc}}, t)
	t.wg.Add(1)
	go func() {
		defer t.wg.Done()
		if err := t.srv.Serve(ln); err != nil && !errors.Is(err, ggrpc.ErrServerStopped) {
			t.mu.Lock()
			t.serveErr = fmt.Errorf("grpc: serve: %w", err)
			t.mu.Unlock()
		}
	}()
	for id, addr := range cfg.Peers {
		if err := t.AddPeer(id, addr); err != nil {
			t.Close()
			return nil, err
		}
	}
	return t, nil
}

func checkListen(addr string, allowRemote bool) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("grpc: listen address: %w", err)
	}
	if allowRemote || host == "localhost" {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("%w: %q", ErrRemoteListen, addr)
}

func listen(addr string, allowRemote bool) (net.Listener, error) {
	if addr == "" {
		addr = defaultListen
	}
	if err := checkListen(addr, allowRemote); err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	// "localhost" başka adrese çözülmüş olabilir: bağlanan adresi de denetle.
	if err := checkListen(ln.Addr().String(), allowRemote); err != nil {
		ln.Close()
		return nil, err
	}
	return ln, nil
}

// newServer: gRPC alma sınırı sunucu genelidir; eş ve KV servisleri bu yüzden ayrı
// sunucu/dinleyicidedir (K49). Sınırı aşan ileti, uzunluk önekinden tahsisten önce reddedilir.
func newServer(maxRecv int) *ggrpc.Server {
	return ggrpc.NewServer(
		ggrpc.ForceServerCodecV2(codec{}),
		ggrpc.MaxRecvMsgSize(maxRecv),
		ggrpc.MaxConcurrentStreams(maxStreams),
		ggrpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: 5 * time.Second}),
	)
}

func newConn(addr string, opts ...ggrpc.DialOption) (*ggrpc.ClientConn, error) {
	return ggrpc.NewClient("passthrough:///"+addr, append([]ggrpc.DialOption{
		ggrpc.WithTransportCredentials(insecure.NewCredentials()),
		ggrpc.WithNoProxy(),
	}, opts...)...)
}

// Addr bağlanılan eş dinleme adresi.
func (t *Transport) Addr() string { return t.addr }

// AddPeer eşi ekler ve göndericisini başlatır. Kendi ID'si yok sayılır.
func (t *Transport) AddPeer(id uint64, addr string) error {
	if _, _, err := net.SplitHostPort(addr); err != nil {
		return fmt.Errorf("grpc: peer %d address: %w", id, err)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case t.closed:
		return ErrClosed
	case id == t.id:
		return nil
	case id == 0 || t.peers[id] != nil:
		return fmt.Errorf("grpc: zero or duplicate peer id %d", id)
	}
	p := &peer{addr: addr, ready: make(chan struct{}, 1)}
	t.peers[id] = p
	t.wg.Add(1)
	go t.run(p)
	return nil
}

// Send iletileri eş kuyruklarına koyar; asla bloklanmaz. İletilerin dilimleri
// çağrıdan sonra değiştirilmemelidir (kodlama gönderici goroutine'inde yapılır).
func (t *Transport) Send(msgs []pb.Message) error {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if t.closed {
		return ErrClosed
	}
	if t.serveErr != nil {
		return t.serveErr
	}
	for _, m := range msgs {
		if p := t.peers[m.To]; p != nil {
			p.push(m)
		} else {
			t.rejected.Add(1)
		}
	}
	return nil
}

// Recv gelen iletiler; Close sonrası kapanır.
func (t *Transport) Recv() <-chan pb.Message { return t.recv }

// Stats sayaçların anlık toplamıdır.
func (t *Transport) Stats() Stats {
	s := Stats{Rejected: t.rejected.Load()}
	t.mu.RLock()
	defer t.mu.RUnlock()
	for _, p := range t.peers {
		p.mu.Lock()
		s.QueueFull += p.full
		s.Disconnected += p.lost
		p.mu.Unlock()
	}
	return s
}

// Close akışları keser, tüm goroutine'leri bekler ve Recv kanalını kapatır.
func (t *Transport) Close() error {
	t.once.Do(func() {
		t.mu.Lock()
		t.closed = true // bundan sonra wg.Add yok
		t.mu.Unlock()
		t.cancel()
		t.srv.Stop() // eş akışları kendiliğinden bitmez: GracefulStop beklenmez
		t.wg.Wait()  // recv'e yazan kalmadı
		close(t.recv)
		t.closeErr = t.serveErr
	})
	return t.closeErr
}

// receive gelen Raft akışıdır. İlk iletinin From'u akışı sabitler.
func (t *Transport) receive(_ any, s ggrpc.ServerStream) error {
	t.mu.RLock()
	if t.closed {
		t.mu.RUnlock()
		return status.Error(codes.Unavailable, ErrClosed.Error())
	}
	t.wg.Add(1) // Close, closed'u yazma kilidiyle kurar: Wait'ten önce olur
	t.mu.RUnlock()
	defer t.wg.Done()

	var from uint64
	for first := true; ; first = false {
		var m pb.Message
		if err := s.RecvMsg(&m); err == io.EOF {
			return s.SendMsg(&ack{})
		} else if err != nil {
			return err
		}
		if first {
			from = m.From
		}
		if m.From != from || m.To != t.id {
			t.rejected.Add(1)
			continue
		}
		if err := t.deliver(s.Context(), m); err != nil {
			return err
		}
	}
}

// deliver m'yi recv'e koyar. Kanal ya da bayt sınırı doluysa bekler: akış bloklanır,
// geri basınç karşı göndericiye ulaşır. Tüketici kanaldan doğrudan okuduğundan boşalan
// yer yoklamayla görülür.
func (t *Transport) deliver(stream context.Context, m pb.Message) error {
	for !t.offer(m) {
		select {
		case <-t.ctx.Done():
			return status.Error(codes.Unavailable, ErrClosed.Error())
		case <-stream.Done():
			return stream.Err()
		case <-time.After(time.Millisecond):
		}
	}
	return nil
}

// offer bloklanmadan dener. Sınırdan büyük ileti yalnız tampon boşken girer.
func (t *Transport) offer(m pb.Message) bool {
	n := msgSize(m)
	t.rmu.Lock()
	defer t.rmu.Unlock()
	for len(t.sizes) > len(t.recv) { // tüketilenlerin baytı geri verilir
		t.held -= t.sizes[0]
		t.sizes = t.sizes[1:]
	}
	if len(t.recv) == cap(t.recv) || t.held > 0 && t.held+n > t.recvLimit {
		return false
	}
	t.recv <- m // yazanlar rmu altında: yer var, bloklanmaz
	t.held += n
	t.sizes = append(t.sizes, n)
	return true
}

// run eşin gönderici goroutine'idir: oturum kopunca üstel geri çekilir.
func (t *Transport) run(p *peer) {
	defer t.wg.Done()
	delay := minBackoff
	for {
		sent := t.session(p)
		if t.ctx.Err() != nil {
			return
		}
		p.setDown(true)
		if sent {
			delay = minBackoff
		}
		select {
		case <-t.ctx.Done():
			return
		case <-time.After(delay + rand.N(delay/4)):
		}
		p.setDown(false)
		delay = min(2*delay, maxBackoff)
	}
}

// session tek bağlantı + tek akış ömrüdür; en az bir ileti yazıldıysa true döner.
// Her deneme yeni bağlantıdır: gRPC'nin kendi (120 s'ye varan) geri çekilmesi karışmaz.
func (t *Transport) session(p *peer) (sent bool) {
	conn, err := newConn(p.addr,
		ggrpc.WithConnectParams(ggrpc.ConnectParams{Backoff: backoff.DefaultConfig, MinConnectTimeout: 2 * time.Second}),
		// Sessizce ölen eşte akış denetimine takılan SendMsg'yi çözer.
		ggrpc.WithKeepaliveParams(keepalive.ClientParameters{Time: 10 * time.Second, Timeout: 5 * time.Second}))
	if err != nil {
		return false
	}
	defer conn.Close()
	ctx, cancel := context.WithCancel(t.ctx)
	defer cancel()
	s, err := conn.NewStream(ctx, &streamDesc, streamMethod, ggrpc.ForceCodecV2(codec{}))
	if err != nil {
		return false
	}
	ended := make(chan struct{})
	go func() { // karşı taraf akışı bitirirse boştayken de fark edilir
		defer close(ended)
		_ = s.RecvMsg(&ack{})
		cancel()
	}()
	defer func() { cancel(); <-ended }()
	for ctx.Err() == nil {
		m, ok := p.pop()
		if !ok {
			select {
			case <-p.ready:
			case <-ctx.Done():
			}
			continue
		}
		if s.SendMsg(&m) != nil {
			p.countLost()
			break
		}
		sent = true
	}
	return sent
}
