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
	snap                              pb.SnapshotMetadata // kırpılmış önek ucu (K23)
	prevSnap                          pb.SnapshotMetadata // son Advance edilen snapshot
	snapData                          []byte              // snap'in durum makinesi özeti (kopya)
	log                               []Entry             // log[k].Index == snap.Index+1+k
	stabled                           uint64              // diske yazıldığı bilinen ilk stabled girdi
	applied                           uint64              // Ready ile uygulanmak üzere verilip onaylanan
	electionTick, heartbeatTick       int
	electionElapsed, heartbeatElapsed int
	timeout                           int    // bu turun rastgele seçim zaman aşımı (tık)
	advGen                            uint64 // 1'den başlar, her Advance'te artar (K4)
	state                             StateType
	lead                              uint64
	rand                              Rand
	bugs                              Bugs          // K30
	votes                             []int8        // peer indeksli: 0 yok, 1 kabul, -1 red
	next, match                       []uint64      // lider: peer indeksli ilerleme (K8)
	readStates                        []ReadState   // onaylı, Advance'e kadar Ready'de kalır (K45)
	readSeq                           uint64        // ReadIndex turu: düğüm ömrü boyunca monoton, kalıcı değil (K46)
	ackSeq                            []uint64      // lider: peer indeksli, yankılanan en büyük tur
	reads                             []pendingRead // lider: onay bekleyenler (FIFO, seq artan)
	eager                             bool          // Config.EagerAppend (K54)
	inflight                          []uint64      // lider: peer indeksli, onayı beklenen son girdili iletinin ucu; 0 = boş
}

// ReadIndex (§6.4) o anki commit'i okuma indeksi olarak kaydeder ve yeni bir kalp
// atışı turu başlatır. Lider değilse veya kendi teriminde commit yoksa false (V6).
// Onay Ready.ReadStates ile gelir; liderlik kaybında bekleyen istek sessizce düşer.
func (n *node) ReadIndex(ctx uint64) bool {
	if n.state != StateLeader || n.term(n.hs.Commit) != n.hs.Term {
		return false
	}
	n.readSeq++
	n.reads = append(n.reads, pendingRead{ReadState{Index: n.hs.Commit, Ctx: ctx}, n.readSeq})
	n.bcastAppend()
	n.releaseReads() // tek düğüm: çoğunluk kendisi
	return true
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
		if m.Type == pb.MsgApp || m.Type == pb.MsgSnap {
			n.msgs = append(n.msgs, pb.Message{Type: pb.MsgAppResp, From: n.id, To: m.From, Term: n.hs.Term, Reject: true})
		}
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
	case pb.MsgApp:
		n.handleAppend(m)
	case pb.MsgSnap:
		n.handleSnapshot(m)
	case pb.MsgAppResp:
		n.handleAppendResp(m)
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

// Ready yan etkisizdir: Advance'e kadar aynı içeriği (artı yeni gelenleri) verir.
func (n *node) Ready() Ready {
	r := Ready{gen: n.advGen}
	hs := n.hs
	if n.bugs.Has(BugVoteNotPersisted) {
		hs.Vote = 0 // K30: yayılan HardState oyu içermez; bellek tutar
	}
	if hs != n.prevHS {
		r.HardState = hs
	}
	if n.snap != n.prevSnap {
		r.Snapshot = &Snapshot{Metadata: n.snap, Data: append([]byte(nil), n.snapData...)}
	}
	r.Entries = cloneEntries(n.log[n.stabled-n.snap.Index:])
	if len(n.msgs) > 0 {
		r.Messages = append([]pb.Message(nil), n.msgs...)
	}
	r.Committed = cloneEntries(n.log[max(n.applied, n.snap.Index)-n.snap.Index : n.hs.Commit-n.snap.Index])
	if len(n.readStates) > 0 {
		r.ReadStates = append([]ReadState(nil), n.readStates...)
	}
	return r
}

// Advance tam bir Ready→Advance çiftini onaylar; r'deki kadar ön eki siler.
// Eski/çift/fazla Ready panic eder. Girdiler yalnız hâlâ aynı (index, term) ise
// stabled'a sayılır (arada kesilip değiştirilmişse değil, K10).
func (n *node) Advance(r Ready) {
	if r.gen != n.advGen || len(r.Messages) > len(n.msgs) || len(r.ReadStates) > len(n.readStates) ||
		uint64(len(r.Committed)) > n.hs.Commit-n.applied {
		panic("raft: Advance with stale Ready")
	}
	if r.Snapshot != nil {
		n.prevSnap = r.Snapshot.Metadata
		n.applied = max(n.applied, r.Snapshot.Metadata.Index)
		n.stabled = max(n.stabled, r.Snapshot.Metadata.Index)
	}
	if !pb.IsEmptyHardState(r.HardState) {
		n.prevHS = r.HardState
	}
	n.msgs = n.msgs[len(r.Messages):]
	n.readStates = n.readStates[len(r.ReadStates):]
	for _, e := range r.Entries {
		if e.Index != n.stabled+1 || n.term(e.Index) != e.Term {
			if e.Index <= n.stabled {
				continue
			}
			break
		}
		n.stabled++
	}
	n.applied += uint64(len(r.Committed))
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
