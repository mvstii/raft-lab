package sim

import (
	"bufio"
	"crypto/sha256"
	"errors"
	"hash"
	"io"
)

// Kind sabitleri (iz olay türleri).
const (
	KindStart     = "start"
	KindKill      = "kill"
	KindRevive    = "revive"
	KindPersist   = "persist"
	KindSend      = "send"
	KindDeliver   = "deliver"
	KindDrop      = "drop"
	KindStepErr   = "step_err"
	KindApply     = "apply"
	KindEnd       = "end"
	KindState     = "state"
	KindPartition = "partition"
	KindHeal      = "heal"
	KindViolation = "violation"
	KindPropose   = "propose"
	KindSnapshot  = "snapshot"

	// KV istemci olayları (K40). Değer ize yazılmaz; yalnız uzunluk.
	KindKVCall    = "kv_call"
	KindKVRet     = "kv_ret"
	KindKVFail    = "kv_fail"
	KindKVTimeout = "kv_timeout"
)

// Event bir iz satırıdır. Alan sırası bayt çıktısını belirler. Tohum, zaman
// damgası, yol veya hostname asla yazılmaz.
type Event struct {
	TMs    int64  `json:"t_ms"`
	Node   uint64 `json:"node,omitempty"`
	Kind   string `json:"kind"`
	From   uint64 `json:"from,omitempty"`
	To     uint64 `json:"to,omitempty"`
	ID     uint64 `json:"id,omitempty"`
	Msg    string `json:"msg,omitempty"`
	Term   uint64 `json:"term,omitempty"`
	Index  uint64 `json:"index,omitempty"`
	Commit uint64 `json:"commit,omitempty"`
	Vote   uint64 `json:"vote,omitempty"`
	Note   string `json:"note,omitempty"`
}

// TraceWriter olayları JSONL olarak yazar ve yazılan baytların SHA-256'sını tutar.
type TraceWriter struct {
	buf     *bufio.Writer
	h       hash.Hash
	n       uint64
	closed  bool
	scratch []byte
}

// NewTraceWriter w'ye yazar; w nil olabilir (yalnız hash).
func NewTraceWriter(w io.Writer) *TraceWriter {
	h := sha256.New()
	var dst io.Writer = h
	if w != nil {
		dst = io.MultiWriter(h, w)
	}
	return &TraceWriter{buf: bufio.NewWriter(dst), h: h}
}

// Emit bir satır (JSON + '\n') yazar.
func (t *TraceWriter) Emit(e Event) error {
	if t.closed {
		return errors.New("sim: trace writer closed")
	}
	t.scratch = append(appendEvent(t.scratch[:0], &e), 10)
	if _, err := t.buf.Write(t.scratch); err != nil {
		return err
	}
	t.n++
	return nil
}

// Close önce tamponu boşaltır, sonra hash'i alır.
func (t *TraceWriter) Close() (n uint64, sum [32]byte, err error) {
	if t.closed {
		return t.n, sum, errors.New("sim: trace writer already closed")
	}
	t.closed = true
	err = t.buf.Flush()
	copy(sum[:], t.h.Sum(nil))
	return t.n, sum, err
}
