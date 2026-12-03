package ctl

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mvstii/raft-lab/kv"
	grpcx "github.com/mvstii/raft-lab/transport/grpc"
	"github.com/mvstii/raft-lab/transport/grpc/wire"
)

func TestParseAddrs(t *testing.T) {
	m, err := ParseAddrs("1=127.0.0.1:7001, 2=127.0.0.1:7002")
	if err != nil || len(m) != 2 || m[2] != "127.0.0.1:7002" {
		t.Fatalf("got %v %v", m, err)
	}
	for in, want := range map[string]string{
		"":                            "empty",
		"127.0.0.1:1":                 "id=host:port",
		"x=127.0.0.1:1":               "id",
		"0=127.0.0.1:1":               "id",
		"1=127.0.0.1:1,1=127.0.0.1:2": "duplicate id",
		"1=127.0.0.1:1,2=127.0.0.1:1": "duplicate address",
		"1=127.0.0.1":                 "address",
		"1=127.0.0.1:1,":              "id=host:port",
	} {
		if _, err := ParseAddrs(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("ParseAddrs(%q) = %v, want %q", in, err, want)
		}
	}
}

type fake struct {
	mu    sync.Mutex
	seen  []kv.Command
	reply func(n int) (wire.Response, error)
}

func (f *fake) Do(_ context.Context, c kv.Command) (wire.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen = append(f.seen, c)
	return f.reply(len(f.seen))
}

func (f *fake) Status(context.Context) (wire.Status, error) { return wire.Status{ID: 7}, nil }

func serve(t *testing.T, f *fake) string {
	t.Helper()
	s, err := grpcx.ServeAPI("", false, f)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s.Addr()
}

// NotLeader ipucu izlenir; belirsiz sonuçlar AYNI client/seq ile yeniden denenir.
func TestRedirectAndRetrySameSeq(t *testing.T) {
	follower := &fake{reply: func(int) (wire.Response, error) {
		return wire.Response{Code: wire.CodeNotLeader, Leader: 3}, nil
	}}
	leader := &fake{reply: func(n int) (wire.Response, error) {
		switch n {
		case 1:
			return wire.Response{}, errors.New("overloaded")
		case 2:
			return wire.Response{Code: wire.CodeStopped}, nil
		}
		return wire.Response{Code: wire.CodeOK, Value: []byte("v")}, nil
	}}
	other := &fake{reply: follower.reply}
	c, err := New(map[uint64]string{1: serve(t, follower), 2: serve(t, other), 3: serve(t, leader)})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := kv.Command{Op: kv.OpAppend, Client: 9, Seq: 4, Key: []byte("k"), Val: []byte("v")}
	r, err := c.Do(ctx, cmd)
	if err != nil || r.Code != wire.CodeOK || string(r.Value) != "v" {
		t.Fatalf("got %+v %v", r, err)
	}
	if len(leader.seen) != 3 {
		t.Fatalf("leader saw %d requests", len(leader.seen))
	}
	for _, f := range []*fake{follower, other, leader} {
		for _, s := range f.seen {
			if s.Client != 9 || s.Seq != 4 || s.Op != kv.OpAppend {
				t.Fatalf("retry changed command: %+v", s)
			}
		}
	}
}

// İpucu vermeyen NotLeader'da sıradaki düğüme geçilir.
func TestNoHintTriesNextNode(t *testing.T) {
	a := &fake{reply: func(int) (wire.Response, error) { return wire.Response{Code: wire.CodeNotLeader}, nil }}
	b := &fake{reply: func(int) (wire.Response, error) { return wire.Response{Code: wire.CodeOK}, nil }}
	c, err := New(map[uint64]string{1: serve(t, a), 2: serve(t, b)})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if r, err := c.Do(ctx, kv.Command{Op: kv.OpGet, Client: 1, Seq: 1}); err != nil || r.Code != wire.CodeOK {
		t.Fatalf("got %+v %v", r, err)
	}
}

func TestDeadlineReportsUnknownOutcome(t *testing.T) {
	f := &fake{reply: func(int) (wire.Response, error) { return wire.Response{Code: wire.CodeNotLeader}, nil }}
	c, err := New(map[uint64]string{1: serve(t, f)})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	_, err = c.Do(ctx, kv.Command{Op: kv.OpGet, Client: 1, Seq: 1})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}
