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

// RunSnapshot K26 snapshot kurallarını sınar (Run ile aynı newStore sözleşmesi).
func RunSnapshot(t *testing.T, newStore func(t *testing.T) (open func() storage.Store)) {
	t.Helper()
	sn := func(i, term uint64, d string) *pb.Snapshot {
		return &pb.Snapshot{Metadata: pb.SnapshotMetadata{Index: i, Term: term}, Data: []byte(d)}
	}
	// seeded: 1..5 term 1, hs{Term:1, Commit:2}.
	seeded := func(t *testing.T) storage.Store {
		s := newStore(t)()
		mustSave(t, s, pb.HardState{Term: 1, Commit: 2}, mk(1, 1, "a", "b", "c", "d", "e"))
		return s
	}
	wantState := func(t *testing.T, s storage.Store, hs pb.HardState, si, st uint64, sd string, ents []pb.Entry) {
		t.Helper()
		got, err := s.Load()
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if got.HardState != hs || got.Snapshot.Metadata != (pb.SnapshotMetadata{Index: si, Term: st}) || string(got.Snapshot.Data) != sd {
			t.Fatalf("state = hs %+v snap %+v %q, want hs %+v snap {%d %d} %q", got.HardState, got.Snapshot.Metadata, got.Snapshot.Data, hs, si, st, sd)
		}
		wantEnts(t, got.Entries, ents)
	}
	t.Run("SnapMatchingPrefixKeepsSuffix", func(t *testing.T) {
		s := seeded(t)
		defer s.Close()
		if err := s.Save(pb.HardState{Term: 1, Commit: 3}, sn(3, 1, "S3"), nil); err != nil {
			t.Fatal(err)
		}
		wantState(t, s, pb.HardState{Term: 1, Commit: 3}, 3, 1, "S3", mk(4, 1, "d", "e"))
	})
	t.Run("SnapMismatchedPrefixDropsAll", func(t *testing.T) {
		s := seeded(t)
		defer s.Close()
		if err := s.Save(pb.HardState{Term: 2, Commit: 3}, sn(3, 2, "S3"), nil); err != nil {
			t.Fatal(err)
		}
		wantState(t, s, pb.HardState{Term: 2, Commit: 3}, 3, 2, "S3", nil)
		mustSave(t, s, pb.HardState{}, mk(4, 2, "x")) // zincir snap'ten sürer
		wantState(t, s, pb.HardState{Term: 2, Commit: 3}, 3, 2, "S3", mk(4, 2, "x"))
	})
	t.Run("SnapBeyondLastDropsAll", func(t *testing.T) {
		s := seeded(t)
		defer s.Close()
		if err := s.Save(pb.HardState{Term: 1, Commit: 7}, sn(7, 1, "S7"), nil); err != nil {
			t.Fatal(err)
		}
		wantState(t, s, pb.HardState{Term: 1, Commit: 7}, 7, 1, "S7", nil)
	})
	t.Run("OldSnapRejected", func(t *testing.T) {
		s := seeded(t)
		defer s.Close()
		if err := s.Save(pb.HardState{Term: 1, Commit: 3}, sn(3, 1, "S3"), nil); err != nil {
			t.Fatal(err)
		}
		before, _ := s.Load()
		if err := s.Save(pb.HardState{}, sn(2, 1, "S2"), nil); err == nil {
			t.Fatal("older snapshot accepted")
		}
		after, err := s.Load()
		if err != nil || after.HardState != before.HardState || after.Snapshot.Metadata != before.Snapshot.Metadata || len(after.Entries) != len(before.Entries) {
			t.Fatalf("state changed: %+v -> %+v %v", before, after, err)
		}
	})
	t.Run("EqualSnapNoop", func(t *testing.T) {
		s := seeded(t)
		defer s.Close()
		if err := s.Save(pb.HardState{Term: 1, Commit: 3}, sn(3, 1, "S3"), nil); err != nil {
			t.Fatal(err)
		}
		if err := s.Save(pb.HardState{}, sn(3, 1, "S3"), nil); err != nil {
			t.Fatalf("equal snapshot: %v", err)
		}
		wantState(t, s, pb.HardState{Term: 1, Commit: 3}, 3, 1, "S3", mk(4, 1, "d", "e"))
	})
	t.Run("SameIndexDifferentRejected", func(t *testing.T) {
		s := seeded(t)
		defer s.Close()
		if err := s.Save(pb.HardState{Term: 1, Commit: 3}, sn(3, 1, "S3"), nil); err != nil {
			t.Fatal(err)
		}
		if err := s.Save(pb.HardState{}, sn(3, 1, "OTHER"), nil); err == nil {
			t.Fatal("same index, different data accepted")
		}
		if err := s.Save(pb.HardState{}, sn(3, 2, "S3"), nil); err == nil {
			t.Fatal("same index, different term accepted")
		}
		wantState(t, s, pb.HardState{Term: 1, Commit: 3}, 3, 1, "S3", mk(4, 1, "d", "e"))
	})
	t.Run("HalfZeroSnapRejected", func(t *testing.T) {
		for _, c := range []*pb.Snapshot{sn(0, 1, "x"), sn(3, 0, "x")} {
			s := seeded(t)
			if err := s.Save(pb.HardState{Term: 1, Commit: 3}, c, nil); err == nil {
				t.Fatalf("snapshot %+v accepted", c.Metadata)
			}
			wantState(t, s, pb.HardState{Term: 1, Commit: 2}, 0, 0, "", mk(1, 1, "a", "b", "c", "d", "e"))
			s.Close()
		}
	})
	t.Run("OversizeSnapRejected", func(t *testing.T) {
		s := seeded(t)
		defer s.Close()
		if err := s.Save(pb.HardState{Term: 1, Commit: 3}, sn(3, 1, string(make([]byte, pb.MaxSnapshotData+1))), nil); err == nil {
			t.Fatal("oversize snapshot accepted")
		}
		wantState(t, s, pb.HardState{Term: 1, Commit: 2}, 0, 0, "", mk(1, 1, "a", "b", "c", "d", "e"))
	})
	t.Run("CommitBelowSnapRejected", func(t *testing.T) {
		s := seeded(t)
		defer s.Close()
		// mevcut Commit(2) < snap.Index(4): sonuç geçersiz, durum değişmez.
		if err := s.Save(pb.HardState{}, sn(4, 1, "S4"), nil); err == nil {
			t.Fatal("commit below snapshot accepted")
		}
		wantState(t, s, pb.HardState{Term: 1, Commit: 2}, 0, 0, "", mk(1, 1, "a", "b", "c", "d", "e"))
	})
	t.Run("SnapPlusEntsOneCall", func(t *testing.T) {
		s := seeded(t)
		defer s.Close()
		if err := s.Save(pb.HardState{Term: 2, Vote: 1, Commit: 5}, sn(3, 1, "S3"), mk(5, 2, "E")); err != nil {
			t.Fatal(err)
		}
		wantState(t, s, pb.HardState{Term: 2, Vote: 1, Commit: 5}, 3, 1, "S3", append(mk(4, 1, "d"), mk(5, 2, "E")...))
	})
	t.Run("EntsGapRelativeToSnap", func(t *testing.T) {
		s := seeded(t)
		defer s.Close()
		if err := s.Save(pb.HardState{Term: 1, Commit: 3}, sn(3, 1, "S3"), nil); err != nil {
			t.Fatal(err)
		}
		if err := s.Save(pb.HardState{}, nil, mk(3, 1, "x")); err == nil {
			t.Fatal("ents at snap.Index accepted")
		}
		if err := s.Save(pb.HardState{}, nil, mk(7, 1, "x")); err == nil {
			t.Fatal("gap after last accepted")
		}
		// aynı çağrıda: snap sonrası ents[0] ≤ snap.Index
		if err := s.Save(pb.HardState{Term: 1, Commit: 4}, sn(4, 1, "S4"), mk(4, 1, "x")); err == nil {
			t.Fatal("ents[0] <= snap.Index accepted")
		}
		wantState(t, s, pb.HardState{Term: 1, Commit: 3}, 3, 1, "S3", mk(4, 1, "d", "e"))
		mustSave(t, s, pb.HardState{Term: 2, Commit: 3}, mk(4, 2, "Y")) // snap sonrası ilk indeks geçerli, sonek kesilir
		wantState(t, s, pb.HardState{Term: 2, Commit: 3}, 3, 1, "S3", mk(4, 2, "Y"))
	})
	t.Run("SnapReopen", func(t *testing.T) {
		open := newStore(t)
		s := open()
		mustSave(t, s, pb.HardState{Term: 1, Commit: 2}, mk(1, 1, "a", "b", "c"))
		if err := s.Save(pb.HardState{}, sn(2, 1, "S2"), nil); err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		s = open()
		defer s.Close()
		wantState(t, s, pb.HardState{Term: 1, Commit: 2}, 2, 1, "S2", mk(3, 1, "c"))
	})
}
