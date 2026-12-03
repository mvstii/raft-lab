package raft

import (
	"fmt"
	"testing"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

// Anında çoğaltma (K54).

// eagerCluster 1 lider, herkes yakalamış, kuyruk boş küme kurar.
func eagerCluster(t *testing.T, eager bool) *cluster {
	t.Helper()
	c := newCluster(t, 3)
	c.eager = eager
	for id := uint64(1); id <= 3; id++ {
		c.boot(id)
	}
	c.campaign(1)
	c.settle()
	c.rounds(2)
	if c.raw(1).state != StateLeader || len(c.queue) != 0 || c.raw(1).hs.Commit != 1 {
		t.Fatalf("setup: %+v queue=%d commit=%d", c.nodes[0].Status(), len(c.queue), c.raw(1).hs.Commit)
	}
	return c
}

func (c *cluster) queued(typ pb.MessageType, id uint64) (ms []pb.Message) {
	for _, m := range c.queue {
		if m.Type == typ && m.To == id {
			ms = append(ms, m)
		}
	}
	return ms
}

// run pred'e uyanları dağıtır ve pred'e uyan her MsgApp/MsgSnap'i sayar.
func (c *cluster) run(pred func(pb.Message) bool) (apps []pb.Message) {
	c.deliver(func(m pb.Message) bool {
		ok := pred(m)
		if ok && (m.Type == pb.MsgApp || m.Type == pb.MsgSnap) {
			apps = append(apps, m)
		}
		return ok
	})
	return apps
}

// first kuyruktaki pred'e uyan ilk iletiyi tek başına dağıtır.
func (c *cluster) first(pred func(pb.Message) bool) {
	c.t.Helper()
	done := false
	c.deliver(func(m pb.Message) bool {
		if done || !pred(m) {
			return false
		}
		done = true
		return true
	})
	if !done {
		c.t.Fatal("first: no matching message")
	}
}

func kind(typ pb.MessageType, peer uint64) func(pb.Message) bool {
	return func(m pb.Message) bool { return m.Type == typ && (m.To == peer || m.From == peer) }
}

func all(pb.Message) bool { return true }

func forPeer(ms []pb.Message, id uint64) (out []pb.Message) {
	for _, m := range ms {
		if m.To == id {
			out = append(out, m)
		}
	}
	return out
}

func sizes(ms []pb.Message) (s []int) {
	for _, m := range ms {
		s = append(s, len(m.Entries))
	}
	return s
}

func TestEagerOffWaitsForHeartbeat(t *testing.T) {
	c := eagerCluster(t, false)
	c.propose(1, "a")
	if len(c.queue) != 0 {
		t.Fatalf("EagerAppend=false: Propose sent %d messages", len(c.queue))
	}
	c.tick(1)
	c.propose(1, "b")
	apps := c.run(all)
	if len(apps) != 2 || len(c.queue) != 0 || c.raw(1).hs.Commit != 2 {
		t.Fatalf("EagerAppend=false: ack triggered send: apps=%d commit=%d", len(apps), c.raw(1).hs.Commit)
	}
}

func TestEagerProposeCommitsWithoutTick(t *testing.T) {
	c := eagerCluster(t, true)
	c.propose(1, "a")
	for _, p := range []uint64{2, 3} {
		if ms := c.queued(pb.MsgApp, p); len(ms) != 1 || len(ms[0].Entries) != 1 {
			t.Fatalf("peer %d: Propose sent %v", p, ms)
		}
	}
	c.settle()
	if !c.appliedData("a") || c.raw(1).hs.Commit != 2 {
		t.Fatalf("not committed without tick: commit=%d", c.raw(1).hs.Commit)
	}
}

// Eş başına tek uçuş: yanıt gelmeden öneriler birikir, ack sıradaki grubu (≤64) yollar.
func TestEagerOneInFlightThenBatches(t *testing.T) {
	c := eagerCluster(t, true)
	for i := 0; i < 200; i++ {
		c.propose(1, fmt.Sprint(i))
	}
	if len(c.queue) != 2 {
		t.Fatalf("200 proposals queued %d messages, want 2 (one per peer)", len(c.queue))
	}
	apps := c.run(all)
	for _, p := range []uint64{2, 3} {
		// run kuyrukta bekleyen ilk gönderimi de sayar.
		if got, want := fmt.Sprint(sizes(forPeer(apps, p))), "[1 64 64 64 7]"; got != want {
			t.Fatalf("peer %d: batches %s, want %s", p, got, want)
		}
	}
	if c.raw(1).hs.Commit != 201 || len(c.queue) != 0 {
		t.Fatalf("commit=%d queue=%d", c.raw(1).hs.Commit, len(c.queue))
	}
}

// İleti sayısı sınırı: tur başına eş başına tam 2 MsgApp (ilk öneri + biriken), kendini
// besleyen döngü yok (settle yakınsar, kuyruk boşalır).
func TestEagerMessageCountBounded(t *testing.T) {
	c := eagerCluster(t, true)
	total := 0
	for round := 0; round < 50; round++ {
		for i := 0; i < 20; i++ {
			c.propose(1, "x")
		}
		total += len(c.run(all))
		if len(c.queue) != 0 {
			t.Fatalf("round %d: queue %d", round, len(c.queue))
		}
	}
	if total != 50*2*2 {
		t.Fatalf("1000 proposals used %d MsgApp, want 200", total)
	}
	// Yakalamış eşlere kalp atışı tek MsgApp'tir; boş ack yeni gönderim doğurmaz.
	c.tick(1)
	if n := len(c.run(all)); n != 2 {
		t.Fatalf("idle heartbeat: %d MsgApp, want 2", n)
	}
}

// Uçuştayken araya giren kalp atışı ikinci bir gönderim zinciri doğurmaz: yalnız en son
// girdi taşıyan MsgApp'i kapsayan ack sıradakini yollar.
func TestEagerHeartbeatDoesNotForkChain(t *testing.T) {
	c := eagerCluster(t, true)
	c.propose(1, "a") // anında: [a]
	c.propose(1, "b")
	c.propose(1, "c")
	c.tick(1) // kalp atışı: [a b c]
	c.propose(1, "d")
	c.dropWhere(to(3))
	if n := len(c.queued(pb.MsgApp, 2)); n != 2 {
		t.Fatalf("setup: %d MsgApp to 2", n)
	}
	c.first(kind(pb.MsgApp, 2))
	c.first(kind(pb.MsgAppResp, 2)) // [a] ackı: kalp atışı hâlâ uçuşta
	if n := len(c.queued(pb.MsgApp, 2)); n != 1 {
		t.Fatalf("stale-range ack forked a chain: %d MsgApp to 2", n)
	}
	c.first(kind(pb.MsgApp, 2))
	c.first(kind(pb.MsgAppResp, 2)) // [a b c] ackı: sıradaki [d]
	if ms := c.queued(pb.MsgApp, 2); len(ms) != 1 || len(ms[0].Entries) != 1 || string(ms[0].Entries[0].Data) != "d" {
		t.Fatalf("follow-up after covering ack: %+v", ms)
	}
}

func TestEagerLostMessageRecoveredByHeartbeat(t *testing.T) {
	c := eagerCluster(t, true)
	c.propose(1, "a")
	c.dropWhere(all)
	c.propose(1, "b")
	if len(c.queue) != 0 {
		t.Fatalf("send while one in flight: %d", len(c.queue))
	}
	c.tick(1)
	for _, p := range []uint64{2, 3} {
		if ms := c.queued(pb.MsgApp, p); len(ms) != 1 || len(ms[0].Entries) != 2 {
			t.Fatalf("heartbeat to %d: %+v", p, ms)
		}
	}
	c.settle()
	c.propose(1, "c")
	if len(c.queue) != 2 {
		t.Fatalf("after recovery Propose sent %d", len(c.queue))
	}
	c.settle()
	if !c.appliedData("c") {
		t.Fatal("c not committed")
	}
}

// Ölü eşe öneri sayısından bağımsız olarak kalp atışı başına bir MsgApp gider.
func TestEagerDeadPeerOnlyHeartbeats(t *testing.T) {
	c := eagerCluster(t, true)
	c.crash(3)
	sent := 0
	for hb := 0; hb < 10; hb++ {
		for i := 0; i < 10; i++ {
			c.propose(1, "x")
			c.settle() // ölü eşe gidenler de kuyruktan düşer; sayım önce yapılır
		}
		c.nodes[0].Tick()
		c.drain(1)
		sent += len(c.queued(pb.MsgApp, 3))
		c.settle()
	}
	// İlk öneri anında, sonrası yalnız kalp atışı (sayım tick sonrası: ilk gönderim settle'da düştü).
	if sent != 10 {
		t.Fatalf("dead peer got %d MsgApp over 10 heartbeats", sent)
	}
	c.propose(1, "y")
	if n := len(c.queued(pb.MsgApp, 3)); n != 0 {
		t.Fatalf("eager send to dead peer between heartbeats: %d", n)
	}
}

func TestEagerRejectRewind(t *testing.T) {
	c := eagerCluster(t, true)
	c.cut(1, 3)
	for i := 0; i < 5; i++ {
		c.propose(1, "x")
		c.settle()
	}
	c.heal()
	c.campaign(2) // yeni lider: next iyimser, 3 geride → red + geri sarma
	c.votes()
	c.propose(2, "y") // no-op MsgApp'leri uçuşta: yeni gönderim yok
	if n := len(c.queued(pb.MsgApp, 3)); n != 1 {
		t.Fatalf("setup: %d MsgApp to 3", n)
	}
	apps := forPeer(c.run(all), 3)
	if len(c.raw(3).log) != len(c.raw(2).log) || len(c.queue) != 0 {
		t.Fatalf("S3 not caught up without tick: %v vs %v", logTerms(c.raw(3)), logTerms(c.raw(2)))
	}
	if got := fmt.Sprint(sizes(apps)); got != "[1 7]" { // sonda + geri sarılmış tek gönderim
		t.Fatalf("catch-up batches %s, want [1 7]", got)
	}
	c.checkSafety()
}

// becomeLeader uçuş işaretini sıfırlar: eski liderlikten kalan işaret yeni term'i kilitlemez.
func TestEagerInFlightResetOnBecomeLeader(t *testing.T) {
	c := eagerCluster(t, true)
	for i := 0; i < 3; i++ {
		c.propose(1, "x")
	}
	c.dropWhere(all)
	c.campaign(2)
	c.settle()
	c.campaign(1)
	c.settle()
	if c.raw(1).state != StateLeader {
		t.Fatalf("setup: %+v", c.nodes[0].Status())
	}
	c.propose(1, "z")
	if len(c.queue) != 2 {
		t.Fatalf("new term: Propose sent %d", len(c.queue))
	}
}

func (c *cluster) compact(id uint64) {
	c.t.Helper()
	n := c.raw(id)
	if err := n.Compact(n.applied, []byte("snap")); err != nil {
		c.t.Fatal(err)
	}
	c.drain(id)
}

func count(ms []pb.Message, typ pb.MessageType) (k int) {
	for _, m := range ms {
		if m.Type == typ {
			k++
		}
	}
	return k
}

// Snapshot anında yoldan hiç gönderilmez (K24): öneri ve ackler MsgSnap tekrarlamaz.
func TestEagerNeverRepeatsSnapshot(t *testing.T) {
	c := eagerCluster(t, true)
	c.cut(1, 3)
	for i := 0; i < 5; i++ {
		c.propose(1, "x")
		c.settle()
	}
	c.compact(1)
	c.heal()
	toOthers := func(m pb.Message) bool { return m.To != 3 && m.From != 3 }
	c.tick(1) // 3'ün işareti eski; kalp atışı snapshot yollar
	if got := c.queued(pb.MsgSnap, 3); len(got) != 1 {
		t.Fatalf("heartbeat: %d MsgSnap", len(got))
	}
	for i := 0; i < 10; i++ {
		c.propose(1, "y")
		c.deliver(toOthers)
	}
	if s, a := len(c.queued(pb.MsgSnap, 3)), len(c.queued(pb.MsgApp, 3)); s != 1 || a != 0 {
		t.Fatalf("proposals during snapshot: MsgSnap=%d MsgApp=%d", s, a)
	}
	// Snapshot ackı sıradaki girdileri hemen getirir; ikinci snapshot yok.
	apps := forPeer(c.run(all), 3)
	if count(apps, pb.MsgSnap) != 1 || count(apps, pb.MsgApp) != 1 || len(c.queue) != 0 {
		t.Fatalf("after snapshot ack: snap=%d app=%d", count(apps, pb.MsgSnap), count(apps, pb.MsgApp))
	}
	if c.raw(3).lastIndex() != c.raw(1).lastIndex() {
		t.Fatalf("S3 last=%d leader=%d", c.raw(3).lastIndex(), c.raw(1).lastIndex())
	}
}

// Ack kırpmanın gerisinde kalırsa anında yol snapshot yollamaz; kalp atışına bırakır.
func TestEagerAckBehindCompactionWaitsForHeartbeat(t *testing.T) {
	c := eagerCluster(t, true)
	c.propose(1, "a")
	c.propose(1, "b")
	c.deliver(func(m pb.Message) bool { return m.To != 3 && m.From != 3 })
	c.compact(1)
	c.first(kind(pb.MsgApp, 3))
	c.first(kind(pb.MsgAppResp, 3))
	if len(c.queue) != 0 {
		t.Fatalf("ack behind compaction sent %+v", c.queue)
	}
	c.tick(1)
	if n := len(c.queued(pb.MsgSnap, 3)); n != 1 {
		t.Fatalf("heartbeat: %d MsgSnap", n)
	}
}

// ReadIndex turu uçuştayken de onaylanır ve ek gönderim zinciri doğurmaz.
func TestEagerWithReadIndex(t *testing.T) {
	c := eagerCluster(t, true)
	c.propose(1, "a") // [a]
	c.propose(1, "b")
	if !c.nodes[0].ReadIndex(7) { // tur: [a b]
		t.Fatal("ReadIndex refused")
	}
	c.drain(1)
	apps := forPeer(c.run(all), 2)
	if got := fmt.Sprint(sizes(apps)); got != "[1 2]" {
		t.Fatalf("batches %s, want [1 2]", got)
	}
	if len(c.reads[0]) != 1 || c.reads[0][0].Ctx != 7 || c.raw(1).hs.Commit != 3 || len(c.queue) != 0 {
		t.Fatalf("reads=%v commit=%d queue=%d", c.reads[0], c.raw(1).hs.Commit, len(c.queue))
	}
	// Yakalamış kümede okuma turu yalnız kendi MsgApp'ini yollar.
	c.nodes[0].ReadIndex(8)
	c.drain(1)
	if n := len(c.run(all)); n != 2 {
		t.Fatalf("idle read round: %d MsgApp", n)
	}
}
