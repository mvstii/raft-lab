package grpc

import (
	"sync"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

// peer bir eşin sınırlı gönderim kuyruğudur (K48).
type peer struct {
	addr  string
	ready chan struct{} // 1 tamponlu uyandırma

	mu      sync.Mutex
	q       []pb.Message
	size    int
	hasSnap bool // kuyrukta MsgSnap var (en çok 1)
	down    bool // geri çekilmede: gelen düşer
	full    uint64
	lost    uint64
}

// msgSize iletinin kuyrukta tuttuğu yaklaşık bayt.
func msgSize(m pb.Message) int {
	n := 128
	for _, e := range m.Entries {
		n += 32 + len(e.Data)
	}
	if m.Snapshot != nil {
		n += len(m.Snapshot.Data)
	}
	return n
}

// push bloklanmadan kuyruğa koyar; düşürdüyse false.
func (p *peer) push(m pb.Message) bool {
	n, snap := msgSize(m), m.Type == pb.MsgSnap
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.down {
		p.lost++
		return false
	}
	if len(p.q) >= maxQueueMsgs || p.size+n > maxQueueBytes || snap && p.hasSnap {
		p.full++
		return false
	}
	p.q = append(p.q, m)
	p.size += n
	p.hasSnap = p.hasSnap || snap
	select {
	case p.ready <- struct{}{}:
	default:
	}
	return true
}

func (p *peer) pop() (pb.Message, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.q) == 0 {
		return pb.Message{}, false
	}
	m := p.q[0]
	p.q[0] = pb.Message{} // dizinin tuttuğu veriyi bırak
	p.q = p.q[1:]
	p.size -= msgSize(m)
	if m.Type == pb.MsgSnap {
		p.hasSnap = false
	}
	return m, true
}

// setDown(true) kuyruktakileri de düşürür.
func (p *peer) setDown(down bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.down = down
	if down {
		p.lost += uint64(len(p.q))
		p.q, p.size, p.hasSnap = nil, 0, false
	}
}

func (p *peer) countLost() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lost++
}
