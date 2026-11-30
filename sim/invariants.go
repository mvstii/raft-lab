package sim

import (
	"sort"
	"strconv"

	"github.com/mvstii/raft-lab/raft"
)

// InvariantError bir güvenlik değişmezinin ihlalidir.
type InvariantError struct {
	Name   string
	TMs    int64
	Detail string
}

func (e *InvariantError) Error() string {
	return "sim: invariant " + e.Name + " violated at t=" + strconv.FormatInt(e.TMs, 10) + "ms: " + e.Detail
}

type termLeader struct {
	term, leader uint64
}

type voteRec struct {
	term, vote uint64
}

// invariants ElectionSafety, TermMonotonic ve VoteOnce denetler. Map yok: sıralı dilimler.
type invariants struct {
	leaders []termLeader // term'e göre sıralı; ölü liderin kaydı silinmez
	maxTerm []uint64     // düğüm başına (enkarnasyonlar arası)
	vote    []voteRec    // düğüm başına son (term, oy>0)
}

func newInvariants(nodes int) *invariants {
	return &invariants{maxTerm: make([]uint64, nodes), vote: make([]voteRec, nodes)}
}

// check düğümün yeni durumunu denetler; ihlalde (ad, ayrıntı) döner.
func (v *invariants) check(id uint64, st raft.Status) (name, detail string) {
	i := id - 1
	if st.Term < v.maxTerm[i] {
		return "TermMonotonic", "node " + u(id) + " term " + u(v.maxTerm[i]) + " -> " + u(st.Term)
	}
	v.maxTerm[i] = st.Term
	if r := v.vote[i]; st.Vote != 0 && r.vote != 0 && r.term == st.Term && r.vote != st.Vote {
		return "VoteOnce", "node " + u(id) + " term " + u(st.Term) + " vote " + u(r.vote) + " -> " + u(st.Vote)
	}
	if st.Vote != 0 {
		v.vote[i] = voteRec{st.Term, st.Vote}
	}
	if st.State == raft.StateLeader {
		k := sort.Search(len(v.leaders), func(j int) bool { return v.leaders[j].term >= st.Term })
		if k < len(v.leaders) && v.leaders[k].term == st.Term {
			if v.leaders[k].leader != id {
				return "ElectionSafety", "term " + u(st.Term) + " leaders " + u(v.leaders[k].leader) + " and " + u(id)
			}
			return "", ""
		}
		v.leaders = append(v.leaders, termLeader{})
		copy(v.leaders[k+1:], v.leaders[k:])
		v.leaders[k] = termLeader{st.Term, id}
	}
	return "", ""
}

func u(x uint64) string { return strconv.FormatUint(x, 10) }
