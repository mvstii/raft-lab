// Package boltstore storage.Store'u bbolt üzerinde gerçekler.
//
// Düzen (K27): kova "snap": "meta" = index,term (2x8 bayt LE), "data" = snapshot verisi;
// H4 dosyalarında snap kovası yoktur (boş snapshot sayılır). Kova "meta" (anahtar "hs" = Term,Vote,Commit 3x8 bayt LE) ve kova
// "entries" (anahtar = 8 bayt BE indeks, değer = term(8 bayt LE) + Data).
// Save tek db.Update işlemidir: HardState + girdiler hep-ya-hiç yazılır.
package boltstore

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	bolt "go.etcd.io/bbolt"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
	"github.com/mvstii/raft-lab/storage"
)

var (
	bucketMeta    = []byte("meta")
	bucketEntries = []byte("entries")
	bucketSnap    = []byte("snap")
	keyHS         = []byte("hs")
	keySnapMeta   = []byte("meta")
	keySnapData   = []byte("data")
)

const (
	hsLen   = 24
	snapLen = 16 // snap/meta: index, term (LE)
	// maxEntryData tek girdi verisi üst sınırı (bozuk dosyada bellek patlamasına karşı).
	maxEntryData = 16 << 20
	// maxSnapData snapshot verisi üst sınırı (tek işlemde yazılır).
	maxSnapData = pb.MaxSnapshotData
	openTimeout = time.Second
)

// Store bbolt tabanlı storage.Store.
type Store struct{ db *bolt.DB }

var _ storage.Store = (*Store)(nil)

// Open path'teki bolt dosyasını açar (yoksa oluşturur); fsync açıktır.
// Dosya başka süreçte kilitliyse 1 sn sonra hata döner.
func Open(path string) (*Store, error) { return open(path, false) }

// OpenNoSync fsync'siz açar; yalnız testler içindir (çökme dayanıklılığı yok).
func OpenNoSync(path string) (*Store, error) { return open(path, true) }

func open(path string, noSync bool) (*Store, error) {
	db, err := bolt.Open(path, 0o600, &bolt.Options{Timeout: openTimeout, NoSync: noSync})
	if err != nil {
		return nil, fmt.Errorf("boltstore: open: %w", err)
	}
	err = db.Update(func(tx *bolt.Tx) error {
		for _, b := range [][]byte{bucketMeta, bucketEntries, bucketSnap} {
			if _, err := tx.CreateBucketIfNotExists(b); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("boltstore: init: %w", err)
	}
	return &Store{db: db}, nil
}

// Close dosyayı kapatır.
func (s *Store) Close() error { return s.db.Close() }

func idxKey(i uint64) []byte {
	var k [8]byte
	binary.BigEndian.PutUint64(k[:], i)
	return k[:]
}

// readSnapMeta snap kovasından (yoksa boş) snapshot üst verisini okur.
func readSnapMeta(sb *bolt.Bucket) (pb.SnapshotMetadata, error) {
	if sb == nil {
		return pb.SnapshotMetadata{}, nil
	}
	hasKey := func(key []byte) bool { k, _ := sb.Cursor().Seek(key); return bytes.Equal(k, key) }
	v := sb.Get(keySnapMeta)
	if v == nil {
		if hasKey(keySnapData) {
			return pb.SnapshotMetadata{}, errors.New("boltstore: snapshot data without meta")
		}
		return pb.SnapshotMetadata{}, nil
	}
	if !hasKey(keySnapData) {
		return pb.SnapshotMetadata{}, errors.New("boltstore: snapshot meta without data")
	}
	if d := sb.Get(keySnapData); len(d) > maxSnapData {
		return pb.SnapshotMetadata{}, fmt.Errorf("boltstore: snapshot data too large (%d)", len(d))
	}
	if len(v) != snapLen {
		return pb.SnapshotMetadata{}, fmt.Errorf("boltstore: corrupt snapshot meta (len %d)", len(v))
	}
	return pb.SnapshotMetadata{Index: binary.LittleEndian.Uint64(v[0:]), Term: binary.LittleEndian.Uint64(v[8:])}, nil
}

// Save tek işlemde yazar (sıra snap → hs → ents); hata durumunda önceki durum aynen kalır.
func (s *Store) Save(hs pb.HardState, snap *pb.Snapshot, ents []pb.Entry) error {
	if pb.IsEmptyHardState(hs) && len(ents) == 0 && snap == nil {
		return nil
	}
	for i, e := range ents {
		if e.Index == 0 || (i > 0 && e.Index != ents[i-1].Index+1) {
			return errors.New("boltstore: entry index gap")
		}
		if len(e.Data) > maxEntryData {
			return errors.New("boltstore: entry too large")
		}
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		meta, eb := tx.Bucket(bucketMeta), tx.Bucket(bucketEntries)
		if meta == nil || eb == nil {
			return errors.New("boltstore: missing bucket")
		}
		sb := tx.Bucket(bucketSnap)
		cur, err := readSnapMeta(sb)
		if err != nil {
			return err
		}
		last, lastTerm := cur.Index, cur.Term
		if k, v := eb.Cursor().Last(); k != nil {
			if len(k) != 8 || len(v) < 8 {
				return errors.New("boltstore: corrupt entry")
			}
			last, lastTerm = binary.BigEndian.Uint64(k), binary.LittleEndian.Uint64(v)
		}
		base, baseTerm := cur.Index, cur.Term
		install, drop := false, false
		if snap != nil {
			m := snap.Metadata
			if (m.Index == 0) != (m.Term == 0) {
				return fmt.Errorf("boltstore: snapshot index %d and term %d must be both zero or both nonzero", m.Index, m.Term)
			}
			if len(snap.Data) > maxSnapData {
				return errors.New("boltstore: snapshot too large")
			}
			switch {
			case m.Index < cur.Index:
				return fmt.Errorf("boltstore: snapshot index %d older than current %d", m.Index, cur.Index)
			case m.Index == cur.Index:
				if m.Term != cur.Term {
					return errors.New("boltstore: snapshot term mismatch at current index")
				}
				var curData []byte
				if sb != nil {
					curData = sb.Get(keySnapData)
				}
				if !bytes.Equal(snap.Data, curData) {
					return errors.New("boltstore: snapshot data differs at current index")
				}
			default:
				install, base, baseTerm = true, m.Index, m.Term
				v := eb.Get(idxKey(m.Index))
				drop = len(v) < 8 || binary.LittleEndian.Uint64(v) != m.Term
			}
		}
		keepLast := last
		if drop {
			keepLast = base
		}
		if len(ents) > 0 && (ents[0].Index < base+1 || ents[0].Index > keepLast+1) {
			return errors.New("boltstore: entry index gap")
		}
		// Sonuçta oluşacak durum Load'un kabul edeceği durum olmalı; yoksa hiçbir şey yazılmaz.
		newLast, newLastTerm := keepLast, lastTerm
		if drop {
			newLastTerm = baseTerm
		}
		if len(ents) > 0 {
			e := ents[len(ents)-1]
			newLast, newLastTerm = e.Index, e.Term
		}
		rhs := hs
		if pb.IsEmptyHardState(hs) {
			if v := meta.Get(keyHS); len(v) == hsLen {
				rhs = pb.HardState{Term: binary.LittleEndian.Uint64(v[0:]), Commit: binary.LittleEndian.Uint64(v[16:])}
			}
		}
		if rhs.Commit > newLast || rhs.Commit < base {
			return fmt.Errorf("boltstore: commit %d outside [snapshot %d, last %d]", rhs.Commit, base, newLast)
		}
		if newLast > 0 && rhs.Term < newLastTerm {
			return fmt.Errorf("boltstore: hardstate term %d below last entry term %d", rhs.Term, newLastTerm)
		}
		if install {
			if sb == nil {
				var err error
				if sb, err = tx.CreateBucketIfNotExists(bucketSnap); err != nil {
					return err
				}
			}
			var m [snapLen]byte
			binary.LittleEndian.PutUint64(m[0:], snap.Metadata.Index)
			binary.LittleEndian.PutUint64(m[8:], snap.Metadata.Term)
			if err := sb.Put(keySnapMeta, m[:]); err != nil {
				return err
			}
			if err := sb.Put(keySnapData, append([]byte{}, snap.Data...)); err != nil {
				return err
			}
			c := eb.Cursor()
			for k, _ := c.First(); k != nil && (drop || binary.BigEndian.Uint64(k) <= base); k, _ = c.First() {
				if err := c.Delete(); err != nil {
					return err
				}
			}
		}
		if len(ents) > 0 {
			c := eb.Cursor()
			for k, _ := c.Seek(idxKey(ents[0].Index)); k != nil; k, _ = c.Seek(idxKey(ents[0].Index)) {
				if err := c.Delete(); err != nil {
					return err
				}
			}
			for _, e := range ents {
				v := make([]byte, 8+len(e.Data))
				binary.LittleEndian.PutUint64(v, e.Term)
				copy(v[8:], e.Data)
				if err := eb.Put(idxKey(e.Index), v); err != nil {
					return err
				}
			}
		}
		if !pb.IsEmptyHardState(hs) {
			var b [hsLen]byte
			binary.LittleEndian.PutUint64(b[0:], hs.Term)
			binary.LittleEndian.PutUint64(b[8:], hs.Vote)
			binary.LittleEndian.PutUint64(b[16:], hs.Commit)
			return meta.Put(keyHS, b[:])
		}
		return nil
	})
}

// Load durumu okur ve doğrular: indeksler 1'den ardışık, anahtar=indeks, term
// azalmaz, Commit <= son indeks, uzunluklar sağlam. Aksi halde hata (panic yok).
func (s *Store) Load() (storage.State, error) {
	var hs pb.HardState
	var ents []pb.Entry
	var snap pb.Snapshot
	err := s.db.View(func(tx *bolt.Tx) error {
		meta, eb := tx.Bucket(bucketMeta), tx.Bucket(bucketEntries)
		if meta == nil || eb == nil {
			return errors.New("boltstore: missing bucket")
		}
		if v := meta.Get(keyHS); v != nil {
			if len(v) != hsLen {
				return fmt.Errorf("boltstore: corrupt hardstate (len %d)", len(v))
			}
			hs = pb.HardState{
				Term:   binary.LittleEndian.Uint64(v[0:]),
				Vote:   binary.LittleEndian.Uint64(v[8:]),
				Commit: binary.LittleEndian.Uint64(v[16:]),
			}
		}
		sb := tx.Bucket(bucketSnap) // H4 dosyasında yok: boş snapshot
		m, err := readSnapMeta(sb)
		if err != nil {
			return err
		}
		snap.Metadata = m
		if sb != nil {
			snap.Data = bytes.Clone(sb.Get(keySnapData))
		}
		want, prevTerm := m.Index+1, m.Term
		return eb.ForEach(func(k, v []byte) error {
			if len(k) != 8 || binary.BigEndian.Uint64(k) != want {
				return fmt.Errorf("boltstore: corrupt entry key at index %d", want)
			}
			if len(v) < 8 || len(v)-8 > maxEntryData {
				return fmt.Errorf("boltstore: corrupt entry value at index %d", want)
			}
			term := binary.LittleEndian.Uint64(v)
			if term < prevTerm {
				return fmt.Errorf("boltstore: term decreases at index %d", want)
			}
			prevTerm = term
			ents = append(ents, pb.Entry{Term: term, Index: want, Data: bytes.Clone(v[8:])})
			want++
			return nil
		})
	})
	if err != nil {
		return storage.State{}, err
	}
	last, lastTerm := snap.Metadata.Index+uint64(len(ents)), snap.Metadata.Term
	if n := len(ents); n > 0 {
		lastTerm = ents[n-1].Term
	}
	if hs.Commit > last || hs.Commit < snap.Metadata.Index {
		return storage.State{}, fmt.Errorf("boltstore: commit %d outside [snapshot %d, last %d]", hs.Commit, snap.Metadata.Index, last)
	}
	if last > 0 && hs.Term < lastTerm {
		return storage.State{}, fmt.Errorf("boltstore: hardstate term %d below last entry term %d", hs.Term, lastTerm)
	}
	return storage.State{HardState: hs, Snapshot: snap, Entries: ents}, nil
}
