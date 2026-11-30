package raft

import "sort"

// Log çoğaltma, lider tarafı (Raft §5.3, §5.4.2).

// becomeLeader next'i no-op'tan önceki lastIndex+1'e kurar (ilk MsgApp no-op'u da
// taşır), K7 gereği term'in no-op girdisini ekler.
func (n *node) becomeLeader() {
	n.state = StateLeader
	n.lead = n.id
	n.heartbeatElapsed = 0
	n.votes = nil
	n.next = make([]uint64, len(n.peers))
	n.match = make([]uint64, len(n.peers))
	for i := range n.next {
		n.next[i] = n.lastIndex() + 1
	}
	n.appendLocal(nil)
	n.bcastHeartbeat()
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
	return idx, n.hs.Term, true
}

// maybeCommit çoğunlukta olan en yüksek indeksi bulur; yalnız o girdi lider
// term'indeyse commit eder (§5.4.2). Commit ilerlediyse true.
func (n *node) maybeCommit() bool {
	sorted := append([]uint64(nil), n.match...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	q := len(n.peers)/2 + 1
	mci := sorted[len(sorted)-q]
	if mci > n.hs.Commit && n.term(mci) == n.hs.Term {
		n.hs.Commit = mci
		return true
	}
	return false
}
