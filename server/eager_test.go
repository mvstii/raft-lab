package server

import (
	"fmt"
	"testing"
	"testing/synctest"
	"time"
)

// K54: anında çoğaltmayla sıralı yazma kalp atışını beklemez. Bellek içi ağda sanal
// süre yalnız zamanlayıcı beklenirse ilerler: 20 yazma tek kalp atışından kısa sürmeli.
// Kapalıyken (denetim) her yazma kalp atışını bekler.
func TestEagerSequentialWritesDoNotWaitHeartbeat(t *testing.T) {
	const writes = 20
	const heartbeat = heartbeatTick * tickInterval
	for _, eager := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			c := newCluster(t, 3, func(c *Config) { c.EagerAppend = eager })
			defer c.close()
			l := c.waitLeader(time.Second, 0)
			c.ok(l, put(1, 1, "k", "v")) // yeni liderin takipçileri yakalaması
			start := time.Now()
			for i := 0; i < writes; i++ {
				c.ok(l, put(1, uint64(i)+2, "k", fmt.Sprint(i)))
			}
			d := time.Since(start)
			t.Logf("eager=%v: %d sequential writes in %v virtual", eager, writes, d)
			if eager && d >= heartbeat {
				t.Fatalf("eager: %d writes took %v, want < %v", writes, d, heartbeat)
			}
			if !eager && d < (writes-1)*heartbeat {
				t.Fatalf("control: %d writes took %v without eager append", writes, d)
			}
		})
	}
}
