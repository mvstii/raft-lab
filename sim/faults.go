package sim

import (
	"math/rand/v2"
	"strconv"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

// Her hata kendi RNG akışını kullanır; kapalı hata akışından çekim yapılmaz.
const (
	partStream  = 0x70617274 // "part"
	lossStream  = 0x6c6f7373 // "loss"
	spikeStream = 0x7370696b // "spik"
)

// faultsActive hataların hâlâ uygulanıp uygulanmadığı (UntilMs=0 → hep).
func (s *Sim) faultsActive() bool {
	u := s.cfg.Faults.UntilMs
	return u == 0 || s.now < u
}

// route gönderilmiş bir mesajı kuyruğa koyar: düşür? kopyala? gecikme (+sıçrama).
// Taban gecikme her zaman net akışından çekilir (hata açık/kapalı akışı kaydırmaz).
func (s *Sim) route(m pb.Message, mid uint64) {
	f := s.cfg.Faults
	base := s.randRange(s.netRng, s.cfg.Net.MinDelayMs, s.cfg.Net.MaxDelayMs)
	active := s.faultsActive()
	if active && f.DropPermille > 0 && s.lossRng.Int64N(1000) < f.DropPermille {
		s.emit(Event{Node: m.From, Kind: KindDrop, ID: mid, From: m.From, To: m.To, Msg: m.Type.String(), Term: m.Term, Note: "loss"})
		return
	}
	s.push(event{at: s.now + s.spike(base, active), kind: evDeliver, node: m.To, msg: m, mid: mid})
	if active && f.DupPermille > 0 && s.lossRng.Int64N(1000) < f.DupPermille {
		d := s.randRange(s.lossRng, s.cfg.Net.MinDelayMs, s.cfg.Net.MaxDelayMs)
		s.msgN++
		dmid := s.msgN
		s.emit(Event{Node: m.From, Kind: KindSend, ID: dmid, From: m.From, To: m.To, Msg: m.Type.String(), Term: m.Term, Index: m.Index, Commit: m.Commit, Note: "dup=" + strconv.FormatUint(mid, 10)})
		s.push(event{at: s.now + s.spike(d, active), kind: evDeliver, node: m.To, msg: m, mid: dmid})
	}
}

func (s *Sim) spike(base int64, active bool) int64 {
	n := s.cfg.Net
	if active && n.SpikePermille > 0 && s.spikeRng.Int64N(1000) < n.SpikePermille {
		return s.randRange(s.spikeRng, n.MaxDelayMs, n.SpikeMaxMs)
	}
	return base
}

func (s *Sim) partitionEnabled() bool {
	return s.cfg.Faults.PartitionMeanMs > 0 && s.cfg.Nodes >= 2
}

func (s *Sim) nextPartitionAt() int64 {
	return s.now + s.randRange(s.partRng, 1, 2*s.cfg.Faults.PartitionMeanMs)
}

// startPartition rastgele bir azınlık ([1, N/2]) ayırır ve iyileşmeyi planlar.
func (s *Sim) startPartition() {
	if !s.faultsActive() {
		return
	}
	n := s.cfg.Nodes
	perm := make([]uint64, n)
	copy(perm, s.peers)
	s.partRng.Shuffle(n, func(i, j int) { perm[i], perm[j] = perm[j], perm[i] })
	k := 1 + s.partRng.IntN(n/2)
	s.part = make([]bool, n)
	for _, id := range perm[:k] {
		s.part[id-1] = true
	}
	note := "minority="
	first := true
	for _, id := range s.peers { // sıralı
		if s.part[id-1] {
			if !first {
				note += ","
			}
			note += strconv.FormatUint(id, 10)
			first = false
		}
	}
	s.emit(Event{Kind: KindPartition, Note: note})
	f := s.cfg.Faults
	end := s.now + s.randRange(s.partRng, f.PartMinMs, f.PartMaxMs)
	if f.UntilMs > 0 && end > f.UntilMs {
		end = f.UntilMs
	}
	s.push(event{at: end, kind: evHeal})
}

func (s *Sim) heal() {
	if s.part != nil {
		s.part = nil
		s.emit(Event{Kind: KindHeal})
	}
	if s.faultsActive() {
		s.push(event{at: s.nextPartitionAt(), kind: evPartition})
	}
}

// partitioned: aktif bölünmede from ve to farklı taraftaysa true.
func (s *Sim) partitioned(from, to uint64) bool {
	return s.part != nil && s.part[from-1] != s.part[to-1]
}

func newStream(seed, stream uint64) *rand.Rand { return rand.New(rand.NewPCG(seed, stream)) }
