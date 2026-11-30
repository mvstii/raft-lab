package sim

import (
	"bytes"
	"crypto/sha256"
	"testing"
)

func TestEventExactBytes(t *testing.T) {
	var buf bytes.Buffer
	tw := NewTraceWriter(&buf)
	evs := []Event{
		{TMs: 0, Kind: KindStart, Note: "v=1 nodes=3 duration_ms=10000"},
		{TMs: 10, Node: 2, Kind: KindSend, From: 2, To: 3, Msg: "MsgHeartbeat", Term: 1, Index: 4, Commit: 3, Vote: 2, Note: "x"},
	}
	for _, e := range evs {
		if err := tw.Emit(e); err != nil {
			t.Fatal(err)
		}
	}
	n, _, err := tw.Close()
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("n = %d", n)
	}
	want := `{"t_ms":0,"kind":"start","note":"v=1 nodes=3 duration_ms=10000"}` + "\n" +
		`{"t_ms":10,"node":2,"kind":"send","from":2,"to":3,"msg":"MsgHeartbeat","term":1,"index":4,"commit":3,"vote":2,"note":"x"}` + "\n"
	if buf.String() != want {
		t.Fatalf("got\n%s\nwant\n%s", buf.String(), want)
	}
}

func TestHashMatchesFileBytes(t *testing.T) {
	var buf bytes.Buffer
	tw := NewTraceWriter(&buf)
	for i := int64(0); i < 500; i++ {
		if err := tw.Emit(Event{TMs: i, Node: uint64(i%3) + 1, Kind: KindDeliver, Note: "a<b&c "}); err != nil {
			t.Fatal(err)
		}
	}
	_, sum, err := tw.Close()
	if err != nil {
		t.Fatal(err)
	}
	if sum != sha256.Sum256(buf.Bytes()) {
		t.Fatal("hash does not match written bytes")
	}
}

func TestHashOnlyMatchesWriter(t *testing.T) {
	var buf bytes.Buffer
	a, b := NewTraceWriter(&buf), NewTraceWriter(nil)
	for i := int64(0); i < 50; i++ {
		e := Event{TMs: i, Kind: KindApply, Index: uint64(i)}
		if err := a.Emit(e); err != nil {
			t.Fatal(err)
		}
		if err := b.Emit(e); err != nil {
			t.Fatal(err)
		}
	}
	_, s1, _ := a.Close()
	_, s2, _ := b.Close()
	if s1 != s2 {
		t.Fatal("nil writer changes hash")
	}
}

func TestNoCR(t *testing.T) {
	var buf bytes.Buffer
	tw := NewTraceWriter(&buf)
	_ = tw.Emit(Event{Kind: KindStart, Note: "a\r\nb"})
	_, _, _ = tw.Close()
	if bytes.Contains(buf.Bytes(), []byte{'\r'}) {
		t.Fatal("raw CR in trace")
	}
	if bytes.Count(buf.Bytes(), []byte{'\n'}) != 1 {
		t.Fatal("expected exactly one newline")
	}
}
