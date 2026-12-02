package kv

import (
	"bytes"
	"errors"
	"testing"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

func enc(t testing.TB, op Op, client, seq uint64, key, val string) []byte {
	t.Helper()
	b, err := Encode(Command{Op: op, Client: client, Seq: seq, Key: []byte(key), Val: []byte(val)})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// recomputeSize durumu sıfırdan tarayıp Size()'ın artımlı sayacını denetler.
func recomputeSize(s *Store) int {
	n := headerSize
	for _, p := range s.pairs {
		n += pairSize(len(p.key), len(p.val))
	}
	for _, se := range s.sessions {
		n += sessionSize(len(se.result))
	}
	return n
}

func TestStoreTable(t *testing.T) {
	steps := []struct {
		op        Op
		client    uint64
		seq       uint64
		key, val  string
		wantValue string
	}{
		{OpGet, 1, 1, "a", "", ""}, // Put'suz Get → ""
		{OpPut, 1, 2, "a", "x", ""},
		{OpGet, 1, 3, "a", "", "x"},
		{OpAppend, 1, 4, "a", "y;", ""},
		{OpGet, 1, 5, "a", "", "xy;"},
		{OpAppend, 2, 1, "b", "z", ""}, // olmayan anahtara Append = Put
		{OpGet, 2, 2, "b", "", "z"},
		{OpPut, 2, 3, "b", "", ""}, // boş değerli Put geçerli
		{OpGet, 2, 4, "b", "", ""},
		{OpGet, 3, 1, "a", "", "xy;"},
	}
	s := New()
	for i, st := range steps {
		r := s.Apply(uint64(i+1), enc(t, st.op, st.client, st.seq, st.key, st.val))
		if r.Err != nil || r.Dup || r.Stale {
			t.Fatalf("step %d: %+v", i, r)
		}
		if string(r.Value) != st.wantValue {
			t.Fatalf("step %d: value %q, want %q", i, r.Value, st.wantValue)
		}
		if got, want := s.Size(), recomputeSize(s); got != want {
			t.Fatalf("step %d: Size %d, recomputed %d", i, got, want)
		}
	}
	// anahtarlar sıralı
	for i := 1; i < len(s.pairs); i++ {
		if bytes.Compare(s.pairs[i-1].key, s.pairs[i].key) >= 0 {
			t.Fatal("pairs not strictly sorted")
		}
	}
	for i := 1; i < len(s.sessions); i++ {
		if s.sessions[i-1].client >= s.sessions[i].client {
			t.Fatal("sessions not strictly sorted")
		}
	}
}

func TestStoreBadCommandNoEffect(t *testing.T) {
	s := New()
	s.Apply(1, enc(t, OpPut, 1, 1, "a", "x"))
	size, dig := s.Size(), s.Digest()
	for _, b := range [][]byte{nil, {1, 2, 3}, append(enc(t, OpPut, 1, 2, "a", "y"), 0)} {
		r := s.Apply(2, b)
		if !errors.Is(r.Err, ErrBadCommand) {
			t.Fatalf("err = %v", r.Err)
		}
	}
	if s.Size() != size {
		t.Fatal("size changed on bad command")
	}
	r := s.Apply(3, enc(t, OpGet, 1, 2, "a", ""))
	if string(r.Value) != "x" {
		t.Fatalf("state changed: %q", r.Value)
	}
	_ = dig
}

func TestDedupRetry(t *testing.T) {
	s := New()
	r := s.Apply(1, enc(t, OpAppend, 1, 1, "k", "a;"))
	if r.Dup {
		t.Fatal("first apply flagged Dup")
	}
	r = s.Apply(2, enc(t, OpAppend, 1, 1, "k", "a;")) // yeniden deneme
	if !r.Dup || r.Err != nil {
		t.Fatalf("retry: %+v, want Dup", r)
	}
	if g := s.Apply(3, enc(t, OpGet, 2, 1, "k", "")); string(g.Value) != "a;" {
		t.Fatalf("value %q, want applied once", g.Value)
	}
	// Get yeniden denemesi: önbellekteki sonucu döner (durum değişse bile)
	g1 := s.Apply(4, enc(t, OpGet, 1, 2, "k", ""))
	s.Apply(5, enc(t, OpAppend, 2, 2, "k", "b;"))
	g2 := s.Apply(6, enc(t, OpGet, 1, 2, "k", ""))
	if !g2.Dup || string(g2.Value) != string(g1.Value) || string(g2.Value) != "a;" {
		t.Fatalf("dup Get = %+v, want cached %q", g2, g1.Value)
	}
}

func TestStaleSeqNoEffect(t *testing.T) {
	s := New()
	s.Apply(1, enc(t, OpPut, 1, 1, "k", "a"))
	s.Apply(2, enc(t, OpPut, 1, 2, "k", "b"))
	size := s.Size()
	r := s.Apply(3, enc(t, OpPut, 1, 1, "k", "zzzz")) // eski kopya sonradan commit
	if !r.Stale || r.Dup || r.Err != nil {
		t.Fatalf("got %+v, want Stale", r)
	}
	if s.Size() != size {
		t.Fatal("stale changed size")
	}
	if g := s.Apply(4, enc(t, OpGet, 2, 1, "k", "")); string(g.Value) != "b" {
		t.Fatalf("value %q, stale had effect", g.Value)
	}
}

func TestStateFull(t *testing.T) {
	s := New()
	s.maxState = headerSize + pairSize(1, 10) + sessionSize(0) + 5
	if r := s.Apply(1, enc(t, OpPut, 1, 1, "a", "0123456789")); r.Err != nil {
		t.Fatalf("fits: %v", r.Err)
	}
	size, dig := s.Size(), s.Digest()
	r := s.Apply(2, enc(t, OpPut, 1, 2, "b", "0123456789")) // yeni anahtar sığmaz
	if !errors.Is(r.Err, ErrStateFull) {
		t.Fatalf("err = %v, want ErrStateFull", r.Err)
	}
	if s.Size() != size || len(s.pairs) != 1 {
		t.Fatal("state changed on ErrStateFull")
	}
	// oturum ilerlemedi: aynı seq yer açılınca uygulanabilir (Dup değil)
	s.maxState = 1 << 20
	if r := s.Apply(3, enc(t, OpPut, 1, 2, "b", "0123456789")); r.Err != nil || r.Dup {
		t.Fatalf("after room: %+v", r)
	}
	_ = dig
}

func TestMaxStateBytesConstant(t *testing.T) {
	if MaxStateBytes != pb.MaxSnapshotData-16-(1<<20) {
		t.Fatalf("MaxStateBytes = %d", MaxStateBytes)
	}
	if New().maxState != MaxStateBytes {
		t.Fatal("default limit not MaxStateBytes")
	}
}

func script(t testing.TB) [][]byte {
	return [][]byte{
		enc(t, OpPut, 1, 1, "a", "x"),
		enc(t, OpAppend, 2, 1, "a", "y"),
		enc(t, OpAppend, 2, 1, "a", "y"), // Dup
		enc(t, OpGet, 1, 2, "a", ""),
		enc(t, OpPut, 1, 1, "a", "q"), // Stale
		{9, 9},                        // bozuk
	}
}

func TestDigestDeterministic(t *testing.T) {
	a, b := New(), New()
	for i, c := range script(t) {
		ra, rb := a.Apply(uint64(i+1), c), b.Apply(uint64(i+1), c)
		if ra.Dup != rb.Dup || ra.Stale != rb.Stale || !bytes.Equal(ra.Value, rb.Value) {
			t.Fatal("results diverge")
		}
		if a.Digest() != b.Digest() {
			t.Fatalf("digest diverges at %d", i)
		}
	}
	if a.Digest() == 0 {
		t.Fatal("digest not advancing")
	}
	// farklı index → farklı digest
	c := New()
	for i, cmd := range script(t) {
		c.Apply(uint64(i+2), cmd)
	}
	if c.Digest() == a.Digest() {
		t.Fatal("digest ignores index")
	}
	// farklı komut dizisi → farklı digest
	d := New()
	d.Apply(1, enc(t, OpPut, 1, 1, "a", "other"))
	e := New()
	e.Apply(1, enc(t, OpPut, 1, 1, "a", "x"))
	if d.Digest() == e.Digest() {
		t.Fatal("digest ignores command")
	}
}

func TestApplyCopiesInput(t *testing.T) {
	s := New()
	cmd := enc(t, OpPut, 1, 1, "a", "xyz")
	s.Apply(1, cmd)
	for i := range cmd {
		cmd[i] = 0xFF
	}
	r := s.Apply(2, enc(t, OpGet, 1, 2, "a", ""))
	if string(r.Value) != "xyz" {
		t.Fatalf("aliasing: %q", r.Value)
	}
	r.Value[0] = 'Q' // dönen dilim durumu bozmamalı
	if r2 := s.Apply(3, enc(t, OpGet, 1, 3, "a", "")); string(r2.Value) != "xyz" {
		t.Fatalf("result aliasing: %q", r2.Value)
	}
}
