package raft

import (
	"errors"
	"sort"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

// Entry, HardState ve Snapshot raftpb tiplerinin takma adlarıdır.
type (
	Entry     = pb.Entry
	HardState = pb.HardState
	Snapshot  = pb.Snapshot
)

// Hata değişkenleri.
var (
	ErrBadMessage  = errors.New("raft: bad message")
	ErrWrongNode   = errors.New("raft: message addressed to another node")
	ErrUnknownPeer = errors.New("raft: unknown peer")
)

// Node çekirdeğin tek kapısıdır (I/O yok). Çağıran seri çağırır.
type Node interface {
	Step(m pb.Message) error                          // dışarıdan gelen her mesaj
	Tick()                                            // sahte saatten bir tık (ör. 10 ms)
	Propose(cmd []byte) (index, term uint64, ok bool) // lider değilse ok=false
	ReadIndex(ctx uint64) bool                        // §6.4 okuma isteği; kabul edilmezse false (K46)
	Ready() Ready                                     // dışarı çıkacak her şey
	Advance(Ready)                                    // "bunları işledim" onayı
	Status() Status                                   // gözlem: yan etkisiz
	Compact(index uint64, data []byte) error          // yerel log kırpma (K22)
}

// ReadState liderliği onaylanmış bir ReadIndex isteğidir (K45): uygulama
// applied ≥ Index olunca Ctx'li okumayı yanıtlayabilir.
type ReadState struct{ Index, Ctx uint64 }

// Ready dışarı çıkacak işleri taşır. Sürücü sırası: Save(HardState, Snapshot,
// Entries) TEK çağrı, SONRA Messages gönder, Snapshot varsa durum makinesine yükle,
// Committed uygula (hep > Snapshot.Index), ReadStates'i işle, Advance.
type Ready struct {
	HardState HardState    // term, vote, commit -> önce diske
	Entries   []Entry      // diske yazılacak yeni girdiler
	Messages  []pb.Message // diskten SONRA gönderilecekler
	Committed []Entry      // KV'ye uygulanacaklar
	Snapshot  *Snapshot
	// ReadStates onaylı okumalar; applied < Index olanları uygulama kendisi bekletir.
	ReadStates []ReadState

	gen uint64 // dışa kapalı: hangi Ready→Advance neslinden (K4)
}

// IsEmpty r'de işlenecek hiçbir şey yoksa true döner.
func (r Ready) IsEmpty() bool {
	return pb.IsEmptyHardState(r.HardState) && len(r.Entries) == 0 &&
		len(r.Messages) == 0 && len(r.Committed) == 0 && r.Snapshot == nil && len(r.ReadStates) == 0
}

// Config düğümü kurar. HardState ve Entries diskten geri yüklenen durumdur
// (zaten kalıcıdır, yeniden yayılmaz).
type Config struct {
	ID                          uint64
	Peers                       []uint64 // kendisi dahil, tekrarsız
	ElectionTick, HeartbeatTick int
	HardState                   HardState
	Entries                     []Entry   // Snapshot.Index+1'den ardışık
	Snapshot                    *Snapshot // nil veya sıfır üst veri: anlık görüntü yok (K28)
	Bugs                        Bugs      // hata bayrakları (K30); 0 = doğru Raft
	Rand                        Rand      // seçim zaman aşımı rastgeleliği; nil olamaz
	// EagerAppend anında çoğaltmayı açar (K54): Propose ve başarı ackı kalp atışını
	// beklemeden MsgApp yollar, eş başına en çok bir uçuşta. false: yalnız kalp atışı.
	EagerAppend bool
}

// NewNode yapılandırmayı doğrular ve düğümü kurar. Peers kopyalanıp sıralanır.
func NewNode(c Config) (Node, error) {
	if c.ID == 0 {
		return nil, errors.New("raft: config: ID must be non-zero")
	}
	if len(c.Peers) == 0 {
		return nil, errors.New("raft: config: Peers must not be empty")
	}
	peers := append([]uint64(nil), c.Peers...)
	sort.Slice(peers, func(i, j int) bool { return peers[i] < peers[j] })
	self := false
	for i, p := range peers {
		if p == 0 {
			return nil, errors.New("raft: config: peer ID must be non-zero")
		}
		if i > 0 && peers[i-1] == p {
			return nil, errors.New("raft: config: duplicate peer")
		}
		if p == c.ID {
			self = true
		}
	}
	if !self {
		return nil, errors.New("raft: config: ID must be in Peers")
	}
	if c.Rand == nil {
		return nil, errors.New("raft: config: Rand must not be nil")
	}
	if c.HeartbeatTick <= 0 || c.ElectionTick <= c.HeartbeatTick {
		return nil, errors.New("raft: config: need HeartbeatTick > 0 and ElectionTick > HeartbeatTick")
	}
	if c.HardState.Vote != 0 && !hasPeer(peers, c.HardState.Vote) {
		return nil, errors.New("raft: config: Vote is not a peer")
	}
	var snap Snapshot
	if c.Snapshot != nil {
		snap = Snapshot{Metadata: c.Snapshot.Metadata, Data: append([]byte(nil), c.Snapshot.Data...)}
	}
	sm := snap.Metadata
	if (sm.Index == 0) != (sm.Term == 0) {
		return nil, errors.New("raft: config: snapshot Index and Term must both be set or both zero")
	}
	if sm.Term > c.HardState.Term {
		return nil, errors.New("raft: config: snapshot term exceeds HardState.Term")
	}
	prevTerm := sm.Term
	for i, e := range c.Entries {
		if e.Index != sm.Index+uint64(i)+1 {
			return nil, errors.New("raft: config: entries must be consecutive from snapshot index+1")
		}
		if e.Term < prevTerm {
			return nil, errors.New("raft: config: entry terms must not decrease")
		}
		if e.Term > c.HardState.Term {
			return nil, errors.New("raft: config: entry term exceeds HardState.Term")
		}
		prevTerm = e.Term
	}
	if c.HardState.Commit < sm.Index {
		return nil, errors.New("raft: config: Commit below snapshot index")
	}
	if c.HardState.Commit > sm.Index+uint64(len(c.Entries)) {
		return nil, errors.New("raft: config: Commit beyond last entry")
	}
	nd := &node{
		log:           append([]Entry(nil), c.Entries...),
		snap:          sm,
		prevSnap:      sm,
		snapData:      snap.Data,
		stabled:       sm.Index + uint64(len(c.Entries)),
		applied:       sm.Index,
		id:            c.ID,
		peers:         peers,
		hs:            c.HardState,
		prevHS:        c.HardState,
		advGen:        1,
		rand:          c.Rand,
		bugs:          c.Bugs,
		eager:         c.EagerAppend,
		electionTick:  c.ElectionTick,
		heartbeatTick: c.HeartbeatTick,
	}
	nd.resetElectionTimer()
	return nd, nil
}

func hasPeer(sorted []uint64, id uint64) bool {
	i := sort.Search(len(sorted), func(i int) bool { return sorted[i] >= id })
	return i < len(sorted) && sorted[i] == id
}
