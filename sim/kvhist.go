package sim

// histInput bir istemci işleminin girdisi (K38; kvmodel.Input ile aynı anlam, op = kv.Op sayısı).
type histInput struct {
	op       uint8
	key, val string
}

// histOutput yalnız Get için anlamlı.
type histOutput struct {
	val string
}

// histOp sanal zamanlı geçmişin bir işlemidir. call/ret olay sayacı damgasıdır (aynı ms
// içinde sim'in gerçek sırası); callMs/retMs ayrıca tutulur. ret == -1: dönmedi (belirsiz, V2).
type histOp struct {
	client        uint64
	in            histInput
	out           histOutput
	call, ret     int64
	callMs, retMs int64
}

// kvStamp monoton olay sayacını artırıp döner (call/ret damgası).
func (s *Sim) kvStamp() int64 {
	s.kvClock++
	return int64(s.kvClock)
}
