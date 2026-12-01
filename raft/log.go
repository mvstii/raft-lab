package raft

// Log yardımcıları (K10): tek log, indeks i girdisi log[i-1]. Anlık görüntü (H5)
// yokken ilk indeks 1'dir.

// lastIndex son girdinin indeksidir (boş log: 0).
func (n *node) lastIndex() uint64 { return uint64(len(n.log)) }

// term i indeksli girdinin term'idir; i==0 veya log dışıysa 0 (gerçek term'ler ≥1).
func (n *node) term(i uint64) uint64 {
	if i == 0 || i > n.lastIndex() {
		return 0
	}
	return n.log[i-1].Term
}

// matchTerm (i, t) ucunun logla eşleşip eşleşmediğidir; i==0 her zaman eşleşir.
func (n *node) matchTerm(i, t uint64) bool {
	if i == 0 {
		return true
	}
	return i <= n.lastIndex() && n.log[i-1].Term == t
}

// truncateAppend ardışık es girdilerini (es[0].Index ≤ lastIndex+1) loga işler:
// ilk çelişen (veya log dışı) girdiden itibaren sonek silinip es'in kalanı eklenir;
// çelişmeyen girdilere dokunulmaz. Çelişki commit edilmiş girdiye denk gelirse
// değişiklik yapmadan false döner (K12).
func (n *node) truncateAppend(es []Entry) bool {
	for i, e := range es {
		if e.Index <= n.lastIndex() && n.log[e.Index-1].Term == e.Term {
			continue
		}
		if e.Index <= n.lastIndex() {
			if e.Index <= n.hs.Commit {
				return false
			}
			n.log = n.log[:e.Index-1]
			if n.stabled > e.Index-1 {
				n.stabled = e.Index - 1
			}
		}
		n.log = append(n.log, es[i:]...)
		return true
	}
	return true
}
