package sim

import (
	"errors"
	"math"
	"strconv"
	"time"

	"github.com/anishathalye/porcupine"
	"github.com/mvstii/raft-lab/kv/kvmodel"
)

// kvLinTimeout tohum başına porcupine zaman aşımı (SPEC: 10 sn).
const kvLinTimeout = 10 * time.Second

// kvOps geçmişi porcupine işlemlerine çevirir (V2): dönmeyen Put/Append Return=MaxInt64
// (etkisi görünür de görünmez de), dönmeyen Get atılır. Reddedilen (ErrStateFull) ve zaman
// aşımına uğrayan işlemler yanıt almadığından geçmişte açık kalır → aynı kural.
func kvOps(h []histOp) []porcupine.Operation {
	ops := make([]porcupine.Operation, 0, len(h))
	for _, o := range h {
		ret := o.ret
		if ret < 0 {
			if o.in.op == uint8(kvmodel.Get) {
				continue
			}
			ret = math.MaxInt64
		}
		ops = append(ops, porcupine.Operation{
			ClientId: int(o.client), Call: o.call, Return: ret,
			Input:  kvmodel.Input{Op: o.in.op, Key: o.in.key, Value: o.in.val},
			Output: kvmodel.Output{Value: o.out.val},
		})
	}
	return ops
}

// linResultErr porcupine sonucunu hataya çevirir. Unknown (timeout) başarı SAYILMAZ ve
// InvariantError değildir (ayrı hata).
func linResultErr(r porcupine.CheckResult, ops int) error {
	switch r {
	case porcupine.Ok:
		return nil
	case porcupine.Unknown:
		return errors.New("sim: porcupine timeout (ops=" + strconv.Itoa(ops) + ")")
	}
	return &InvariantError{Name: "Linearizability", Detail: "history not linearizable (ops=" + strconv.Itoa(ops) + ")"}
}

// checkLinearizable KV geçmişini kvmodel + porcupine ile doğrular (K39). Illegal →
// KindViolation olayı + *InvariantError{Linearizability}.
func (s *Sim) checkLinearizable(timeout time.Duration) error {
	ops := kvOps(s.kvh)
	err := linResultErr(porcupine.CheckOperationsTimeout(kvmodel.Model(), ops, timeout), len(ops))
	var ie *InvariantError
	if errors.As(err, &ie) {
		return s.violate(0, 0, ie.Name, ie.Detail)
	}
	return err
}
