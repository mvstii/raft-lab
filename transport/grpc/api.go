package grpc

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	ggrpc "google.golang.org/grpc"

	"github.com/mvstii/raft-lab/kv"
	"github.com/mvstii/raft-lab/transport/grpc/wire"
)

const (
	maxAPIRecv   = 2 << 20                  // KV isteği (K49)
	maxReplyRecv = kv.MaxStateBytes + 1<<20 // Get değeri MaxStateBytes'a çıkabilir
	stopGrace    = time.Second              // K47
)

const (
	kvService    = "raftlab.wire.KV"
	doMethod     = "/" + kvService + "/Do"
	statusMethod = "/" + kvService + "/Status"
)

// Handler KV.Do ve KV.Status isteklerini yanıtlar; sürücü gerçekler. Eşzamanlı
// çağrılır, ctx iptaline uymalıdır. Anlamsal doğrulama (op, client/seq) onundur.
type Handler interface {
	Do(context.Context, kv.Command) (wire.Response, error)
	Status(context.Context) (wire.Status, error)
}

// APIServer istemci (KV) dinleyicisidir; eş dinleyicisinden ayrıdır (alma sınırı 2 MiB).
type APIServer struct {
	addr     string
	srv      *ggrpc.Server
	done     chan struct{} // Serve döndü
	serveErr error

	once     sync.Once
	closeErr error
}

func unary[Req any](name string, call func(context.Context, *Req) (any, error)) ggrpc.MethodDesc {
	// Interceptor kurulmaz; bu yüzden çağrılmaz.
	return ggrpc.MethodDesc{MethodName: name,
		Handler: func(_ any, ctx context.Context, dec func(any) error, _ ggrpc.UnaryServerInterceptor) (any, error) {
			req := new(Req)
			if err := dec(req); err != nil {
				return nil, err
			}
			return call(ctx, req)
		}}
}

// ServeAPI h'yi listenAddr'da (boş → 127.0.0.1:0) sunar.
func ServeAPI(listenAddr string, allowRemote bool, h Handler) (*APIServer, error) {
	if h == nil {
		return nil, errors.New("grpc: nil handler")
	}
	ln, err := listen(listenAddr, allowRemote)
	if err != nil {
		return nil, err
	}
	s := &APIServer{addr: ln.Addr().String(), srv: newServer(maxAPIRecv), done: make(chan struct{})}
	s.srv.RegisterService(&ggrpc.ServiceDesc{ServiceName: kvService, HandlerType: (*Handler)(nil),
		Methods: []ggrpc.MethodDesc{
			unary("Do", func(ctx context.Context, c *kv.Command) (any, error) {
				r, err := h.Do(ctx, *c)
				return &r, err
			}),
			unary("Status", func(ctx context.Context, _ *ack) (any, error) {
				r, err := h.Status(ctx)
				return &r, err
			}),
		}}, h)
	go func() {
		defer close(s.done)
		if err := s.srv.Serve(ln); err != nil && !errors.Is(err, ggrpc.ErrServerStopped) {
			s.serveErr = fmt.Errorf("grpc: serve: %w", err)
		}
	}()
	return s, nil
}

// Addr bağlanılan adres.
func (s *APIServer) Addr() string { return s.addr }

// Close süren istekleri stopGrace kadar bekler, sonra keser. Tekrar çağrılabilir.
func (s *APIServer) Close() error {
	s.once.Do(func() {
		stopped := make(chan struct{})
		go func() { s.srv.GracefulStop(); close(stopped) }()
		select {
		case <-stopped:
		case <-time.After(stopGrace):
			s.srv.Stop()
			<-stopped
		}
		<-s.done
		s.closeErr = s.serveErr
	})
	return s.closeErr
}

// Client KV istemcisidir (raftctl, raftbench). Süre sınırı çağıranın ctx'idir.
type Client struct{ conn *ggrpc.ClientConn }

// Dial tembel bağlantı kurar; erişilemezlik ilk çağrıda görülür.
func Dial(addr string) (*Client, error) {
	conn, err := newConn(addr, ggrpc.WithDefaultCallOptions(
		ggrpc.ForceCodecV2(codec{}), ggrpc.MaxCallRecvMsgSize(maxReplyRecv)))
	if err != nil {
		return nil, err
	}
	return &Client{conn}, nil
}

// Do bir KV isteği gönderir.
func (c *Client) Do(ctx context.Context, cmd kv.Command) (wire.Response, error) {
	var r wire.Response
	err := c.conn.Invoke(ctx, doMethod, &cmd, &r)
	return r, err
}

// Status düğüm durumunu sorar.
func (c *Client) Status(ctx context.Context) (wire.Status, error) {
	var s wire.Status
	err := c.conn.Invoke(ctx, statusMethod, &ack{}, &s)
	return s, err
}

// Close bağlantıyı kapatır.
func (c *Client) Close() error { return c.conn.Close() }
