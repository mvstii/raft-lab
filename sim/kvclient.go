package sim

import (
	"errors"
	"slices"
	"strconv"

	"github.com/mvstii/raft-lab/kv"
	"github.com/mvstii/raft-lab/raft"
)

// kvClient sim istemcisi (K37): tek bekleyen istek, seq 1'den artar. Zaman aşımı ve
// yeniden denemelerde AYNI seq/komut yeniden gönderilir; deneme sayacı (att) eski
// zamanlayıcı/waiter olaylarını geçersiz kılar.
type kvClient struct {
	id      uint64
	seq     uint64
	pending bool
	cmd     []byte // kodlanmış komut (yeniden denemede aynı bayt)
	op      kv.Op
	key     string
	val     string
	hist    int    // s.kvh indeksi
	att     uint64 // istemci ömrü boyunca monoton deneme sayacı
	tries   int    // bu işlemdeki deneme sayısı
	hint    uint64 // bilinen lider (0: bilinmiyor)
	rr      uint64 // son denenen düğüm (sıradaki canlı düğüm seçimi)
	last    uint64 // son denemenin Propose düğümü
}

// waiter bir düğümde commit/apply bekleyen öneridir (K37): (idx, term) girdinin kimliği,
// (client, seq) istek kimliği, att öneriyi yapan deneme.
type waiter struct {
	idx, term   uint64
	client, seq uint64
	att         uint64
}

// kvReply planlı yanıt teslimi (evKVRet): apply eden düğümden istemciye.
type kvReply struct {
	client, seq uint64
	node, index uint64
	val         []byte
}

func opName(op kv.Op) string {
	switch op {
	case kv.OpPut:
		return "put"
	case kv.OpGet:
		return "get"
	}
	return "append"
}

// kvNote iz notu: "c3#7 append k2 len=8" (değer yazılmaz, K40).
func (c *kvClient) note(n int) string {
	return "c" + u(c.id) + "#" + u(c.seq) + " " + opName(c.op) + " " + c.key + " len=" + strconv.Itoa(n)
}

// kvStart istemcileri kurar ve ilk işlemlerini planlar (artan id; kvRng çekimi).
func (s *Sim) kvStart() {
	s.kvc = make([]kvClient, s.cfg.KV.Clients)
	for i := range s.kvc {
		s.kvc[i].id = uint64(i + 1)
		s.kvScheduleOp(s.kvc[i].id)
	}
}

func (s *Sim) kvScheduleOp(client uint64) {
	s.push(event{at: s.now + s.randRange(s.kvRng, 1, 2*s.cfg.KV.OpMeanMs), kind: evKVOp, node: client})
}

// kvOp yeni işlem seçer (kvRng: önce tür, sonra anahtar), geçmişe call yazar, ilk denemeyi yapar.
func (s *Sim) kvOp(c *kvClient) error {
	if c.pending {
		return nil
	}
	k := s.cfg.KV
	r := s.kvRng.Int64N(1000)
	op := kv.OpPut
	switch {
	case r < k.GetPermille:
		op = kv.OpGet
	case r < k.GetPermille+k.AppendPermille:
		op = kv.OpAppend
	}
	key := "k" + strconv.Itoa(s.kvRng.IntN(k.Keys))
	c.seq++
	val := ""
	if op != kv.OpGet {
		val = "c" + u(c.id) + "s" + u(c.seq) + ";" // benzersiz: çift uygulama Get'te görünür (K38)
	}
	cmd, err := kv.Encode(kv.Command{Op: op, Client: c.id, Seq: c.seq, Key: []byte(key), Val: []byte(val)})
	if err != nil {
		return err
	}
	c.pending, c.cmd, c.op, c.key, c.val, c.tries = true, cmd, op, key, val, 0
	s.kvh = append(s.kvh, histOp{
		client: c.id, in: histInput{op: uint8(op), key: key, val: val},
		call: s.kvStamp(), callMs: s.now, ret: -1,
	})
	c.hist = len(s.kvh) - 1
	return s.kvAttempt(c)
}

// kvPick denemenin hedef düğümü: bilinen lider canlıysa o, değilse son denenenden sonraki
// canlı düğüm; hiç canlı yoksa 0.
func (s *Sim) kvPick(c *kvClient) uint64 {
	if c.hint != 0 && s.nodes[c.hint-1] != nil {
		return c.hint
	}
	n := uint64(len(s.peers))
	for i := uint64(0); i < n; i++ {
		if id := (c.rr+i)%n + 1; s.nodes[id-1] != nil {
			return id
		}
	}
	return 0
}

// kvAttempt bir gönderim: zaman aşımı kurar, düğüme (gerekirse bir kez lidere yönlenerek)
// Propose eder, waiter kaydeder. Reddedilirse RetryMs sonra yeniden dener.
func (s *Sim) kvAttempt(c *kvClient) error {
	c.att++
	c.tries++
	s.push(event{at: s.now + s.cfg.KV.TimeoutMs, kind: evKVTimeout, node: c.id, gen: c.att})
	note := c.note(len(c.val))
	if c.tries > 1 {
		note += " try=" + strconv.Itoa(c.tries)
	}
	id := s.kvPick(c)
	if id == 0 {
		s.emit(Event{Kind: KindKVCall, Note: note})
		s.emit(Event{Kind: KindKVFail, Note: c.note(len(c.val)) + " nolive"})
		c.hint = 0
		s.push(event{at: s.now + s.cfg.KV.RetryMs, kind: evKVRetry, node: c.id, gen: c.att})
		return nil
	}
	c.rr = id
	if st := s.nodes[id-1].Status(); st.State != raft.StateLeader &&
		st.Lead != 0 && st.Lead != id && s.nodes[st.Lead-1] != nil {
		id = st.Lead // lider yönlendirmesi (bir kez, sim/workload.go deseni)
	}
	c.last = id
	s.emit(Event{Node: id, Kind: KindKVCall, Note: note})
	if s.cfg.KVBugs&kv.BugLocalRead != 0 && c.op == kv.OpGet && s.nodes[id-1].Status().State == raft.StateLeader {
		// HATA (kv-local-read): lider sanan düğüm Get'i log'a yazmadan yerel durumdan yanıtlar.
		// Bölünmedeki eski lider eski değer döner (K34 ihlali). Yanıt gecikmesi kvRng'den (yalnız bayrak açıkken).
		n := s.cfg.Net
		at := s.now + s.randRange(s.kvRng, n.MinDelayMs, n.MaxDelayMs)
		val := slices.Clone(s.sm[id-1].store.Peek([]byte(c.key)))
		s.push(event{at: at, kind: evKVRet, rep: &kvReply{client: c.id, seq: c.seq, node: id, val: val}})
		return nil
	}
	idx, term, ok := s.nodes[id-1].Propose(c.cmd)
	if !ok {
		s.emit(Event{Node: id, Kind: KindKVFail, Note: c.note(len(c.val)) + " reject"})
		c.hint = 0
		s.push(event{at: s.now + s.cfg.KV.RetryMs, kind: evKVRetry, node: c.id, gen: c.att})
		return nil
	}
	m := &s.sm[id-1]
	m.addWaiter(waiter{idx: idx, term: term, client: c.id, seq: c.seq, att: c.att})
	return s.drain(id) // waiter drain'den ÖNCE kayıtlı olmalı (tek düğümlü küme aynı drain'de uygular)
}

// kvTimeout: deneme hâlâ güncelse AYNI seq ile sıradaki düğüme geç.
func (s *Sim) kvTimeout(e event) error {
	c := &s.kvc[e.node-1]
	if !c.pending || c.att != e.gen {
		return nil
	}
	s.emit(Event{Node: c.last, Kind: KindKVTimeout, Note: c.note(len(c.val))})
	c.hint, c.rr = 0, c.last
	return s.kvAttempt(c)
}

// kvRetry: kv_fail/reddedilen deneme sonrası yeniden dene (deneme güncelse).
func (s *Sim) kvRetry(e event) error {
	c := &s.kvc[e.node-1]
	if !c.pending || c.att != e.gen {
		return nil
	}
	return s.kvAttempt(c)
}

// kvApply düğümün durum makinesine girdiyi uygular ve bekleyen kayıtları eşleştirir (K37).
// Eşleşme: idx aynı ∧ e.Term == waiter.term ∧ cmd (client, seq) aynı. Eşleşen ve etkili/Dup
// sonuç → kayıpsız gecikmeyle yanıt planlanır (Stale/Err → yanıt yok). Eşleşmeyen → kv_fail
// (yalnız istemcinin GÜNCEL denemesi için; eski deneme sessiz). idx < e.Index kalanlar
// (snapshot atlaması) sessizce düşer → istemci zaman aşımı.
func (s *Sim) kvApply(id uint64, e raft.Entry) error {
	m := &s.sm[id-1]
	res := m.store.Apply(e.Index, e.Data)
	if name, detail := s.inv.onKVApply(id, e, res, m.store.Digest()); name != "" {
		return s.violate(id, e.Term, name, detail)
	}
	if res.Dup {
		s.kvDup++
	}
	if res.Stale {
		s.kvStale++
	}
	n := 0
	for n < len(m.waiters) && m.waiters[n].idx <= e.Index {
		n++
	}
	if n == 0 {
		return nil
	}
	ws := slices.Clone(m.waiters[:n])
	m.waiters = slices.Delete(m.waiters, 0, n)
	cmd, derr := kv.Decode(e.Data)
	for _, w := range ws {
		if w.idx != e.Index {
			continue
		}
		if e.Term == w.term && derr == nil && cmd.Client == w.client && cmd.Seq == w.seq {
			if res.Err == nil && !res.Stale {
				k := s.cfg.Net
				at := s.now + s.randRange(s.kvRng, k.MinDelayMs, k.MaxDelayMs)
				s.push(event{at: at, kind: evKVRet, rep: &kvReply{client: w.client, seq: w.seq, node: id, index: e.Index, val: res.Value}})
			}
			continue
		}
		c := &s.kvc[w.client-1]
		if c.pending && c.seq == w.seq && c.att == w.att {
			s.emit(Event{Node: id, Kind: KindKVFail, Term: e.Term, Index: e.Index, Note: c.note(len(c.val)) + " overwritten"})
			c.hint, c.rr = 0, id
			s.push(event{at: s.now + s.cfg.KV.RetryMs, kind: evKVRetry, node: c.id, gen: c.att})
		}
	}
	return nil
}

// kvInstall snapshot yükünü (K35) katı çözer; bu düğümün store'unu değiştirir ve
// atlanan indekslerin waiter'larını düşürür.
func (s *Sim) kvInstall(id uint64, payload []byte, snapIdx uint64) error {
	st, err := kv.Unmarshal(payload)
	if err != nil {
		return errors.New("sim: snapshot kv payload malformed")
	}
	if name, detail := s.inv.onKVInstall(id, snapIdx, st.Digest()); name != "" {
		return s.violate(id, 0, name, detail)
	}
	st.SetBugs(s.cfg.KVBugs)
	m := &s.sm[id-1]
	m.store = st
	n := 0
	for n < len(m.waiters) && m.waiters[n].idx <= snapIdx {
		n++
	}
	m.waiters = slices.Delete(m.waiters, 0, n)
	return nil
}

// kvDeliver planlı yanıtı teslim eder: yalnız istemcinin bekleyen seq'ine; eski seq yok sayılır.
func (s *Sim) kvDeliver(r *kvReply) {
	c := &s.kvc[r.client-1]
	if !c.pending || c.seq != r.seq {
		return
	}
	h := &s.kvh[c.hist]
	h.ret, h.retMs = s.kvStamp(), s.now
	n := len(c.val)
	if c.op == kv.OpGet {
		h.out.val = string(r.val)
		n = len(r.val)
	}
	s.emit(Event{Node: r.node, Kind: KindKVRet, Index: r.index, Note: c.note(n)})
	c.pending = false
	c.hint = r.node
	s.kvScheduleOp(c.id)
}
