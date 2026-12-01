package sim

import (
	"bytes"
	"encoding/json"
	"testing"
)

func FuzzAppendEventMatchesJSON(f *testing.F) {
	f.Add(int64(0), uint64(0), uint64(0), "kind", "", "")
	f.Add(int64(1500), uint64(3), uint64(42), "send", "MsgApp", "a<b>&c")
	f.Add(int64(-1), uint64(1<<63), uint64(1), "x"+string(rune(0x2028))+"y"+string(rune(0x2029)), string([]byte{0xff}), string([]byte{0, 0x1f, 0x7f, 0x22, 0x5c, 10, 13, 9, 8, 12}))
	f.Add(int64(9223372036854775807), uint64(18446744073709551615), uint64(18446744073709551615), "\xc3", "é世界😀", "a\xe2\x80")
	f.Fuzz(func(t *testing.T, tms int64, n, id uint64, kind, msg, note string) {
		e := Event{TMs: tms, Node: n, Kind: kind, From: n >> 1, To: n >> 2, ID: id, Msg: msg, Term: n >> 3, Index: n >> 4, Commit: n >> 5, Vote: n >> 6, Note: note}
		want, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		if got := appendEvent(nil, &e); !bytes.Equal(got, want) {
			t.Fatalf("mismatch\n got %q\nwant %q", got, want)
		}
	})
}

func BenchmarkTraceEmit(b *testing.B) {
	tw := NewTraceWriter(nil)
	e := Event{TMs: 12345, Node: 2, Kind: KindSend, From: 2, To: 3, Msg: "MsgApp", Term: 7, Index: 120, Commit: 118, Note: "x"}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = tw.Emit(e)
	}
}

func BenchmarkJSONMarshalBaseline(b *testing.B) {
	e := Event{TMs: 12345, Node: 2, Kind: KindSend, From: 2, To: 3, Msg: "MsgApp", Term: 7, Index: 120, Commit: 118, Note: "x"}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_, _ = json.Marshal(e)
	}
}
