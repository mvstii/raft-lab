package sim

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/fnv"

	"github.com/mvstii/raft-lab/raft"
	pb "github.com/mvstii/raft-lab/raft/raftpb"
	"github.com/mvstii/raft-lab/storage"
)

// memDisk bir düğümün "kalıcı" deposudur; düğüm ölünce korunur.
// entries[i] indeksi snap.Index+1+i'dir (snapshot yoksa 1+i).
type memDisk struct {
	hs        raft.HardState
	snap      pb.Snapshot
	entries   []raft.Entry
	baseChain uint64   // snapshot'a kadar zincir tabanı: dataHash(snap.Data) (snap yoksa 0)
	chain     []uint64 // chain[i]: girdi entries[i]'ye kadar FNV-64a zincir hash'i (LogMatching)
}

// lastIndex son girdi indeksi (girdi yoksa snap.Index).
func (d *memDisk) lastIndex() uint64 { return d.snap.Metadata.Index + uint64(len(d.entries)) }

// Save storage.Store (K26): sıra snap → hs → ents. Önce sonuç durumu doğrulanır;
// hata durumunda hiçbir şey değişmez.
func (d *memDisk) Save(hs pb.HardState, snap *pb.Snapshot, ents []pb.Entry) error {
	for i := 1; i < len(ents); i++ {
		if ents[i].Index != ents[i-1].Index+1 {
			return errors.New("sim: disk: entry index gap")
		}
	}
	base, baseTerm, last := d.snap.Metadata.Index, d.snap.Metadata.Term, d.lastIndex()
	install := false
	drop := false // snapshot tüm girdileri siler
	if snap != nil {
		m := snap.Metadata
		if (m.Index == 0) != (m.Term == 0) {
			return errors.New("sim: disk: snapshot index and term must be both zero or both nonzero")
		}
		if len(snap.Data) > pb.MaxSnapshotData {
			return errors.New("sim: disk: snapshot too large")
		}
		switch {
		case m.Index < base:
			return errors.New("sim: disk: snapshot older than current")
		case m.Index == base:
			if m.Term != baseTerm {
				return errors.New("sim: disk: snapshot term mismatch at current index")
			}
			if !bytes.Equal(snap.Data, d.snap.Data) {
				return errors.New("sim: disk: snapshot data differs at current index")
			}
		default:
			install = true
			base, baseTerm = m.Index, m.Term
			drop = m.Index > last || d.entries[m.Index-d.snap.Metadata.Index-1].Term != m.Term
		}
	}
	// Sonuç son indeks/terim.
	keepLast := last
	if drop {
		keepLast = base
	}
	if len(ents) > 0 && (ents[0].Index < base+1 || ents[0].Index > keepLast+1) {
		return errors.New("sim: disk: entry index gap")
	}
	if pb.IsEmptyHardState(hs) && len(ents) == 0 && !install {
		return nil
	}
	rhs := d.hs
	if !pb.IsEmptyHardState(hs) {
		rhs = hs
	}
	newLast, newLastTerm := keepLast, baseTerm
	if keepLast > base {
		newLastTerm = d.entries[keepLast-d.snap.Metadata.Index-1].Term
	}
	if n := len(ents); n > 0 {
		newLast, newLastTerm = ents[n-1].Index, ents[n-1].Term
	}
	if rhs.Commit > newLast || rhs.Commit < base {
		return errors.New("sim: disk: commit outside [snapshot index, last index]")
	}
	if newLast > 0 && rhs.Term < newLastTerm {
		return errors.New("sim: disk: hardstate term below last entry term")
	}
	if install {
		d.applySnap(*snap, drop)
	}
	d.apply(rhs, ents)
	return nil
}

// applySnap doğrulamasız snapshot kurar: drop ise tüm girdiler gider, değilse
// ≤snap.Index kırpılır; kalan sonekin zinciri yeni tabandan yeniden hesaplanır.
func (d *memDisk) applySnap(snap pb.Snapshot, drop bool) {
	var rest []raft.Entry
	if !drop {
		rest = append(rest, d.entries[snap.Metadata.Index-d.snap.Metadata.Index:]...)
	}
	d.snap = pb.Snapshot{Metadata: snap.Metadata, Data: append([]byte(nil), snap.Data...)}
	d.baseChain = snapBase(snap.Data)
	d.entries, d.chain = nil, nil
	d.apply(d.hs, rest)
}

// apply doğrulamasız yazar (Save'in çekirdeği; invaryant testleri bozuk durum kurmak için de kullanır).
func (d *memDisk) apply(rhs pb.HardState, ents []pb.Entry) {
	d.hs = rhs
	for _, e := range ents {
		pos := e.Index - d.snap.Metadata.Index - 1
		prev := d.baseChain
		if pos > 0 {
			prev = d.chain[pos-1]
		}
		d.entries = append(d.entries[:pos], e)
		d.chain = append(d.chain[:pos], chainHash(prev, e))
	}
}

// Load kalıcı durumu döndürür (girdi ve snapshot verisi kopyadır).
func (d *memDisk) Load() (storage.State, error) {
	return storage.State{
		HardState: d.hs,
		Snapshot:  pb.Snapshot{Metadata: d.snap.Metadata, Data: append([]byte(nil), d.snap.Data...)},
		Entries:   append([]pb.Entry(nil), d.entries...),
	}, nil
}

// Close no-op'tur (bellek diski düğüm ölünce de korunur).
func (d *memDisk) Close() error { return nil }

var _ storage.Store = (*memDisk)(nil)

// dataHash girdi verisinin FNV-64a özeti.
func dataHash(b []byte) uint64 {
	h := fnv.New64a()
	_, _ = h.Write(b)
	return h.Sum64()
}

// chainHash önceki zincir hash'ine (term, index, veri) ekler.
func chainHash(prev uint64, e raft.Entry) uint64 {
	var b [32]byte
	binary.LittleEndian.PutUint64(b[0:], prev)
	binary.LittleEndian.PutUint64(b[8:], e.Term)
	binary.LittleEndian.PutUint64(b[16:], e.Index)
	binary.LittleEndian.PutUint64(b[24:], dataHash(e.Data))
	h := fnv.New64a()
	_, _ = h.Write(b[:])
	return h.Sum64()
}

// smData durum makinesi özetini snapshot verisine kodlar: 16 bayt LE (index, özet) (V1).
func smData(index, hash uint64) []byte {
	b := make([]byte, 16)
	binary.LittleEndian.PutUint64(b[0:], index)
	binary.LittleEndian.PutUint64(b[8:], hash)
	return b
}

// smDataKV smData başlığına KV yükünü ekler (K35). Boş yük → smData ile bayt-özdeş.
func smDataKV(index, hash uint64, payload []byte) []byte {
	return append(smData(index, hash), payload...)
}

// parseSmData smData'yı çözer: [0:16] başlık, [16:] KV yükü (K35); len<16 → ok=false.
func parseSmData(b []byte) (index, hash uint64, payload []byte, ok bool) {
	if len(b) < 16 {
		return 0, 0, nil, false
	}
	return binary.LittleEndian.Uint64(b[0:]), binary.LittleEndian.Uint64(b[8:]), b[16:], true
}

// snapBase snapshot verisinden zincir tabanını türetir: sim verisinde küresel zincir
// değeri (düğümler arası karşılaştırılabilir), değilse dataHash.
func snapBase(b []byte) uint64 {
	if _, h, _, ok := parseSmData(b); ok {
		return h
	}
	return dataHash(b)
}

// entry i indeksli girdiyi döner; kırpılmış (≤snap.Index) veya log dışıysa ok=false.
func (d *memDisk) entry(i uint64) (raft.Entry, bool) {
	b := d.snap.Metadata.Index
	if i <= b || i > d.lastIndex() {
		return raft.Entry{}, false
	}
	return d.entries[i-b-1], true
}

// chainAt i indeksli girdiye kadarki zincir hash'i (i kırpılmış/log dışıysa ok=false).
func (d *memDisk) chainAt(i uint64) (uint64, bool) {
	b := d.snap.Metadata.Index
	if i <= b || i > d.lastIndex() {
		return 0, false
	}
	return d.chain[i-b-1], true
}
