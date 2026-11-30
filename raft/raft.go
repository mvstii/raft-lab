package raft

import pb "github.com/mvstii/raft-lab/raft/raftpb"

// node boş çekirdektir: tek gerçek kural Raft §5.1 (daha yüksek terim görünce
// terime geç, oyu sıfırla). Seçim ve çoğaltma H2-H3'tedir.
type node struct {
	id                                uint64
	peers                             []uint64 // sıralı
	hs                                pb.HardState
	prevHS                            pb.HardState // son Advance edilen (diskte olduğu bilinen)
	msgs                              []pb.Message
	log                               []Entry // geri yüklenen kalıcı log (H3te büyür)
	unstable                          []Entry
	committed                         []Entry
	electionTick, heartbeatTick       int
	electionElapsed, heartbeatElapsed int
	timeout                           int    // bu turun rastgele seçim zaman aşımı (tık)
	advGen                            uint64 // 1'den başlar, her Advance'te artar (K4)
	state                             StateType
	lead                              uint64
	rand                              Rand
	votes                             []int8 // peer indeksli: 0 yok, 1 kabul, -1 red
}

func (n *node) Step(m pb.Message) error {
	if m.Type == pb.MsgNone {
		return ErrBadMessage
	}
	if m.To != n.id {
		return ErrWrongNode
	}
	if m.From == 0 || m.From == n.id || !hasPeer(n.peers, m.From) {
		return ErrUnknownPeer
	}
	if m.Term > n.hs.Term {
		n.becomeFollower(m.Term, 0) // §5.1
	} else if m.Term < n.hs.Term {
		if m.Type == pb.MsgHeartbeat {
			n.msgs = append(n.msgs, pb.Message{Type: pb.MsgHeartbeatResp, From: n.id, To: m.From, Term: n.hs.Term, Reject: true})
		}
		if m.Type == pb.MsgVote {
			n.msgs = append(n.msgs, pb.Message{Type: pb.MsgVoteResp, From: n.id, To: m.From, Term: n.hs.Term, Reject: true})
		}
		return nil
	}
	switch m.Type {
	case pb.MsgVote:
		n.handleVote(m)
	case pb.MsgHeartbeat:
		n.handleHeartbeat(m)
	case pb.MsgVoteResp:
		n.handleVoteResp(m)
	}
	return nil
}

func (n *node) Tick() {
	if n.state == StateLeader {
		n.tickHeartbeat()
		return
	}
	n.tickElection()
}

func (n *node) Propose(cmd []byte) (index, term uint64, ok bool) { return 0, 0, false }

// Ready yan etkisizdir: Advance'e kadar aynı içeriği (artı yeni gelenleri) verir.
func (n *node) Ready() Ready {
	r := Ready{gen: n.advGen}
	if n.hs != n.prevHS {
		r.HardState = n.hs
	}
	r.Entries = cloneEntries(n.unstable)
	if len(n.msgs) > 0 {
		r.Messages = append([]pb.Message(nil), n.msgs...)
	}
	r.Committed = cloneEntries(n.committed)
	return r
}

// Advance tam bir Ready→Advance çiftini onaylar; r'deki kadar ön eki siler.
// Eski/çift/fazla Ready panic eder.
func (n *node) Advance(r Ready) {
	if r.gen != n.advGen || r.Snapshot != nil || len(r.Messages) > len(n.msgs) ||
		len(r.Entries) > len(n.unstable) || len(r.Committed) > len(n.committed) {
		panic("raft: Advance with stale Ready")
	}
	if !pb.IsEmptyHardState(r.HardState) {
		n.prevHS = r.HardState
	}
	n.msgs = n.msgs[len(r.Messages):]
	n.unstable = n.unstable[len(r.Entries):]
	n.committed = n.committed[len(r.Committed):]
	n.advGen++
}

func cloneEntries(es []Entry) []Entry {
	if len(es) == 0 {
		return nil
	}
	return append([]Entry(nil), es...)
}

func (n *node) Status() Status {
	return Status{ID: n.id, Term: n.hs.Term, Vote: n.hs.Vote, Lead: n.lead, State: n.state}
}
