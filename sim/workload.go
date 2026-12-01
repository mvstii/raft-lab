package sim

import "github.com/mvstii/raft-lab/raft"

// scheduleProposal sonraki öneriyi workStream ile planlar; UntilMs sonrası planlamaz.
func (s *Sim) scheduleProposal() {
	w := s.cfg.Workload
	at := s.now + s.randRange(s.workRng, 1, 2*w.ProposeMeanMs)
	if w.UntilMs > 0 && at > w.UntilMs {
		return
	}
	s.push(event{at: at, kind: evPropose})
}

// propose rastgele canlı düğüme öneri yollar; lider değilse bir kez Lead'e yönlenir.
// Çekim sırası sabit: önce düğüm seçimi, sonra (defer) sonraki aralık.
func (s *Sim) propose() error {
	defer s.scheduleProposal()
	var live []uint64
	for _, id := range s.peers {
		if s.nodes[id-1] != nil {
			live = append(live, id)
		}
	}
	if len(live) == 0 {
		return nil
	}
	s.propN++
	data := "p" + u(s.propN)
	id := live[s.workRng.IntN(len(live))]
	if st := s.nodes[id-1].Status(); st.State != raft.StateLeader {
		if st.Lead == 0 || st.Lead == id || s.nodes[st.Lead-1] == nil {
			s.emit(Event{Node: id, Kind: KindPropose, Note: "drop " + data})
			return nil
		}
		id = st.Lead
	}
	idx, term, ok := s.nodes[id-1].Propose([]byte(data))
	note := "reject " + data
	if ok {
		note = "ok " + data
	}
	s.emit(Event{Node: id, Kind: KindPropose, Term: term, Index: idx, Note: note})
	return s.drain(id)
}
