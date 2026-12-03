// Package sim: tek iş parçacıklı, tohumlu, deterministik simülatör.
// Sahte saat (1 tık = 10 ms), mesaj kuyruğu, düğüm öldür/dirilt, JSONL iz.
package sim

import (
	"container/heap"
	"errors"
	"io"
	"math/rand/v2"
	"strconv"

	"github.com/mvstii/raft-lab/kv"
	"github.com/mvstii/raft-lab/raft"
	pb "github.com/mvstii/raft-lab/raft/raftpb"
	"github.com/mvstii/raft-lab/storage"
)

const (
	tickMs        = 10
	electionTick  = 10
	heartbeatTick = 1
	maxDrainLoops = 64
	faultStream   = 0x6661756c74 // "fault"
	netStream     = 0x6e6574     // "net"
	raftStream    = 0x72616674   // "raft"
	workStream    = 0x776f726b   // "work"
	drainStream   = 0x6472616e   // "dran"
	kvStream      = 0x6b7673     // "kvs" (K37)
)

// Result bir koşunun özeti. Events iz satırı sayısıdır.
type Result struct {
	Events   uint64
	Hash     [32]byte
	LeaderMs int64 // ilk liderin görüldüğü an (ms); -1: hiç
}

// Short hash'in ilk 6 hex hanesi.
func (r Result) Short() string {
	const hexd = "0123456789abcdef"
	var b [6]byte
	for i := range b {
		v := r.Hash[i/2]
		if i%2 == 0 {
			v >>= 4
		}
		b[i] = hexd[v&0xf]
	}
	return string(b[:])
}

// Sim simülatör durumudur. Düğümler dilimde tutulur (indeks id-1); map yok.
type Sim struct {
	cfg      Config
	tw       *TraceWriter
	now      int64
	seq      uint64
	msgN     uint64 // K18: yönlendirilen her mesaj kopyası için benzersiz kimlik
	q        eventQueue
	faultRng *rand.Rand
	netRng   *rand.Rand
	partRng  *rand.Rand
	lossRng  *rand.Rand
	spikeRng *rand.Rand
	workRng  *rand.Rand
	drainRng *rand.Rand
	kvRng    *rand.Rand // K37: yalnız KV açıkken oluşur (kapalıyken hiç çekilmez)
	kvc      []kvClient // K37: istemciler (KV kapalıyken nil)
	kvh      []histOp   // K38: sanal zamanlı geçmiş
	kvClock  uint64     // call/ret olay sayacı
	kvDup    int        // sayaç (yalnız rapor; RNG/hash'e girmez): Dup uygulamalar
	kvStale  int        // sayaç: Stale uygulamalar
	kvReads  int        // sayaç: ReadIndex ile yanıtlanan okumalar
	armed    []armState // K16: silahlı (ara-drain çökecek) düğümler
	propN    uint64     // öneri deneme sayacı (Data = p<propN>)
	part     []bool     // aktif bölünmede azınlık tarafı (indeks id-1); nil → yok
	peers    []uint64
	nodes    []raft.Node // ölü düğüm nil
	disks    []memDisk
	sm       []smState     // düğüm başına durum makinesi özeti (V1); enkarnasyonla sıfırlanır
	gen      []uint64      // düğüm başına ölüm nesli (her kill artırır)
	ticks    []uint64      // tüm enkarnasyonlar toplamı
	last     []raft.Status // observe: düğümün son gözlenen durumu
	inv      *invariants
	leaderMs int64 // ilk lider anı; -1: yok
	closed   bool
	shadow   []storage.Store // yalnız testler: her Save yansıtılır, revive'da Load karşılaştırılır
	shadowN  int             // yalnız testler: yapılan gölge karşılaştırması sayısı
	err      error           // ilk iz yazım hatası

	sendBeforeSave bool // yalnız testler: drain mesajları Save'den önce yollar (I10 mutasyonu)
}

// New simülatörü kurur ve start olayını yazar. trace nil olabilir (yalnız hash).
func New(cfg Config, trace io.Writer) (*Sim, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if cfg.NewNode == nil {
		cfg.NewNode = raft.NewNode
	}
	s := &Sim{
		cfg:      cfg,
		tw:       NewTraceWriter(trace),
		faultRng: rand.New(rand.NewPCG(cfg.Seed, faultStream)),
		netRng:   rand.New(rand.NewPCG(cfg.Seed, netStream)),
		partRng:  newStream(cfg.Seed, partStream),
		lossRng:  newStream(cfg.Seed, lossStream),
		spikeRng: newStream(cfg.Seed, spikeStream),
		workRng:  newStream(cfg.Seed, workStream),
		drainRng: newStream(cfg.Seed, drainStream),
		armed:    make([]armState, cfg.Nodes),
		nodes:    make([]raft.Node, cfg.Nodes),
		disks:    make([]memDisk, cfg.Nodes),
		sm:       make([]smState, cfg.Nodes),
		ticks:    make([]uint64, cfg.Nodes),
		gen:      make([]uint64, cfg.Nodes),
		last:     make([]raft.Status, cfg.Nodes),
		inv:      newInvariants(cfg.Nodes),
		leaderMs: -1,
	}
	s.inv.safetyOnly = cfg.SafetyOnly
	if cfg.KV.Clients > 0 {
		s.kvRng = newStream(cfg.Seed, kvStream)
	}
	for id := uint64(1); id <= uint64(cfg.Nodes); id++ {
		s.peers = append(s.peers, id)
	}
	ver := "v=2"
	if cfg.KV.Clients > 0 {
		ver = "v=3 kv=1" // K40: KV açıkken eklemeli sürüm; kapalıyken v=2 (hash aynı)
	}
	s.emit(Event{Kind: KindStart, Note: ver + " nodes=" + strconv.Itoa(cfg.Nodes) +
		" duration_ms=" + strconv.FormatInt(cfg.DurationMs, 10)})
	for _, id := range s.peers {
		n, err := s.newIncarnation(id)
		if err != nil {
			_, _, _ = s.tw.Close() // iz yazıcıyı kapat
			return nil, err
		}
		s.nodes[id-1] = n
		s.last[id-1] = n.Status()
	}
	s.push(event{at: tickMs, kind: evTick})
	if cfg.Faults.CrashMeanMs > 0 && cfg.Faults.MaxDown > 0 {
		s.push(event{at: s.nextCrashDelay(), kind: evCrash})
	}
	if s.partitionEnabled() {
		s.push(event{at: s.nextPartitionAt(), kind: evPartition})
	}
	if cfg.Workload.ProposeMeanMs > 0 {
		s.scheduleProposal()
	}
	if cfg.KV.Clients > 0 {
		s.kvStart()
	}
	return s, s.err
}

// Run New + RunUntil(DurationMs) + Close.
func Run(cfg Config, trace io.Writer) (Result, error) {
	s, err := New(cfg, trace)
	if err != nil {
		return Result{}, err
	}
	err = s.RunUntil(cfg.DurationMs)
	if err == nil && s.kvOn() {
		err = s.checkLinearizable(kvLinTimeout) // K39
	}
	if err != nil {
		_, cerr := s.Close() // ihlal izi diske yazılabilsin; yazım hatası yutulmaz
		if cerr != nil && !errors.Is(err, cerr) {
			err = errors.Join(err, cerr)
		}
		return Result{}, err
	}
	return s.Close()
}

// Now sahte saati (ms) döner.
func (s *Sim) Now() int64 { return s.now }

func (s *Sim) emit(e Event) {
	e.TMs = s.now
	if s.err == nil {
		s.err = s.tw.Emit(e)
	}
}

func (s *Sim) push(e event) {
	e.seq = s.seq
	s.seq++
	heap.Push(&s.q, e)
}

func (s *Sim) newIncarnation(id uint64) (raft.Node, error) {
	d := &s.disks[id-1]
	if err := s.shadowCheck(id); err != nil {
		return nil, err
	}
	// K28: durum makinesi snapshot verisinden kurulur; Committed snap.Index+1'den yeniden oynatılır.
	var snap *pb.Snapshot
	s.sm[id-1] = smState{}
	if d.snap.Metadata.Index > 0 {
		snap = &pb.Snapshot{Metadata: d.snap.Metadata, Data: append([]byte(nil), d.snap.Data...)}
		si, sh, payload, ok := parseSmData(d.snap.Data)
		if !ok || si != d.snap.Metadata.Index || s.kvOn() != (len(payload) > 0) {
			return nil, errors.New("sim: disk snapshot data malformed")
		}
		s.sm[id-1] = smState{index: si, hash: sh, snapIdx: si}
		if s.kvOn() {
			if err := s.kvInstall(id, payload, si); err != nil {
				var ie *InvariantError
				if errors.As(err, &ie) {
					return nil, err
				}
				return nil, errors.New("sim: disk snapshot data malformed")
			}
		}
	}
	if s.kvOn() && s.sm[id-1].store == nil {
		s.sm[id-1].store = kv.NewWithBugs(s.cfg.KVBugs)
	}
	s.inv.resetApply(id)
	s.inv.lastApply[id-1] = d.snap.Metadata.Index
	s.inv.resetMem(id, d.hs)
	return s.cfg.NewNode(raft.Config{
		ID:            id,
		Peers:         s.peers,
		ElectionTick:  electionTick,
		HeartbeatTick: heartbeatTick,
		HardState:     d.hs,
		Snapshot:      snap,
		Entries:       d.entries,
		Bugs:          raft.Bugs(s.cfg.Bugs),
		EagerAppend:   s.cfg.EagerAppend,
		Rand:          rand.New(rand.NewPCG(s.cfg.Seed, raftStream+id<<32+s.gen[id-1])),
	})
}

func (s *Sim) checkID(id uint64) error {
	if s.closed {
		return errors.New("sim: closed")
	}
	if id == 0 || id > uint64(s.cfg.Nodes) {
		return errors.New("sim: unknown node " + strconv.FormatUint(id, 10))
	}
	return nil
}

// Kill düğümü öldürür: bellek (düğüm nesnesi) gider, disk kalır.
func (s *Sim) Kill(id uint64) error {
	if err := s.checkID(id); err != nil {
		return err
	}
	if s.nodes[id-1] == nil {
		return errors.New("sim: node already dead")
	}
	s.kill(id)
	return s.err
}

func (s *Sim) kill(id uint64) { s.killNote(id, "") }

func (s *Sim) killNote(id uint64, note string) {
	s.nodes[id-1] = nil
	s.gen[id-1]++
	s.armed[id-1] = armState{}
	s.sm[id-1].waiters = nil // K37: bekleyen istekler silinir (yanıt yok → istemci zaman aşımı)
	s.sm[id-1].reads = nil   // K52: bekleyen okumalar da
	s.emit(Event{Node: id, Kind: KindKill, Note: note})
}

// Revive düğümü diskteki durumdan yeni bir enkarnasyon olarak diriltir.
func (s *Sim) Revive(id uint64) error {
	if err := s.checkID(id); err != nil {
		return err
	}
	if s.nodes[id-1] != nil {
		return errors.New("sim: node already alive")
	}
	n, err := s.newIncarnation(id)
	if err != nil {
		return err
	}
	s.nodes[id-1] = n
	s.emit(Event{Node: id, Kind: KindRevive})
	s.last[id-1] = raft.Status{}
	if err := s.observe(id); err != nil {
		return err
	}
	if err := s.drain(id); err != nil {
		return err
	}
	return s.err
}

// RunUntil olayları tMs'ye (dahil) dek işler; sonunda now = tMs.
func (s *Sim) RunUntil(tMs int64) error {
	if s.closed {
		return errors.New("sim: closed")
	}
	if tMs < s.now {
		return errors.New("sim: RunUntil in the past")
	}
	for len(s.q) > 0 && s.q[0].at <= tMs {
		e := heap.Pop(&s.q).(event)
		s.now = e.at
		if err := s.handle(e); err != nil {
			return err
		}
		if s.err != nil {
			return s.err
		}
	}
	s.now = tMs
	return nil
}

// Close her düğüm için end olayını (artan id) yazar ve izi kapatır.
func (s *Sim) Close() (Result, error) {
	if s.closed {
		return Result{}, errors.New("sim: already closed")
	}
	for _, id := range s.peers {
		s.emit(Event{Node: id, Kind: KindEnd, Note: "ticks=" + strconv.FormatUint(s.ticks[id-1], 10) +
			" alive=" + strconv.FormatBool(s.nodes[id-1] != nil)})
	}
	s.closed = true
	n, sum, err := s.tw.Close()
	if s.err != nil {
		err = s.err
	}
	return Result{Events: n, Hash: sum, LeaderMs: s.leaderMs}, err
}

func (s *Sim) handle(e event) error {
	switch e.kind {
	case evTick:
		for _, id := range s.peers {
			n := s.nodes[id-1]
			if n == nil {
				continue
			}
			s.ticks[id-1]++
			n.Tick()
			if err := s.observe(id); err != nil {
				return err
			}
			if err := s.drain(id); err != nil {
				return err
			}
		}
		s.push(event{at: s.now + tickMs, kind: evTick})
	case evDeliver:
		return s.deliver(e.msg, e.mid)
	case evCrash:
		return s.crash()
	case evPartition:
		s.startPartition()
	case evHeal:
		s.heal()
	case evPropose:
		return s.propose()
	case evArmKill:
		return s.armTimeout(e)
	case evKVOp:
		return s.kvOp(&s.kvc[e.node-1])
	case evKVTimeout:
		return s.kvTimeout(e)
	case evKVRetry:
		return s.kvRetry(e)
	case evKVRet:
		s.kvDeliver(e.rep)
	case evRevive:
		if s.nodes[e.node-1] != nil || s.gen[e.node-1] != e.gen {
			return nil // elle diriltildi ya da arada yeniden öldürüldü (başka ölümün olayı)
		}
		return s.Revive(e.node)
	}
	return nil
}

func (s *Sim) deliver(m pb.Message, mid uint64) error {
	if m.To == 0 || m.To > uint64(s.cfg.Nodes) || m.To == m.From {
		s.emit(Event{Node: m.To, Kind: KindDrop, ID: mid, From: m.From, To: m.To, Msg: m.Type.String(), Term: m.Term, Note: "bad_to"})
		return nil
	}
	if s.partitioned(m.From, m.To) {
		s.emit(Event{Node: m.To, Kind: KindDrop, ID: mid, From: m.From, To: m.To, Msg: m.Type.String(), Term: m.Term, Note: "partition"})
		return nil
	}
	n := s.nodes[m.To-1]
	if n == nil {
		s.emit(Event{Node: m.To, Kind: KindDrop, ID: mid, From: m.From, To: m.To, Msg: m.Type.String(), Term: m.Term, Note: "dead"})
		return nil
	}
	s.emit(Event{Node: m.To, Kind: KindDeliver, ID: mid, From: m.From, To: m.To, Msg: m.Type.String(), Term: m.Term, Index: traceIndex(m), Commit: m.Commit})
	if err := n.Step(m); err != nil {
		s.emit(Event{Node: m.To, Kind: KindStepErr, From: m.From, To: m.To, Msg: m.Type.String(), Note: err.Error()})
	}
	if err := s.observe(m.To); err != nil {
		return err
	}
	return s.drain(m.To)
}

// drain düğümün Ready'sini boşaltır: önce diske, sonra mesajlar, sonra uygula, Advance.
func (s *Sim) drain(id uint64) error {
	n := s.nodes[id-1]
	for i := 0; ; i++ {
		r := n.Ready()
		if r.IsEmpty() {
			return nil
		}
		if i > maxDrainLoops {
			return errors.New("sim: ready did not converge")
		}
		if s.sendBeforeSave {
			if err := s.sendAll(id, n, r.Messages); err != nil {
				return err
			}
		}
		midPoint := -1 // K16: bu Ready'de ara-drain çökmesi noktası (-1: yok)
		if a := s.armed[id-1]; a.on && (!pb.IsEmptyHardState(r.HardState) || len(r.Entries) > 0 || r.Snapshot != nil) {
			if s.faultsActive() {
				midPoint = a.point
			} else {
				s.armed[id-1] = armState{} // hatalar bitti: silah iptal
			}
		}
		if midPoint == 0 {
			s.killArmed(id, "mid=save") // Ready'den hiçbir şey kalıcı olmaz
			return nil
		}
		if name, detail := s.inv.beforeSave(id, r.Snapshot); name != "" {
			return s.violate(id, n.Status().Term, name, detail)
		}
		prevCommit := s.disks[id-1].hs.Commit
		if err := s.disks[id-1].Save(r.HardState, r.Snapshot, r.Entries); err != nil {
			return err
		}
		if err := s.shadowSave(id, r); err != nil {
			return err
		}
		var firstNew uint64
		if len(r.Entries) > 0 {
			firstNew = r.Entries[0].Index
		}
		nCommitted := len(s.inv.committed)
		if name, detail := s.inv.afterSave(id, s.disks, prevCommit, n.Status().Term, firstNew); name != "" {
			return s.violate(id, n.Status().Term, name, detail)
		}
		if err := s.checkLateCommits(nCommitted); err != nil {
			return err
		}
		if r.Snapshot != nil {
			note := "install"
			if r.Snapshot.Metadata.Index <= s.sm[id-1].index {
				note = "local"
			}
			s.emit(Event{Node: id, Kind: KindSnapshot, Term: r.Snapshot.Metadata.Term, Index: r.Snapshot.Metadata.Index, Note: note})
		}
		if !pb.IsEmptyHardState(r.HardState) || len(r.Entries) > 0 {
			ev := Event{Node: id, Kind: KindPersist, Term: r.HardState.Term, Vote: r.HardState.Vote, Commit: r.HardState.Commit}
			if len(r.Entries) > 0 {
				ev.Index = r.Entries[len(r.Entries)-1].Index
				ev.Note = "entries=" + strconv.Itoa(len(r.Entries))
			}
			s.emit(ev)
		}
		if midPoint == 1 {
			s.killArmed(id, "mid=send") // kalıcı, ama hiçbir mesaj gitmedi
			return nil
		}
		if midPoint == 2 {
			k := min(s.armed[id-1].k, len(r.Messages))
			if err := s.sendAll(id, n, r.Messages[:k]); err != nil {
				return err
			}
			s.killArmed(id, "mid=sendk="+strconv.Itoa(k))
			return nil
		}
		if !s.sendBeforeSave {
			if err := s.sendAll(id, n, r.Messages); err != nil {
				return err
			}
		}
		if r.Snapshot != nil && r.Snapshot.Metadata.Index > s.sm[id-1].index {
			if name, detail := s.inv.onInstall(id, r.Snapshot.Metadata.Index); name != "" {
				return s.violate(id, n.Status().Term, name, detail)
			}
			payload, err := s.sm[id-1].install(r.Snapshot, s.kvOn())
			if err != nil {
				return err
			}
			if s.kvOn() {
				if err := s.kvInstall(id, payload, r.Snapshot.Metadata.Index); err != nil {
					return err
				}
			}
		}
		for _, e := range r.Committed {
			s.emit(Event{Node: id, Kind: KindApply, Term: e.Term, Index: e.Index})
			if name, detail := s.inv.onApply(id, e); name != "" {
				return s.violate(id, n.Status().Term, name, detail)
			}
			s.sm[id-1].apply(e)
			if s.kvOn() {
				if err := s.kvApply(id, e); err != nil {
					return err
				}
			}
		}
		if s.kvOn() {
			s.kvReadStates(id, r.ReadStates) // kurulum/uygulamadan SONRA: applied güncel (K52)
		}
		n.Advance(r)
		if err := s.maybeCompact(id, n); err != nil {
			return err
		}
	}
}

// sendAll mesajları yollar; her biri yönlendirilmeden önce göndericinin diskine
// karşı I10 PersistBeforeSend ile denetlenir.
func (s *Sim) sendAll(id uint64, n raft.Node, msgs []pb.Message) error {
	for _, m := range msgs {
		if detail := s.inv.persistBeforeSend(&s.disks[id-1], m); detail != "" {
			return s.violate(id, n.Status().Term, "PersistBeforeSend", detail)
		}
		s.msgN++
		mid := s.msgN
		s.emit(Event{Node: id, Kind: KindSend, ID: mid, From: m.From, To: m.To, Msg: m.Type.String(), Term: m.Term, Index: traceIndex(m), Commit: m.Commit})
		s.route(m, mid)
	}
	return nil
}

func (s *Sim) crash() error {
	if !s.faultsActive() {
		return nil // UntilMs sonrası yeni çökme ve yeniden planlama yok
	}
	var live []uint64
	for _, id := range s.peers {
		if s.nodes[id-1] != nil && !s.armed[id-1].on { // silahlı = kapalı sayılır (MaxDown)
			live = append(live, id)
		}
	}
	if s.cfg.Nodes-len(live) < s.cfg.Faults.MaxDown {
		victim := live[s.faultRng.IntN(len(live))]
		f := s.cfg.Faults
		down := s.randRange(s.faultRng, f.DownMinMs, f.DownMaxMs)
		if f.MidDrainPermille > 0 && s.drainRng.Int64N(1000) < f.MidDrainPermille {
			a := armState{on: true, point: s.drainRng.IntN(3), down: down, gen: s.gen[victim-1]}
			if a.point == 2 {
				a.k = 1 + s.drainRng.IntN(3)
			}
			s.armed[victim-1] = a
			s.push(event{at: s.now + armWindowMs, kind: evArmKill, node: victim, gen: a.gen})
		} else {
			s.kill(victim)
			s.push(event{at: s.now + down, kind: evRevive, node: victim, gen: s.gen[victim-1]})
		}
	}
	s.push(event{at: s.nextCrashDelay(), kind: evCrash})
	return nil
}

// nextCrashDelay mutlak zamanı döner: now + [1, 2*CrashMeanMs].
func (s *Sim) nextCrashDelay() int64 {
	return s.now + s.randRange(s.faultRng, 1, 2*s.cfg.Faults.CrashMeanMs)
}

// randRange [lo, hi] aralığından çeker (Validate lo<=hi sağlar).
func (s *Sim) randRange(r *rand.Rand, lo, hi int64) int64 {
	return lo + r.Int64N(hi-lo+1)
}

// observe düğümün Status'unu önceki gözlemle karşılaştırır; değiştiyse state olayı yazar.
func (s *Sim) observe(id uint64) error {
	st := s.nodes[id-1].Status()
	if st == s.last[id-1] {
		return nil
	}
	s.last[id-1] = st
	s.emit(Event{Node: id, Kind: KindState, Term: st.Term, Vote: st.Vote,
		Note: "role=" + st.State.String() + " lead=" + strconv.FormatUint(st.Lead, 10)})
	s.kvDropReads(id, st)
	if st.State == raft.StateLeader && s.leaderMs < 0 {
		s.leaderMs = s.now
	}
	if name, detail := s.inv.check(id, st); name != "" {
		return s.violate(id, st.Term, name, detail)
	}
	if st.State == raft.StateLeader {
		if name, detail := s.inv.leaderComplete(id, &s.disks[id-1], st.Term, 0); name != "" {
			return s.violate(id, st.Term, name, detail)
		}
	}
	return nil
}

func (s *Sim) violate(id, term uint64, name, detail string) error {
	s.emit(Event{Node: id, Kind: KindViolation, Term: term, Note: name + ": " + detail})
	return &InvariantError{Name: name, TMs: s.now, Detail: detail}
}

// checkLateCommits I5 geç commit: from'dan sonra eklenen commit kayıtlarını, o an canlı
// her lidere karşı denetler (seçimden sonra eski term'de commit edilen girdi).
func (s *Sim) checkLateCommits(from int) error {
	if len(s.inv.committed) == from {
		return nil
	}
	for _, pid := range s.peers {
		n := s.nodes[pid-1]
		if n == nil {
			continue
		}
		if st := n.Status(); st.State == raft.StateLeader {
			if name, detail := s.inv.leaderComplete(pid, &s.disks[pid-1], st.Term, from); name != "" {
				return s.violate(pid, st.Term, name, detail)
			}
		}
	}
	return nil
}
