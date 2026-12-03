// Command raftctl raftd kümesine put/get/append/status gönderir.
//
//	raftctl [-servers 1=host:port,...] [-timeout 5s] put KEY VAL | append KEY VAL | get KEY | status
package main

import (
	"context"
	crand "crypto/rand"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"time"

	"github.com/mvstii/raft-lab/cmd/internal/ctl"
	"github.com/mvstii/raft-lab/kv"
	"github.com/mvstii/raft-lab/raft"
	"github.com/mvstii/raft-lab/transport/grpc/wire"
)

// defaultServers raftd'nin -api varsayılanlarıdır (5 düğüm).
const defaultServers = "1=127.0.0.1:8001,2=127.0.0.1:8002,3=127.0.0.1:8003,4=127.0.0.1:8004,5=127.0.0.1:8005"

const usage = "usage: raftctl [flags] put KEY VAL | append KEY VAL | get KEY | status"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

// run çıkış kodu: 0 başarı, 1 işlem hatası, 2 kullanım hatası.
func run(ctx context.Context, args []string, out, errw io.Writer) int {
	fs := flag.NewFlagSet("raftctl", flag.ContinueOnError)
	fs.SetOutput(errw)
	servers := fs.String("servers", defaultServers, "API addresses: 1=host:port,...")
	timeout := fs.Duration("timeout", 5*time.Second, "overall deadline")
	client := fs.Uint64("client", 0, "client id for safe manual retry (with -seq; default random)")
	seq := fs.Uint64("seq", 0, "sequence number for safe manual retry (with -client)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	bad := func(msg string) int {
		fmt.Fprintln(errw, "raftctl:", msg)
		fmt.Fprintln(errw, usage)
		return 2
	}
	cmd := kv.Command{Client: *client, Seq: *seq}
	var want int
	switch fs.Arg(0) {
	case "put":
		cmd.Op, want = kv.OpPut, 3
	case "append":
		cmd.Op, want = kv.OpAppend, 3
	case "get":
		cmd.Op, want = kv.OpGet, 2
	case "status":
		want = 1
	default:
		return bad("missing or unknown command")
	}
	if fs.NArg() != want {
		return bad("wrong number of arguments for " + fs.Arg(0))
	}
	if (*client == 0) != (*seq == 0) {
		return bad("-client and -seq must be given together")
	}
	addrs, err := ctl.ParseAddrs(*servers)
	if err != nil {
		return bad("-servers: " + err.Error())
	}
	c, err := ctl.New(addrs)
	if err != nil {
		fmt.Fprintln(errw, "raftctl:", err)
		return 1
	}
	defer c.Close()
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	if want == 1 {
		return printStatus(ctx, c, out)
	}

	cmd.Key = []byte(fs.Arg(1))
	if want == 3 {
		cmd.Val = []byte(fs.Arg(2))
	}
	if cmd.Client == 0 {
		var b [8]byte
		if _, err := crand.Read(b[:]); err != nil {
			fmt.Fprintln(errw, "raftctl:", err)
			return 1
		}
		cmd.Client, cmd.Seq = binary.LittleEndian.Uint64(b[:])|1, 1
	}
	if _, err := kv.Encode(cmd); err != nil {
		return bad("key or value too large")
	}
	r, err := c.Do(ctx, cmd)
	switch {
	case err != nil:
		fmt.Fprintf(errw, "raftctl: %v\nretry safely with: -client %d -seq %d\n", err, cmd.Client, cmd.Seq)
	case r.Code == wire.CodeOK:
		if cmd.Op == kv.OpGet {
			fmt.Fprintf(out, "%s\n", r.Value)
		} else {
			fmt.Fprintln(out, "OK")
		}
		return 0
	case r.Code == wire.CodeStale:
		fmt.Fprintln(errw, "raftctl: stale sequence number for this client")
	case r.Code == wire.CodeStateFull:
		fmt.Fprintln(errw, "raftctl: state machine is full")
	default:
		fmt.Fprintln(errw, "raftctl: request rejected")
	}
	return 1
}

// printStatus her düğümü sorar; hiçbiri yanıt vermezse 1.
func printStatus(ctx context.Context, c *ctl.Cluster, out io.Writer) int {
	code := 1
	for _, id := range c.IDs() {
		actx, cancel := context.WithTimeout(ctx, time.Second)
		s, err := c.Status(actx, id)
		cancel()
		if err != nil {
			fmt.Fprintf(out, "node %d: unreachable: %v\n", id, err)
			continue
		}
		code = 0
		fmt.Fprintf(out, "node %d: state=%s term=%d leader=%d commit=%d applied=%d\n",
			s.ID, raft.StateType(s.State), s.Term, s.Lead, s.Commit, s.Applied)
	}
	return code
}
