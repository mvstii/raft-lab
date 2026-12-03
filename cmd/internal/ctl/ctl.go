// Package ctl raftd kümesinin istemci tarafıdır (raftctl, raftbench): adres listesi
// ayrıştırma, lider yönlendirme ve aynı client/seq ile yeniden deneme.
package ctl

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/mvstii/raft-lab/kv"
	grpcx "github.com/mvstii/raft-lab/transport/grpc"
	"github.com/mvstii/raft-lab/transport/grpc/wire"
)

const (
	attemptTimeout = time.Second // yanıt vermeyen düğümde takılma sınırı
	retryDelay     = 20 * time.Millisecond
)

// ParseAddrs "1=host:port,2=host:port" listesini çözer.
func ParseAddrs(s string) (map[uint64]string, error) {
	if strings.TrimSpace(s) == "" {
		return nil, errors.New("empty address list")
	}
	out := map[uint64]string{}
	used := map[string]bool{}
	for item := range strings.SplitSeq(s, ",") {
		k, addr, ok := strings.Cut(strings.TrimSpace(item), "=")
		if !ok {
			return nil, fmt.Errorf("entry %q: want id=host:port", item)
		}
		id, err := strconv.ParseUint(k, 10, 64)
		if err != nil || id == 0 {
			return nil, fmt.Errorf("entry %q: id must be a positive integer", item)
		}
		if _, port, err := net.SplitHostPort(addr); err != nil || port == "" {
			return nil, fmt.Errorf("entry %q: address must be host:port", item)
		}
		if _, dup := out[id]; dup {
			return nil, fmt.Errorf("duplicate id %d", id)
		}
		if used[addr] {
			return nil, fmt.Errorf("duplicate address %s", addr)
		}
		out[id], used[addr] = addr, true
	}
	return out, nil
}

// Cluster bir kümenin API istemcisidir. Eşzamanlı kullanılamaz: her istemci
// goroutine'i kendi Cluster'ını açar.
type Cluster struct {
	ids     []uint64 // artan sırada
	clients map[uint64]*grpcx.Client
	leader  uint64 // 0 = bilinmiyor
	next    int    // lider bilinmiyorken sıradaki düğüm
	sent    uint64 // gönderilen Do denemesi
}

// Attempts bu istemcinin gönderdiği toplam Do denemesi (yönlendirme ve tekrar dahil).
func (c *Cluster) Attempts() uint64 { return c.sent }

// New API adreslerine tembel bağlantı kurar.
func New(api map[uint64]string) (*Cluster, error) {
	if len(api) == 0 {
		return nil, errors.New("empty address list")
	}
	c := &Cluster{ids: slices.Sorted(maps.Keys(api)), clients: map[uint64]*grpcx.Client{}}
	for _, id := range c.ids {
		cl, err := grpcx.Dial(api[id])
		if err != nil {
			_ = c.Close()
			return nil, fmt.Errorf("node %d: %w", id, err)
		}
		c.clients[id] = cl
	}
	return c, nil
}

// IDs düğüm kimlikleri (artan).
func (c *Cluster) IDs() []uint64 { return slices.Clone(c.ids) }

// Status tek düğümün durumunu sorar.
func (c *Cluster) Status(ctx context.Context, id uint64) (wire.Status, error) {
	cl := c.clients[id]
	if cl == nil {
		return wire.Status{}, fmt.Errorf("unknown node %d", id)
	}
	return cl.Status(ctx)
}

// Do isteği lidere ulaştırana veya ctx bitene dek dener. Her denemede AYNI client/seq
// gider (oturum tekilleştirir, K33). Dönen yanıt kesindir (OK, Stale, BadRequest,
// StateFull); ctx hatasında yazmanın uygulanıp uygulanmadığı BİLİNMEZ.
func (c *Cluster) Do(ctx context.Context, cmd kv.Command) (wire.Response, error) {
	var last error
	hinted := false
	for {
		id := c.leader
		if id == 0 {
			id = c.ids[c.next%len(c.ids)]
		}
		actx, cancel := context.WithTimeout(ctx, attemptTimeout)
		c.sent++
		r, err := c.clients[id].Do(actx, cmd)
		cancel()
		switch {
		case err != nil:
			if status.Code(err) == codes.ResourceExhausted { // boyut sınırı: tekrarı anlamsız
				return wire.Response{}, fmt.Errorf("node %d: %w", id, err)
			}
			last = fmt.Errorf("node %d: %w", id, err)
		case r.Code == wire.CodeOK || r.Code == wire.CodeStale ||
			r.Code == wire.CodeBadRequest || r.Code == wire.CodeStateFull:
			c.leader = id
			return r, nil
		case r.Code == wire.CodeNotLeader && r.Leader != id && c.clients[r.Leader] != nil:
			last = fmt.Errorf("node %d: not leader (hint %d)", id, r.Leader)
			c.leader = r.Leader
			if !hinted { // ilk ipucu beklemeden izlenir; ping-pong beklemeye düşer
				hinted = true
				continue
			}
		default:
			last = fmt.Errorf("node %d: code %d", id, r.Code)
		}
		if err != nil || r.Code != wire.CodeNotLeader || r.Leader == id || c.clients[r.Leader] == nil {
			c.leader = 0 // geçerli ipucu yok: sıradaki düğüm
			c.next++
		}
		hinted = false
		select {
		case <-ctx.Done():
			return wire.Response{}, fmt.Errorf("outcome unknown: %w (last: %v)", ctx.Err(), last)
		case <-time.After(retryDelay):
		}
	}
}

// Close bağlantıları kapatır.
func (c *Cluster) Close() error {
	var errs []error
	for _, cl := range c.clients {
		errs = append(errs, cl.Close())
	}
	return errors.Join(errs...)
}
