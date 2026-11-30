package raftpb

import (
	"flag"
	"testing"
)

// -seeds: `go test ./... -seeds=N` bu pakette kullanılmasa da düşmesin.
var _ = flag.Int("seeds", 20, "kullanılmaz")

func TestMessageTypeString(t *testing.T) {
	all := []MessageType{MsgNone, MsgHup, MsgHeartbeat, MsgHeartbeatResp, MsgVote, MsgVoteResp, MsgApp, MsgAppResp, MsgSnap}
	want := []string{"MsgNone", "MsgHup", "MsgHeartbeat", "MsgHeartbeatResp", "MsgVote", "MsgVoteResp", "MsgApp", "MsgAppResp", "MsgSnap"}
	seen := map[string]bool{}
	for i, ty := range all {
		s := ty.String()
		if s != want[i] {
			t.Errorf("String(%d) = %q, want %q", int32(ty), s, want[i])
		}
		if seen[s] {
			t.Errorf("duplicate string %q", s)
		}
		seen[s] = true
	}
	if got := MessageType(99).String(); got != "MessageType(99)" {
		t.Errorf("unknown = %q", got)
	}
	if got := MessageType(-1).String(); got != "MessageType(-1)" {
		t.Errorf("negative = %q", got)
	}
}

func TestIsEmptyHardState(t *testing.T) {
	cases := []struct {
		h    HardState
		want bool
	}{
		{HardState{}, true},
		{HardState{Term: 1}, false},
		{HardState{Vote: 2}, false},
		{HardState{Commit: 3}, false},
	}
	for _, c := range cases {
		if got := IsEmptyHardState(c.h); got != c.want {
			t.Errorf("IsEmptyHardState(%+v) = %v, want %v", c.h, got, c.want)
		}
	}
}
