package boltstore

import (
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
	storagetest.Run(t, func(t *testing.T) func() storage.Store {
		path := filepath.Join(t.TempDir(), "raft.db")
		return func() storage.Store { return openAt(t, path) }
	})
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
