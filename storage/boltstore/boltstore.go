// Package boltstore storage.Store'u bbolt üzerinde gerçekler.
//
// Düzen: kova "meta" (anahtar "hs" = Term,Vote,Commit 3x8 bayt LE) ve kova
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
	keyHS         = []byte("hs")
)

const (
	hsLen = 24
	// maxEntryData tek girdi verisi üst sınırı (bozuk dosyada bellek patlamasına karşı).
	maxEntryData = 16 << 20
	openTimeout  = time.Second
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
		for _, b := range [][]byte{bucketMeta, bucketEntries} {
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

// Save tek işlemde yazar; hata durumunda önceki durum aynen kalır.
func (s *Store) Save(hs pb.HardState, snap *pb.Snapshot, ents []pb.Entry) error {
	if snap != nil {
		return errors.New("boltstore: snapshot not supported yet")
	}
	if pb.IsEmptyHardState(hs) && len(ents) == 0 {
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
		var last, lastTerm uint64
		if k, v := eb.Cursor().Last(); k != nil {
			if len(k) != 8 || len(v) < 8 {
				return errors.New("boltstore: corrupt entry")
			}
			last, lastTerm = binary.BigEndian.Uint64(k), binary.LittleEndian.Uint64(v)
		}
		if len(ents) > 0 && ents[0].Index > last+1 {
			return errors.New("boltstore: entry index gap")
		}
		// Sonuçta oluşacak durum Load'un kabul edeceği durum olmalı; yoksa hiçbir şey yazılmaz.
		newLast, newLastTerm := last, lastTerm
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
		if rhs.Commit > newLast {
			return fmt.Errorf("boltstore: commit %d beyond last index %d", rhs.Commit, newLast)
		}
		if newLast > 0 && rhs.Term < newLastTerm {
			return fmt.Errorf("boltstore: hardstate term %d below last entry term %d", rhs.Term, newLastTerm)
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
		var want, prevTerm uint64 = 1, 0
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
	if hs.Commit > uint64(len(ents)) {
		return storage.State{}, fmt.Errorf("boltstore: commit %d beyond last index %d", hs.Commit, len(ents))
	}
	if n := len(ents); n > 0 && hs.Term < ents[n-1].Term {
		return storage.State{}, fmt.Errorf("boltstore: hardstate term %d below last entry term %d", hs.Term, ents[n-1].Term)
	}
	return storage.State{HardState: hs, Entries: ents}, nil
}
