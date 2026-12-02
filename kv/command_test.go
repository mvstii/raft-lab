package kv

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

func TestEncodeDecodeTable(t *testing.T) {
	cases := []struct {
		name string
		cmd  Command
	}{
		{"put", Command{OpPut, 1, 1, []byte("k"), []byte("v")}},
		{"get empty val", Command{OpGet, 7, 3, []byte("key"), nil}},
		{"append", Command{OpAppend, 1 << 63, 1 << 62, []byte("k2"), []byte("c3s7;")}},
		{"empty key and value", Command{OpPut, 2, 2, nil, nil}},
		{"max key", Command{OpPut, 1, 1, bytes.Repeat([]byte("k"), MaxKeyBytes), nil}},
		{"max value", Command{OpPut, 1, 1, []byte("k"), bytes.Repeat([]byte("v"), MaxValueBytes)}},
	}
	for _, tc := range cases {
		b, err := Encode(tc.cmd)
		if err != nil {
			t.Fatalf("%s: encode: %v", tc.name, err)
		}
		got, err := Decode(b)
		if err != nil {
			t.Fatalf("%s: decode: %v", tc.name, err)
		}
		if got.Op != tc.cmd.Op || got.Client != tc.cmd.Client || got.Seq != tc.cmd.Seq ||
			!bytes.Equal(got.Key, tc.cmd.Key) || !bytes.Equal(got.Val, tc.cmd.Val) {
			t.Fatalf("%s: round-trip mismatch: %+v vs %+v", tc.name, got, tc.cmd)
		}
	}
}

func TestEncodeLayout(t *testing.T) {
	b, err := Encode(Command{OpAppend, 0x0102, 0x0304, []byte("ab"), []byte("xyz")})
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{3, 2, 1, 0, 0, 0, 0, 0, 0, 4, 3, 0, 0, 0, 0, 0, 0, 2, 0, 'a', 'b', 3, 0, 0, 0, 'x', 'y', 'z'}
	if !bytes.Equal(b, want) {
		t.Fatalf("layout = %v, want %v", b, want)
	}
}

func TestEncodeRejects(t *testing.T) {
	bad := []Command{
		{0, 1, 1, nil, nil},
		{4, 1, 1, nil, nil},
		{OpPut, 0, 1, nil, nil},
		{OpPut, 1, 0, nil, nil},
		{OpPut, 1, 1, bytes.Repeat([]byte("k"), MaxKeyBytes+1), nil},
		{OpPut, 1, 1, []byte("k"), bytes.Repeat([]byte("v"), MaxValueBytes+1)},
	}
	for i, c := range bad {
		if _, err := Encode(c); !errors.Is(err, ErrBadCommand) {
			t.Errorf("case %d: err = %v, want ErrBadCommand", i, err)
		}
	}
}

func TestDecodeStrict(t *testing.T) {
	good, _ := Encode(Command{OpPut, 1, 1, []byte("kk"), []byte("vv")})
	mut := func(f func(b []byte) []byte) []byte { return f(append([]byte(nil), good...)) }
	cases := map[string][]byte{
		"nil":          nil,
		"short header": good[:10],
		"truncated":    good[:len(good)-1],
		"trailing":     append(append([]byte(nil), good...), 0),
		"op 0":         mut(func(b []byte) []byte { b[0] = 0; return b }),
		"op 9":         mut(func(b []byte) []byte { b[0] = 9; return b }),
		"client 0":     mut(func(b []byte) []byte { clear(b[1:9]); return b }),
		"seq 0":        mut(func(b []byte) []byte { clear(b[9:17]); return b }),
		"klen overflow": mut(func(b []byte) []byte {
			binary.LittleEndian.PutUint16(b[17:], 0xFFFF)
			return b
		}),
		"klen above limit": mut(func(b []byte) []byte {
			binary.LittleEndian.PutUint16(b[17:], MaxKeyBytes+1)
			return append(b, make([]byte, MaxKeyBytes)...)
		}),
		"vlen overflow": mut(func(b []byte) []byte {
			binary.LittleEndian.PutUint32(b[len(b)-6:], 0xFFFFFFFF)
			return b
		}),
	}
	for name, b := range cases {
		if _, err := Decode(b); !errors.Is(err, ErrBadCommand) {
			t.Errorf("%s: err = %v, want ErrBadCommand", name, err)
		}
	}
}

func FuzzDecode(f *testing.F) {
	for _, c := range []Command{
		{OpPut, 1, 1, []byte("k"), []byte("v")},
		{OpGet, 2, 5, []byte("key"), nil},
		{OpAppend, 3, 9, nil, []byte("x;")},
	} {
		b, _ := Encode(c)
		f.Add(b)
	}
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		c, err := Decode(b)
		if err != nil {
			return
		}
		b2, err := Encode(c)
		if err != nil {
			t.Fatalf("decoded but cannot re-encode: %v", err)
		}
		if !bytes.Equal(b, b2) {
			t.Fatalf("round-trip differs: %x vs %x", b, b2)
		}
	})
}
