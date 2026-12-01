package sim

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

// K18: her yönlendirilen kopya tek ID; ID başına tek send, en çok bir deliver/drop.
func TestMessageIDsPairSendDeliver(t *testing.T) {
	cfgs := map[string]func(uint64) Config{"chaos": ChaosConfig, "persist": PersistCrashConfig}
	for name, mk := range cfgs {
		for seed := uint64(1); seed <= 6; seed++ {
			cfg := mk(seed)
			cfg.Faults.DupPermille = 200
			var buf bytes.Buffer
			if _, err := Run(cfg, &buf); err != nil {
				t.Fatalf("%s seed %d: %v", name, seed, err)
			}
			sent := map[uint64]bool{}
			term := map[uint64]bool{}
			dups := 0
			for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
				var e Event
				if err := json.Unmarshal([]byte(line), &e); err != nil {
					t.Fatal(err)
				}
				switch e.Kind {
				case KindSend:
					if e.ID == 0 || sent[e.ID] {
						t.Fatalf("%s/%d: send id %d missing or repeated", name, seed, e.ID)
					}
					if rest, ok := strings.CutPrefix(e.Note, "dup="); ok {
						o, err := strconv.ParseUint(rest, 10, 64)
						if err != nil || o == 0 || o >= e.ID || !sent[o] {
							t.Fatalf("%s/%d: bad dup ref %q for id %d", name, seed, e.Note, e.ID)
						}
						dups++
					}
					sent[e.ID] = true
				case KindDeliver, KindDrop:
					if e.ID == 0 || !sent[e.ID] || term[e.ID] {
						t.Fatalf("%s/%d: %s id %d without send or twice", name, seed, e.Kind, e.ID)
					}
					term[e.ID] = true
				}
			}
			if dups == 0 {
				t.Fatalf("%s/%d: no dup events exercised", name, seed)
			}
		}
	}
}
