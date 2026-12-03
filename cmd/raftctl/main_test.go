package main

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/mvstii/raft-lab/kv"
	grpcx "github.com/mvstii/raft-lab/transport/grpc"
	"github.com/mvstii/raft-lab/transport/grpc/wire"
)

type fake struct {
	mu   sync.Mutex
	seen []kv.Command
}

func (f *fake) Do(_ context.Context, c kv.Command) (wire.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seen = append(f.seen, c)
	return wire.Response{Code: wire.CodeOK, Value: []byte("val")}, nil
}

func (f *fake) Status(context.Context) (wire.Status, error) {
	return wire.Status{ID: 1, Term: 3, Lead: 1, State: 2}, nil
}

func TestCommands(t *testing.T) {
	f := &fake{}
	s, err := grpcx.ServeAPI("", false, f)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	servers := "1=" + s.Addr()
	ctl := func(args ...string) (int, string, string) {
		var out, errw strings.Builder
		code := run(context.Background(), append([]string{"-servers", servers}, args...), &out, &errw)
		return code, out.String(), errw.String()
	}
	for _, args := range [][]string{{"put", "k", "v"}, {"append", "k", "v"}, {"get", "k"}} {
		if code, out, errw := ctl(args...); code != 0 || (args[0] == "get" && out != "val\n") {
			t.Fatalf("%v: %d %q %q", args, code, out, errw)
		}
	}
	if f.seen[0].Client == 0 || f.seen[0].Client == f.seen[1].Client || f.seen[0].Seq != 1 {
		t.Fatalf("client ids: %+v", f.seen)
	}
	if code, _, errw := ctl("-client", "5", "-seq", "8", "put", "k", "v"); code != 0 || f.seen[3].Client != 5 || f.seen[3].Seq != 8 {
		t.Fatalf("explicit client/seq: %d %q %+v", code, errw, f.seen[3])
	}
	if code, out, _ := ctl("status"); code != 0 || !strings.Contains(out, "term=3") {
		t.Fatalf("status: %d %q", code, out)
	}
	for _, args := range [][]string{nil, {"put", "k"}, {"get"}, {"nope"}, {"status", "x"}, {"-client", "5", "put", "k", "v"}} {
		if code, _, errw := ctl(args...); code != 2 || errw == "" {
			t.Errorf("%v: exit %d %q", args, code, errw)
		}
	}
}
