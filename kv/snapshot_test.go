package kv

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

func filled(t testing.TB) *Store {
	s := New()
	for i, c := range script(t) {
		s.Apply(uint64(i+1), c)
	}
	s.Apply(10, enc(t, OpPut, 5, 1, "zz", ""))
	s.Apply(11, enc(t, OpGet, 3, 1, "a", ""))
	return s
}

func TestMarshalSizeAndRoundTrip(t *testing.T) {
	for name, s := range map[string]*Store{"empty": New(), "filled": filled(t)} {
		b := s.Marshal()
		if len(b) != s.Size() {
			t.Fatalf("%s: len(Marshal)=%d, Size=%d", name, len(b), s.Size())
		}
		u, err := Unmarshal(b)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !bytes.Equal(u.Marshal(), b) {
			t.Fatalf("%s: Marshal(Unmarshal(b)) != b", name)
		}
		if u.Digest() != s.Digest() || u.Size() != s.Size() {
			t.Fatalf("%s: digest/size not preserved", name)
		}
	}
}

func TestUnmarshalKeepsSessions(t *testing.T) {
	src := filled(t)
	u, err := Unmarshal(src.Marshal())
	if err != nil {
		t.Fatal(err)
	}
	// snapshot sonrası dedup: tablo yükten gelir
	r := u.Apply(12, enc(t, OpAppend, 2, 1, "a", "y")) // script'te (2,1) uygulanmıştı
	if !r.Dup {
		t.Fatalf("want Dup after restore, got %+v", r)
	}
	r = u.Apply(13, enc(t, OpPut, 1, 1, "a", "q")) // (1,1) < son seq 2 → Stale
	if !r.Stale {
		t.Fatalf("want Stale after restore, got %+v", r)
	}
	// aynı devam komutu → özdeş durum/digest
	next := enc(t, OpAppend, 7, 1, "k", "n")
	src.Apply(12, next)
	u2, _ := Unmarshal(filled(t).Marshal())
	u2.Apply(12, next)
	if !bytes.Equal(src.Marshal(), u2.Marshal()) {
		t.Fatal("restored store diverges from original")
	}
}

func TestUnmarshalStrict(t *testing.T) {
	good := filled(t).Marshal()
	put32 := func(b []byte, off int, v uint32) []byte {
		binary.LittleEndian.PutUint32(b[off:], v)
		return b
	}
	clone := func() []byte { return append([]byte(nil), good...) }
	cases := map[string][]byte{
		"nil":        nil,
		"short":      good[:5],
		"truncated":  good[:len(good)-1],
		"trailing":   append(clone(), 0),
		"bad magic":  func() []byte { b := clone(); b[0] = 'X'; return b }(),
		"bad ver":    func() []byte { b := clone(); b[1] = 2; return b }(),
		"nKeys huge": put32(clone(), 10, 0xFFFFFFFF),
		"nKeys one more": func() []byte {
			b := clone()
			return put32(b, 10, binary.LittleEndian.Uint32(b[10:])+1)
		}(),
	}
	for name, b := range cases {
		if _, err := Unmarshal(b); !errors.Is(err, ErrBadSnapshot) {
			t.Errorf("%s: err = %v, want ErrBadSnapshot", name, err)
		}
	}

	// elle kurulan sırasız / tekrarlı anahtar ve oturumlar
	pair := func(k, v string) []byte {
		b := binary.LittleEndian.AppendUint16(nil, uint16(len(k)))
		b = append(b, k...)
		b = binary.LittleEndian.AppendUint32(b, uint32(len(v)))
		return append(b, v...)
	}
	sess := func(client, seq uint64, op byte, res string) []byte {
		b := binary.LittleEndian.AppendUint64(nil, client)
		b = binary.LittleEndian.AppendUint64(b, seq)
		b = append(b, op)
		b = binary.LittleEndian.AppendUint32(b, uint32(len(res)))
		return append(b, res...)
	}
	build := func(pairs [][]byte, sessions [][]byte) []byte {
		b := []byte{'K', 1, 0, 0, 0, 0, 0, 0, 0, 0}
		b = binary.LittleEndian.AppendUint32(b, uint32(len(pairs)))
		for _, p := range pairs {
			b = append(b, p...)
		}
		b = binary.LittleEndian.AppendUint32(b, uint32(len(sessions)))
		for _, s := range sessions {
			b = append(b, s...)
		}
		return b
	}
	if _, err := Unmarshal(build([][]byte{pair("a", "1"), pair("b", "2")}, [][]byte{sess(1, 1, 1, ""), sess(2, 1, 2, "x")})); err != nil {
		t.Fatalf("hand-built valid rejected: %v", err)
	}
	bad := map[string][]byte{
		"unsorted keys":     build([][]byte{pair("b", ""), pair("a", "")}, nil),
		"duplicate keys":    build([][]byte{pair("a", ""), pair("a", "")}, nil),
		"unsorted sessions": build(nil, [][]byte{sess(2, 1, 1, ""), sess(1, 1, 1, "")}),
		"duplicate clients": build(nil, [][]byte{sess(1, 1, 1, ""), sess(1, 2, 1, "")}),
		"client 0":          build(nil, [][]byte{sess(0, 1, 1, "")}),
		"seq 0":             build(nil, [][]byte{sess(1, 0, 1, "")}),
		"op 0":              build(nil, [][]byte{sess(1, 1, 0, "")}),
		"op 4":              build(nil, [][]byte{sess(1, 1, 4, "")}),
		"put with result":   build(nil, [][]byte{sess(1, 1, 1, "x")}),
	}
	// vlen taşması
	ov := build([][]byte{pair("a", "v")}, nil)
	put32(ov, 10+4+2+1, 1000)
	bad["vlen overflow"] = ov
	for name, b := range bad {
		if _, err := Unmarshal(b); !errors.Is(err, ErrBadSnapshot) {
			t.Errorf("%s: err = %v, want ErrBadSnapshot", name, err)
		}
	}
}

func FuzzUnmarshal(f *testing.F) {
	f.Add(New().Marshal())
	f.Add(filled(f).Marshal())
	f.Add([]byte{})
	f.Add([]byte{'K', 1})
	f.Fuzz(func(t *testing.T, b []byte) {
		s, err := Unmarshal(b)
		if err != nil {
			return
		}
		if !bytes.Equal(s.Marshal(), b) {
			t.Fatalf("Marshal(Unmarshal(b)) != b")
		}
		if s.Size() != len(b) {
			t.Fatalf("Size %d != len %d", s.Size(), len(b))
		}
	})
}
