package sim

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/mvstii/raft-lab/raft"
	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

// scriptNode her Tick'te script(tickNo) ile Status'unu değiştirir; mesaj üretmez.
type scriptNode struct {
	id     uint64
	n      int
	st     raft.Status
	script func(id uint64, tick int) raft.Status
}

func (f *scriptNode) Step(pb.Message) error { return nil }
func (f *scriptNode) Tick() {
	f.n++
	f.st = f.script(f.id, f.n)
}
func (f *scriptNode) Status() raft.Status                          { return f.st }
func (f *scriptNode) Compact(uint64, []byte) error                 { return raft.ErrUnavailable }
func (f *scriptNode) Propose([]byte) (index, term uint64, ok bool) { return 0, 0, false }
func (f *scriptNode) ReadIndex(uint64) bool                        { return false }
func (f *scriptNode) Advance(raft.Ready)                           {}
func (f *scriptNode) Ready() raft.Ready                            { return raft.Ready{} }

func runScript(t *testing.T, script func(id uint64, tick int) raft.Status) (*bytes.Buffer, error) {
	t.Helper()
	cfg := noCrash(1)
	cfg.NewNode = func(c raft.Config) (raft.Node, error) {
		return &scriptNode{id: c.ID, st: raft.Status{ID: c.ID}, script: script}, nil
	}
	var buf bytes.Buffer
	_, err := Run(cfg, &buf)
	return &buf, err
}

func wantInvariant(t *testing.T, err error, name string) {
	t.Helper()
	var ie *InvariantError
	if !errors.As(err, &ie) || ie.Name != name {
		t.Fatalf("err = %v, want InvariantError %s", err, name)
	}
}

func TestElectionSafetyCheckerDetects(t *testing.T) {
	buf, err := runScript(t, func(id uint64, tick int) raft.Status {
		return raft.Status{ID: id, Term: 1, Lead: id, State: raft.StateLeader}
	})
	wantInvariant(t, err, "ElectionSafety")
	if count(parseTrace(t, buf.Bytes()), KindViolation) != 1 {
		t.Fatal("expected one violation event")
	}
}

func TestElectionSafetyDeadLeaderRecordKept(t *testing.T) {
	cfg := noCrash(1)
	cfg.NewNode = func(c raft.Config) (raft.Node, error) {
		return &scriptNode{id: c.ID, st: raft.Status{ID: c.ID}, script: func(id uint64, tick int) raft.Status {
			if id == 1 || id == 2 {
				return raft.Status{ID: id, Term: 1, Lead: id, State: raft.StateLeader}
			}
			return raft.Status{ID: id}
		}}, nil
	}
	s, _ := newTestSim(t, cfg)
	if err := s.Kill(2); err != nil { // yalnız node 1 lider olur
		t.Fatal(err)
	}
	if err := s.RunUntil(50); err != nil {
		t.Fatal(err)
	}
	if err := s.Kill(1); err != nil { // lider ölür, kaydı kalır
		t.Fatal(err)
	}
	if err := s.Revive(2); err != nil {
		t.Fatal(err)
	}
	wantInvariant(t, s.RunUntil(100), "ElectionSafety")
}

func TestVoteOnceCheckerDetects(t *testing.T) {
	_, err := runScript(t, func(id uint64, tick int) raft.Status {
		return raft.Status{ID: id, Term: 1, Vote: uint64(tick)}
	})
	wantInvariant(t, err, "VoteOnce")
}

func TestTermMonotonicDetects(t *testing.T) {
	_, err := runScript(t, func(id uint64, tick int) raft.Status {
		return raft.Status{ID: id, Term: uint64(10 - tick)}
	})
	wantInvariant(t, err, "TermMonotonic")
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestRunJoinsTraceErrorWithInvariant(t *testing.T) {
	cfg := noCrash(1)
	cfg.NewNode = func(c raft.Config) (raft.Node, error) {
		return &scriptNode{id: c.ID, st: raft.Status{ID: c.ID}, script: func(id uint64, tick int) raft.Status {
			return raft.Status{ID: id, Term: 1, Lead: id, State: raft.StateLeader}
		}}, nil
	}
	_, err := Run(cfg, failWriter{})
	wantInvariant(t, err, "ElectionSafety")
	if err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("trace write error swallowed: %v", err)
	}
}
