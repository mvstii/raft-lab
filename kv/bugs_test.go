package kv

import "testing"

func TestBugNoDedupOnOff(t *testing.T) {
	retry := func(s *Store) (Result, string) {
		s.Apply(1, enc(t, OpAppend, 1, 1, "k", "a;"))
		r := s.Apply(2, enc(t, OpAppend, 1, 1, "k", "a;")) // yeniden deneme
		g := s.Apply(3, enc(t, OpGet, 2, 1, "k", ""))
		return r, string(g.Value)
	}
	// kapalı (sıfır = doğru): tek uygulama
	r, v := retry(New())
	if !r.Dup || v != "a;" {
		t.Fatalf("off: dup=%v value=%q, want Dup and single apply", r.Dup, v)
	}
	r, v = retry(NewWithBugs(0))
	if !r.Dup || v != "a;" {
		t.Fatalf("zero mask: dup=%v value=%q", r.Dup, v)
	}
	// açık: iki kez uygulanır
	r, v = retry(NewWithBugs(BugNoDedup))
	if r.Dup || v != "a;a;" {
		t.Fatalf("on: dup=%v value=%q, want double apply", r.Dup, v)
	}
}

func TestBugNamesTable(t *testing.T) {
	var seen Bugs
	for _, e := range BugNames {
		if e.Name == "" || e.Bug == 0 || seen&e.Bug != 0 {
			t.Fatalf("bad entry %+v", e)
		}
		seen |= e.Bug
	}
	if seen != AllBugs {
		t.Fatalf("AllBugs %b != %b", AllBugs, seen)
	}
	if b, ok := BugByName("kv-local-read"); !ok || b != BugLocalRead {
		t.Fatal("kv-local-read missing")
	}
	if _, ok := BugByName("nope"); ok {
		t.Fatal("unknown name accepted")
	}
	if len(BugNames) == 0 || BugNames[0].Name != "kv-no-dedup" || BugNames[0].Bug != BugNoDedup {
		t.Fatal("kv-no-dedup missing")
	}
}
