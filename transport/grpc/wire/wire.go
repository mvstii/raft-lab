// Package wire: raftpb.Message ve KV/Status mesajlarının elle protobuf kodlaması (K44).
// Alan numarası sözleşmesi raft.proto'dadır (yalnız belge; üretilmiş kod yok).
//
// Çözücü katıdır (K49): bozuk/sınır aşan girdi ve bilinen alanda yanlış wire tipi
// ErrDecode döner; bilinmeyen alan atlanır; tekrarlı tekil alanda protobuf kuralı
// geçerlidir (skaler/bytes son kazanır, gömülü mesaj birleşir). Dönen dilimler
// girdiden bağımsız kopyadır; boş bytes nil çözülür. Anlamsal doğrulama (mesaj türü,
// op, client/seq) yapılmaz; çağıranın işidir.
package wire

import (
	"errors"
	"fmt"
	"math"

	"google.golang.org/protobuf/encoding/protowire"

	"github.com/mvstii/raft-lab/kv"
	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

// MaxEntries Message.Entries üst sınırı (K49).
const MaxEntries = 1024

// ErrDecode çözülemeyen veya sınır aşan girdi.
var ErrDecode = errors.New("wire: bad message")

// Code KV yanıt kodudur.
type Code uint32

// Yanıt kodları; sıfır "belirtilmemiş"tir, boş yanıt başarı sayılmaz.
const (
	CodeUnknown Code = iota
	CodeOK
	CodeNotLeader
	CodeStale
	CodeBadRequest
	CodeStateFull
	CodeStopped
)

// Response KV yanıtıdır. İstek türü kv.Command'dır.
type Response struct {
	Code   Code
	Value  []byte // Get değeri; Append ile kv.MaxValueBytes'ı aşabilir, sınır kv.MaxStateBytes
	Leader uint64 // CodeNotLeader ipucu; 0 = bilinmiyor
}

// Status düğüm durumu yanıtıdır (istek boştur).
type Status struct {
	ID, Term, Vote, Lead uint64
	State                uint32 // raft.StateType
	Commit, Applied      uint64
}

// ---- kodlama ----

// proto3: sıfır skaler ve boş bytes yazılmaz.
func appendUint(b []byte, num protowire.Number, v uint64) []byte {
	if v == 0 {
		return b
	}
	return protowire.AppendVarint(protowire.AppendTag(b, num, protowire.VarintType), v)
}

func sizeUint(num protowire.Number, v uint64) int {
	if v == 0 {
		return 0
	}
	return protowire.SizeTag(num) + protowire.SizeVarint(v)
}

func appendBytes(b []byte, num protowire.Number, v []byte) []byte {
	if len(v) == 0 {
		return b
	}
	return protowire.AppendBytes(protowire.AppendTag(b, num, protowire.BytesType), v)
}

func sizeBytes(num protowire.Number, v []byte) int {
	if len(v) == 0 {
		return 0
	}
	return sizeMsg(num, len(v))
}

// sizeMsg n baytlık uzunluk önekli alanın toplam boyu.
func sizeMsg(num protowire.Number, n int) int { return protowire.SizeTag(num) + protowire.SizeBytes(n) }

func appendMsgHeader(b []byte, num protowire.Number, n int) []byte {
	return protowire.AppendVarint(protowire.AppendTag(b, num, protowire.BytesType), uint64(n))
}

func sizeEntry(e pb.Entry) int {
	return sizeUint(1, e.Term) + sizeUint(2, e.Index) + sizeBytes(3, e.Data)
}

func sizeMetadata(m pb.SnapshotMetadata) int { return sizeUint(1, m.Index) + sizeUint(2, m.Term) }

func sizeSnapshot(s *pb.Snapshot) int {
	n := sizeBytes(2, s.Data)
	if s.Metadata != (pb.SnapshotMetadata{}) {
		n += sizeMsg(1, sizeMetadata(s.Metadata))
	}
	return n
}

// MarshalMessage m'yi kodlar. Sınırlar burada denetlenmez; alıcı reddeder.
func MarshalMessage(m pb.Message) []byte {
	size := 128 // skaler alanların toplamına yeter
	for _, e := range m.Entries {
		size += sizeMsg(8, sizeEntry(e))
	}
	if m.Snapshot != nil {
		size += sizeMsg(11, sizeSnapshot(m.Snapshot))
	}
	b := make([]byte, 0, size)
	b = appendUint(b, 1, uint64(m.Type)) // int32: negatif değer işaret genişletilir
	b = appendUint(b, 2, m.From)
	b = appendUint(b, 3, m.To)
	b = appendUint(b, 4, m.Term)
	b = appendUint(b, 5, m.LogTerm)
	b = appendUint(b, 6, m.Index)
	b = appendUint(b, 7, m.Commit)
	for _, e := range m.Entries {
		b = appendMsgHeader(b, 8, sizeEntry(e))
		b = appendUint(b, 1, e.Term)
		b = appendUint(b, 2, e.Index)
		b = appendBytes(b, 3, e.Data)
	}
	b = appendUint(b, 9, protowire.EncodeBool(m.Reject))
	b = appendUint(b, 10, m.RejectHint)
	if s := m.Snapshot; s != nil { // boş olsa da yazılır: varlık korunur
		b = appendMsgHeader(b, 11, sizeSnapshot(s))
		if s.Metadata != (pb.SnapshotMetadata{}) {
			b = appendMsgHeader(b, 1, sizeMetadata(s.Metadata))
			b = appendUint(b, 1, s.Metadata.Index)
			b = appendUint(b, 2, s.Metadata.Term)
		}
		b = appendBytes(b, 2, s.Data)
	}
	return appendUint(b, 12, m.Context)
}

// MarshalRequest KV isteğini kodlar.
func MarshalRequest(c kv.Command) []byte {
	b := appendUint(nil, 1, uint64(c.Op))
	b = appendUint(b, 2, c.Client)
	b = appendUint(b, 3, c.Seq)
	b = appendBytes(b, 4, c.Key)
	return appendBytes(b, 5, c.Val)
}

// MarshalResponse KV yanıtını kodlar.
func MarshalResponse(r Response) []byte {
	b := appendUint(nil, 1, uint64(r.Code))
	b = appendBytes(b, 2, r.Value)
	return appendUint(b, 3, r.Leader)
}

// MarshalStatusRequest boş Status isteğini kodlar.
func MarshalStatusRequest() []byte { return nil }

// MarshalStatus Status yanıtını kodlar.
func MarshalStatus(s Status) []byte {
	b := appendUint(nil, 1, s.ID)
	b = appendUint(b, 2, s.Term)
	b = appendUint(b, 3, s.Vote)
	b = appendUint(b, 4, s.Lead)
	b = appendUint(b, 5, uint64(s.State))
	b = appendUint(b, 6, s.Commit)
	return appendUint(b, 7, s.Applied)
}

// ---- çözme ----

func bad(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrDecode}, args...)...)
}

// field çözülmüş tek bir alan: v (varint) veya b (uzunluk önekli, girdiyi gösterir).
type field struct {
	num protowire.Number
	typ protowire.Type
	v   uint64
	b   []byte
}

// walk b'nin alanlarını sırayla fn'e verir; fn'in tanımadığı alan atlanmış olur.
// Her uzunluk kalan baytla sınırlıdır (protowire), burada tahsis yapılmaz.
func walk(b []byte, fn func(field) error) error {
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 || num > protowire.MaxValidNumber {
			return bad("tag")
		}
		b = b[n:]
		f := field{num: num, typ: typ}
		switch typ {
		case protowire.VarintType:
			f.v, n = protowire.ConsumeVarint(b)
		case protowire.BytesType:
			f.b, n = protowire.ConsumeBytes(b)
		default:
			n = protowire.ConsumeFieldValue(num, typ, b)
		}
		if n < 0 {
			return bad("field %d: %v", num, protowire.ParseError(n))
		}
		b = b[n:]
		if err := fn(f); err != nil {
			return err
		}
	}
	return nil
}

func (f field) uint64(p *uint64) error {
	if f.typ != protowire.VarintType {
		return bad("field %d: wire type %d", f.num, f.typ)
	}
	*p = f.v
	return nil
}

// uint32 protobuf gibi üst bitleri atar.
func (f field) uint32(p *uint32) error {
	var v uint64
	err := f.uint64(&v)
	*p = uint32(v)
	return err
}

// raw uzunluk önekli alanın yükünü kopyalamadan döner; max aşılırsa hata.
func (f field) raw(max int) ([]byte, error) {
	if f.typ != protowire.BytesType {
		return nil, bad("field %d: wire type %d", f.num, f.typ)
	}
	if len(f.b) > max {
		return nil, bad("field %d: %d > %d bytes", f.num, len(f.b), max)
	}
	return f.b, nil
}

// bytes sınır denetiminden sonra kopyalar; boş yük nil olur.
func (f field) bytes(p *[]byte, max int) error {
	b, err := f.raw(max)
	if err != nil {
		return err
	}
	*p = append([]byte(nil), b...)
	return nil
}

func (f field) message(decode func(field) error) error {
	b, err := f.raw(math.MaxInt)
	if err != nil {
		return err
	}
	return walk(b, decode)
}

// UnmarshalMessage raftpb.Message çözer.
func UnmarshalMessage(b []byte) (pb.Message, error) {
	var m pb.Message
	err := walk(b, func(f field) error {
		switch f.num {
		case 1:
			var v uint64
			err := f.uint64(&v)
			m.Type = pb.MessageType(int32(v))
			return err
		case 2:
			return f.uint64(&m.From)
		case 3:
			return f.uint64(&m.To)
		case 4:
			return f.uint64(&m.Term)
		case 5:
			return f.uint64(&m.LogTerm)
		case 6:
			return f.uint64(&m.Index)
		case 7:
			return f.uint64(&m.Commit)
		case 8:
			if len(m.Entries) >= MaxEntries {
				return bad("more than %d entries", MaxEntries)
			}
			var e pb.Entry
			err := f.message(func(f field) error { return decodeEntry(&e, f) })
			m.Entries = append(m.Entries, e)
			return err
		case 9:
			var v uint64
			err := f.uint64(&v)
			m.Reject = protowire.DecodeBool(v)
			return err
		case 10:
			return f.uint64(&m.RejectHint)
		case 11:
			if m.Snapshot == nil {
				m.Snapshot = new(pb.Snapshot)
			}
			return f.message(func(f field) error { return decodeSnapshot(m.Snapshot, f) })
		case 12:
			return f.uint64(&m.Context)
		}
		return nil
	})
	if err != nil {
		return pb.Message{}, err
	}
	return m, nil
}

func decodeEntry(e *pb.Entry, f field) error {
	switch f.num {
	case 1:
		return f.uint64(&e.Term)
	case 2:
		return f.uint64(&e.Index)
	case 3:
		return f.bytes(&e.Data, math.MaxInt) // girdi boyu mesaj boyuyla sınırlı
	}
	return nil
}

func decodeSnapshot(s *pb.Snapshot, f field) error {
	switch f.num {
	case 1:
		return f.message(func(f field) error {
			switch f.num {
			case 1:
				return f.uint64(&s.Metadata.Index)
			case 2:
				return f.uint64(&s.Metadata.Term)
			}
			return nil
		})
	case 2:
		return f.bytes(&s.Data, pb.MaxSnapshotData)
	}
	return nil
}

// UnmarshalRequest KV isteği çözer; anahtar/değer sınırları kv'ninkilerdir.
func UnmarshalRequest(b []byte) (kv.Command, error) {
	var c kv.Command
	err := walk(b, func(f field) error {
		switch f.num {
		case 1:
			var v uint32
			if err := f.uint32(&v); err != nil {
				return err
			}
			if v > math.MaxUint8 {
				return bad("op %d", v)
			}
			c.Op = kv.Op(v)
		case 2:
			return f.uint64(&c.Client)
		case 3:
			return f.uint64(&c.Seq)
		case 4:
			return f.bytes(&c.Key, kv.MaxKeyBytes)
		case 5:
			return f.bytes(&c.Val, kv.MaxValueBytes)
		}
		return nil
	})
	if err != nil {
		return kv.Command{}, err
	}
	return c, nil
}

// UnmarshalResponse KV yanıtı çözer.
func UnmarshalResponse(b []byte) (Response, error) {
	var r Response
	err := walk(b, func(f field) error {
		switch f.num {
		case 1:
			return f.uint32((*uint32)(&r.Code))
		case 2:
			return f.bytes(&r.Value, kv.MaxStateBytes)
		case 3:
			return f.uint64(&r.Leader)
		}
		return nil
	})
	if err != nil {
		return Response{}, err
	}
	return r, nil
}

// UnmarshalStatusRequest boş isteği doğrular (bilinmeyen alanlar atlanır).
func UnmarshalStatusRequest(b []byte) error {
	return walk(b, func(field) error { return nil })
}

// UnmarshalStatus Status yanıtı çözer.
func UnmarshalStatus(b []byte) (Status, error) {
	var s Status
	err := walk(b, func(f field) error {
		switch f.num {
		case 1:
			return f.uint64(&s.ID)
		case 2:
			return f.uint64(&s.Term)
		case 3:
			return f.uint64(&s.Vote)
		case 4:
			return f.uint64(&s.Lead)
		case 5:
			return f.uint32(&s.State)
		case 6:
			return f.uint64(&s.Commit)
		case 7:
			return f.uint64(&s.Applied)
		}
		return nil
	})
	if err != nil {
		return Status{}, err
	}
	return s, nil
}
