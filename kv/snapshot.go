package kv

import (
	"bytes"
	"encoding/binary"
	"errors"
	"slices"
)

// ErrBadSnapshot katı Unmarshal reddi (sıra/tekrar/taşma/fazla bayt/geçersiz alan).
var ErrBadSnapshot = errors.New("kv: bad snapshot payload")

// Marshal K35 yükünü üretir:
// 'K',1 | digest u64 | nKeys u32 | (klen u16,key,vlen u32,val)* | nSess u32 | (client u64,seq u64,op u8,rlen u32,result)*
// Sıralı dilimler sayesinde çıktı belirlenimcidir; len == Size().
func (s *Store) Marshal() []byte {
	b := make([]byte, 0, s.size)
	b = append(b, 'K', 1)
	b = binary.LittleEndian.AppendUint64(b, s.digest)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(s.pairs)))
	for _, p := range s.pairs {
		b = binary.LittleEndian.AppendUint16(b, uint16(len(p.key)))
		b = append(b, p.key...)
		b = binary.LittleEndian.AppendUint32(b, uint32(len(p.val)))
		b = append(b, p.val...)
	}
	b = binary.LittleEndian.AppendUint32(b, uint32(len(s.sessions)))
	for _, se := range s.sessions {
		b = binary.LittleEndian.AppendUint64(b, se.client)
		b = binary.LittleEndian.AppendUint64(b, se.seq)
		b = append(b, byte(se.op))
		b = binary.LittleEndian.AppendUint32(b, uint32(len(se.result)))
		b = append(b, se.result...)
	}
	return b
}

type reader struct {
	b   []byte
	bad bool
}

func (r *reader) take(n uint64) []byte {
	if r.bad || n > uint64(len(r.b)) {
		r.bad = true
		return nil
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}

func (r *reader) u16() uint16 {
	if v := r.take(2); v != nil {
		return binary.LittleEndian.Uint16(v)
	}
	return 0
}

func (r *reader) u32() uint32 {
	if v := r.take(4); v != nil {
		return binary.LittleEndian.Uint32(v)
	}
	return 0
}

func (r *reader) u64() uint64 {
	if v := r.take(8); v != nil {
		return binary.LittleEndian.Uint64(v)
	}
	return 0
}

// Unmarshal Marshal çıktısını katı biçimde çözer: sırasız/tekrarlı anahtar veya client,
// uzunluk taşması, geçersiz op/seq/client, Put/Append için dolu sonuç, sınır aşımı ve
// fazla bayt → ErrBadSnapshot. Panic yok. Dönen Store girdiden bağımsızdır.
func Unmarshal(b []byte) (*Store, error) {
	if len(b) > MaxStateBytes {
		return nil, ErrBadSnapshot
	}
	r := &reader{b: b}
	if h := r.take(2); h == nil || h[0] != 'K' || h[1] != 1 {
		return nil, ErrBadSnapshot
	}
	s := New()
	s.digest = r.u64()
	nKeys := r.u32()
	if r.bad || uint64(nKeys)*6 > uint64(len(r.b)) { // her çift ≥ 6 bayt
		return nil, ErrBadSnapshot
	}
	s.pairs = make([]kvPair, 0, nKeys)
	for i := uint32(0); i < nKeys; i++ {
		klen := r.u16()
		key := r.take(uint64(klen))
		vlen := r.u32()
		if r.bad || klen > MaxKeyBytes || vlen > MaxValueBytes {
			return nil, ErrBadSnapshot
		}
		val := r.take(uint64(vlen))
		if r.bad {
			return nil, ErrBadSnapshot
		}
		if n := len(s.pairs); n > 0 && bytes.Compare(s.pairs[n-1].key, key) >= 0 {
			return nil, ErrBadSnapshot
		}
		s.pairs = append(s.pairs, kvPair{key: slices.Clone(key), val: slices.Clone(val)})
		s.size += pairSize(int(klen), int(vlen))
	}
	nSess := r.u32()
	if r.bad || uint64(nSess)*21 > uint64(len(r.b)) { // her oturum ≥ 21 bayt
		return nil, ErrBadSnapshot
	}
	s.sessions = make([]session, 0, nSess)
	for i := uint32(0); i < nSess; i++ {
		client, seq := r.u64(), r.u64()
		opb := r.take(1)
		rlen := r.u32()
		if r.bad || client == 0 || seq == 0 || rlen > MaxValueBytes {
			return nil, ErrBadSnapshot
		}
		op := Op(opb[0])
		if op < OpPut || op > OpAppend || (op != OpGet && rlen != 0) {
			return nil, ErrBadSnapshot
		}
		res := r.take(uint64(rlen))
		if r.bad {
			return nil, ErrBadSnapshot
		}
		if n := len(s.sessions); n > 0 && s.sessions[n-1].client >= client {
			return nil, ErrBadSnapshot
		}
		s.sessions = append(s.sessions, session{client: client, seq: seq, op: op, result: slices.Clone(res)})
		s.size += sessionSize(int(rlen))
	}
	if len(r.b) != 0 || s.size != len(b) || s.size > s.maxState {
		return nil, ErrBadSnapshot
	}
	return s, nil
}
