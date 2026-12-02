package sim

import (
	"bytes"
	"testing"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

// K35: KV kapalıyken smData bayt-özdeş 16 bayt; başlık + yük round-trip.
func TestSmDataPayloadRoundTrip(t *testing.T) {
	if got := smData(7, 99); len(got) != 16 {
		t.Fatalf("KV kapalı smData %d bayt", len(got))
	}
	i, h, p, ok := parseSmData(smData(7, 99))
	if !ok || i != 7 || h != 99 || len(p) != 0 {
		t.Fatalf("16 bayt: %d %d %v %v", i, h, p, ok)
	}
	b := smDataKV(7, 99, []byte("yuk"))
	if !bytes.Equal(b[:16], smData(7, 99)) {
		t.Fatal("başlık değişti")
	}
	i, h, p, ok = parseSmData(b)
	if !ok || i != 7 || h != 99 || string(p) != "yuk" {
		t.Fatalf("yük: %d %d %q %v", i, h, p, ok)
	}
	if _, _, _, ok := parseSmData(make([]byte, 15)); ok {
		t.Fatal("15 bayt kabul edildi")
	}
	if snapBase(b) != 99 {
		t.Fatal("snapBase yük varken başlığı kullanmalı")
	}
}

func TestSmInstallPayloadConfigMismatch(t *testing.T) {
	snap := func(d []byte) *pb.Snapshot {
		return &pb.Snapshot{Metadata: pb.SnapshotMetadata{Index: 7, Term: 1}, Data: d}
	}
	var m smState
	if _, err := m.install(snap(smData(7, 99)), false); err != nil {
		t.Fatal(err)
	}
	if p, err := m.install(snap(smDataKV(7, 99, []byte("y"))), true); err != nil || string(p) != "y" {
		t.Fatalf("%q %v", p, err)
	}
	if _, err := m.install(snap(smDataKV(7, 99, []byte("y"))), false); err == nil {
		t.Fatal("KV kapalı ∧ yük var: malformed bekleniyordu")
	}
	if _, err := m.install(snap(smData(7, 99)), true); err == nil {
		t.Fatal("KV açık ∧ yük yok: malformed bekleniyordu")
	}
	if _, err := m.install(snap(smData(8, 99)), false); err == nil {
		t.Fatal("indeks uyuşmazlığı")
	}
}
