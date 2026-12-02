package sim

import (
	"sort"
	"strconv"

	"github.com/mvstii/raft-lab/raft"
	pb "github.com/mvstii/raft-lab/raft/raftpb"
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
	// Disk tarafı (K17, R3): revive'da sıfırlanmaz; afterSave denetler.
	diskTerm []uint64
	diskVote []voteRec

	committed []commitRec // indeks-1; ilk commit edilen girdi (I5, I6)
	applied   []applyRec  // indeks-1; ilk uygulanan (term, veri) (I6)
	lastApply []uint64    // düğüm başına bu enkarnasyonda son uygulanan indeks (I8)

	// allowUnrecordedLead yalnız testler içindir: elle mesaj enjekte eden testler
	// lidersiz bir term'de Lead!=0 üretir; bayrak kapalıyken bu LeadConsistency ihlalidir.
	allowUnrecordedLead bool
}

// commitRec bir girdinin ilk commit kaydıdır. at: commit'i ilk kalıcılaştıran
// düğümün o andaki term'i (commit'i önce lider ilerletir) = committedAt (R3).
type commitRec struct{ term, at, dh uint64 }

type applyRec struct{ term, dh uint64 }

func newInvariants(nodes int) *invariants {
	return &invariants{maxTerm: make([]uint64, nodes), vote: make([]voteRec, nodes), diskTerm: make([]uint64, nodes), diskVote: make([]voteRec, nodes), lastApply: make([]uint64, nodes)}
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
	if st.State == raft.StateFollower && st.Lead != 0 {
		k := sort.Search(len(v.leaders), func(j int) bool { return v.leaders[j].term >= st.Term })
		// Kayıtsız term yalnız test bayrağıyla atlanır: elle enjekte edilen mesajlı testler lidersiz Lead üretir.
		if k < len(v.leaders) && v.leaders[k].term == st.Term {
			if v.leaders[k].leader != st.Lead {
				return "LeadConsistency", "node " + u(id) + " term " + u(st.Term) + " lead " + u(st.Lead) + ", recorded leader " + u(v.leaders[k].leader)
			}
		} else if !v.allowUnrecordedLead {
			return "LeadConsistency", "node " + u(id) + " term " + u(st.Term) + " lead " + u(st.Lead) + ", no recorded leader"
		}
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

// afterSave bir Save'den sonra diski denetler (I4, I6, I7). firstNew: bu Save'in
// yazdığı en küçük indeks (0: girdi yok); prevCommit: Save öncesi diskteki Commit;
// nodeTerm: düğümün o anki term'i.
func (v *invariants) afterSave(id uint64, disks []memDisk, prevCommit, nodeTerm, firstNew uint64) (name, detail string) {
	d := &disks[id-1]
	i := id - 1
	if d.hs.Term < v.diskTerm[i] {
		return "TermMonotonic", "disk node " + u(id) + " term " + u(v.diskTerm[i]) + " -> " + u(d.hs.Term)
	}
	v.diskTerm[i] = d.hs.Term
	if r := v.diskVote[i]; r.vote != 0 && r.term == d.hs.Term && r.vote != d.hs.Vote {
		return "VoteOnce", "disk node " + u(id) + " term " + u(d.hs.Term) + " vote " + u(r.vote) + " -> " + u(d.hs.Vote)
	}
	if d.hs.Vote != 0 {
		v.diskVote[i] = voteRec{d.hs.Term, d.hs.Vote}
	}
	if d.hs.Commit < prevCommit {
		return "CommitMonotonic", "node " + u(id) + " commit " + u(prevCommit) + " -> " + u(d.hs.Commit)
	}
	last := d.lastIndex()
	if d.hs.Commit > last {
		return "CommitMonotonic", "node " + u(id) + " commit " + u(d.hs.Commit) + " beyond log " + u(last)
	}
	if firstNew > 0 {
		for i := firstNew; i <= last; i++ {
			mine, ok := d.chainAt(i)
			if !ok {
				continue
			}
			for j := range disks {
				if uint64(j) == id-1 {
					continue
				}
				// Zincir tabanı snapshot verisinden küresel zincir olduğundan kalan sonek karşılaştırılabilir.
				if oc, ok := disks[j].chainAt(i); ok {
					if o, _ := disks[j].entry(i); o.Term == d.entries[i-d.snap.Metadata.Index-1].Term && oc != mine {
						return "LogMatching", "index " + u(i) + " term " + u(o.Term) + " differs between nodes " + u(id) + " and " + u(uint64(j)+1)
					}
				}
			}
		}
	}
	lo := prevCommit + 1
	if firstNew > 0 && firstNew < lo {
		lo = firstNew
	}
	lo = max(lo, d.snap.Metadata.Index+1) // kırpılmış önek I11 ile denetlenir
	for i := lo; i <= d.hs.Commit; i++ {
		e, _ := d.entry(i)
		if i <= uint64(len(v.committed)) {
			if c := v.committed[i-1]; c.term != e.Term || c.dh != dataHash(e.Data) {
				return "StateMachineSafety", "node " + u(id) + " index " + u(i) + " committed as term " + u(c.term) + ", disk has term " + u(e.Term)
			}
		} else if i == uint64(len(v.committed))+1 {
			v.committed = append(v.committed, commitRec{term: e.Term, at: nodeTerm, dh: dataHash(e.Data)})
		} else {
			return "CompactedPrefixCommitted", "node " + u(id) + " commit " + u(i) + " recorded before compacted prefix committed"
		}
	}
	return "", ""
}

// leaderComplete I5: term'i T olan lider, committedAt<T her commit girdisini aynı term ve
// veriyle içermeli. from: denetime başlanacak commit kaydı (0: hepsi; geç commit için yeni kayıtlar).
func (v *invariants) leaderComplete(id uint64, d *memDisk, term uint64, from int) (name, detail string) {
	for i := from; i < len(v.committed); i++ {
		c := v.committed[i]
		if c.at >= term {
			continue
		}
		if uint64(i+1) <= d.snap.Metadata.Index {
			continue // kırpılmış önek: I11 SnapshotConsistency kapsar
		}
		if e, ok := d.entry(uint64(i) + 1); !ok || e.Term != c.term || dataHash(e.Data) != c.dh {
			return "LeaderCompleteness", "leader " + u(id) + " term " + u(term) + " lacks committed index " + u(uint64(i)+1) + " term " + u(c.term)
		}
	}
	return "", ""
}

// onApply I8 (art arda, bir kez) ve I6 (indeks başına tek term+veri).
func (v *invariants) onApply(id uint64, e raft.Entry) (name, detail string) {
	if e.Index != v.lastApply[id-1]+1 {
		return "ApplyOrder", "node " + u(id) + " applied " + u(e.Index) + " after " + u(v.lastApply[id-1])
	}
	v.lastApply[id-1] = e.Index
	r := applyRec{e.Term, dataHash(e.Data)}
	if e.Index <= uint64(len(v.applied)) {
		if v.applied[e.Index-1] != r {
			return "StateMachineSafety", "index " + u(e.Index) + " applied with different term/data on node " + u(id)
		}
	} else {
		v.applied = append(v.applied, r)
	}
	return "", ""
}

// onInstall durum makinesi snapshot kurulumu: lastApply'ı geri almaz (I13 uzantısı).
func (v *invariants) onInstall(id, index uint64) (name, detail string) {
	if index < v.lastApply[id-1] {
		return "CompactedPrefixCommitted", "node " + u(id) + " snapshot install " + u(index) + " rolls back applied " + u(v.lastApply[id-1])
	}
	v.lastApply[id-1] = index
	return "", ""
}

// resetApply yeni enkarnasyonda ApplyOrder sayacını sıfırlar (K11: yeniden oynatma).
func (v *invariants) resetApply(id uint64) { v.lastApply[id-1] = 0 }

// resetMem revive'da bellek I2/I3 tabanını diskteki HardState'ten kurar (K17). Disk
// tarafı kayıtları, ElectionSafety/leaders ve committed/applied sıfırlanmaz.
func (v *invariants) resetMem(id uint64, hs raft.HardState) {
	v.maxTerm[id-1] = hs.Term
	v.vote[id-1] = voteRec{}
	if hs.Vote != 0 {
		v.vote[id-1] = voteRec{hs.Term, hs.Vote}
	}
}

// persistBeforeSend I10: m gönderilmeden önce göndericinin diski m'nin dayandığı
// durumu içermeli. İhlalde ayrıntı, aksi halde "" döner.
func (v *invariants) persistBeforeSend(d *memDisk, m pb.Message) string {
	if m.Term > d.hs.Term {
		return m.Type.String() + " term " + u(m.Term) + " > disk term " + u(d.hs.Term)
	}
	switch m.Type {
	case pb.MsgVoteResp:
		if !m.Reject && (d.hs.Vote != m.To || d.hs.Term != m.Term) {
			return "granted vote to " + u(m.To) + " term " + u(m.Term) + ", disk vote " + u(d.hs.Vote) + " term " + u(d.hs.Term)
		}
	case pb.MsgVote:
		if d.hs.Vote != m.From || d.hs.Term != m.Term {
			return "MsgVote self-vote " + u(m.From) + " term " + u(m.Term) + " not on disk (vote " + u(d.hs.Vote) + " term " + u(d.hs.Term) + ")"
		}
	case pb.MsgAppResp:
		if !m.Reject && m.Index > d.lastIndex() {
			return "MsgAppResp index " + u(m.Index) + " > disk last " + u(d.lastIndex())
		}
	case pb.MsgApp:
		for _, e := range m.Entries {
			if e.Index <= d.snap.Metadata.Index && e.Index != 0 {
				continue // kırpılmış önek: I11 kapsar
			}
			if de, ok := d.entry(e.Index); !ok || de.Term != e.Term {
				return "MsgApp entry index " + u(e.Index) + " term " + u(e.Term) + " not on disk"
			}
		}
	}
	return ""
}
