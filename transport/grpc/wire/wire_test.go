package wire

import (
	"bytes"
	"errors"
	"math"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"

	"github.com/mvstii/raft-lab/kv"
	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

// ---- raft.proto'nun elle kurulmuş eşdeğeri ----

type fdp = descriptorpb.FieldDescriptorProto

func fld(name string, num int32, typ descriptorpb.FieldDescriptorProto_Type) *fdp {
	return &fdp{
		Name: proto.String(name), Number: proto.Int32(num), Type: typ.Enum(),
		Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
	}
}

func sub(name string, num int32, msg string) *fdp {
	f := fld(name, num, descriptorpb.FieldDescriptorProto_TYPE_MESSAGE)
	f.TypeName = proto.String(".raftlab.wire." + msg)
	return f
}

func rep(f *fdp) *fdp {
	f.Label = descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum()
	return f
}

func msgd(name string, f ...*fdp) *descriptorpb.DescriptorProto {
	return &descriptorpb.DescriptorProto{Name: proto.String(name), Field: f}
}

var schema = func() protoreflect.FileDescriptor {
	const (
		u64 = descriptorpb.FieldDescriptorProto_TYPE_UINT64
		u32 = descriptorpb.FieldDescriptorProto_TYPE_UINT32
		i32 = descriptorpb.FieldDescriptorProto_TYPE_INT32
		boo = descriptorpb.FieldDescriptorProto_TYPE_BOOL
		byt = descriptorpb.FieldDescriptorProto_TYPE_BYTES
	)
	fd, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name: proto.String("raft.proto"), Package: proto.String("raftlab.wire"), Syntax: proto.String("proto3"),
		MessageType: []*descriptorpb.DescriptorProto{
			msgd("Entry", fld("term", 1, u64), fld("index", 2, u64), fld("data", 3, byt)),
			msgd("SnapshotMetadata", fld("index", 1, u64), fld("term", 2, u64)),
			msgd("Snapshot", sub("metadata", 1, "SnapshotMetadata"), fld("data", 2, byt)),
			msgd("Message", fld("type", 1, i32), fld("from", 2, u64), fld("to", 3, u64), fld("term", 4, u64),
				fld("log_term", 5, u64), fld("index", 6, u64), fld("commit", 7, u64), rep(sub("entries", 8, "Entry")),
				fld("reject", 9, boo), fld("reject_hint", 10, u64), sub("snapshot", 11, "Snapshot"), fld("context", 12, u64)),
			msgd("KVRequest", fld("op", 1, u32), fld("client", 2, u64), fld("seq", 3, u64), fld("key", 4, byt), fld("val", 5, byt)),
			msgd("KVResponse", fld("code", 1, u32), fld("value", 2, byt), fld("leader", 3, u64)),
			msgd("StatusRequest"),
			msgd("StatusResponse", fld("id", 1, u64), fld("term", 2, u64), fld("vote", 3, u64), fld("lead", 4, u64),
				fld("state", 5, u32), fld("commit", 6, u64), fld("applied", 7, u64)),
		},
	}, nil)
	if err != nil {
		panic(err)
	}
	return fd
}()

// codec bir üst düzey mesajın Go tipi, proto adı ve kodlayıcı/çözücüsü.
type codec struct {
	name string
	zero any
	enc  func(any) []byte
	dec  func([]byte) (any, error)
}

func mk[T any](name string, enc func(T) []byte, dec func([]byte) (T, error)) codec {
	var z T
	return codec{name, z,
		func(v any) []byte { return enc(v.(T)) },
		func(b []byte) (any, error) { v, err := dec(b); return v, err }}
}

var (
	cMsg    = mk("Message", MarshalMessage, UnmarshalMessage)
	cReq    = mk("KVRequest", MarshalRequest, UnmarshalRequest)
	cResp   = mk("KVResponse", MarshalResponse, UnmarshalResponse)
	cStatus = mk("StatusResponse", MarshalStatus, UnmarshalStatus)
	codecs  = []codec{cMsg, cReq, cResp, cStatus}
)

func (c codec) desc() protoreflect.MessageDescriptor {
	return schema.Messages().ByName(protoreflect.Name(c.name))
}

func snake(s string) protoreflect.Name {
	var b strings.Builder
	prevLower := false
	for _, r := range s {
		if unicode.IsUpper(r) && prevLower {
			b.WriteByte('_')
		}
		prevLower = unicode.IsLower(r)
		b.WriteRune(unicode.ToLower(r))
	}
	return protoreflect.Name(b.String())
}

// protoField Go alanının proto karşılığını bulur; Go yapısına alan eklenip şema
// güncellenmezse burada (ve alan sayısı denetiminde) patlar.
func protoField(t testing.TB, st reflect.Type, i int, m protoreflect.Message) protoreflect.FieldDescriptor {
	t.Helper()
	if n := m.Descriptor().Fields().Len(); n != st.NumField() {
		t.Fatalf("%s: Go %d alan, proto %d alan", st, st.NumField(), n)
	}
	fd := m.Descriptor().Fields().ByName(snake(st.Field(i).Name))
	if fd == nil {
		t.Fatalf("%s.%s proto'da yok", st, st.Field(i).Name)
	}
	return fd
}

func toProto(t testing.TB, v reflect.Value, m protoreflect.Message) {
	t.Helper()
	for i := range v.NumField() {
		fd, f := protoField(t, v.Type(), i, m), v.Field(i)
		switch f.Kind() {
		case reflect.Uint64:
			m.Set(fd, protoreflect.ValueOfUint64(f.Uint()))
		case reflect.Uint8, reflect.Uint32:
			m.Set(fd, protoreflect.ValueOfUint32(uint32(f.Uint())))
		case reflect.Int32:
			m.Set(fd, protoreflect.ValueOfInt32(int32(f.Int())))
		case reflect.Bool:
			m.Set(fd, protoreflect.ValueOfBool(f.Bool()))
		case reflect.Pointer:
			if !f.IsNil() {
				toProto(t, f.Elem(), m.Mutable(fd).Message())
			}
		case reflect.Struct:
			if !f.IsZero() {
				toProto(t, f, m.Mutable(fd).Message())
			}
		case reflect.Slice:
			if f.Type().Elem().Kind() == reflect.Uint8 {
				m.Set(fd, protoreflect.ValueOfBytes(f.Bytes()))
				continue
			}
			for j := range f.Len() {
				l := m.Mutable(fd).List()
				e := l.NewElement()
				toProto(t, f.Index(j), e.Message())
				l.Append(e)
			}
		default:
			t.Fatalf("desteklenmeyen tür %s", f.Type())
		}
	}
}

func fromProto(t testing.TB, m protoreflect.Message, v reflect.Value) {
	t.Helper()
	for i := range v.NumField() {
		fd, f := protoField(t, v.Type(), i, m), v.Field(i)
		switch f.Kind() {
		case reflect.Uint64, reflect.Uint8, reflect.Uint32:
			f.SetUint(m.Get(fd).Uint())
		case reflect.Int32:
			f.SetInt(m.Get(fd).Int())
		case reflect.Bool:
			f.SetBool(m.Get(fd).Bool())
		case reflect.Pointer:
			if m.Has(fd) {
				f.Set(reflect.New(f.Type().Elem()))
				fromProto(t, m.Get(fd).Message(), f.Elem())
			}
		case reflect.Struct:
			if m.Has(fd) {
				fromProto(t, m.Get(fd).Message(), f)
			}
		case reflect.Slice:
			if f.Type().Elem().Kind() == reflect.Uint8 {
				if b := m.Get(fd).Bytes(); len(b) > 0 {
					f.SetBytes(bytes.Clone(b))
				}
				continue
			}
			l := m.Get(fd).List()
			for j := range l.Len() {
				e := reflect.New(f.Type().Elem()).Elem()
				fromProto(t, l.Get(j).Message(), e)
				f.Set(reflect.Append(f, e))
			}
		}
	}
}

func (c codec) dyn(t testing.TB, v any) *dynamicpb.Message {
	m := dynamicpb.NewMessage(c.desc())
	toProto(t, reflect.ValueOf(v), m)
	return m
}

// viaProto baytları dynamicpb ile çözüp Go değerine çevirir.
func (c codec) viaProto(t testing.TB, b []byte) (any, error) {
	m := dynamicpb.NewMessage(c.desc())
	if err := (proto.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(b, m); err != nil {
		return nil, err
	}
	v := reflect.New(reflect.TypeOf(c.zero)).Elem()
	fromProto(t, m, v)
	return v.Interface(), nil
}

// fill her alanı (iç içe dahil) sıfırdan farklı yapar.
func fill(v reflect.Value, n *uint64) {
	*n++
	switch v.Kind() {
	case reflect.Uint64, reflect.Uint8, reflect.Uint32:
		v.SetUint(*n)
	case reflect.Int32:
		v.SetInt(int64(*n))
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(v.Elem(), n)
	case reflect.Struct:
		for i := range v.NumField() {
			fill(v.Field(i), n)
		}
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 2, 2))
		for i := range v.Len() {
			fill(v.Index(i), n)
		}
	default:
		panic("fill: " + v.Type().String())
	}
}

func cases(c codec) map[string]any {
	full := reflect.New(reflect.TypeOf(c.zero)).Elem()
	var n uint64
	fill(full, &n)
	out := map[string]any{"zero": c.zero, "all-fields": full.Interface()}
	const max = uint64(math.MaxUint64)
	switch c.name {
	case "Message":
		out["max"] = pb.Message{Type: -1, From: max, To: max, Term: max, LogTerm: max, Index: max, Commit: max, RejectHint: max, Context: max}
		out["empty-entry"] = pb.Message{Type: pb.MsgApp, Entries: []pb.Entry{{}, {Term: 1, Index: 2, Data: []byte("x")}, {}}}
		out["max-entries"] = pb.Message{Type: pb.MsgApp, Entries: make([]pb.Entry, MaxEntries)}
		out["empty-snapshot"] = pb.Message{Type: pb.MsgSnap, Snapshot: &pb.Snapshot{}}
		out["max-snapshot"] = pb.Message{Type: pb.MsgSnap, Snapshot: &pb.Snapshot{
			Metadata: pb.SnapshotMetadata{Index: 9, Term: 3}, Data: make([]byte, pb.MaxSnapshotData)}}
		out["context-only"] = pb.Message{Context: 7}
	case "KVRequest":
		out["limits"] = kv.Command{Op: kv.OpAppend, Client: max, Seq: max, Key: make([]byte, kv.MaxKeyBytes), Val: make([]byte, kv.MaxValueBytes)}
		out["op-255"] = kv.Command{Op: 255}
	case "KVResponse":
		// Append değeri MaxValueBytes'ı aşabilir.
		out["grown-value"] = Response{Code: CodeOK, Value: make([]byte, kv.MaxValueBytes+1)}
		out["not-leader"] = Response{Code: CodeNotLeader, Leader: 3}
	case "StatusResponse":
		out["leader"] = Status{ID: 1, Term: 4, Vote: 1, Lead: 1, State: 2, Commit: max, Applied: 8}
	}
	return out
}

// Round-trip + iki yönlü dynamicpb uyumu.
func TestRoundTripAndCompat(t *testing.T) {
	for _, c := range codecs {
		for name, want := range cases(c) {
			t.Run(c.name+"/"+name, func(t *testing.T) {
				b := c.enc(want)
				got, err := c.dec(b)
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("round-trip: err=%v eşit=%v", err, reflect.DeepEqual(got, want))
				}
				// bizim baytlar -> dynamicpb (bilinmeyen alan dahil birebir)
				m := dynamicpb.NewMessage(c.desc())
				if err := proto.Unmarshal(b, m); err != nil {
					t.Fatal(err)
				}
				ref := c.dyn(t, want)
				if !proto.Equal(m, ref) {
					t.Fatal("dynamicpb bizim baytları farklı çözdü")
				}
				// dynamicpb baytları -> bizim çözücü
				rb, err := proto.MarshalOptions{Deterministic: true}.Marshal(ref)
				if err != nil {
					t.Fatal(err)
				}
				got, err = c.dec(rb)
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Fatalf("dynamicpb -> wire: err=%v eşit=%v", err, reflect.DeepEqual(got, want))
				}
			})
		}
	}
}

// Çözülen dilimler girdiden bağımsız kopyadır (gRPC tamponu yeniden kullanabilir).
func TestDecodeCopies(t *testing.T) {
	want := pb.Message{Entries: []pb.Entry{{Data: []byte("abc")}}, Snapshot: &pb.Snapshot{Data: []byte("def")}}
	b := MarshalMessage(want)
	got, err := UnmarshalMessage(b)
	clear(b)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got=%+v err=%v", got, err)
	}
}

// Tekrarlı tekil alan: skaler son-kazanır, gömülü mesaj birleşir; dynamicpb ile aynı.
func TestDuplicateFieldsFollowProtobuf(t *testing.T) {
	a := pb.Message{From: 1, To: 2, Entries: []pb.Entry{{Index: 1}},
		Snapshot: &pb.Snapshot{Metadata: pb.SnapshotMetadata{Index: 5}, Data: []byte("a")}}
	b := pb.Message{From: 9, Entries: []pb.Entry{{Index: 2}},
		Snapshot: &pb.Snapshot{Metadata: pb.SnapshotMetadata{Term: 7}}}
	in := append(MarshalMessage(a), MarshalMessage(b)...)
	want := pb.Message{From: 9, To: 2, Entries: []pb.Entry{{Index: 1}, {Index: 2}},
		Snapshot: &pb.Snapshot{Metadata: pb.SnapshotMetadata{Index: 5, Term: 7}, Data: []byte("a")}}
	got, err := UnmarshalMessage(in)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got=%+v snap=%+v err=%v", got, got.Snapshot, err)
	}
	ref, err := cMsg.viaProto(t, in)
	if err != nil || !reflect.DeepEqual(ref, any(want)) {
		t.Fatalf("dynamicpb farklı: %+v err=%v", ref, err)
	}
}

func TestUnknownFieldsSkipped(t *testing.T) {
	var junk []byte
	junk = protowire.AppendVarint(protowire.AppendTag(junk, 100, protowire.VarintType), 1)
	junk = protowire.AppendFixed32(protowire.AppendTag(junk, 101, protowire.Fixed32Type), 1)
	junk = protowire.AppendFixed64(protowire.AppendTag(junk, 102, protowire.Fixed64Type), 1)
	junk = protowire.AppendString(protowire.AppendTag(junk, 103, protowire.BytesType), "z")
	junk = protowire.AppendTag(protowire.AppendTag(junk, 104, protowire.StartGroupType), 104, protowire.EndGroupType)
	for _, c := range codecs {
		want := cases(c)["all-fields"]
		got, err := c.dec(append(append(bytes.Clone(junk), c.enc(want)...), junk...))
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: err=%v", c.name, err)
		}
	}
	if err := UnmarshalStatusRequest(junk); err != nil {
		t.Error(err)
	}
	if len(MarshalStatusRequest()) != 0 {
		t.Error("StatusRequest boş olmalı")
	}
}

func lenField(num protowire.Number, body []byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(nil, num, protowire.BytesType), body)
}

// Her bilinen alan (iç içe dahil) yanlış wire tipiyle reddedilir.
func TestWrongWireType(t *testing.T) {
	var walk func(c codec, md protoreflect.MessageDescriptor, wrap func([]byte) []byte)
	walk = func(c codec, md protoreflect.MessageDescriptor, wrap func([]byte) []byte) {
		for i := range md.Fields().Len() {
			f := md.Fields().Get(i)
			num := protowire.Number(f.Number())
			bad := protowire.AppendFixed32(protowire.AppendTag(nil, num, protowire.Fixed32Type), 1)
			if _, err := c.dec(wrap(bad)); !errors.Is(err, ErrDecode) {
				t.Errorf("%s alan %s: err=%v", c.name, f.FullName(), err)
			}
			if f.Kind() == protoreflect.MessageKind {
				walk(c, f.Message(), func(b []byte) []byte { return wrap(lenField(num, b)) })
			}
		}
	}
	for _, c := range codecs {
		walk(c, c.desc(), func(b []byte) []byte { return b })
	}
}

func TestStrictLimits(t *testing.T) {
	over := func(num protowire.Number, n int) []byte { return lenField(num, make([]byte, n)) }
	var entries []byte
	for range MaxEntries + 1 {
		entries = append(entries, lenField(8, nil)...)
	}
	huge := protowire.AppendVarint(protowire.AppendTag(nil, 11, protowire.BytesType), math.MaxUint64)
	for _, tc := range []struct {
		name string
		c    codec
		in   []byte
	}{
		{"entries", cMsg, entries},
		{"snapshot-data", cMsg, lenField(11, over(2, pb.MaxSnapshotData+1))},
		{"len>remaining", cMsg, []byte{0x5a, 5, 1}},
		{"huge-len", cMsg, huge},
		{"truncated-varint", cMsg, []byte{0x10, 0x80}},
		{"truncated-tag", cMsg, []byte{0x80}},
		{"field-zero", cMsg, []byte{0, 0}},
		{"field-too-big", cMsg, protowire.AppendVarint(protowire.AppendVarint(nil, uint64(protowire.MaxValidNumber+1)<<3), 0)},
		{"stray-end-group", cMsg, protowire.AppendTag(nil, 100, protowire.EndGroupType)},
		{"bad-entry", cMsg, lenField(8, []byte{0x08})},
		{"key", cReq, over(4, kv.MaxKeyBytes+1)},
		{"val", cReq, over(5, kv.MaxValueBytes+1)},
		{"op>255", cReq, protowire.AppendVarint(protowire.AppendTag(nil, 1, protowire.VarintType), 256)},
		{"resp-value", cResp, over(2, kv.MaxStateBytes+1)},
	} {
		if _, err := tc.c.dec(tc.in); !errors.Is(err, ErrDecode) {
			t.Errorf("%s: err=%v", tc.name, err)
		}
	}
}

// raft.proto belgesi testteki şemadan sapamaz.
func TestProtoDocMatchesSchema(t *testing.T) {
	src, err := os.ReadFile("raft.proto")
	if err != nil {
		t.Fatal(err)
	}
	var got, want []string
	msgRe := regexp.MustCompile(`^message (\w+)`)
	fieldRe := regexp.MustCompile(`^\s+(repeated )?(\w+) (\w+) = (\d+);`)
	cur := ""
	for _, line := range strings.Split(string(src), "\n") {
		if m := msgRe.FindStringSubmatch(line); m != nil {
			cur = m[1]
			got = append(got, cur)
		}
		if m := fieldRe.FindStringSubmatch(line); m != nil {
			got = append(got, cur+" "+m[1]+m[2]+" "+m[3]+" "+m[4])
		}
	}
	for i := range schema.Messages().Len() {
		md := schema.Messages().Get(i)
		want = append(want, string(md.Name()))
		for j := range md.Fields().Len() {
			f := md.Fields().Get(j)
			typ := f.Kind().String()
			if f.Kind() == protoreflect.MessageKind {
				typ = string(f.Message().Name())
			}
			if f.IsList() {
				typ = "repeated " + typ
			}
			want = append(want, string(md.Name())+" "+typ+" "+string(f.Name())+" "+strconv.Itoa(int(f.Number())))
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("raft.proto sapması:\n got %q\nwant %q", got, want)
	}
}

// FuzzDecode: panik yok; kabul edilen her girdi dynamicpb ile aynı değere çözülür
// ve yeniden kodlama aynı değeri verir.
func FuzzDecode(f *testing.F) {
	for _, c := range codecs {
		for name, v := range cases(c) {
			if !strings.HasPrefix(name, "max-") && name != "limits" && name != "grown-value" {
				f.Add(c.enc(v))
			}
		}
	}
	f.Add(append(lenField(11, lenField(1, nil)), lenField(11, lenField(2, []byte("d")))...))
	f.Add([]byte{0x5a, 0xff, 0xff, 0xff, 0xff, 0x0f})
	f.Fuzz(func(t *testing.T, in []byte) {
		_ = UnmarshalStatusRequest(in)
		for _, c := range codecs {
			v, err := c.dec(in)
			if err != nil {
				if !errors.Is(err, ErrDecode) {
					t.Fatalf("%s: sarılmamış hata %v", c.name, err)
				}
				continue
			}
			ref, err := c.viaProto(t, in)
			if err != nil || !reflect.DeepEqual(v, ref) {
				t.Fatalf("%s: dynamicpb farkı err=%v\n got %+v\n ref %+v", c.name, err, v, ref)
			}
			again, err := c.dec(c.enc(v))
			if err != nil || !reflect.DeepEqual(v, again) {
				t.Fatalf("%s: yeniden kodlama farkı err=%v", c.name, err)
			}
		}
	})
}
