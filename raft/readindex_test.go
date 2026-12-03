package raft

import (
	"reflect"
	"testing"
)

// K45: ReadStates Ready'nin parçasıdır; Advance tam olarak verilen ön eki siler.
func TestReadyReadStates(t *testing.T) {
	n := mustNode(t, baseConfig()).(*node)
	n.readStates = []ReadState{{Index: 1, Ctx: 7}}
	r := n.Ready()
	if r.IsEmpty() || !reflect.DeepEqual(r.ReadStates, []ReadState{{Index: 1, Ctx: 7}}) {
		t.Fatalf("Ready = %+v (empty=%v), want one ReadState", r.ReadStates, r.IsEmpty())
	}
	n.readStates = append(n.readStates, ReadState{Index: 2, Ctx: 8}) // Ready'den sonra gelen
	r.ReadStates[0].Ctx = 99                                         // kopya: düğüm etkilenmez
	if n.readStates[0].Ctx != 7 {
		t.Fatal("Ready.ReadStates aliases node memory")
	}
	n.Advance(r)
	r2 := n.Ready()
	if !reflect.DeepEqual(r2.ReadStates, []ReadState{{Index: 2, Ctx: 8}}) {
		t.Fatalf("after Advance: ReadStates = %+v, want only the later one", r2.ReadStates)
	}
	n.Advance(r2)
	if r3 := n.Ready(); !r3.IsEmpty() {
		t.Fatalf("not empty after draining: %+v", r3)
	}
}

func TestAdvanceExcessReadStatesPanics(t *testing.T) {
	n := mustNode(t, baseConfig()).(*node)
	r := n.Ready()
	r.ReadStates = []ReadState{{Index: 1, Ctx: 1}}
	mustPanic(t, "excess ReadStates", func() { n.Advance(r) })
}
