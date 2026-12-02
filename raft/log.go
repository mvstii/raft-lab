package raft

// Log yardımcıları (K10, K23): log[k].Index == snap.Index+1+k. Anlık görüntü yokken
// snap.Index=0 ve formüller tek-log haline iner (ilk indeks 1).

// lastIndex son girdinin indeksidir (boş log: snap.Index).
func (n *node) lastIndex() uint64 { return n.snap.Index + uint64(len(n.log)) }

// compacted i'nin snapshot ile kırpılmış (term'i bilinmeyen) bir indeks olduğunu söyler.
func (n *node) compacted(i uint64) bool { return i < n.snap.Index }

// term i indeksli girdinin term'idir; i==snap.Index için snap.Term; i==0, kırpılmış
// veya log dışıysa 0 (gerçek term'ler ≥1).
func (n *node) term(i uint64) uint64 {
	if i == 0 || i < n.snap.Index || i > n.lastIndex() {
		return 0
	}
	if i == n.snap.Index {
		return n.snap.Term
	}
	return n.log[i-n.snap.Index-1].Term
}

// matchTerm (i, t) ucunun logla eşleşip eşleşmediğidir; i==0 her zaman eşleşir,
// kırpılmış indeks eşleşmez.
func (n *node) matchTerm(i, t uint64) bool {
	if i == 0 {
		return true
	}
	return i >= n.snap.Index && i <= n.lastIndex() && n.term(i) == t
}

// truncateAppend ardışık es girdilerini (es[0].Index ≤ lastIndex+1) loga işler:
// snapshot'a dahil girdiler atlanır; ilk çelişen (veya log dışı) girdiden itibaren
// sonek silinip es'in kalanı eklenir; çelişmeyen girdilere dokunulmaz. Çelişki commit
// edilmiş girdiye denk gelirse değişiklik yapmadan false döner (K12).
func (n *node) truncateAppend(es []Entry) bool {
	for i, e := range es {
		if e.Index <= n.snap.Index {
			continue
		}
		if e.Index <= n.lastIndex() && n.term(e.Index) == e.Term {
			continue
		}
		if e.Index <= n.lastIndex() {
			if e.Index <= n.hs.Commit {
				return false
			}
			n.log = n.log[:e.Index-n.snap.Index-1]
			if n.stabled > e.Index-1 {
				n.stabled = e.Index - 1
			}
		}
		n.log = append(n.log, es[i:]...)
		return true
	}
	return true
}
