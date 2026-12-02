package sim

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"
)

func TestSnapshotOffHashUnchanged(t *testing.T) {
	const want = "89f89bda0d46eef8c57f4e224a60e2b0e2562f0de72fc70fed1f0de0896486e3"
	c := DefaultConfig(1)
	c.Snapshot.Every = 0
	c.Bugs = 0
	r, err := Run(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(r.Hash[:]); got != want {
		t.Fatalf("hash = %s, want %s", got, want)
	}
}

func TestSnapDeterministic(t *testing.T) {
	var a, b bytes.Buffer
	ra, err := Run(SnapChaosConfig(3), &a)
	if err != nil {
		t.Fatal(err)
	}
	rb, err := Run(SnapChaosConfig(3), &b)
	if err != nil {
		t.Fatal(err)
	}
	if ra != rb {
		t.Fatal("not deterministic")
	}
	if !strings.Contains(a.String(), `"kind":"snapshot"`) {
		t.Fatal("no snapshot event in SnapChaos run")
	}
	if !strings.Contains(a.String(), `"msg":"MsgSnap"`) {
		t.Log("no MsgSnap in this seed (informational)")
	}
}

func TestReviveFromSnapshot(t *testing.T) {
	c := DefaultConfig(5)
	c.Faults = Faults{}
	c.Snapshot.Every = 8
	s, err := New(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	var id uint64
	for ms := int64(100); ms <= c.DurationMs && id == 0; ms += 100 {
		if err := s.RunUntil(ms); err != nil {
			t.Fatal(err)
		}
		for i := range s.disks {
			if s.disks[i].snap.Metadata.Index > 0 {
				id = uint64(i + 1)
			}
		}
	}
	if id == 0 {
		t.Fatal("no node took a snapshot")
	}
	snapIdx := s.disks[id-1].snap.Metadata.Index
	if err := s.Kill(id); err != nil {
		t.Fatal(err)
	}
	if err := s.Revive(id); err != nil {
		t.Fatal(err)
	}
	if got := s.inv.lastApply[id-1]; got < snapIdx {
		t.Fatalf("lastApply %d < snapshot index %d after revive", got, snapIdx)
	}
	if s.sm[id-1].index < snapIdx {
		t.Fatalf("state machine index %d < snapshot index %d", s.sm[id-1].index, snapIdx)
	}
	if err := s.RunUntil(c.DurationMs); err != nil {
		t.Fatal(err)
	}
}
