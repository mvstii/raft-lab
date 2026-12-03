package raft

import (
	"sort"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

// Log çoğaltma, lider tarafı (Raft §5.3, §5.4.2).

// pendingRead liderlik onayı bekleyen bir ReadIndex isteğidir (K46).
type pendingRead struct {
	ReadState
	seq uint64 // isteğin turu; çoğunluk ≥ seq yankılayınca onaylanır
}

// becomeLeader next'i no-op'tan önceki lastIndex+1'e kurar (ilk MsgApp no-op'u da
// taşır), K7 gereği term'in no-op girdisini ekler.
func (n *node) becomeLeader() {
	n.state = StateLeader
	n.lead = n.id
	n.heartbeatElapsed = 0
	n.votes = nil
	n.next = make([]uint64, len(n.peers))
	n.match = make([]uint64, len(n.peers))
	n.ackSeq = make([]uint64, len(n.peers))
	n.inflight = make([]uint64, len(n.peers))
	for i := range n.next {
		n.next[i] = n.lastIndex() + 1
	}
	n.appendLocal(nil)
	n.bcastAppend()
}

// appendLocal lider logunun sonuna bir girdi ekler (data sahiplenilir) ve kendi
// match'ini ilerletir; tek düğümde hemen commit olabilir.
func (n *node) appendLocal(data []byte) uint64 {
	idx := n.lastIndex() + 1
	n.log = append(n.log, Entry{Term: n.hs.Term, Index: idx, Data: data})
	n.match[n.peerIndex(n.id)] = idx
	n.maybeCommit()
	return idx
}

// Propose lider değilse veya komut boşsa (0,0,false) döner. Data kopyalanır.
func (n *node) Propose(cmd []byte) (index, term uint64, ok bool) {
	if n.state != StateLeader || len(cmd) == 0 {
		return 0, 0, false
	}
	idx := n.appendLocal(append([]byte(nil), cmd...))
	for i, p := range n.peers {
		if p != n.id {
			n.eagerAppend(i)
		}
	}
	return idx, n.hs.Term, true
}

// maybeCommit çoğunlukta olan en yüksek indeksi bulur; yalnız o girdi lider
// term'indeyse commit eder (§5.4.2). Commit ilerlediyse true.
func (n *node) maybeCommit() bool {
	sorted := append([]uint64(nil), n.match...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	q := len(n.peers)/2 + 1
	mci := sorted[len(sorted)-q]
	if mci > n.hs.Commit && (n.term(mci) == n.hs.Term || n.bugs.Has(BugCommitOldTerm)) {
		n.hs.Commit = mci
		return true
	}
	return false
}

// releaseReads çoğunluğun (kendisi = readSeq) onayladığı turlardaki bekleyen
// okumaları FIFO sırayla ReadStates'e taşır (K46).
func (n *node) releaseReads() {
	if len(n.reads) == 0 {
		return
	}
	sorted := append([]uint64(nil), n.ackSeq...)
	sorted[n.peerIndex(n.id)] = n.readSeq
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	q := len(n.peers)/2 + 1
	acked := sorted[len(sorted)-q]
	if n.bugs.Has(BugReadNoQuorum) {
		acked = n.readSeq // K30: çoğunluk ackını bekleme
	}
	k := 0
	for ; k < len(n.reads) && n.reads[k].seq <= acked; k++ {
		n.readStates = append(n.readStates, n.reads[k].ReadState)
	}
	n.reads = n.reads[k:]
}

const maxAppBatch = 64

// bcastAppend her peer'e MsgApp yollar (K8: kalp atışı ve çoğaltma tek mesaj).
func (n *node) bcastAppend() {
	for i, p := range n.peers {
		if p != n.id {
			n.sendAppend(i)
		}
	}
}

// sendAppend peer i'ye next[i]'den başlayan en çok 64 girdiyi prev denetimiyle yollar.
func (n *node) sendAppend(i int) {
	prev := n.next[i] - 1
	if prev < n.snap.Index { // gereken önek kırpılmış: parçasız snapshot (K24)
		n.msgs = append(n.msgs, pb.Message{Type: pb.MsgSnap, From: n.id, To: n.peers[i], Term: n.hs.Term,
			Index: n.snap.Index, Commit: n.hs.Commit, Context: n.readSeq,
			Snapshot: &Snapshot{Metadata: n.snap, Data: append([]byte(nil), n.snapData...)}})
		n.next[i] = n.snap.Index + 1 // iyimser; yanıt gelmezse kalp atışı geri sarar
		n.markInflight(i, n.snap.Index)
		return
	}
	var es []Entry
	if last := n.lastIndex(); n.next[i] <= last {
		hi := last
		if hi-prev > maxAppBatch {
			hi = prev + maxAppBatch
		}
		es = append(es, n.log[prev-n.snap.Index:hi-n.snap.Index]...)
		n.markInflight(i, hi)
	}
	n.msgs = append(n.msgs, pb.Message{Type: pb.MsgApp, From: n.id, To: n.peers[i], Term: n.hs.Term,
		LogTerm: n.term(prev), Index: prev, Entries: es, Commit: n.hs.Commit, Context: n.readSeq})
}

// markInflight peer i'ye giden son iletinin ucunu kaydeder (yalnız EagerAppend).
func (n *node) markInflight(i int, hi uint64) {
	if n.eager {
		n.inflight[i] = hi
	}
}

// eagerAppend EagerAppend açıkken, uçuşta ileti yoksa ve gönderilecek girdi varsa peer
// i'ye kalp atışını beklemeden yollar (K54). Kırpılmış öneki onaylamamış eşe
// (match < snap.Index) dokunmaz: MsgSnap yalnız kalp atışı/ReadIndex/red yolundan gider.
func (n *node) eagerAppend(i int) {
	if n.eager && n.inflight[i] == 0 && n.next[i] <= n.lastIndex() && n.match[i] >= n.snap.Index {
		n.sendAppend(i)
	}
}

// handleAppend follower tarafı (§5.3). m.Term == n.hs.Term varsayılır (düşük term
// Step'te reddedildi, yüksek term follower yaptı). Bozuk veya commit'i kesecek
// MsgApp yanıtsız yok sayılır (K12).
func (n *node) handleAppend(m pb.Message) {
	if !wellFormedApp(m) {
		return
	}
	switch n.state {
	case StateLeader:
		return // aynı term'de ikinci lider yok; yok say (K5)
	case StateCandidate:
		n.becomeFollower(n.hs.Term, m.From)
	default:
		n.lead = m.From
		n.resetElectionTimer()
	}
	resp := pb.Message{Type: pb.MsgAppResp, From: n.id, To: m.From, Term: n.hs.Term, Context: m.Context}
	if m.Index < n.snap.Index { // önek zaten snapshot'ta: başarı, ack = commit (K25)
		resp.Index = n.hs.Commit
		n.msgs = append(n.msgs, resp)
		return
	}
	if !n.matchTerm(m.Index, m.LogTerm) {
		resp.Reject, resp.Index = true, m.Index
		if m.Index > n.lastIndex() {
			resp.RejectHint = n.lastIndex() + 1
		} else {
			ct := n.term(m.Index)
			first := m.Index
			for first > 1 && n.term(first-1) == ct {
				first--
			}
			resp.LogTerm, resp.RejectHint = ct, first
		}
		n.msgs = append(n.msgs, resp)
		return
	}
	// m.Index ≤ lastIndex burada garanti; toplama güvenli.
	if !n.truncateAppend(m.Entries) {
		return
	}
	lastNew := m.Index + uint64(len(m.Entries))
	if c := min(m.Commit, lastNew); c > n.hs.Commit {
		n.hs.Commit = c
	}
	resp.Index = lastNew
	n.msgs = append(n.msgs, resp)
}

// wellFormedApp girdilerin m.Index+1'den ardışık, term'lerinin 1..m.Term olduğunu doğrular.
func wellFormedApp(m pb.Message) bool {
	for i, e := range m.Entries {
		if e.Index <= m.Index || e.Index-m.Index != uint64(i)+1 || e.Term == 0 || e.Term > m.Term {
			return false
		}
	}
	return true
}

// handleAppendResp lider tarafı: yalnız aynı term'de ve liderken işlenir.
// Başarı: match=max, next=max(next, match+1), commit dene. Red (K9): yalnız
// m.Index==next-1 ve match'in üstündeyse geri sar, hemen yeniden gönder.
func (n *node) handleAppendResp(m pb.Message) {
	if n.state != StateLeader || m.Term != n.hs.Term {
		return
	}
	i := n.peerIndex(m.From)
	// Aynı term'deki her yanıt (red dahil) liderlik onayıdır; erken dönüşlerden önce say (K46).
	// Context > readSeq hiç gönderilmemiş turdur (bozuk/sahte yanıt): sayılmaz.
	if m.Context > n.ackSeq[i] && m.Context <= n.readSeq {
		n.ackSeq[i] = m.Context
		n.releaseReads()
	}
	if !m.Reject {
		if m.Index > n.lastIndex() || m.Index <= n.match[i] {
			return
		}
		n.match[i] = m.Index
		n.next[i] = max(n.next[i], m.Index+1)
		if n.eager && m.Index >= n.inflight[i] { // daha eski bir iletinin ackı ikinci zincir açmaz
			n.inflight[i] = 0
		}
		n.maybeCommit()
		n.eagerAppend(i)
		return
	}
	if m.Index != n.next[i]-1 || m.Index <= n.match[i] {
		return
	}
	nn := m.RejectHint
	if m.LogTerm != 0 {
		for j := n.lastIndex(); j > n.snap.Index; j-- {
			if n.term(j) == m.LogTerm {
				nn = j + 1
				break
			}
			if n.term(j) < m.LogTerm {
				break
			}
		}
	}
	nn = min(nn, m.Index)
	n.next[i] = max(nn, n.match[i]+1)
	n.sendAppend(i)
}
