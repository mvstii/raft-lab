package sim

import (
	"container/heap"
	"testing"
)

func TestQueueOrdersByTimeThenSeq(t *testing.T) {
	q := &eventQueue{}
	in := []event{
		{at: 20, seq: 1, node: 1},
		{at: 10, seq: 5, node: 2},
		{at: 10, seq: 2, node: 3},
		{at: 20, seq: 0, node: 4},
		{at: 5, seq: 9, node: 5},
	}
	for _, e := range in {
		heap.Push(q, e)
	}
	want := []uint64{5, 3, 2, 4, 1}
	for i, w := range want {
		got := heap.Pop(q).(event)
		if got.node != w {
			t.Fatalf("pop %d: node %d, want %d", i, got.node, w)
		}
	}
	if q.Len() != 0 {
		t.Fatal("queue not empty")
	}
}
