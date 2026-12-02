package kv

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/fnv"
	"slices"
	"sort"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

// MaxStateBytes Size() üst sınırı (K31): H5 başlığı (16 B) + 1 MiB pay ile snapshot
// Data'sı pb.MaxSnapshotData'yı asla aşmaz.
const MaxStateBytes = pb.MaxSnapshotData - 16 - (1 << 20)

// ErrStateFull yeni durum MaxStateBytes'ı aşacaksa; durum değişmez.
var ErrStateFull = errors.New("kv: state full")

// Marshal biçiminin sabit parçaları (K35): 'K',1 | digest u64 | nKeys u32 ... nSess u32.
const headerSize = 2 + 8 + 4 + 4

func pairSize(klen, vlen int) int { return 2 + klen + 4 + vlen }
func sessionSize(rlen int) int    { return 8 + 8 + 1 + 4 + rlen }

type kvPair struct {
	key, val []byte
}

type session struct {
	client, seq uint64
	op          Op
	result      []byte
}

// Result bir komutun uygulanma sonucudur.
type Result struct {
	Value []byte // Get değeri (Put/Append için nil)
	Dup   bool   // seq == son seq: önbellekteki sonuç, durum değişmedi
	Stale bool   // seq < son seq: etkisiz, yanıtlanmaz
	Err   error  // ErrBadCommand | ErrStateFull
}

// Store deterministik, I/O'suz KV durum makinesidir. Map yok: sıralı dilimler (K31).
type Store struct {
	pairs    []kvPair  // anahtara göre sıralı
	sessions []session // client'a göre sıralı
	size     int       // artımlı Size()
	digest   uint64
	maxState int
	bugs     Bugs
}

// New boş bir Store döner.
func New() *Store { return NewWithBugs(0) }

// NewWithBugs bug bayraklı Store döner (yalnız hunt/test; sıfır = doğru, RNG çekmez).
func NewWithBugs(b Bugs) *Store {
	return &Store{size: headerSize, maxState: MaxStateBytes, bugs: b}
}

// SetBugs bug bayraklarını atar (Unmarshal ile kurulan Store için; yalnız sim/hunt).
func (s *Store) SetBugs(b Bugs) { s.bugs = b }

// Size Marshal çıktısının bayt uzunluğudur (artımlı izlenir).
func (s *Store) Size() int { return s.size }

// Peek anahtarın mevcut değerini log'suz okur (yalnız sim'in kv-local-read hatası; durum değişmez).
// Yoksa nil. Dönen dilim paylaşılır: değiştirilmemeli.
func (s *Store) Peek(key []byte) []byte {
	if i, ok := s.findPair(key); ok {
		return s.pairs[i].val
	}
	return nil
}

// Digest uygulanan komut zincirinin özetidir (K36).
func (s *Store) Digest() uint64 { return s.digest }

func (s *Store) findPair(key []byte) (int, bool) {
	return sort.Find(len(s.pairs), func(i int) int { return bytes.Compare(key, s.pairs[i].key) })
}

func (s *Store) findSession(client uint64) (int, bool) {
	i := sort.Search(len(s.sessions), func(i int) bool { return s.sessions[i].client >= client })
	return i, i < len(s.sessions) && s.sessions[i].client == client
}

func fnvBytes(b []byte) uint64 {
	h := fnv.New64a()
	h.Write(b)
	return h.Sum64()
}

// chain K36: FNV64a(önceki, index, hash(cmd), hash(result), bayrak).
func (s *Store) chain(index uint64, cmd []byte, r Result) {
	var buf [33]byte
	binary.LittleEndian.PutUint64(buf[0:], s.digest)
	binary.LittleEndian.PutUint64(buf[8:], index)
	binary.LittleEndian.PutUint64(buf[16:], fnvBytes(cmd))
	binary.LittleEndian.PutUint64(buf[24:], fnvBytes(r.Value))
	switch {
	case r.Err != nil:
		buf[32] = 3
	case r.Stale:
		buf[32] = 2
	case r.Dup:
		buf[32] = 1
	}
	s.digest = fnvBytes(buf[:])
}

// Apply log girdisini uygular. Çözülemeyen cmd → ErrBadCommand, durum değişmez.
// Her çağrı (hata dahil) Digest zincirine girer: aynı index → aynı digest (I14).
func (s *Store) Apply(index uint64, cmd []byte) Result {
	r := s.apply(cmd)
	s.chain(index, cmd, r)
	return r
}

func (s *Store) apply(raw []byte) Result {
	c, err := Decode(raw)
	if err != nil {
		return Result{Err: ErrBadCommand}
	}
	si, haveSess := s.findSession(c.Client)
	if haveSess && s.bugs&BugNoDedup == 0 {
		last := s.sessions[si]
		if c.Seq == last.seq {
			return Result{Value: slices.Clone(last.result), Dup: true}
		}
		if c.Seq < last.seq {
			return Result{Stale: true}
		}
	}

	pi, havePair := s.findPair(c.Key)
	var cur []byte
	if havePair {
		cur = s.pairs[pi].val
	}
	var res, next []byte // sonuç değeri; Put/Append için yeni değer
	delta := 0
	switch c.Op {
	case OpGet:
		res = slices.Clone(cur)
	case OpPut:
		next = slices.Clone(c.Val)
	case OpAppend:
		next = append(slices.Clone(cur), c.Val...)
	}
	if c.Op != OpGet {
		if havePair {
			delta += len(next) - len(cur)
		} else {
			delta += pairSize(len(c.Key), len(next))
		}
	}
	oldRes := 0
	if haveSess {
		oldRes = len(s.sessions[si].result)
	} else {
		delta += sessionSize(0)
	}
	delta += len(res) - oldRes
	if s.size+delta > s.maxState {
		return Result{Err: ErrStateFull}
	}

	if c.Op != OpGet {
		if havePair {
			s.pairs[pi].val = next
		} else {
			s.pairs = slices.Insert(s.pairs, pi, kvPair{key: slices.Clone(c.Key), val: next})
		}
	}
	ns := session{client: c.Client, seq: c.Seq, op: c.Op, result: slices.Clone(res)}
	if haveSess {
		s.sessions[si] = ns
	} else {
		s.sessions = slices.Insert(s.sessions, si, ns)
	}
	s.size += delta
	return Result{Value: res}
}
