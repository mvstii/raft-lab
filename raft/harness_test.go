package raft

import (
	"reflect"
	"testing"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

// cluster sıralı id'li (1..n), tek iş parçacıklı sahte ağdır. Zamanlayıcı yok:
// seçimler campaign() ile, kalp atışları lider Tick'iyle elle sürülür. Kuyruk FIFO'dur;
// map yalnız arama için kullanılır, yineleme yok.
type cluster struct {
	t       *testing.T
	n       int
	nodes   []Node // nil = çökmüş
	disks   []*cdisk
	cuts    map[[2]uint64]bool
	queue   []pb.Message
	applied [][]Entry     // düğüm başına, tüm enkarnasyonlar boyunca uygulananlar
	reads   [][]ReadState // düğüm başına yayınlanan ReadState'ler
	eager   bool          // boot Config.EagerAppend (K54)
}

type cdisk struct {
	hs      HardState
	entries []Entry
}

func (d *cdisk) save(r Ready) {
	if !pb.IsEmptyHardState(r.HardState) {
		d.hs = r.HardState
	}
	// Snapshot kurulan geride kalmış düğümde eksik indekslere yer tutucu (yeniden başlatma desteklenmez).
	if s := r.Snapshot; s != nil && s.Metadata.Index > uint64(len(d.entries)) {
		d.entries = append(d.entries, make([]Entry, s.Metadata.Index-uint64(len(d.entries)))...)
	}
	for _, e := range r.Entries {
		d.entries = append(d.entries[:e.Index-1], e)
	}
}

func newCluster(t *testing.T, n int) *cluster {
	c := &cluster{t: t, n: n, nodes: make([]Node, n), disks: make([]*cdisk, n),
		cuts: map[[2]uint64]bool{}, applied: make([][]Entry, n), reads: make([][]ReadState, n)}
	for i := range c.disks {
		c.disks[i] = &cdisk{}
		c.boot(uint64(i + 1))
	}
	return c
}

func (c *cluster) boot(id uint64) {
	peers := make([]uint64, c.n)
	for i := range peers {
		peers[i] = uint64(i + 1)
	}
	d := c.disks[id-1]
	nd, err := NewNode(Config{ID: id, Peers: peers, ElectionTick: 10, HeartbeatTick: 1, Rand: fakeRand{},
		HardState: d.hs, Entries: append([]Entry(nil), d.entries...), EagerAppend: c.eager})
	if err != nil {
		c.t.Fatalf("boot %d: %v", id, err)
	}
	c.nodes[id-1] = nd
}

// drain Ready'yi sürücü sırasıyla işler: disk, mesajlar, uygula, Advance.
func (c *cluster) drain(id uint64) {
	n := c.nodes[id-1]
	for i := 0; i < 1000; i++ {
		r := n.Ready()
		if r.IsEmpty() {
			return
		}
		c.disks[id-1].save(r)
		c.queue = append(c.queue, r.Messages...)
		c.applied[id-1] = append(c.applied[id-1], r.Committed...)
		c.reads[id-1] = append(c.reads[id-1], r.ReadStates...)
		n.Advance(r)
	}
	c.t.Fatalf("node %d: Ready did not converge", id)
}

func (c *cluster) raw(id uint64) *node { return c.nodes[id-1].(*node) }

func (c *cluster) campaign(id uint64) {
	c.raw(id).campaign()
	c.drain(id)
}

func (c *cluster) tick(id uint64) {
	c.nodes[id-1].Tick()
	c.drain(id)
}

func (c *cluster) propose(id uint64, data string) bool {
	_, _, ok := c.nodes[id-1].Propose([]byte(data))
	c.drain(id)
	return ok
}

func cutKey(a, b uint64) [2]uint64 {
	if a > b {
		a, b = b, a
	}
	return [2]uint64{a, b}
}

func (c *cluster) cut(a, b uint64) { c.cuts[cutKey(a, b)] = true }
func (c *cluster) heal()           { c.cuts = map[[2]uint64]bool{} }

func (c *cluster) crash(id uint64) { c.nodes[id-1] = nil }

func (c *cluster) restart(id uint64) {
	c.boot(id)
	c.drain(id)
}

// deliver pred'e uyan mesajları FIFO sırayla dağıtır (yenileri de), uymayanlar kuyrukta kalır.
func (c *cluster) deliver(pred func(pb.Message) bool) {
	for iter := 0; iter < 100000; iter++ {
		idx := -1
		for i, m := range c.queue {
			if pred(m) {
				idx = i
				break
			}
		}
		if idx < 0 {
			return
		}
		m := c.queue[idx]
		rest := make([]pb.Message, 0, len(c.queue))
		rest = append(rest, c.queue[:idx]...)
		c.queue = append(rest, c.queue[idx+1:]...)
		if c.nodes[m.To-1] == nil || c.cuts[cutKey(m.From, m.To)] {
			continue
		}
		if err := c.nodes[m.To-1].Step(m); err != nil {
			c.t.Fatalf("Step %v: %v", m, err)
		}
		c.drain(m.To)
	}
	c.t.Fatal("deliver did not converge")
}

func (c *cluster) settle() { c.deliver(func(pb.Message) bool { return true }) }

func (c *cluster) votes() {
	c.deliver(func(m pb.Message) bool { return m.Type == pb.MsgVote || m.Type == pb.MsgVoteResp })
}

func (c *cluster) dropWhere(pred func(pb.Message) bool) {
	var keep []pb.Message
	for _, m := range c.queue {
		if !pred(m) {
			keep = append(keep, m)
		}
	}
	c.queue = keep
}

func to(ids ...uint64) func(pb.Message) bool {
	return func(m pb.Message) bool {
		for _, id := range ids {
			if m.To == id {
				return true
			}
		}
		return false
	}
}

// rounds her canlı liderde Tick + settle'ı k kez tekrarlar (id sırasıyla).
func (c *cluster) rounds(k int) {
	for ; k > 0; k-- {
		for id := uint64(1); id <= uint64(c.n); id++ {
			if c.nodes[id-1] != nil && c.raw(id).state == StateLeader {
				c.tick(id)
				c.settle()
			}
		}
	}
}

func (c *cluster) appliedHas(index, term uint64) bool {
	for _, as := range c.applied {
		for _, e := range as {
			if e.Index == index && e.Term == term {
				return true
			}
		}
	}
	return false
}

func (c *cluster) appliedData(data string) bool {
	for _, as := range c.applied {
		for _, e := range as {
			if string(e.Data) == data {
				return true
			}
		}
	}
	return false
}

// checkSafety: indeks başına tek (term, Data) uygulanmış olmalı.
func (c *cluster) checkSafety() {
	c.t.Helper()
	seen := map[uint64]Entry{}
	for _, as := range c.applied {
		for _, e := range as {
			if p, ok := seen[e.Index]; ok && (p.Term != e.Term || string(p.Data) != string(e.Data)) {
				c.t.Fatalf("StateMachineSafety: index %d applied as %+v and %+v", e.Index, p, e)
			}
			seen[e.Index] = e
		}
	}
}

// figure8Upto4 Şekil 8 (a)-(c): idx2/term2 yalnız S1,S2'de; S5 term 3'te kendi idx2'sini
// yazıp çöker; S1 term 4'te lider olur (mesajları kuyrukta bekler).
func figure8Upto4(c *cluster) {
	c.campaign(1)
	c.settle()
	c.rounds(2) // no-op (idx1, term 1) commit
	// (a) S1 term 2 lideri; idx2 yalnız S2'ye ulaşır
	c.campaign(1)
	c.votes()
	c.dropWhere(to(3, 4, 5))
	c.settle()
	c.crash(1)
	// (b) S5 term 3 lideri (S3, S4 oyu); girdisi kimseye ulaşmaz
	c.campaign(5)
	c.votes()
	c.dropWhere(func(m pb.Message) bool { return m.From == 5 })
	c.crash(5)
	// (c) S1 döner; term 3'te S3/S4 S5'e oy vermişti, term 4'te lider olur
	c.restart(1)
	c.campaign(1)
	c.votes()
	c.campaign(1)
	c.votes()
	if c.raw(1).state != StateLeader || c.raw(1).hs.Term != 4 {
		c.t.Fatalf("S1 not term-4 leader: %+v", c.nodes[0].Status())
	}
}

func TestFigure8(t *testing.T) {
	t.Run("d: eski term girdisi çoğunlukta olsa da commit edilmez ve ezilir", func(t *testing.T) {
		c := newCluster(t, 5)
		figure8Upto4(c)
		// idx2/term2 S1,S2,S3'te; S1'in term-4 no-op'u yalnız S1,S3'te -> çoğunluk yok
		c.dropWhere(to(2, 4, 5))
		c.settle()
		// S2'nin "idx2 bende" yanıtı da ulaşır: idx2 artık sayıca çoğunlukta (S1,S2,S3)
		if err := c.nodes[0].Step(pb.Message{Type: pb.MsgAppResp, From: 2, To: 1, Term: 4, Index: 2}); err != nil {
			t.Fatal(err)
		}
		c.drain(1)
		if c.raw(1).match[1] != 2 || c.raw(1).match[2] != 3 {
			t.Fatalf("setup: match = %v", c.raw(1).match)
		}
		for _, id := range []uint64{1, 2, 3} {
			if c.raw(id).term(2) != 2 {
				t.Fatalf("S%d idx2 term = %d, want 2", id, c.raw(id).term(2))
			}
		}
		if c.raw(1).hs.Commit != 1 || c.appliedHas(2, 2) {
			t.Fatalf("old-term entry committed by counting: commit=%d", c.raw(1).hs.Commit)
		}
		c.crash(1)
		// S5 döner; term 4'te oy alamaz, term 5'te S2,S4 oyuyla seçilir
		c.restart(5)
		c.campaign(5)
		c.votes()
		if c.raw(5).state == StateLeader {
			t.Fatal("S5 won term 4 although S2..S4 already voted S1")
		}
		c.dropWhere(func(pb.Message) bool { return true })
		c.campaign(5)
		c.votes()
		if c.raw(5).state != StateLeader || c.raw(5).hs.Term != 5 {
			t.Fatalf("S5 should lead term 5: %+v", c.nodes[4].Status())
		}
		c.settle()
		c.rounds(4)
		if c.appliedHas(2, 2) {
			t.Fatal("(2, term 2) applied; Figure 8 violated")
		}
		for _, id := range []uint64{2, 3, 4, 5} {
			if c.raw(id).term(2) != 3 || c.raw(id).term(3) != 5 || c.raw(id).hs.Commit < 3 {
				t.Fatalf("S%d not converged to S5's log: terms=%v commit=%d", id, logTerms(c.raw(id)), c.raw(id).hs.Commit)
			}
		}
		c.checkSafety()
	})
	t.Run("e: no-op çoğunlukta commit olur, S5 seçilemez", func(t *testing.T) {
		c := newCluster(t, 5)
		figure8Upto4(c)
		c.settle()
		c.rounds(3)
		if !c.appliedHas(2, 2) || !c.appliedHas(3, 4) {
			t.Fatalf("no-op did not commit idx2,3: %v", c.applied)
		}
		c.crash(1)
		c.restart(5)
		for i := 0; i < 3; i++ {
			c.campaign(5)
			c.settle()
			if c.raw(5).state == StateLeader {
				t.Fatal("S5 elected with a log missing committed entries")
			}
		}
		c.campaign(2)
		c.settle()
		if c.raw(2).state != StateLeader || c.raw(2).term(2) != 2 || c.raw(2).term(3) != 4 {
			t.Fatalf("S2 should lead keeping committed entries: %+v", c.nodes[1].Status())
		}
		c.checkSafety()
	})
}

func TestMinorityLeaderProposeNeverCommits(t *testing.T) {
	c := newCluster(t, 5)
	c.campaign(1)
	c.settle()
	c.rounds(2)
	for id := uint64(2); id <= 5; id++ {
		c.cut(1, id)
	}
	for _, d := range []string{"x1", "x2", "x3"} {
		if !c.propose(1, d) {
			t.Fatal("leader refused Propose")
		}
	}
	c.rounds(5)
	if c.raw(1).hs.Commit != 1 || c.appliedData("x1") {
		t.Fatalf("minority leader committed: commit=%d", c.raw(1).hs.Commit)
	}
	c.campaign(2)
	c.settle()
	c.rounds(3)
	if c.raw(2).state != StateLeader {
		t.Fatal("majority side elected no leader")
	}
	c.heal()
	c.rounds(6)
	if c.raw(1).state == StateLeader || c.appliedData("x1") || c.appliedData("x2") {
		t.Fatalf("minority entries survived: state=%v", c.raw(1).state)
	}
	if !reflect.DeepEqual(logTerms(c.raw(1)), logTerms(c.raw(2))) {
		t.Fatalf("S1 log %v != leader log %v", logTerms(c.raw(1)), logTerms(c.raw(2)))
	}
	c.checkSafety()
}

func TestLogsConvergeAfterHeal(t *testing.T) {
	c := newCluster(t, 5)
	c.campaign(1)
	c.settle()
	c.rounds(2)
	for _, a := range []uint64{1, 2} {
		for _, b := range []uint64{3, 4, 5} {
			c.cut(a, b)
		}
	}
	c.propose(1, "a1")
	c.propose(1, "a2")
	c.rounds(2)
	c.campaign(3)
	c.settle()
	c.propose(3, "b1")
	c.rounds(4)
	if !c.appliedData("b1") || c.appliedData("a1") {
		t.Fatal("partition phase: wrong commits")
	}
	c.heal()
	c.rounds(8)
	want := c.raw(3).log
	for id := uint64(1); id <= 5; id++ {
		n := c.raw(id)
		if !reflect.DeepEqual(n.log, want) || n.hs.Commit != c.raw(3).hs.Commit {
			t.Fatalf("S%d diverged: terms=%v commit=%d vs %v", id, logTerms(n), n.hs.Commit, logTerms(c.raw(3)))
		}
	}
	if c.appliedData("a1") || c.appliedData("a2") {
		t.Fatal("minority-side entries applied")
	}
	c.checkSafety()
}
