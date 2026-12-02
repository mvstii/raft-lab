package sim

import pb "github.com/mvstii/raft-lab/raft/raftpb"

type evKind int

const (
	evTick evKind = iota
	evDeliver
	evCrash
	evRevive
	evPartition
	evHeal
	evPropose
	evArmKill
	evKVOp      // node = istemci id: yeni işlem başlat
	evKVTimeout // node = istemci id, gen = deneme (att)
	evKVRetry   // node = istemci id, gen = deneme (att)
	evKVRet     // reply: planlı yanıt teslimi
)

// event simülatör olay kuyruğunun öğesi. Sıra: at, sonra seq (artan) → tamamen belirli.
type event struct {
	at   int64
	seq  uint64
	kind evKind
	node uint64
	gen  uint64 // evRevive: hedef düğümün ölüm nesli
	mid  uint64 // evDeliver: mesaj kimliği (K18)
	msg  pb.Message
	rep  *kvReply // evKVRet
}

// eventQueue container/heap.Interface gerçeklemesi.
type eventQueue []event

func (q eventQueue) Len() int { return len(q) }
func (q eventQueue) Less(i, j int) bool {
	if q[i].at != q[j].at {
		return q[i].at < q[j].at
	}
	return q[i].seq < q[j].seq
}
func (q eventQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *eventQueue) Push(x any)   { *q = append(*q, x.(event)) }
func (q *eventQueue) Pop() any {
	old := *q
	n := len(old)
	e := old[n-1]
	old[n-1] = event{} // referans sızıntısını önle
	*q = old[:n-1]
	return e
}
