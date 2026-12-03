// Command raftd gerçek ağ üzerinde bir Raft KV düğümüdür (K47): server/ sürücüsü +
// gRPC eş taşıyıcısı + gRPC KV/Status API'si + bbolt deposu. TLS/kimlik YOKTUR.
package main

import (
	"context"
	crand "crypto/rand"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"maps"
	"math/rand/v2"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"
	"time"

	"github.com/mvstii/raft-lab/cmd/internal/ctl"
	"github.com/mvstii/raft-lab/raft"
	"github.com/mvstii/raft-lab/server"
	"github.com/mvstii/raft-lab/storage"
	"github.com/mvstii/raft-lab/storage/boltstore"
	grpcx "github.com/mvstii/raft-lab/transport/grpc"
)

const (
	basePeerPort = 7000 // -listen varsayılanı 127.0.0.1:(7000+id) (K49)
	baseAPIPort  = 8000 // -api varsayılanı 127.0.0.1:(8000+id)
	// Her snapshot tüm KV durumunu yazar; 0 kapatır (log sınırsız büyür).
	defaultSnapshotEvery = 10000
)

type options struct {
	id            uint64
	peers         map[uint64]string
	listen, api   string
	data          string
	readIndex     bool
	allowRemote   bool
	snapshotEvery uint64
}

func parseFlags(args []string, errw io.Writer) (options, error) {
	var o options
	var peers, read string
	fs := flag.NewFlagSet("raftd", flag.ContinueOnError)
	fs.SetOutput(errw)
	fs.Uint64Var(&o.id, "id", 0, "node id (positive, must appear in -peers)")
	fs.StringVar(&peers, "peers", "", "all members' peer addresses, including this node: 1=host:port,2=host:port")
	fs.StringVar(&o.listen, "listen", "", "peer listen address (default 127.0.0.1:7000+id)")
	fs.StringVar(&o.api, "api", "", "KV/Status API listen address (default 127.0.0.1:8000+id)")
	fs.StringVar(&o.data, "data", "", "data directory")
	fs.StringVar(&read, "read", "log", "read mode: log or readindex")
	fs.BoolVar(&o.allowRemote, "allow-remote", false, "allow non-loopback listen addresses (NO TLS, NO authentication)")
	fs.Uint64Var(&o.snapshotEvery, "snapshot-every", defaultSnapshotEvery, "compact after this many applied entries (0 = never)")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	switch {
	case fs.NArg() > 0:
		return o, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	case o.id == 0:
		return o, errors.New("-id is required and must be positive")
	case peers == "":
		return o, errors.New("-peers is required")
	case o.data == "":
		return o, errors.New("-data is required")
	case read != "log" && read != "readindex":
		return o, fmt.Errorf("-read must be log or readindex, got %q", read)
	}
	var err error
	if o.peers, err = ctl.ParseAddrs(peers); err != nil {
		return o, fmt.Errorf("-peers: %w", err)
	}
	if _, ok := o.peers[o.id]; !ok {
		return o, fmt.Errorf("-id %d is not listed in -peers", o.id)
	}
	o.readIndex = read == "readindex"
	for _, a := range []struct {
		name string
		addr *string
		base uint64
	}{{"-listen", &o.listen, basePeerPort}, {"-api", &o.api, baseAPIPort}} {
		if *a.addr != "" {
			continue
		}
		if o.id > 65535-a.base {
			return o, fmt.Errorf("%s is required for id %d (default port out of range)", a.name, o.id)
		}
		*a.addr = fmt.Sprintf("127.0.0.1:%d", a.base+o.id)
	}
	return o, nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	go func() { <-ctx.Done(); stop() }() // ikinci Ctrl+C süreci doğrudan öldürür
	os.Exit(run(ctx, os.Args[1:], os.Stderr))
}

// run çıkış kodunu döndürür: 0 temiz kapanış, 1 çalışma hatası, 2 bayrak hatası.
func run(ctx context.Context, args []string, errw io.Writer) int {
	o, err := parseFlags(args, errw)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintln(errw, "raftd:", err)
		return 2
	}
	return serve(ctx, o, openBolt, errw)
}

func openBolt(dir string) (storage.Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s, err := boltstore.Open(filepath.Join(dir, "raft.db"))
	if err != nil {
		return nil, err
	}
	return s, nil
}

// newRand her süreçte farklı tohumlanır: aynı tohum seçim zaman aşımlarını eşitlerdi.
func newRand() (*rand.Rand, error) {
	var b [16]byte
	if _, err := crand.Read(b[:]); err != nil {
		return nil, err
	}
	return rand.New(rand.NewPCG(binary.LittleEndian.Uint64(b[:8]), binary.LittleEndian.Uint64(b[8:]))), nil
}

// start düğümü ayağa kaldırır; hata dönerse açılan her şey kapatılmıştır.
func start(o options, open func(string) (storage.Store, error)) (*server.Server, string, string, error) {
	rng, err := newRand()
	if err != nil {
		return nil, "", "", err
	}
	store, err := open(o.data)
	if err != nil {
		return nil, "", "", err
	}
	tr, err := grpcx.New(grpcx.Config{ID: o.id, Listen: o.listen, Peers: o.peers, AllowRemote: o.allowRemote})
	if err != nil {
		return nil, "", "", errors.Join(fmt.Errorf("peer listener: %w", err), store.Close())
	}
	srv, err := server.Start(server.Config{
		ID: o.id, Peers: slices.Sorted(maps.Keys(o.peers)), Store: store, Transport: tr,
		Rand: rng, ReadIndex: o.readIndex, SnapshotEvery: o.snapshotEvery,
		EagerAppend: true, // K54: yazma kalp atışını beklemez
	})
	if err != nil {
		return nil, "", "", errors.Join(err, tr.Close(), store.Close())
	}
	api, err := grpcx.ServeAPI(o.api, o.allowRemote, srv)
	if err != nil {
		return nil, "", "", errors.Join(fmt.Errorf("api listener: %w", err), srv.Close())
	}
	srv.Attach(api) // Close: API → sürücü → taşıyıcı → depo
	return srv, tr.Addr(), api.Addr(), nil
}

func serve(ctx context.Context, o options, open func(string) (storage.Store, error), errw io.Writer) int {
	l := log.New(errw, fmt.Sprintf("raftd[%d] ", o.id), log.LstdFlags|log.Lmicroseconds)
	if o.allowRemote {
		l.Print("WARNING: -allow-remote: no TLS, no authentication; anyone who can reach these ports controls the cluster")
	}
	srv, peerAddr, apiAddr, err := start(o, open)
	if err != nil {
		l.Print("start: ", err)
		return 1
	}
	mode := "log"
	if o.readIndex {
		mode = "readindex"
	}
	l.Printf("ready peer=%s api=%s read=%s data=%s", peerAddr, apiAddr, mode, o.data)

	t := time.NewTicker(50 * time.Millisecond)
	defer t.Stop()
	var term, lead uint64
	var state raft.StateType
	for running := true; running; {
		select {
		case <-ctx.Done():
			running = false
		case <-srv.Done(): // ölümcül sürücü hatası (ör. Store)
			running = false
		case <-t.C:
			s, err := srv.Status(ctx)
			if err != nil {
				continue
			}
			if st := raft.StateType(s.State); s.Term != term || s.Lead != lead || st != state {
				term, lead, state = s.Term, s.Lead, st
				l.Printf("term=%d state=%s leader=%d commit=%d applied=%d", term, state, lead, s.Commit, s.Applied)
			}
		}
	}
	l.Print("shutting down")
	if err := srv.Close(); err != nil {
		l.Print("exit with error: ", err)
		return 1
	}
	l.Printf("stopped (dropped messages: %d)", srv.Dropped())
	return 0
}
