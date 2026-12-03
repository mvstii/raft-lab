// Package server: Raft düğümü sürücüsü (K47). raft.Node, storage.Store ve kv.Store
// TEK goroutine'e aittir; dışarısı onunla yalnız kanallar ve atomik gözlemlerle konuşur.
// Zaman yalnız burada akar (testte testing/synctest, K50).
package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mvstii/raft-lab/kv"
	"github.com/mvstii/raft-lab/raft"
	pb "github.com/mvstii/raft-lab/raft/raftpb"
	"github.com/mvstii/raft-lab/storage"
	"github.com/mvstii/raft-lab/transport"
	"github.com/mvstii/raft-lab/transport/grpc/wire"
)

const (
	tickInterval  = 10 * time.Millisecond
	electionTick  = 50 // seçim zaman aşımı 500-990 ms
	heartbeatTick = 5

	// Bir turda en çok bu kadar girdi alınır; bayt bütçesi dolunca da durulur
	// (bütçeyi aşan son girdi tura dahildir).
	maxBatch      = 256
	maxBatchBytes = 4 << 20

	maxPendingReads  = 4096
	maxPendingWrites = 4096
	// maxReadRounds onaylanmamış ReadIndex turu sınırı: azınlıktaki liderde çekirdeğin
	// bekleyen listesi büyümez, yeni okumalar sürücüde (sınırlı) kuyrukta kalır.
	maxReadRounds = 8

	// maxWireNum ağdan gelen term/indeks üst sınırı: çekirdekte +1 taşmasını önler.
	maxWireNum = 1 << 62
)

var (
	// ErrOverloaded bekleyen istek sınırı doldu.
	ErrOverloaded = errors.New("server: overloaded")
	// ErrStopped sürücü durdu.
	ErrStopped = errors.New("server: stopped")

	errTransportClosed = errors.New("server: transport closed")
)

// Config sürücü ayarıdır. Store ve Transport'un sahipliği başarılı Start ile
// Server'a geçer (Close kapatır).
type Config struct {
	ID            uint64
	Peers         []uint64 // kendisi dahil
	Store         storage.Store
	Transport     transport.Transport
	Rand          raft.Rand
	ReadIndex     bool   // false: Get log'dan geçer (K34, A5)
	SnapshotEvery uint64 // bu kadar uygulanan girdide bir Compact; 0 = kapalı
	EagerAppend   bool   // raft.Config.EagerAppend (K54)
}

type request struct {
	ctx   context.Context
	cmd   kv.Command
	data  []byte     // kodlanmış komut
	reply chan reply // 1 tamponlu, en çok bir yanıt: sürücü bloklanmaz
}

type reply struct {
	resp wire.Response
	err  error
}

func (r *request) answer(resp wire.Response) { r.reply <- reply{resp: resp} }
func (r *request) overloaded()               { r.reply <- reply{err: ErrOverloaded} }
func (r *request) canceled() bool            { return r.ctx.Err() != nil }

type writeWaiter struct {
	index, term uint64
	req         *request
}

// readRound tek ReadIndex çağrısını paylaşan okumalardır.
type readRound struct {
	ctx, index uint64
	confirmed  bool
	reqs       []*request
}

// Server çalışan bir düğümdür; transport/grpc.Handler'ı gerçekler.
type Server struct {
	id        uint64
	peers     []uint64
	store     storage.Store
	tr        transport.Transport
	readIndex bool
	every     uint64

	reqs    chan *request
	stop    chan struct{}
	done    chan struct{} // sürücü döngüsü bitti
	err     error         // ölümcül hata; done kapandıktan sonra okunur
	status  atomic.Pointer[wire.Status]
	dropped atomic.Uint64

	mu       sync.Mutex // api, closing
	api      io.Closer
	closing  bool
	once     sync.Once
	closeErr error

	// Aşağısı yalnız sürücü goroutine'ine aittir.
	node                     raft.Node
	sm                       *kv.Store
	st                       raft.Status
	applied, commit, snapIdx uint64
	writes                   []writeWaiter // indeks sırasında
	queued                   []*request    // henüz tura girmemiş okumalar
	rounds                   []readRound   // ctx sırasında
	readCtx, ackedCtx        uint64        // verilen ve onaylanan/terk edilen son tur
}

// Start depoyu yükler (K28; Committed snapshot sonrasından yeniden oynatılır, K11)
// ve sürücü goroutine'ini başlatır. Hata dönerse Store ve Transport çağıranındır.
func Start(c Config) (*Server, error) {
	if c.Store == nil || c.Transport == nil {
		return nil, errors.New("server: config: Store and Transport are required")
	}
	st, err := c.Store.Load()
	if err != nil {
		return nil, fmt.Errorf("server: load: %w", err)
	}
	sm := kv.New()
	var snap *pb.Snapshot
	if st.Snapshot.Metadata.Index != 0 {
		if sm, err = kv.Unmarshal(st.Snapshot.Data); err != nil {
			return nil, fmt.Errorf("server: load snapshot: %w", err)
		}
		snap = &st.Snapshot
	}
	node, err := raft.NewNode(raft.Config{
		ID: c.ID, Peers: c.Peers, ElectionTick: electionTick, HeartbeatTick: heartbeatTick,
		HardState: st.HardState, Entries: st.Entries, Snapshot: snap, Rand: c.Rand,
		EagerAppend: c.EagerAppend,
	})
	if err != nil {
		return nil, fmt.Errorf("server: %w", err)
	}
	return start(c, node, sm, st.Snapshot.Metadata.Index, st.HardState.Commit), nil
}

func start(c Config, node raft.Node, sm *kv.Store, snapIdx, commit uint64) *Server {
	s := &Server{
		id: c.ID, peers: slices.Clone(c.Peers), store: c.Store, tr: c.Transport,
		readIndex: c.ReadIndex, every: c.SnapshotEvery,
		reqs: make(chan *request), stop: make(chan struct{}), done: make(chan struct{}),
		node: node, sm: sm, st: node.Status(),
		applied: snapIdx, snapIdx: snapIdx, commit: commit,
	}
	s.publish()
	go s.run()
	return s
}

// Do bir KV isteğini yürütür. Sonuç yanıt kodundadır; hata yalnız ctx bitişi veya
// ErrOverloaded'dır. CodeNotLeader/CodeStopped yazmanın uygulanmadığını GARANTİ ETMEZ:
// istemci aynı client/seq ile yeniden dener (oturum tekilleştirir, K33).
func (s *Server) Do(ctx context.Context, cmd kv.Command) (wire.Response, error) {
	stopped := wire.Response{Code: wire.CodeStopped}
	data, err := kv.Encode(cmd) // anlamsal denetim: op, client, seq, boyut
	if err != nil {
		return wire.Response{Code: wire.CodeBadRequest}, nil
	}
	r := &request{ctx: ctx, cmd: cmd, data: data, reply: make(chan reply, 1)}
	select {
	case s.reqs <- r:
	case <-ctx.Done():
		return wire.Response{}, ctx.Err()
	case <-s.done:
		return stopped, nil
	}
	select {
	case x := <-r.reply:
		return x.resp, x.err
	case <-ctx.Done():
		return wire.Response{}, ctx.Err() // waiter bir sonraki tıkta düşer
	case <-s.done:
		select {
		case x := <-r.reply:
			return x.resp, x.err
		default:
			return stopped, nil
		}
	}
}

// Status son turun sonundaki durumu döndürür.
func (s *Server) Status(context.Context) (wire.Status, error) {
	select {
	case <-s.done:
		return wire.Status{}, ErrStopped
	default:
		return *s.status.Load(), nil
	}
}

// Done sürücü döngüsü bitince (Close veya ölümcül hata) kapanır.
func (s *Server) Done() <-chan struct{} { return s.done }

// Err ölümcül sürücü hatasıdır; Done kapanmadan önce nil.
func (s *Server) Err() error {
	select {
	case <-s.done:
		return s.err
	default:
		return nil
	}
}

// Dropped ağdan gelip denetimden geçemeyen ileti sayısı.
func (s *Server) Dropped() uint64 { return s.dropped.Load() }

// Attach istemci dinleyicisini bağlar; Close onu sürücüden ÖNCE kapatır. Kapanan
// sunucuya bağlanan dinleyici hemen kapatılır.
func (s *Server) Attach(api io.Closer) {
	s.mu.Lock()
	closing := s.closing
	if !closing {
		s.api = api
	}
	s.mu.Unlock()
	if closing {
		_ = api.Close()
	}
}

// Close sırayla istemci dinleyicisini, sürücüyü (bekleyenler CodeStopped alır),
// taşıyıcıyı ve depoyu kapatır. Tekrar çağrılabilir; hep ilk sonucu döner.
func (s *Server) Close() error {
	s.once.Do(func() {
		s.mu.Lock()
		s.closing = true
		api := s.api
		s.mu.Unlock()
		var apiErr error
		if api != nil {
			apiErr = api.Close()
		}
		close(s.stop)
		<-s.done
		trErr := s.tr.Close()
		s.closeErr = errors.Join(s.err, apiErr, trErr, s.store.Close())
	})
	return s.closeErr
}

// ---- sürücü goroutine'i ----

func (s *Server) run() {
	defer close(s.done)
	s.err = s.loop()
	s.failAll(wire.Response{Code: wire.CodeStopped})
}

// loop: bir girdi bekle, bloksuz toplulaştır, Ready'yi boşalt.
func (s *Server) loop() error {
	t := time.NewTicker(tickInterval)
	defer t.Stop()
	recv := s.tr.Recv()
	for {
		if err := s.drain(); err != nil {
			return err
		}
		s.publish()
		size := 0
		select {
		case <-s.stop:
			return nil
		case <-t.C:
			s.tick()
		case m, ok := <-recv:
			if !ok {
				return errTransportClosed
			}
			size += s.step(m)
		case r := <-s.reqs:
			size += s.request(r)
		}
	batch:
		for n := 1; n < maxBatch && size < maxBatchBytes; n++ {
			select {
			case <-t.C:
				s.tick()
			case m, ok := <-recv:
				if !ok {
					return errTransportClosed
				}
				size += s.step(m)
			case r := <-s.reqs:
				size += s.request(r)
			default:
				break batch
			}
		}
		select { // yük altında kapanış gecikmesin
		case <-s.stop:
			return nil
		default:
		}
	}
}

func (s *Server) tick() {
	s.node.Tick()
	s.observe()
	s.sweep()
}

// step ağ iletisini denetleyip çekirdeğe verir; veri baytını döner.
func (s *Server) step(m pb.Message) int {
	size := 0
	for _, e := range m.Entries {
		size += len(e.Data)
	}
	if m.Snapshot != nil {
		size += len(m.Snapshot.Data)
	}
	if !s.valid(m) || s.node.Step(m) != nil {
		s.dropped.Add(1)
		return size
	}
	s.observe()
	return size
}

// valid wire'ın yapmadığı anlamsal denetimdir. Bozuk snapshot yükü diske yazılmadan
// burada düşer.
func (s *Server) valid(m pb.Message) bool {
	if m.To != s.id || m.From == s.id || !slices.Contains(s.peers, m.From) ||
		m.Type < pb.MsgHeartbeat || m.Type > pb.MsgSnap ||
		max(m.Term, m.LogTerm, m.Index, m.Commit, m.Context) > maxWireNum {
		return false
	}
	for _, e := range m.Entries {
		if max(e.Term, e.Index) > maxWireNum {
			return false
		}
	}
	if m.Type != pb.MsgSnap {
		return true
	}
	sn := m.Snapshot
	if sn == nil || max(sn.Metadata.Index, sn.Metadata.Term) > maxWireNum {
		return false
	}
	_, err := kv.Unmarshal(sn.Data)
	return err == nil
}

// observe term/rol değiştiyse tüm bekleyenleri düşürür (K47); çekirdek de bekleyen
// ReadIndex turlarını silmiştir.
func (s *Server) observe() {
	st := s.node.Status()
	changed := st.State != s.st.State || st.Term != s.st.Term
	s.st = st
	if changed {
		s.failAll(s.notLeader())
		s.ackedCtx = s.readCtx
	}
}

func (s *Server) notLeader() wire.Response {
	return wire.Response{Code: wire.CodeNotLeader, Leader: s.st.Lead}
}

func (s *Server) failAll(resp wire.Response) {
	for _, w := range s.writes {
		w.req.answer(resp)
	}
	for _, r := range s.queued {
		r.answer(resp)
	}
	for _, rd := range s.rounds {
		for _, r := range rd.reqs {
			r.answer(resp)
		}
	}
	s.writes, s.queued, s.rounds = nil, nil, nil
}

// sweep istemcisi vazgeçen (ctx biten) bekleyenleri düşürür.
func (s *Server) sweep() {
	s.writes = slices.DeleteFunc(s.writes, func(w writeWaiter) bool { return w.req.canceled() })
	s.queued = slices.DeleteFunc(s.queued, (*request).canceled)
	for i := range s.rounds {
		s.rounds[i].reqs = slices.DeleteFunc(s.rounds[i].reqs, (*request).canceled)
	}
	s.rounds = slices.DeleteFunc(s.rounds, func(rd readRound) bool { return len(rd.reqs) == 0 })
}

func (s *Server) pendingReads() int {
	n := len(s.queued)
	for _, rd := range s.rounds {
		n += len(rd.reqs)
	}
	return n
}

// request istemci isteğini kaydeder; veri baytını döner.
func (s *Server) request(r *request) int {
	switch {
	case r.canceled():
	case s.readIndex && r.cmd.Op == kv.OpGet:
		switch {
		case s.st.State != raft.StateLeader:
			r.answer(s.notLeader())
		case s.pendingReads() >= maxPendingReads:
			r.overloaded()
		default:
			s.queued = append(s.queued, r)
		}
	case len(s.writes) >= maxPendingWrites:
		r.overloaded()
	default:
		index, term, ok := s.node.Propose(r.data)
		if !ok {
			r.answer(s.notLeader())
			break
		}
		s.writes = append(s.writes, writeWaiter{index, term, r})
	}
	return len(r.data)
}

// startReads kuyruktaki okumaların hepsi için TEK ReadIndex turu açar.
func (s *Server) startReads() {
	if len(s.queued) == 0 || s.readCtx-s.ackedCtx >= maxReadRounds {
		return
	}
	ctx := s.readCtx + 1
	if !s.node.ReadIndex(ctx) { // lider kendi teriminde henüz commit etmedi (V6)
		for _, r := range s.queued {
			r.answer(s.notLeader())
		}
		s.queued = nil
		return
	}
	s.readCtx = ctx
	s.rounds = append(s.rounds, readRound{ctx: ctx, reqs: s.queued})
	s.queued = nil
}

// drain Ready'leri boşaltır: Save → Send → snapshot → apply → ReadStates → Advance →
// Compact. Hata ölümcüldür; Save başarısızsa hiçbir şey gönderilmez veya uygulanmaz.
func (s *Server) drain() error {
	for {
		s.startReads()
		r := s.node.Ready()
		if r.IsEmpty() {
			return nil
		}
		if !pb.IsEmptyHardState(r.HardState) || r.Snapshot != nil || len(r.Entries) > 0 {
			if err := s.store.Save(r.HardState, r.Snapshot, r.Entries); err != nil {
				return fmt.Errorf("server: save: %w", err)
			}
		}
		if !pb.IsEmptyHardState(r.HardState) {
			s.commit = r.HardState.Commit
		}
		if len(r.Messages) > 0 {
			if err := s.tr.Send(r.Messages); err != nil {
				return fmt.Errorf("server: send: %w", err)
			}
		}
		if sn := r.Snapshot; sn != nil && sn.Metadata.Index > s.applied { // değilse yerel Compact
			if err := s.install(sn); err != nil {
				return err
			}
		}
		for _, e := range r.Committed {
			s.apply(e)
		}
		s.readStates(r.ReadStates) // kurulum/uygulamadan SONRA: applied güncel
		s.node.Advance(r)
		if err := s.compact(); err != nil {
			return err
		}
	}
}

func (s *Server) install(sn *pb.Snapshot) error {
	sm, err := kv.Unmarshal(sn.Data)
	if err != nil {
		return fmt.Errorf("server: install snapshot %d: %w", sn.Metadata.Index, err)
	}
	s.sm, s.applied, s.snapIdx = sm, sn.Metadata.Index, sn.Metadata.Index
	for len(s.writes) > 0 && s.writes[0].index <= s.applied { // sonucu bilinemez
		s.writes[0].req.answer(s.notLeader())
		s.writes = s.writes[1:]
	}
	return nil
}

func (s *Server) apply(e pb.Entry) {
	res := s.sm.Apply(e.Index, e.Data)
	s.applied = e.Index
	for len(s.writes) > 0 && s.writes[0].index <= e.Index {
		w := s.writes[0]
		s.writes = s.writes[1:]
		if w.index != e.Index || w.term != e.Term || !bytes.Equal(w.req.data, e.Data) {
			w.req.answer(s.notLeader())
			continue
		}
		var resp wire.Response
		switch {
		case errors.Is(res.Err, kv.ErrStateFull):
			resp.Code = wire.CodeStateFull
		case res.Err != nil:
			resp.Code = wire.CodeBadRequest
		case res.Stale:
			resp.Code = wire.CodeStale
		default:
			resp.Code, resp.Value = wire.CodeOK, slices.Clone(res.Value)
		}
		w.req.answer(resp)
	}
}

// readStates onayları işler ve applied ≥ Index olan turları yanıtlar; kalanlar bekler.
// Bilinmeyen (düşmüş) ctx yok sayılır.
func (s *Server) readStates(states []raft.ReadState) {
	for _, rs := range states {
		if rs.Ctx > s.readCtx {
			continue
		}
		s.ackedCtx = max(s.ackedCtx, rs.Ctx)
		for i := range s.rounds {
			if s.rounds[i].ctx == rs.Ctx {
				s.rounds[i].index, s.rounds[i].confirmed = rs.Index, true
			}
		}
	}
	s.rounds = slices.DeleteFunc(s.rounds, func(rd readRound) bool {
		if !rd.confirmed || s.applied < rd.index {
			return false
		}
		for _, r := range rd.reqs {
			r.answer(wire.Response{Code: wire.CodeOK, Value: slices.Clone(s.sm.Peek(r.cmd.Key))})
		}
		return true
	})
}

func (s *Server) compact() error {
	if s.every == 0 || s.applied-s.snapIdx < s.every {
		return nil
	}
	switch err := s.node.Compact(s.applied, s.sm.Marshal()); {
	case err == nil:
		s.snapIdx = s.applied
	case !errors.Is(err, raft.ErrCompacted) && !errors.Is(err, raft.ErrUnavailable):
		return fmt.Errorf("server: compact: %w", err)
	}
	return nil
}

func (s *Server) publish() {
	st := s.node.Status()
	s.status.Store(&wire.Status{ID: st.ID, Term: st.Term, Vote: st.Vote, Lead: st.Lead,
		State: uint32(st.State), Commit: s.commit, Applied: s.applied})
}
