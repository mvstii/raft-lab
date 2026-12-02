package boltstore

import (
	"encoding/binary"
	"path/filepath"
	"testing"

	bolt "go.etcd.io/bbolt"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
	"github.com/mvstii/raft-lab/storage"
	"github.com/mvstii/raft-lab/storage/storagetest"
)

func openAt(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestConformance(t *testing.T) {
	mk := func(t *testing.T) func() storage.Store {
		path := filepath.Join(t.TempDir(), "raft.db")
		return func() storage.Store { return openAt(t, path) }
	}
	storagetest.Run(t, mk)
	storagetest.RunSnapshot(t, mk)
}

func ents(from, term uint64, data ...string) []pb.Entry {
	var out []pb.Entry
	for i, d := range data {
		out = append(out, pb.Entry{Term: term, Index: from + uint64(i), Data: []byte(d)})
	}
	return out
}

func TestReopenAfterClose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "raft.db")
	s := openAt(t, path)
	hs := pb.HardState{Term: 3, Vote: 2, Commit: 2}
	if err := s.Save(hs, nil, ents(1, 3, "a", "b")); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openAt(t, path)
	defer s.Close()
	st, err := s.Load()
	gh, ge := st.HardState, st.Entries
	if err != nil || gh != hs || len(ge) != 2 || string(ge[1].Data) != "b" {
		t.Fatalf("Load = %+v %+v %v", gh, ge, err)
	}
}

func TestTruncateConflictingSuffix(t *testing.T) {
	s := openAt(t, filepath.Join(t.TempDir(), "raft.db"))
	defer s.Close()
	if err := s.Save(pb.HardState{Term: 1}, nil, ents(1, 1, "a", "b", "c", "d", "e")); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(pb.HardState{Term: 2}, nil, ents(3, 2, "X")); err != nil {
		t.Fatal(err)
	}
	st, err := s.Load()
	ge := st.Entries
	if err != nil || len(ge) != 3 || ge[2].Term != 2 || string(ge[2].Data) != "X" {
		t.Fatalf("Load = %+v %v", ge, err)
	}
}

func TestCorruptValueRejected(t *testing.T) {
	cases := map[string]func(tx *bolt.Tx) error{
		"short entry value": func(tx *bolt.Tx) error { return tx.Bucket(bucketEntries).Put(idxKey(1), []byte{1, 2}) },
		"bad entry key":     func(tx *bolt.Tx) error { return tx.Bucket(bucketEntries).Put([]byte{1}, make([]byte, 8)) },
		"index gap":         func(tx *bolt.Tx) error { return tx.Bucket(bucketEntries).Put(idxKey(3), make([]byte, 8)) },
		"bad hs length":     func(tx *bolt.Tx) error { return tx.Bucket(bucketMeta).Put(keyHS, []byte{1}) },
		"commit beyond last": func(tx *bolt.Tx) error {
			var b [hsLen]byte
			b[16] = 9
			return tx.Bucket(bucketMeta).Put(keyHS, b[:])
		},
		"term decreases": func(tx *bolt.Tx) error {
			v := make([]byte, 8)
			v[0] = 1
			return tx.Bucket(bucketEntries).Put(idxKey(2), v) // idx1 term 5 -> idx2 term 1
		},
		"missing bucket": func(tx *bolt.Tx) error { return tx.DeleteBucket(bucketEntries) },
	}
	for name, corrupt := range cases {
		t.Run(name, func(t *testing.T) {
			s := openAt(t, filepath.Join(t.TempDir(), "raft.db"))
			defer s.Close()
			if err := s.Save(pb.HardState{Term: 5}, nil, ents(1, 5, "a")); err != nil {
				t.Fatal(err)
			}
			if err := s.db.Update(corrupt); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Load(); err == nil {
				t.Fatal("corrupt data accepted")
			}
		})
	}
}

func TestOpenLockedFileTimesOut(t *testing.T) {
	path := filepath.Join(t.TempDir(), "raft.db")
	s := openAt(t, path)
	defer s.Close()
	if s2, err := Open(path); err == nil {
		s2.Close()
		t.Fatal("second open of locked file succeeded")
	}
}

func TestSaveAtomicOnError(t *testing.T) {
	s := openAt(t, filepath.Join(t.TempDir(), "raft.db"))
	defer s.Close()
	hs := pb.HardState{Term: 1, Vote: 1}
	if err := s.Save(hs, nil, ents(1, 1, "a", "b")); err != nil {
		t.Fatal(err)
	}
	// Geçerli ilk girdi + boşluklu ikinci: hs değişmemeli, sonek silinmemeli.
	bad := []pb.Entry{{Term: 2, Index: 2, Data: []byte("Z")}, {Term: 2, Index: 5}}
	if err := s.Save(pb.HardState{Term: 9}, nil, bad); err == nil {
		t.Fatal("bad save accepted")
	}
	if err := s.Save(pb.HardState{Term: 9}, nil, ents(4, 2, "g")); err == nil {
		t.Fatal("gap save accepted")
	}
	st, err := s.Load()
	gh, ge := st.HardState, st.Entries
	if err != nil || gh != hs || len(ge) != 2 || ge[1].Term != 1 || string(ge[1].Data) != "b" {
		t.Fatalf("state changed: %+v %+v %v", gh, ge, err)
	}
}

func snapPut(meta, data []byte) func(tx *bolt.Tx) error {
	return func(tx *bolt.Tx) error {
		b := tx.Bucket(bucketSnap)
		if err := b.Put(keySnapMeta, meta); err != nil {
			return err
		}
		return b.Put(keySnapData, data)
	}
}

func snapMeta(index, term uint64) []byte {
	b := make([]byte, 16)
	binary.LittleEndian.PutUint64(b[0:], index)
	binary.LittleEndian.PutUint64(b[8:], term)
	return b
}

func TestSnapSaveAtomicOnError(t *testing.T) {
	s := openAt(t, filepath.Join(t.TempDir(), "raft.db"))
	defer s.Close()
	hs := pb.HardState{Term: 1, Commit: 2}
	if err := s.Save(hs, nil, ents(1, 1, "a", "b", "c")); err != nil {
		t.Fatal(err)
	}
	snap := &pb.Snapshot{Metadata: pb.SnapshotMetadata{Index: 2, Term: 1}, Data: []byte("S2")}
	// snap geçerli ama hs.Commit son indeksi aşıyor: snap da yazılmamalı, girdiler silinmemeli.
	if err := s.Save(pb.HardState{Term: 1, Commit: 9}, snap, nil); err == nil {
		t.Fatal("bad save accepted")
	}
	// snap geçerli ama ents boşluklu.
	if err := s.Save(pb.HardState{Term: 1, Commit: 2}, snap, ents(9, 1, "x")); err == nil {
		t.Fatal("gap save accepted")
	}
	st, err := s.Load()
	if err != nil || st.HardState != hs || st.Snapshot.Metadata != (pb.SnapshotMetadata{}) || len(st.Snapshot.Data) != 0 || len(st.Entries) != 3 {
		t.Fatalf("state changed: %+v %v", st, err)
	}
}

func TestLoadH4FileNoSnapBucket(t *testing.T) {
	path := filepath.Join(t.TempDir(), "raft.db")
	// H4 dosyası: yalnız meta + entries kovaları.
	db, err := bolt.Open(path, 0o600, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = db.Update(func(tx *bolt.Tx) error {
		m, err := tx.CreateBucket(bucketMeta)
		if err != nil {
			return err
		}
		e, err := tx.CreateBucket(bucketEntries)
		if err != nil {
			return err
		}
		var b [hsLen]byte
		b[0], b[16] = 1, 1
		if err := m.Put(keyHS, b[:]); err != nil {
			return err
		}
		v := make([]byte, 9)
		v[0], v[8] = 1, 'a'
		return e.Put(idxKey(1), v)
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s := openAt(t, path)
	defer s.Close()
	st, err := s.Load()
	if err != nil || st.HardState != (pb.HardState{Term: 1, Commit: 1}) || st.Snapshot.Metadata != (pb.SnapshotMetadata{}) || len(st.Entries) != 1 {
		t.Fatalf("Load = %+v %v", st, err)
	}
	// snap kovası sonradan silinse de (eski dosya) Load boş snapshot ile çalışır.
	if err := s.db.Update(func(tx *bolt.Tx) error { return tx.DeleteBucket(bucketSnap) }); err != nil {
		t.Fatal(err)
	}
	if st, err = s.Load(); err != nil || len(st.Entries) != 1 {
		t.Fatalf("Load without snap bucket = %+v %v", st, err)
	}
	// ve yazma yine çalışır (kova yeniden oluşur).
	snap := &pb.Snapshot{Metadata: pb.SnapshotMetadata{Index: 1, Term: 1}, Data: []byte("S")}
	if err := s.Save(pb.HardState{}, snap, nil); err != nil {
		t.Fatalf("Save snap on H4 file: %v", err)
	}
}

func TestCorruptSnapMetaRejected(t *testing.T) {
	cases := map[string]func(tx *bolt.Tx) error{
		"short snap meta": snapPut([]byte{1, 2}, nil),
		"meta without data": func(tx *bolt.Tx) error {
			return tx.Bucket(bucketSnap).Put(keySnapMeta, snapMeta(0, 0))
		},
		"data too large":       snapPut(snapMeta(0, 0), make([]byte, pb.MaxSnapshotData+1)),
		"first key not snap+1": snapPut(snapMeta(2, 5), nil), // girdiler 1,2 duruyor; 3 beklenir
		"first entry term low": snapPut(snapMeta(0, 9), nil), // ilk girdi term 5 < 9
		"commit below snap": func(tx *bolt.Tx) error {
			eb := tx.Bucket(bucketEntries)
			for _, i := range []uint64{1, 2} {
				if err := eb.Delete(idxKey(i)); err != nil {
					return err
				}
			}
			v := make([]byte, 8)
			v[0] = 5
			if err := eb.Put(idxKey(3), v); err != nil {
				return err
			}
			var b [hsLen]byte
			b[0], b[16] = 5, 1 // Commit 1 < snap.Index 2
			if err := tx.Bucket(bucketMeta).Put(keyHS, b[:]); err != nil {
				return err
			}
			return snapPut(snapMeta(2, 5), nil)(tx)
		},
	}
	for name, corrupt := range cases {
		t.Run(name, func(t *testing.T) {
			s := openAt(t, filepath.Join(t.TempDir(), "raft.db"))
			defer s.Close()
			if err := s.Save(pb.HardState{Term: 5, Commit: 2}, nil, ents(1, 5, "a", "b")); err != nil {
				t.Fatal(err)
			}
			if err := s.db.Update(corrupt); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Load(); err == nil {
				t.Fatal("corrupt snap state accepted")
			}
		})
	}
}

func TestSnapCloseReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "raft.db")
	s := openAt(t, path)
	if err := s.Save(pb.HardState{Term: 2, Commit: 2}, nil, ents(1, 2, "a", "b", "c")); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(pb.HardState{}, &pb.Snapshot{Metadata: pb.SnapshotMetadata{Index: 2, Term: 2}, Data: []byte("S2")}, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openAt(t, path)
	defer s.Close()
	st, err := s.Load()
	if err != nil || st.Snapshot.Metadata.Index != 2 || string(st.Snapshot.Data) != "S2" || len(st.Entries) != 1 || st.Entries[0].Index != 3 {
		t.Fatalf("reopen = %+v %v", st, err)
	}
}
