package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mvstii/raft-lab/cmd/internal/ctl"
	"github.com/mvstii/raft-lab/kv"
	"github.com/mvstii/raft-lab/raft"
	pb "github.com/mvstii/raft-lab/raft/raftpb"
	"github.com/mvstii/raft-lab/storage"
	"github.com/mvstii/raft-lab/transport/grpc/wire"
)

const childEnv = "RAFTD_TEST_CHILD"

// Test ikilisi childEnv ile raftd olarak yeniden çalıştırılır (gerçek süreç, gerçek kill).
func TestMain(m *testing.M) {
	if os.Getenv(childEnv) == "1" {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestFlagErrors(t *testing.T) {
	const peers = "1=127.0.0.1:7001,2=127.0.0.1:7002"
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"-peers", peers, "-data", "d"}, "-id"},
		{[]string{"-id", "1", "-data", "d"}, "-peers"},
		{[]string{"-id", "3", "-peers", peers, "-data", "d"}, "not listed"},
		{[]string{"-id", "1", "-peers", "1=127.0.0.1:1,1=127.0.0.1:2", "-data", "d"}, "duplicate id"},
		{[]string{"-id", "1", "-peers", "0=127.0.0.1:1", "-data", "d"}, "id"},
		{[]string{"-id", "1", "-peers", peers}, "-data"},
		{[]string{"-id", "1", "-peers", peers, "-data", "d", "-read", "stale"}, "-read"},
		{[]string{"-id", "1", "-peers", peers, "-data", "d", "extra"}, "unexpected"},
		{[]string{"-id", "60000", "-peers", "60000=127.0.0.1:1", "-data", "d"}, "-listen"},
	} {
		_, err := parseFlags(tc.args, io.Discard)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: err = %v, want %q", tc.args, err, tc.want)
		}
	}
	o, err := parseFlags([]string{"-id", "2", "-peers", peers, "-data", "d"}, io.Discard)
	if err != nil || o.listen != "127.0.0.1:7002" || o.api != "127.0.0.1:8002" || o.readIndex ||
		o.allowRemote || o.snapshotEvery == 0 {
		t.Fatalf("defaults: %+v %v", o, err)
	}
}

func TestRemoteListenNeedsConsent(t *testing.T) {
	for _, flag := range []string{"-listen", "-api"} {
		args := []string{"-id", "1", "-peers", "1=127.0.0.1:7001", "-data", t.TempDir(),
			"-listen", "127.0.0.1:0", "-api", "127.0.0.1:0", flag, "0.0.0.0:0"}
		var out syncBuffer
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		code := run(ctx, args, &out)
		cancel()
		if code != 1 {
			t.Errorf("%s: exit %d: %s", flag, code, out.String())
		}
	}
}

type badStore struct{}

func (badStore) Load() (storage.State, error) { return storage.State{}, nil }
func (badStore) Save(pb.HardState, *pb.Snapshot, []pb.Entry) error {
	return errors.New("disk on fire")
}
func (badStore) Close() error { return nil }

func TestStoreErrorExitsNonZero(t *testing.T) {
	o, err := parseFlags([]string{"-id", "1", "-peers", "1=127.0.0.1:7001", "-data", t.TempDir()}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	o.listen, o.api = "127.0.0.1:0", "127.0.0.1:0"
	var out syncBuffer
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	code := serve(ctx, o, func(string) (storage.Store, error) { return badStore{}, nil }, &out)
	if code != 1 || ctx.Err() != nil || !strings.Contains(out.String(), "disk on fire") {
		t.Fatalf("exit %d ctx %v: %s", code, ctx.Err(), out.String())
	}
}

func TestCancelShutsDownCleanly(t *testing.T) {
	dir := t.TempDir()
	args := []string{"-id", "1", "-peers", "1=127.0.0.1:7001", "-data", dir,
		"-listen", "127.0.0.1:0", "-api", "127.0.0.1:0"}
	for range 2 { // ikinci tur: depo kapatılmış olmalı (bolt kilidi)
		var out syncBuffer
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan int, 1)
		go func() { done <- run(ctx, args, &out) }()
		waitFor(t, "leader", func() bool { return strings.Contains(out.String(), "state=leader") })
		cancel()
		select {
		case code := <-done:
			if code != 0 {
				t.Fatalf("exit %d: %s", code, out.String())
			}
		case <-time.After(10 * time.Second):
			t.Fatal("shutdown hung")
		}
	}
}

// H6 (c): üretim yolu bug bayraklarına dokunmaz.
func TestNoBugHooks(t *testing.T) {
	dirs := []string{".", "../internal/ctl", "../raftctl", "../../server",
		"../../transport/grpc", "../../transport/grpc/wire", "../../storage/boltstore"}
	n := 0
	for _, d := range dirs {
		files, err := filepath.Glob(filepath.Join(d, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			tree, err := parser.ParseFile(token.NewFileSet(), f, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			n++
			for _, im := range tree.Imports {
				if strings.Contains(im.Path.Value, "raft-lab/sim") {
					t.Errorf("%s imports sim", f)
				}
			}
			ast.Inspect(tree, func(node ast.Node) bool {
				if id, ok := node.(*ast.Ident); ok {
					switch id.Name {
					case "NewWithBugs", "SetBugs", "Bugs":
						t.Errorf("%s uses %s", f, id.Name)
					}
				}
				return true
			})
		}
	}
	if n < 8 {
		t.Fatalf("only %d files scanned", n)
	}
}

// ---- gerçek süreçler ----

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout: %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// freeAddrs n boş loopback adresi seçer (kapatıp yeniden bağlanma arasında küçük yarış payı).
func freeAddrs(t *testing.T, n int) []string {
	t.Helper()
	var out []string
	for range n {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		out = append(out, l.Addr().String())
	}
	return out
}

type proc struct {
	cmd  *exec.Cmd
	args []string
	log  syncBuffer
}

func startProc(t *testing.T, args []string) *proc {
	t.Helper()
	p := &proc{cmd: exec.Command(os.Args[0], args...), args: args}
	p.cmd.Env = append(os.Environ(), childEnv+"=1")
	p.cmd.Stderr = &p.log
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return p
}

func (p *proc) kill() {
	if p.cmd.ProcessState == nil {
		_ = p.cmd.Process.Kill()
		_ = p.cmd.Wait()
	}
}

// leader verilen düğümlerden minTerm üstündeki lideri bekler.
func leader(t *testing.T, c *ctl.Cluster, ids []uint64, minTerm uint64) wire.Status {
	t.Helper()
	var lead wire.Status
	waitFor(t, "leader", func() bool {
		for _, id := range ids {
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			s, err := c.Status(ctx, id)
			cancel()
			if err == nil && raft.StateType(s.State) == raft.StateLeader && s.Term > minTerm {
				lead = s
				return true
			}
		}
		return false
	})
	return lead
}

func TestProcessCluster(t *testing.T) {
	for _, tc := range []struct {
		nodes int
		read  string
	}{{5, "log"}, {3, "readindex"}} {
		t.Run(tc.read, func(t *testing.T) { clusterScenario(t, tc.nodes, tc.read) })
	}
}

func clusterScenario(t *testing.T, n int, read string) {
	addrs := freeAddrs(t, 2*n)
	var peers []string
	api := map[uint64]string{}
	var ids []uint64
	for i := range n {
		id := uint64(i + 1)
		ids = append(ids, id)
		peers = append(peers, fmt.Sprintf("%d=%s", id, addrs[i]))
		api[id] = addrs[n+i]
	}
	root := t.TempDir()
	procs := map[uint64]*proc{}
	t.Cleanup(func() { // TempDir temizliğinden önce çalışır
		for id, p := range procs {
			p.kill()
			if t.Failed() {
				t.Logf("node %d:\n%s", id, p.log.String())
			}
		}
	})
	for i, id := range ids {
		s := strconv.FormatUint(id, 10)
		procs[id] = startProc(t, []string{"-id", s, "-peers", strings.Join(peers, ","),
			"-listen", addrs[i], "-api", api[id], "-data", filepath.Join(root, s),
			"-read", read, "-snapshot-every", "20"})
	}
	c, err := ctl.New(api)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	seq := uint64(0)
	do := func(op kv.Op, key, val string) string {
		t.Helper()
		seq++
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		r, err := c.Do(ctx, kv.Command{Op: op, Client: 42, Seq: seq, Key: []byte(key), Val: []byte(val)})
		if err != nil || r.Code != wire.CodeOK {
			t.Fatalf("op %d %q: %+v %v", op, key, r, err)
		}
		return string(r.Value)
	}
	do(kv.OpPut, "k", "v1")
	do(kv.OpAppend, "k", "+a")
	if got := do(kv.OpGet, "k", ""); got != "v1+a" {
		t.Fatalf("get = %q", got)
	}

	old := leader(t, c, ids, 0)
	procs[old.ID].kill()
	var rest []uint64
	for _, id := range ids {
		if id != old.ID {
			rest = append(rest, id)
		}
	}
	leader(t, c, rest, old.Term)
	if got := do(kv.OpGet, "k", ""); got != "v1+a" {
		t.Fatalf("after failover get = %q", got)
	}
	for i := range 30 { // snapshot eşiğini geç: ölü düğüm snapshot ile yakalar
		do(kv.OpPut, "n", strconv.Itoa(i))
	}

	procs[old.ID] = startProc(t, procs[old.ID].args)
	caughtUp := func(id, index uint64) bool {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		s, err := c.Status(ctx, id)
		return err == nil && s.Applied >= index
	}
	now := leader(t, c, ids, old.Term)
	waitFor(t, "restarted node catches up", func() bool { return caughtUp(old.ID, now.Applied) })

	// Tüm küme öldürülür, diskten döner.
	for _, p := range procs {
		p.kill()
	}
	for id, p := range procs {
		procs[id] = startProc(t, p.args)
	}
	if got := do(kv.OpGet, "k", ""); got != "v1+a" {
		t.Fatalf("after full restart k = %q", got)
	}
	if got := do(kv.OpGet, "n", ""); got != "29" {
		t.Fatalf("after full restart n = %q", got)
	}
}
