package raft

import (
	"sort"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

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

// campaign aday olur ve oy ister; tek düğümde anında lider olur.
func (n *node) campaign() {
	n.becomeCandidate()
	n.votes = make([]int8, len(n.peers))
	n.votes[n.peerIndex(n.id)] = 1
	if n.quorumGranted() {
		n.becomeLeader()
		return
	}
	lt, li := n.lastLog()
	for _, p := range n.peers {
		if p == n.id {
			continue
		}
		n.msgs = append(n.msgs, pb.Message{Type: pb.MsgVote, From: n.id, To: p, Term: n.hs.Term, LogTerm: lt, Index: li})
	}
}

func (n *node) becomeCandidate() {
	n.state = StateCandidate
	n.hs.Term++
	n.hs.Vote = n.id
	n.lead = 0
	n.resetElectionTimer()
}

func (n *node) becomeLeader() {
	n.state = StateLeader
	n.lead = n.id
	n.heartbeatElapsed = 0
	n.votes = nil
	n.bcastHeartbeat()
}

// lastLog son log girdisinin term ve indeksini döner (boş log: 0, 0).
func (n *node) lastLog() (term, index uint64) {
	if len(n.log) == 0 {
		return 0, 0
	}
	e := n.log[len(n.log)-1]
	return e.Term, e.Index
}

// handleVote §5.2 + §5.4.1 (K2). m.Term == n.hs.Term varsayılır.
func (n *node) handleVote(m pb.Message) {
	lt, li := n.lastLog()
	upToDate := m.LogTerm > lt || (m.LogTerm == lt && m.Index >= li)
	grant := (n.hs.Vote == 0 || n.hs.Vote == m.From) && upToDate
	if grant {
		n.hs.Vote = m.From
		n.resetElectionTimer()
	}
	n.msgs = append(n.msgs, pb.Message{Type: pb.MsgVoteResp, From: n.id, To: m.From, Term: n.hs.Term, Reject: !grant})
}

func (n *node) peerIndex(id uint64) int {
	return sort.Search(len(n.peers), func(i int) bool { return n.peers[i] >= id })
}

func (n *node) quorumGranted() bool {
	g := 0
	for _, v := range n.votes {
		if v > 0 {
			g++
		}
	}
	return g >= len(n.peers)/2+1
}

// handleVoteResp yalnız aynı term'deki adayda sayar (düşük term Step'te elenir).
func (n *node) handleVoteResp(m pb.Message) {
	if n.state != StateCandidate || m.Term != n.hs.Term {
		return
	}
	i := n.peerIndex(m.From)
	if n.votes[i] != 0 {
		return
	}
	if m.Reject {
		n.votes[i] = -1
		return
	}
	n.votes[i] = 1
	if n.quorumGranted() {
		n.becomeLeader()
	}
}

// tickHeartbeat lider için: her HeartbeatTick'te kalp atışı yayınlar.
func (n *node) tickHeartbeat() {
	n.heartbeatElapsed++
	if n.heartbeatElapsed >= n.heartbeatTick {
		n.heartbeatElapsed = 0
		n.bcastHeartbeat()
	}
}

func (n *node) bcastHeartbeat() {
	for _, p := range n.peers {
		if p == n.id {
			continue
		}
		n.msgs = append(n.msgs, pb.Message{Type: pb.MsgHeartbeat, From: n.id, To: p, Term: n.hs.Term})
	}
}

// handleHeartbeat m.Term == n.hs.Term varsayılır (yüksek term Step'te follower yaptı).
// Aynı term'de başka liderin kalp atışı lidere gelirse yok sayılır (K5).
func (n *node) handleHeartbeat(m pb.Message) {
	switch n.state {
	case StateLeader:
		return
	case StateCandidate:
		n.becomeFollower(n.hs.Term, m.From)
	default:
		n.lead = m.From
		n.resetElectionTimer()
	}
}
