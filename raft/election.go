package raft

// Seçim mantığı (Raft §5.2). Çekirdek I/O'suzdur; rastgelelik Config.Rand'dan gelir.

// resetElectionTimer sayacı sıfırlar ve zaman aşımını [ET, 2ET-1] tıkta yeniden çeker.
func (n *node) resetElectionTimer() {
	n.electionElapsed = 0
	n.timeout = n.electionTick + int(n.rand.Uint64N(uint64(n.electionTick)))
}

// tickElection follower/aday için bir tık sayar; süre dolunca seçim başlatır.
func (n *node) tickElection() {
	n.electionElapsed++
	if n.electionElapsed >= n.timeout {
		n.campaign()
	}
}

// becomeFollower §5.1: daha yüksek term'e geçişte oy sıfırlanır; aynı term'de korunur.
func (n *node) becomeFollower(term, lead uint64) {
	if term > n.hs.Term {
		n.hs.Term = term
		n.hs.Vote = 0
	}
	n.state = StateFollower
	n.lead = lead
	n.resetElectionTimer()
}

// campaign aday olur ve oy ister.
func (n *node) campaign() {
	n.becomeCandidate()
}

func (n *node) becomeCandidate() {
	n.state = StateCandidate
	n.hs.Term++
	n.lead = 0
	n.resetElectionTimer()
}
