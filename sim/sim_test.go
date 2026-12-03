package sim

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"flag"
	"strings"
	"testing"

	"github.com/mvstii/raft-lab/kv"
	"github.com/mvstii/raft-lab/raft"
	pb "github.com/mvstii/raft-lab/raft/raftpb"
)

var seeds = flag.Int("seeds", 20, "kaç tohum denenecek (1..seeds)")

// Gecelik koşu bayrakları (TestNightly; -nightly yoksa atlanır).
var (
	nightly  = flag.Bool("nightly", false, "TestNightly gecelik taramayı çalıştırır")
	seedFrom = flag.Uint64("seed-from", 1, "TestNightly ilk tohum (seeds adet ardışık)")
)

func parseTrace(t *testing.T, b []byte) []Event {
	t.Helper()
	var evs []Event
	for _, line := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		var e Event
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("bad trace line %q: %v", line, err)
		}
		evs = append(evs, e)
	}
	return evs
}

// parseKinds yalnızca verilen türlerdeki satırları çözer (büyük izlerde JSON maliyetini keser).
func parseKinds(t *testing.T, b []byte, kinds ...string) []Event {
	t.Helper()
	var evs []Event
	for _, line := range bytes.Split(b, []byte("\n")) {
		for _, k := range kinds {
			if bytes.Contains(line, []byte(`"kind":"`+k+`"`)) {
				var e Event
				if err := json.Unmarshal(line, &e); err != nil {
					t.Fatalf("bad trace line %q: %v", line, err)
				}
				evs = append(evs, e)
				break
			}
		}
	}
	return evs
}

func count(evs []Event, kind string) int {
	n := 0
	for _, e := range evs {
		if e.Kind == kind {
			n++
		}
	}
	return n
}

func TestDeterminismSeeds(t *testing.T) {
	t.Parallel()
	for seed := uint64(1); seed <= uint64(*seeds); seed++ {
		a, err := Run(DefaultConfig(seed), nil)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		b, err := Run(DefaultConfig(seed), nil)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		if a != b {
			t.Fatalf("seed %d not deterministic: %+v vs %+v", seed, a, b)
		}
	}
}

func TestDifferentSeedsDiffer(t *testing.T) {
	n := *seeds
	distinct := map[[32]byte]bool{}
	for seed := uint64(1); seed <= uint64(n); seed++ {
		r, err := Run(DefaultConfig(seed), nil)
		if err != nil {
			t.Fatal(err)
		}
		distinct[r.Hash] = true
	}
	if len(distinct)*100 < n*95 {
		t.Fatalf("only %d distinct hashes out of %d seeds", len(distinct), n)
	}
}

func TestResultShort(t *testing.T) {
	r := Result{Hash: [32]byte{0xab, 0xcd, 0xef, 0x01}}
	if got := r.Short(); got != "abcdef" {
		t.Fatalf("Short = %q", got)
	}
}

func newTestSim(t *testing.T, cfg Config) (*Sim, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	s, err := New(cfg, &buf)
	if err != nil {
		t.Fatal(err)
	}
	return s, &buf
}

func noCrash(seed uint64) Config {
	c := DefaultConfig(seed)
	c.Faults.CrashMeanMs = 0
	return c
}

func hb(from, to, term uint64) pb.Message {
	return pb.Message{Type: pb.MsgHeartbeat, From: from, To: to, Term: term}
}

func TestKilledNodeGetsNoMessage(t *testing.T) {
	s, buf := newTestSim(t, noCrash(1))
	s.push(event{at: 1, kind: evDeliver, node: 2, msg: hb(1, 2, 1)})
	if err := s.Kill(2); err != nil {
		t.Fatal(err)
	}
	if err := s.RunUntil(100); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Close(); err != nil {
		t.Fatal(err)
	}
	evs := parseTrace(t, buf.Bytes())
	dropped := false
	for _, e := range evs {
		if e.Kind == KindDrop && e.Note == "dead" {
			dropped = true
		}
	}
	if !dropped {
		t.Fatal("expected drop note=dead")
	}
	for _, e := range evs {
		if e.Kind == KindDeliver && e.To == 2 {
			t.Fatalf("dead node got a delivery: %+v", e)
		}
	}
	if s.disks[1].hs.Term != 0 {
		t.Fatalf("dead node disk changed: %+v", s.disks[1].hs)
	}
}

func TestLiveNodeGetsMessage(t *testing.T) {
	s, buf := newTestSim(t, noCrash(1))
	s.inv.allowUnrecordedLead = true // elle enjekte edilen lidersiz heartbeat
	s.push(event{at: 1, kind: evDeliver, node: 2, msg: hb(1, 2, 1)})
	if err := s.RunUntil(100); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Close(); err != nil {
		t.Fatal(err)
	}
	got := false
	for _, e := range parseTrace(t, buf.Bytes()) {
		if e.Kind == KindDeliver && e.TMs == 1 && e.To == 2 && e.From == 1 && e.Msg == pb.MsgHeartbeat.String() {
			got = true
		}
	}
	if !got {
		t.Fatal("expected MsgHeartbeat delivery to node 2 at t=1")
	}
	if s.disks[1].hs.Term < 1 {
		t.Fatalf("disk term = %d, want >= 1", s.disks[1].hs.Term)
	}
}

func TestDropBadToAndStepErr(t *testing.T) {
	s, buf := newTestSim(t, noCrash(1))
	s.push(event{at: 1, kind: evDeliver, node: 2, msg: hb(2, 2, 1)}) // To==From
	s.push(event{at: 2, kind: evDeliver, node: 7, msg: hb(1, 7, 1)}) // küme dışı
	s.push(event{at: 3, kind: evDeliver, node: 2, msg: hb(9, 2, 1)}) // yabancı gönderen
	if err := s.RunUntil(100); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Close(); err != nil {
		t.Fatal(err)
	}
	evs := parseTrace(t, buf.Bytes())
	bad := 0
	for _, e := range evs {
		if e.Kind == KindDrop && e.Note == "bad_to" {
			bad++
		}
	}
	if bad != 2 {
		t.Fatalf("bad_to drops = %d, want 2", bad)
	}
	if count(evs, KindStepErr) != 1 {
		t.Fatalf("step_err = %d, want 1", count(evs, KindStepErr))
	}
	if s.disks[1].hs.Term != 0 {
		t.Fatal("step error changed state")
	}
}

func TestMaxDownRespected(t *testing.T) {
	t.Parallel()
	for _, nodes := range []int{3, 5} {
		for seed := uint64(1); seed <= uint64(*seeds); seed++ {
			cfg := DefaultConfig(seed)
			cfg.Nodes = nodes
			cfg.Faults.MaxDown = (nodes - 1) / 2
			var buf bytes.Buffer
			if _, err := Run(cfg, &buf); err != nil {
				t.Fatal(err)
			}
			evs := parseKinds(t, buf.Bytes(), KindKill, KindRevive)
			down, kills := 0, 0
			for _, e := range evs {
				switch e.Kind {
				case KindKill:
					down++
					kills++
				case KindRevive:
					down--
				}
				if down > cfg.Faults.MaxDown {
					t.Fatalf("nodes=%d seed=%d: %d down > MaxDown %d", nodes, seed, down, cfg.Faults.MaxDown)
				}
			}
			if kills == 0 {
				t.Fatalf("nodes=%d seed=%d: no kill happened", nodes, seed)
			}
		}
	}
}

func TestSmallClustersNoKills(t *testing.T) {
	for _, nodes := range []int{1, 2} {
		cfg := DefaultConfig(1)
		cfg.Nodes = nodes
		cfg.Faults.MaxDown = 0
		var buf bytes.Buffer
		if _, err := Run(cfg, &buf); err != nil {
			t.Fatal(err)
		}
		evs := parseTrace(t, buf.Bytes())
		if count(evs, KindKill) != 0 {
			t.Fatalf("nodes=%d: unexpected kill", nodes)
		}
		if count(evs, KindStart) != 1 || count(evs, KindEnd) != nodes {
			t.Fatalf("nodes=%d: start/end events wrong", nodes)
		}
	}
}

func TestReviveKeepsDiskDropsMemory(t *testing.T) {
	s, buf := newTestSim(t, noCrash(1))
	s.inv.allowUnrecordedLead = true // elle enjekte edilen lidersiz heartbeat
	s.push(event{at: 1, kind: evDeliver, node: 2, msg: hb(1, 2, 5)})
	if err := s.RunUntil(100); err != nil {
		t.Fatal(err)
	}
	old := s.nodes[1]
	if err := s.Kill(2); err != nil {
		t.Fatal(err)
	}
	if s.nodes[1] != nil {
		t.Fatal("killed node object must be dropped")
	}
	if s.disks[1].hs.Term != 5 {
		t.Fatalf("disk lost on kill: %+v", s.disks[1].hs)
	}
	if err := s.Revive(2); err != nil {
		t.Fatal(err)
	}
	if s.nodes[1] == nil || s.nodes[1] == old {
		t.Fatal("revive must create a new incarnation")
	}
	// Aynı terim: yeniden kalıcılaştırma olmamalı (HardState diskten geldi). Term 6: olmalı.
	s.push(event{at: 110, kind: evDeliver, node: 2, msg: hb(1, 2, 5)})
	s.push(event{at: 120, kind: evDeliver, node: 2, msg: hb(1, 2, 6)})
	if err := s.RunUntil(200); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Close(); err != nil {
		t.Fatal(err)
	}
	persists := 0
	for _, e := range parseTrace(t, buf.Bytes()) {
		if e.Kind == KindPersist && e.Node == 2 && e.TMs > 100 {
			persists++
			if e.Term != 6 {
				t.Fatalf("persist after revive term = %d, want 6", e.Term)
			}
		}
	}
	if persists != 1 {
		t.Fatalf("persists after revive = %d, want 1", persists)
	}
}

func TestKillReviveAPIErrors(t *testing.T) {
	s, _ := newTestSim(t, noCrash(1))
	if s.Kill(0) == nil || s.Kill(4) == nil || s.Revive(0) == nil || s.Revive(4) == nil {
		t.Fatal("unknown id must error")
	}
	if s.Revive(1) == nil {
		t.Fatal("reviving a live node must error")
	}
	if err := s.Kill(1); err != nil {
		t.Fatal(err)
	}
	if s.Kill(1) == nil {
		t.Fatal("killing a dead node must error")
	}
	if _, err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if s.Kill(2) == nil || s.Revive(1) == nil || s.RunUntil(10) == nil {
		t.Fatal("calls after Close must error")
	}
	if _, err := s.Close(); err == nil {
		t.Fatal("second Close must error")
	}
}

// fakeNode Step'te HardState + yanıt mesajı üretir (Ready sırası testi için).
type fakeNode struct {
	id   uint64
	hs   pb.HardState
	prev pb.HardState
	msgs []pb.Message
}

func (f *fakeNode) Step(m pb.Message) error {
	if m.Term > f.hs.Term {
		f.hs.Term = m.Term
		f.msgs = append(f.msgs, pb.Message{Type: pb.MsgHeartbeatResp, From: f.id, To: m.From, Term: m.Term})
	}
	return nil
}
func (f *fakeNode) Tick()                        {}
func (f *fakeNode) Compact(uint64, []byte) error { return raft.ErrUnavailable }

func (f *fakeNode) Status() raft.Status {
	return raft.Status{ID: f.id, Term: f.hs.Term, Vote: f.hs.Vote}
}
func (f *fakeNode) Propose([]byte) (index, term uint64, ok bool) { return 0, 0, false }
func (f *fakeNode) ReadIndex(uint64) bool                        { return false }
func (f *fakeNode) Advance(r raft.Ready) {
	if !pb.IsEmptyHardState(r.HardState) {
		f.prev = r.HardState
	}
	f.msgs = f.msgs[len(r.Messages):]
}
func (f *fakeNode) Ready() raft.Ready {
	var r raft.Ready
	if f.hs != f.prev {
		r.HardState = f.hs
	}
	if len(f.msgs) > 0 {
		r.Messages = append([]pb.Message(nil), f.msgs...)
	}
	return r
}

func TestReadyOrderPersistBeforeSend(t *testing.T) {
	cfg := noCrash(1)
	cfg.NewNode = func(c raft.Config) (raft.Node, error) {
		return &fakeNode{id: c.ID, hs: c.HardState, prev: c.HardState}, nil
	}
	s, buf := newTestSim(t, cfg)
	s.push(event{at: 1, kind: evDeliver, node: 2, msg: hb(1, 2, 3)})
	if err := s.RunUntil(100); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Close(); err != nil {
		t.Fatal(err)
	}
	idx := func(kind string, node uint64) int {
		for i, e := range parseTrace(t, buf.Bytes()) {
			if e.Kind == kind && e.Node == node {
				return i
			}
		}
		return -1
	}
	d2, p2, s2, d1 := idx(KindDeliver, 2), idx(KindPersist, 2), idx(KindSend, 2), idx(KindDeliver, 1)
	if d2 < 0 || p2 < 0 || s2 < 0 || d1 < 0 {
		t.Fatalf("missing events: deliver2=%d persist2=%d send2=%d deliver1=%d", d2, p2, s2, d1)
	}
	if !(d2 < p2 && p2 < s2 && s2 < d1) {
		t.Fatalf("bad order: deliver2=%d persist2=%d send2=%d deliver1=%d", d2, p2, s2, d1)
	}
}

func validKV() KVConfig {
	return KVConfig{Clients: 5, Keys: 4, OpMeanMs: 20, TimeoutMs: 400, RetryMs: 50, GetPermille: 300, AppendPermille: 300}
}

func TestKVChaosConfig(t *testing.T) {
	c := KVChaosConfig(1)
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.KV.Clients == 0 || c.Workload.ProposeMeanMs != 0 || c.Snapshot.Every != 32 {
		t.Fatalf("KVChaos = %+v", c)
	}
	s, err := New(c, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !s.kvOn() || s.kvRng == nil {
		t.Fatal("kvOn false / kvRng yok")
	}
	s2, _ := New(SnapChaosConfig(1), nil)
	if s2.kvRng != nil {
		t.Fatal("KV kapalı: kvRng oluşmamalı")
	}
	if s2.kvOn() {
		t.Fatal("KV kapalı config kvOn")
	}
}

func TestConfigValidate(t *testing.T) {
	cases := []struct {
		name string
		mod  func(*Config)
		ok   bool
	}{
		{"default", func(c *Config) {}, true},
		{"nodes 0", func(c *Config) { c.Nodes = 0 }, false},
		{"nodes 16", func(c *Config) { c.Nodes = 16 }, false},
		{"nodes 15", func(c *Config) { c.Nodes = 15; c.Faults.MaxDown = 7 }, true},
		{"duration 0", func(c *Config) { c.DurationMs = 0 }, false},
		{"duration too big", func(c *Config) { c.DurationMs = 86_400_001 }, false},
		{"min delay 0", func(c *Config) { c.Net.MinDelayMs = 0 }, false},
		{"min > max", func(c *Config) { c.Net.MinDelayMs = 20 }, false},
		{"max delay too big", func(c *Config) { c.Net.MaxDelayMs = 60_001 }, false},
		{"down min > max", func(c *Config) { c.Faults.DownMinMs = 2000 }, false},
		{"down min negative", func(c *Config) { c.Faults.DownMinMs = -1 }, false},
		{"crash mean negative", func(c *Config) { c.Faults.CrashMeanMs = -1 }, false},
		{"maxdown negative", func(c *Config) { c.Faults.MaxDown = -1 }, false},
		{"maxdown == nodes", func(c *Config) { c.Faults.MaxDown = 3 }, false},
		{"drop permille 1001", func(c *Config) { c.Faults.DropPermille = 1001 }, false},
		{"drop permille negative", func(c *Config) { c.Faults.DropPermille = -1 }, false},
		{"dup permille 1001", func(c *Config) { c.Faults.DupPermille = 1001 }, false},
		{"spike permille 1001", func(c *Config) { c.Net.SpikePermille = 1001; c.Net.SpikeMaxMs = 200 }, false},
		{"spike max below delay max", func(c *Config) { c.Net.SpikePermille = 10; c.Net.SpikeMaxMs = 5 }, false},
		{"spike ok", func(c *Config) { c.Net.SpikePermille = 10; c.Net.SpikeMaxMs = 200 }, true},
		{"part min > max", func(c *Config) { c.Faults.PartitionMeanMs = 100; c.Faults.PartMinMs = 20; c.Faults.PartMaxMs = 10 }, false},
		{"part min 0", func(c *Config) { c.Faults.PartitionMeanMs = 100; c.Faults.PartMinMs = 0; c.Faults.PartMaxMs = 10 }, false},
		{"part mean negative", func(c *Config) { c.Faults.PartitionMeanMs = -1 }, false},
		{"propose mean negative", func(c *Config) { c.Workload.ProposeMeanMs = -1 }, false},
		{"propose mean too big", func(c *Config) { c.Workload.ProposeMeanMs = 86_400_001 }, false},
		{"propose off", func(c *Config) { c.Workload = Workload{} }, true},
		{"workload until negative", func(c *Config) { c.Workload.UntilMs = -1 }, false},
		{"workload until > duration", func(c *Config) { c.Workload.UntilMs = c.DurationMs + 1 }, false},
		{"workload until ok", func(c *Config) { c.Workload.UntilMs = c.DurationMs }, true},
		{"until negative", func(c *Config) { c.Faults.UntilMs = -1 }, false},
		{"until > duration", func(c *Config) { c.Faults.UntilMs = c.DurationMs + 1 }, false},
		{"until == duration", func(c *Config) { c.Faults.UntilMs = c.DurationMs }, true},
		{"single node", func(c *Config) { c.Nodes = 1; c.Faults.MaxDown = 0 }, true},
		{"kv off default", func(c *Config) { c.KV = KVConfig{} }, true},
		{"kv on, workload on", func(c *Config) { c.KV = validKV() }, false},
		{"kv on, workload off", func(c *Config) { c.KV = validKV(); c.Workload = Workload{} }, true},
		{"kv clients negative", func(c *Config) { c.KV = KVConfig{Clients: -1} }, false},
		{"kv clients 17", func(c *Config) { c.KV = validKV(); c.KV.Clients = 17; c.Workload = Workload{} }, false},
		{"kv keys 0", func(c *Config) { c.KV = validKV(); c.KV.Keys = 0; c.Workload = Workload{} }, false},
		{"kv keys 65", func(c *Config) { c.KV = validKV(); c.KV.Keys = 65; c.Workload = Workload{} }, false},
		{"kv opmean 0", func(c *Config) { c.KV = validKV(); c.KV.OpMeanMs = 0; c.Workload = Workload{} }, false},
		{"kv timeout 0", func(c *Config) { c.KV = validKV(); c.KV.TimeoutMs = 0; c.Workload = Workload{} }, false},
		{"kv retry 0", func(c *Config) { c.KV = validKV(); c.KV.RetryMs = 0; c.Workload = Workload{} }, false},
		{"kv get permille 1001", func(c *Config) { c.KV = validKV(); c.KV.GetPermille = 1001; c.Workload = Workload{} }, false},
		{"kv append permille negative", func(c *Config) { c.KV = validKV(); c.KV.AppendPermille = -1; c.Workload = Workload{} }, false},
		{"kv get+append > 1000", func(c *Config) {
			c.KV = validKV()
			c.KV.GetPermille = 600
			c.KV.AppendPermille = 401
			c.Workload = Workload{}
		}, false},
		{"kv get+append == 1000", func(c *Config) {
			c.KV = validKV()
			c.KV.GetPermille = 600
			c.KV.AppendPermille = 400
			c.Workload = Workload{}
		}, true},
		{"kv bugs without kv", func(c *Config) { c.KVBugs = kv.BugNoDedup }, false},
		{"kv bugs with kv", func(c *Config) { c.KV = validKV(); c.Workload = Workload{}; c.KVBugs = kv.BugNoDedup }, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := DefaultConfig(1)
			tc.mod(&c)
			if err := c.Validate(); (err == nil) != tc.ok {
				t.Fatalf("Validate = %v, want ok=%v", err, tc.ok)
			}
		})
	}
}

func TestStaleReviveIgnoredAfterManualKillCycle(t *testing.T) {
	s, _ := newTestSim(t, noCrash(1))
	if err := s.Kill(2); err != nil {
		t.Fatal(err)
	}
	s.push(event{at: 100, kind: evRevive, node: 2, gen: s.gen[1]}) // planlı revive (1. ölüm)
	if err := s.Revive(2); err != nil {
		t.Fatal(err)
	}
	if err := s.Kill(2); err != nil { // 2. ölüm: eski olay geçersiz
		t.Fatal(err)
	}
	if err := s.RunUntil(150); err != nil {
		t.Fatal(err)
	}
	if s.nodes[1] != nil {
		t.Fatal("stale planned revive resurrected a node killed later")
	}
}

func TestGoldenHashSeed1(t *testing.T) {
	// toolchain/platform kayması veya bilinçli iz formatı değişikliğinde güncellenir;
	// güncelleme PR'da gerekçelendirilir. Linux CI'da geçmesi Windows ile eşitliği dolaylı kanıtlar.
	const want = "89f89bda0d46eef8c57f4e224a60e2b0e2562f0de72fc70fed1f0de0896486e3" // v=2: mesaj ID (K18)
	r, err := Run(DefaultConfig(1), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(r.Hash[:]); got != want {
		t.Fatalf("seed 1 hash = %s, want %s", got, want)
	}
}

func TestGoldenHashSnapChaosSeed1(t *testing.T) {
	// H6 hash kilidi (K41): KV kapalı yolda tüm H6 adımları boyunca aynı kalmalı.
	const want = "818bdb50121439b92f1a0e4f3ad1010f5f64b0ee9786c05643e5dd2417967d6d"
	r, err := Run(SnapChaosConfig(1), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(r.Hash[:]); got != want {
		t.Fatalf("snapchaos seed 1 hash = %s, want %s", got, want)
	}
}

func TestStateEventsEmitted(t *testing.T) {
	var buf bytes.Buffer
	if _, err := Run(noCrash(1), &buf); err != nil {
		t.Fatal(err)
	}
	evs := parseTrace(t, buf.Bytes())
	if count(evs, KindState) == 0 {
		t.Fatal("no state events")
	}
	leader := false
	for _, e := range evs {
		if e.Kind == KindState && strings.HasPrefix(e.Note, "role=leader lead=") && e.Term > 0 {
			leader = true
		}
	}
	if !leader {
		t.Fatal("no state event with role=leader")
	}
}

func TestRestartKeepsVote(t *testing.T) {
	const term = 7
	s, _ := newTestSim(t, noCrash(1))
	vreq := func(from uint64) pb.Message {
		return pb.Message{Type: pb.MsgVote, From: from, To: 1, Term: term}
	}
	s.push(event{at: 1, kind: evDeliver, node: 1, msg: vreq(2)})
	if err := s.RunUntil(1); err != nil {
		t.Fatal(err)
	}
	if st := s.nodes[0].Status(); st.Term != term || st.Vote != 2 {
		t.Fatalf("before kill: %+v", st)
	}
	if err := s.Kill(1); err != nil {
		t.Fatal(err)
	}
	if err := s.Revive(1); err != nil {
		t.Fatal(err)
	}
	if st := s.nodes[0].Status(); st.Term != term || st.Vote != 2 {
		t.Fatalf("after revive: %+v, want term %d vote 2", st, term)
	}
	s.push(event{at: 2, kind: evDeliver, node: 1, msg: vreq(3)})
	if err := s.RunUntil(2); err != nil {
		t.Fatal(err)
	}
	if st := s.nodes[0].Status(); st.Term != term || st.Vote != 2 {
		t.Fatalf("after rival vote request: %+v", st)
	}
	rejected := false
	for _, e := range s.q {
		if e.kind == evDeliver && e.msg.Type == pb.MsgVoteResp && e.msg.To == 3 {
			if !e.msg.Reject || e.msg.Term != term {
				t.Fatalf("rival must be rejected at term %d: %+v", term, e.msg)
			}
			rejected = true
		}
	}
	if !rejected {
		t.Fatal("no vote response to rival found in queue")
	}
	if s.disks[0].hs.Vote != 2 || s.disks[0].hs.Term != term {
		t.Fatalf("disk hs = %+v", s.disks[0].hs)
	}
}

func TestWorkloadDeterministic(t *testing.T) {
	a, err := Run(DefaultConfig(7), nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Run(DefaultConfig(7), nil)
	if err != nil {
		t.Fatal(err)
	}
	if a.Hash != b.Hash {
		t.Fatalf("hash differs: %s vs %s", a.Short(), b.Short())
	}
	var buf bytes.Buffer
	if _, err := Run(DefaultConfig(7), &buf); err != nil {
		t.Fatal(err)
	}
	if count(parseTrace(t, buf.Bytes()), KindPropose) == 0 {
		t.Fatal("no propose events")
	}
}

// Öneriler lider seçiminden önce raft durumunu değiştirmez; ilk lider anı iş yüküne bağlı olmamalı.
func TestWorkloadStreamIndependent(t *testing.T) {
	for seed := uint64(1); seed <= 20; seed++ {
		on := noCrash(seed)
		off := noCrash(seed)
		off.Workload = Workload{}
		a, err := Run(on, nil)
		if err != nil {
			t.Fatal(err)
		}
		b, err := Run(off, nil)
		if err != nil {
			t.Fatal(err)
		}
		if a.LeaderMs != b.LeaderMs || a.LeaderMs < 0 {
			t.Fatalf("seed %d: first leader at %d (on) vs %d (off)", seed, a.LeaderMs, b.LeaderMs)
		}
	}
}

func TestProposalsCommitNoFaults(t *testing.T) {
	for seed := uint64(1); seed <= 5; seed++ {
		c := noCrash(seed)
		c.Workload.UntilMs = 5000
		var buf bytes.Buffer
		if _, err := Run(c, &buf); err != nil {
			t.Fatal(err)
		}
		evs := parseTrace(t, buf.Bytes())
		ok := 0
		for _, e := range evs {
			if e.Kind == KindPropose && strings.HasPrefix(e.Note, "ok ") {
				ok++
			}
		}
		if ok == 0 {
			t.Fatalf("seed %d: no accepted proposals", seed)
		}
		applied := make([]int, c.Nodes+1)
		for _, e := range evs {
			if e.Kind == KindApply {
				applied[e.Node]++
			}
		}
		for id := 1; id <= c.Nodes; id++ {
			if applied[id] != applied[1] || applied[id] < ok {
				t.Fatalf("seed %d: node %d applied %d (node1 %d), accepted %d", seed, id, applied[id], applied[1], ok)
			}
		}
	}
}

// parseKinds türü uymayan satırları çözmez; bu test ilk 20 tohumda HER satırın geçerli JSON olduğunu denetler.
func TestTraceEveryLineValidJSON(t *testing.T) {
	t.Parallel()
	n := *seeds
	if n > 20 {
		n = 20
	}
	for seed := uint64(1); seed <= uint64(n); seed++ {
		for name, cfg := range map[string]Config{"default": DefaultConfig(seed), "chaos": ChaosConfig(seed), "figure8": Figure8Config(seed)} {
			var buf bytes.Buffer
			if _, err := Run(cfg, &buf); err != nil {
				t.Fatalf("%s seed %d: %v", name, seed, err)
			}
			for i, line := range bytes.Split(bytes.TrimSuffix(buf.Bytes(), []byte("\n")), []byte("\n")) {
				if !json.Valid(line) {
					t.Fatalf("%s seed %d line %d invalid JSON: %q", name, seed, i+1, line)
				}
			}
		}
	}
}
