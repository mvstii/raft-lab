package kv

import (
	"encoding/binary"
	"errors"
)

// Op komut türüdür (K32).
type Op uint8

const (
	OpPut    Op = 1
	OpGet    Op = 2
	OpAppend Op = 3
)

const (
	// MaxKeyBytes anahtar üst sınırı (K31).
	MaxKeyBytes = 256
	// MaxValueBytes değer üst sınırı (K31).
	MaxValueBytes = 1 << 20

	cmdHeader = 1 + 8 + 8 + 2 // op | client | seq | klen
)

// ErrBadCommand çözülemeyen/geçersiz komut.
var ErrBadCommand = errors.New("kv: bad command")

// Command çözülmüş KV komutudur.
type Command struct {
	Op     Op
	Client uint64
	Seq    uint64
	Key    []byte
	Val    []byte
}

func (c Command) valid() bool {
	return c.Op >= OpPut && c.Op <= OpAppend && c.Client != 0 && c.Seq != 0 &&
		len(c.Key) <= MaxKeyBytes && len(c.Val) <= MaxValueBytes
}

// Encode komutu K32 biçiminde kodlar: op u8 | client u64 | seq u64 | klen u16 | key | vlen u32 | val (LE).
func Encode(c Command) ([]byte, error) {
	if !c.valid() {
		return nil, ErrBadCommand
	}
	b := make([]byte, 0, cmdHeader+len(c.Key)+4+len(c.Val))
	b = append(b, byte(c.Op))
	b = binary.LittleEndian.AppendUint64(b, c.Client)
	b = binary.LittleEndian.AppendUint64(b, c.Seq)
	b = binary.LittleEndian.AppendUint16(b, uint16(len(c.Key)))
	b = append(b, c.Key...)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(c.Val)))
	b = append(b, c.Val...)
	return b, nil
}

// Decode katı çözücüdür: eksik/fazla bayt, bilinmeyen op, client=0, seq=0 → ErrBadCommand.
// Dönen Key/Val girdiden bağımsız kopyadır.
func Decode(b []byte) (Command, error) {
	if len(b) < cmdHeader {
		return Command{}, ErrBadCommand
	}
	c := Command{
		Op:     Op(b[0]),
		Client: binary.LittleEndian.Uint64(b[1:]),
		Seq:    binary.LittleEndian.Uint64(b[9:]),
	}
	klen := int(binary.LittleEndian.Uint16(b[17:]))
	rest := b[cmdHeader:]
	if klen > MaxKeyBytes || len(rest) < klen+4 {
		return Command{}, ErrBadCommand
	}
	c.Key = append([]byte(nil), rest[:klen]...)
	rest = rest[klen:]
	vlen := binary.LittleEndian.Uint32(rest)
	rest = rest[4:]
	if uint64(vlen) > MaxValueBytes || uint64(len(rest)) != uint64(vlen) {
		return Command{}, ErrBadCommand
	}
	c.Val = append([]byte(nil), rest...)
	if !c.valid() {
		return Command{}, ErrBadCommand
	}
	return c, nil
}
