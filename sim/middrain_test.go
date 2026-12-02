package sim

import (
	"bytes"
	"strings"
	"testing"
)

func TestMidDrainDeterministic(t *testing.T) {
	t.Parallel()
	mids := 0
	var all strings.Builder
	for seed := uint64(1); seed <= 5; seed++ {
		var a, b bytes.Buffer
		ra, err := Run(PersistCrashConfig(seed), &a)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		rb, err := Run(PersistCrashConfig(seed), &b)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		if ra.Hash != rb.Hash {
			t.Fatalf("seed %d: hash differs between runs", seed)
		}
		mids += strings.Count(a.String(), "mid=")
		all.WriteString(a.String())
	}
	if mids == 0 {
		t.Fatal("no mid-drain kill observed in 5 seeds")
	}
	for _, k := range []string{"mid=save", "mid=send", "mid=sendk="} {
		if !strings.Contains(all.String(), k) {
			t.Fatalf("kill kind %q never observed across seeds", k)
		}
	}
}

// MidDrainPermille=0 → drainRng'den hiç çekim yok ve iz Figure8Config ile aynı.
func TestMidDrainOffNoDraws(t *testing.T) {
	t.Parallel()
	for seed := uint64(1); seed <= 3; seed++ {
		c := PersistCrashConfig(seed)
		c.Faults.MidDrainPermille = 0
		s, _ := newTestSim(t, c)
		if err := s.RunUntil(c.DurationMs); err != nil {
			t.Fatal(err)
		}
		if got, want := s.drainRng.Uint64(), newStream(seed, drainStream).Uint64(); got != want {
			t.Fatalf("seed %d: drainRng was drawn from", seed)
		}
		r1, err := Run(c, nil)
		if err != nil {
			t.Fatal(err)
		}
		r2, err := Run(Figure8Config(seed), nil)
		if err != nil {
			t.Fatal(err)
		}
		if r1.Hash != r2.Hash {
			t.Fatalf("seed %d: hash differs from Figure8Config with permille=0", seed)
		}
	}
}

func TestMidDrainBeforeSaveNothingPersisted(t *testing.T) {
	t.Parallel()
	s, buf := newTestSim(t, noCrash(1))
	if err := s.RunUntil(2000); err != nil {
		t.Fatal(err)
	}
	const id = 2
	hs, n := s.disks[id-1].hs, len(s.disks[id-1].entries)
	s.armed[id-1] = armState{on: true, point: 0, down: 300, gen: s.gen[id-1]}
	s.push(event{at: s.now + armWindowMs, kind: evArmKill, node: id, gen: s.gen[id-1]})
	for end := s.now + 2*armWindowMs; s.now < end && s.nodes[id-1] != nil; {
		if err := s.RunUntil(s.now + 1); err != nil {
			t.Fatal(err)
		}
	}
	if s.nodes[id-1] != nil {
		t.Fatal("armed node did not die")
	}
	if _, err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "mid=save") {
		t.Fatal("kill without mid=save note (armed point did not fire)")
	}
	if s.disks[id-1].hs != hs || len(s.disks[id-1].entries) != n {
		t.Fatalf("disk changed by a point-0 mid-drain kill: hs %+v -> %+v, entries %d -> %d", hs, s.disks[id-1].hs, n, len(s.disks[id-1].entries))
	}
}

// Silahlı düğümler kapalı sayılır: aynı anda kapalı+silahlı sayısı MaxDown'u aşmaz.
func TestMidDrainMaxDownRespected(t *testing.T) {
	t.Parallel()
	for seed := uint64(1); seed <= 10; seed++ {
		c := PersistCrashConfig(seed)
		s, _ := newTestSim(t, c)
		for ms := int64(1); ms <= c.DurationMs; ms++ {
			if err := s.RunUntil(ms); err != nil {
				t.Fatalf("seed %d: %v", seed, err)
			}
			down := 0
			for i := range s.nodes {
				if s.nodes[i] == nil || s.armed[i].on {
					down++
				}
			}
			if down > c.Faults.MaxDown {
				t.Fatalf("seed %d t=%d: %d down/armed > MaxDown %d", seed, ms, down, c.Faults.MaxDown)
			}
		}
	}
}

func TestPersistCrashSeeds(t *testing.T) {
	if st := runLogSafety(t, "persistcrash", PersistCrashConfig); st.mids == 0 {
		t.Fatal("no mid-drain kill fired across persistcrash seeds")
	}
}
