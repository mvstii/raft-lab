// Package storagetest storage.Store gerçeklemeleri için ortak uyum testleridir.
package storagetest

import (
	"bytes"
	"testing"

	pb "github.com/mvstii/raft-lab/raft/raftpb"
	"github.com/mvstii/raft-lab/storage"
)

// Run uyum testlerini çalıştırır. newStore her alt test için YENİ boş bir kalıcı
// depo kurar ve open döndürür; open her çağrıda aynı kalıcı depoyu (kapatılıp
// yeniden açılmış gibi) verir. Testler depoyu kendileri Close eder.
func Run(t *testing.T, newStore func(t *testing.T) (open func() storage.Store)) {
	t.Helper()
	t.Run("EmptyLoad", func(t *testing.T) {
		s := newStore(t)()
		defer s.Close()
		st, err := s.Load()
		if err != nil || !pb.IsEmptyHardState(st.HardState) || len(st.Entries) != 0 || st.Snapshot.Metadata != (pb.SnapshotMetadata{}) {
			t.Fatalf("Load = %+v %v", st, err)
		}
	})
	t.Run("SaveLoad", func(t *testing.T) {
		s := newStore(t)()
		defer s.Close()
		hs := pb.HardState{Term: 2, Vote: 1, Commit: 1}
		mustSave(t, s, hs, mk(1, 1, "a", "b"))
		mustSave(t, s, pb.HardState{}, mk(3, 2, "c"))
		st, err := s.Load()
		gh, ge := st.HardState, st.Entries
		if err != nil || gh != hs {
			t.Fatalf("Load hs = %+v %v", gh, err)
		}
		wantEnts(t, ge, []pb.Entry{{Term: 1, Index: 1, Data: []byte("a")}, {Term: 1, Index: 2, Data: []byte("b")}, {Term: 2, Index: 3, Data: []byte("c")}})
	})
	t.Run("EmptyHardStateKept", func(t *testing.T) {
		s := newStore(t)()
		defer s.Close()
		hs := pb.HardState{Term: 3, Vote: 2}
		mustSave(t, s, hs, nil)
		mustSave(t, s, pb.HardState{}, mk(1, 3, "x"))
		mustSave(t, s, pb.HardState{}, nil)
		st, err := s.Load()
		gh := st.HardState
		if err != nil || gh != hs {
			t.Fatalf("hs = %+v %v, want %+v", gh, err, hs)
		}
	})
	t.Run("TruncateSuffix", func(t *testing.T) {
		s := newStore(t)()
		defer s.Close()
		mustSave(t, s, pb.HardState{Term: 2}, mk(1, 1, "a", "b", "c", "d"))
		mustSave(t, s, pb.HardState{}, mk(3, 2, "C"))
		st, err := s.Load()
		ge := st.Entries
		if err != nil {
			t.Fatal(err)
		}
		wantEnts(t, ge, []pb.Entry{{Term: 1, Index: 1, Data: []byte("a")}, {Term: 1, Index: 2, Data: []byte("b")}, {Term: 2, Index: 3, Data: []byte("C")}})
		mustSave(t, s, pb.HardState{Term: 5}, mk(1, 5, "z")) // tüm log yerine
		st, err = s.Load()
		ge = st.Entries
		if err != nil {
			t.Fatal(err)
		}
		wantEnts(t, ge, []pb.Entry{{Term: 5, Index: 1, Data: []byte("z")}})
	})
	t.Run("GapRejected", func(t *testing.T) {
		s := newStore(t)()
		defer s.Close()
		mustSave(t, s, pb.HardState{Term: 1}, mk(1, 1, "a"))
		if err := s.Save(pb.HardState{Term: 9}, nil, mk(3, 1, "x")); err == nil {
			t.Fatal("gap accepted")
		}
		if err := s.Save(pb.HardState{}, nil, []pb.Entry{{Term: 1, Index: 0}}); err == nil {
			t.Fatal("index 0 accepted")
		}
		st, err := s.Load()
		gh, ge := st.HardState, st.Entries
		if err != nil || gh.Term != 1 {
			t.Fatalf("state changed: %+v %v", gh, err)
		}
		wantEnts(t, ge, []pb.Entry{{Term: 1, Index: 1, Data: []byte("a")}})
	})
	t.Run("InvalidStateRejected", func(t *testing.T) {
		s := newStore(t)()
		defer s.Close()
		mustSave(t, s, pb.HardState{Term: 2, Vote: 1, Commit: 1}, mk(1, 2, "a"))
		bad := map[string]struct {
			hs   pb.HardState
			ents []pb.Entry
		}{
			"commit>last (with entries)": {pb.HardState{Term: 2, Commit: 3}, mk(2, 2, "b")},
			"commit>last (hs only)":      {pb.HardState{Term: 2, Commit: 2}, nil},
			"term<last entry (new hs)":   {pb.HardState{Term: 1, Commit: 1}, mk(2, 2, "b")},
			"term<last entry (old hs)":   {pb.HardState{}, mk(2, 3, "b")},
			"term<last entry (hs only)":  {pb.HardState{Term: 1}, nil},
		}
		for name, c := range bad {
			if err := s.Save(c.hs, nil, c.ents); err == nil {
				t.Fatalf("%s: accepted", name)
			}
		}
		st, err := s.Load()
		gh, ge := st.HardState, st.Entries
		if err != nil || gh != (pb.HardState{Term: 2, Vote: 1, Commit: 1}) {
			t.Fatalf("state changed: %+v %v", gh, err)
		}
		wantEnts(t, ge, []pb.Entry{{Term: 2, Index: 1, Data: []byte("a")}})
	})
	t.Run("NoopSave", func(t *testing.T) {
		s := newStore(t)()
		defer s.Close()
		if err := s.Save(pb.HardState{}, nil, nil); err != nil {
			t.Fatal(err)
		}
		st, err := s.Load()
		if err != nil || !pb.IsEmptyHardState(st.HardState) || len(st.Entries) != 0 {
			t.Fatalf("Load = %+v %v", st, err)
		}
	})
	t.Run("CloseReopen", func(t *testing.T) {
		open := newStore(t)
		s := open()
		hs := pb.HardState{Term: 4, Vote: 3, Commit: 2}
		mustSave(t, s, hs, mk(1, 4, "a", "b"))
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		s = open()
		defer s.Close()
		st, err := s.Load()
		gh, ge := st.HardState, st.Entries
		if err != nil || gh != hs {
			t.Fatalf("reopen hs = %+v %v", gh, err)
		}
		wantEnts(t, ge, []pb.Entry{{Term: 4, Index: 1, Data: []byte("a")}, {Term: 4, Index: 2, Data: []byte("b")}})
	})
}

func mk(from, term uint64, data ...string) []pb.Entry {
	var out []pb.Entry
	for i, d := range data {
		out = append(out, pb.Entry{Term: term, Index: from + uint64(i), Data: []byte(d)})
	}
	return out
}

func mustSave(t *testing.T, s storage.Store, hs pb.HardState, e []pb.Entry) {
	t.Helper()
	if err := s.Save(hs, nil, e); err != nil {
		t.Fatalf("Save: %v", err)
	}
}

func wantEnts(t *testing.T, got, want []pb.Entry) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("entries = %+v, want %+v", got, want)
	}
	for i := range got {
		if got[i].Term != want[i].Term || got[i].Index != want[i].Index || !bytes.Equal(got[i].Data, want[i].Data) {
			t.Fatalf("entry %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
