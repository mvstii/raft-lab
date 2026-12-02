package sim

import (
	"slices"
	"sort"
	"strconv"

	"github.com/mvstii/raft-lab/kv"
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
	diskSnap []uint64 // I12: düğümün gördüğü en yüksek kalıcı snapshot indeksi (enkarnasyonlar arası)

	committed []commitRec // indeks-1; ilk commit edilen girdi (I5, I6)
	applied   []applyRec  // indeks-1; ilk uygulanan (term, veri) (I6)
	lastApply []uint64    // düğüm başına bu enkarnasyonda son uygulanan indeks (I8)

	kvApplied []kvRec    // I14: indeks-1
	kvDedup   []dedupRec // I15: (client, seq)'e göre sıralı

	// allowUnrecordedLead yalnız testler içindir: elle mesaj enjekte eden testler
	// lidersiz bir term'de Lead!=0 üretir; bayrak kapalıyken bu LeadConsistency ihlalidir.
	allowUnrecordedLead bool

	// safetyOnly yalnız hunt (K30): I2/I3/I8/I10/I12/CommitMonotonic sessiz; durum yine güncellenir.
	safetyOnly bool
}

// commitRec bir girdinin ilk commit kaydıdır. at: commit'i ilk kalıcılaştıran
// düğümün o andaki term'i (commit'i önce lider ilerletir) = committedAt (R3).
type commitRec struct{ term, at, dh, chain uint64 } // chain: küresel commit zinciri (V1)

type applyRec struct{ term, dh uint64 }

func newInvariants(nodes int) *invariants {
	return &invariants{maxTerm: make([]uint64, nodes), vote: make([]voteRec, nodes), diskTerm: make([]uint64, nodes), diskVote: make([]voteRec, nodes), diskSnap: make([]uint64, nodes), lastApply: make([]uint64, nodes)}
}

// check düğümün yeni durumunu denetler; ihlalde (ad, ayrıntı) döner.
func (v *invariants) check(id uint64, st raft.Status) (name, detail string) {
	i := id - 1
	if st.Term < v.maxTerm[i] && !v.safetyOnly {
		return "TermMonotonic", "node " + u(id) + " term " + u(v.maxTerm[i]) + " -> " + u(st.Term)
	}
	v.maxTerm[i] = max(v.maxTerm[i], st.Term)
	if r := v.vote[i]; st.Vote != 0 && r.vote != 0 && r.term == st.Term && r.vote != st.Vote && !v.safetyOnly {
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
	if d.hs.Term < v.diskTerm[i] && !v.safetyOnly {
		return "TermMonotonic", "disk node " + u(id) + " term " + u(v.diskTerm[i]) + " -> " + u(d.hs.Term)
	}
	v.diskTerm[i] = max(v.diskTerm[i], d.hs.Term)
	if r := v.diskVote[i]; r.vote != 0 && r.term == d.hs.Term && r.vote != d.hs.Vote && !v.safetyOnly {
		return "VoteOnce", "disk node " + u(id) + " term " + u(d.hs.Term) + " vote " + u(r.vote) + " -> " + u(d.hs.Vote)
	}
	if d.hs.Vote != 0 {
		v.diskVote[i] = voteRec{d.hs.Term, d.hs.Vote}
	}
	if d.hs.Commit < prevCommit && !v.safetyOnly {
		return "CommitMonotonic", "node " + u(id) + " commit " + u(prevCommit) + " -> " + u(d.hs.Commit)
	}
	last := d.lastIndex()
	commit := d.hs.Commit
	if commit > last {
		if !v.safetyOnly {
			return "CommitMonotonic", "node " + u(id) + " commit " + u(d.hs.Commit) + " beyond log " + u(last)
		}
		commit = last // kapalı invariant sahte açık ihlal üretmesin
	}
	if sm := d.snap.Metadata; sm.Index > d.hs.Commit {
		return "CompactedPrefixCommitted", "node " + u(id) + " snapshot index " + u(sm.Index) + " > commit " + u(d.hs.Commit)
	}
	if name, detail := v.snapConsistent(id, d); name != "" {
		return name, detail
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
	for i := lo; i <= commit; i++ {
		e, _ := d.entry(i)
		if i <= uint64(len(v.committed)) {
			if c := v.committed[i-1]; c.term != e.Term || c.dh != dataHash(e.Data) {
				return "StateMachineSafety", "node " + u(id) + " index " + u(i) + " committed as term " + u(c.term) + ", disk has term " + u(e.Term)
			}
		} else if i == uint64(len(v.committed))+1 {
			var prev uint64
			if n := len(v.committed); n > 0 {
				prev = v.committed[n-1].chain
			}
			v.committed = append(v.committed, commitRec{term: e.Term, at: nodeTerm, dh: dataHash(e.Data), chain: chainHash(prev, e)})
		} else {
			return "CompactedPrefixCommitted", "node " + u(id) + " commit " + u(i) + " recorded before compacted prefix committed"
		}
	}
	return "", ""
}

// snapConsistent I11: kalıcı snapshot (Index, Term) commit kaydıyla, Data özeti küresel
// commit zinciriyle uyuşmalı. Yalnız snapshot indeksi değişince denetlenir; I12 tabanını günceller.
func (v *invariants) snapConsistent(id uint64, d *memDisk) (name, detail string) {
	sm := d.snap.Metadata
	if sm.Index == 0 || sm.Index == v.diskSnap[id-1] {
		return "", ""
	}
	if sm.Index > uint64(len(v.committed)) {
		return "SnapshotConsistency", "node " + u(id) + " snapshot " + u(sm.Index) + " beyond committed " + u(uint64(len(v.committed)))
	}
	c := v.committed[sm.Index-1]
	if c.term != sm.Term {
		return "SnapshotConsistency", "node " + u(id) + " snapshot index " + u(sm.Index) + " term " + u(sm.Term) + ", committed term " + u(c.term)
	}
	if i, h, _, ok := parseSmData(d.snap.Data); !ok || i != sm.Index || h != c.chain {
		return "SnapshotConsistency", "node " + u(id) + " snapshot data digest differs from commit chain at " + u(sm.Index)
	}
	v.diskSnap[id-1] = sm.Index
	return "", ""
}

// beforeSave I12: Save'e girecek snapshot, düğümün kalıcı snapshot indeksinden geri gitmemeli
// (Save ÖNCESİ denetlenir; yoksa depo hatası sim hatası olurdu).
func (v *invariants) beforeSave(id uint64, snap *pb.Snapshot) (name, detail string) {
	if snap != nil && snap.Metadata.Index < v.diskSnap[id-1] && !v.safetyOnly {
		return "SnapshotMonotonic", "node " + u(id) + " snapshot " + u(v.diskSnap[id-1]) + " -> " + u(snap.Metadata.Index)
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
	if e.Index != v.lastApply[id-1]+1 && !v.safetyOnly {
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

// kvRec I14: index başına ilk uygulayanın (sonuç özeti, Digest) kaydı.
type kvRec struct {
	set         bool
	res, digest uint64
}

// dedupRec I15: (client, seq) çiftinin ilk etkili uygulandığı index.
type dedupRec struct{ client, seq, idx uint64 }

// kvResultHash Result'ın düğümler arası karşılaştırılan özeti (değer + bayraklar).
func kvResultHash(r kv.Result) uint64 {
	var flag byte
	switch {
	case r.Err != nil:
		flag = 3
	case r.Stale:
		flag = 2
	case r.Dup:
		flag = 1
	}
	return dataHash(append([]byte{flag}, r.Value...))
}

// onKVApply I14 KVApplyConsistency (aynı index → aynı sonuç özeti ve Digest) ve
// I15 DedupOnce. I15 kv'nin oturum tablosuna güvenmez: cmd'yi bağımsız çözer ve
// kv'nin Dup/Stale/Err bayrağından bağımsız olarak yalnız "etkili" uygulamayı sayar
// (Dup=false ∧ Stale=false ∧ Err=nil); aynı (client, seq) iki farklı index'te etkili olamaz.
func (v *invariants) onKVApply(id uint64, e raft.Entry, r kv.Result, digest uint64) (name, detail string) {
	rec := kvRec{set: true, res: kvResultHash(r), digest: digest}
	for uint64(len(v.kvApplied)) < e.Index {
		v.kvApplied = append(v.kvApplied, kvRec{})
	}
	if p := v.kvApplied[e.Index-1]; !p.set {
		v.kvApplied[e.Index-1] = rec
	} else if p != rec {
		return "KVApplyConsistency", "node " + u(id) + " index " + u(e.Index) + " applied with different result/digest"
	}
	if r.Dup || r.Stale || r.Err != nil {
		return "", ""
	}
	c, err := kv.Decode(e.Data)
	if err != nil {
		return "", ""
	}
	k := sort.Search(len(v.kvDedup), func(i int) bool {
		d := v.kvDedup[i]
		return d.client > c.Client || (d.client == c.Client && d.seq >= c.Seq)
	})
	if k < len(v.kvDedup) && v.kvDedup[k].client == c.Client && v.kvDedup[k].seq == c.Seq {
		if first := v.kvDedup[k].idx; first != e.Index {
			return "DedupOnce", "node " + u(id) + " client " + u(c.Client) + " seq " + u(c.Seq) + " effective at index " + u(e.Index) + ", first at " + u(first)
		}
		return "", ""
	}
	v.kvDedup = slices.Insert(v.kvDedup, k, dedupRec{c.Client, c.Seq, e.Index})
	return "", ""
}

// onKVInstall I14: snapshot yükünün Digest'i, o indeksteki küresel kayıtla eşleşmeli.
func (v *invariants) onKVInstall(id, index, digest uint64) (name, detail string) {
	if index == 0 || index > uint64(len(v.kvApplied)) || !v.kvApplied[index-1].set {
		return "", ""
	}
	if want := v.kvApplied[index-1].digest; want != digest {
		return "KVApplyConsistency", "node " + u(id) + " snapshot install " + u(index) + " payload digest differs from applied record"
	}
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
	if v.safetyOnly {
		return ""
	}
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
	case pb.MsgSnap:
		if m.Snapshot == nil || m.Snapshot.Metadata.Index > d.snap.Metadata.Index {
			return "MsgSnap snapshot not on disk"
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
