package alert

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeClock lets us advance time deterministically.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func newLimiterAt(t *testing.T, ttl time.Duration) (*RateLimiter, *fakeClock) {
	t.Helper()
	c := &fakeClock{now: time.Unix(1_700_000_000, 0).UTC()}
	l := New(Config{
		TTL:           ttl,
		SweepInterval: 0, // disable background sweep in tests
		Now:           c.Now,
	})
	return l, c
}

func TestLimiter_FirstAdmitWins(t *testing.T) {
	l, _ := newLimiterAt(t, time.Minute)
	if !l.TryAdmit(0xABCD, 1006) {
		t.Errorf("first admit should succeed")
	}
	admitted, suppressed, _, n := l.Stats()
	if admitted != 1 || suppressed != 0 || n != 1 {
		t.Errorf("stats=%d/%d/%d want 1/0/1", admitted, suppressed, n)
	}
}

func TestLimiter_DuplicateWithinTTLSuppressed(t *testing.T) {
	l, clk := newLimiterAt(t, time.Minute)

	l.TryAdmit(0xABCD, 1006)
	for i := 0; i < 10; i++ {
		clk.Advance(time.Second) // still within TTL
		if l.TryAdmit(0xABCD, 1006) {
			t.Errorf("attempt %d should be suppressed", i)
		}
	}
	admitted, suppressed, _, _ := l.Stats()
	if admitted != 1 || suppressed != 10 {
		t.Errorf("admitted=%d suppressed=%d, want 1/10", admitted, suppressed)
	}
}

func TestLimiter_AdmitAfterTTLExpires(t *testing.T) {
	l, clk := newLimiterAt(t, time.Minute)

	l.TryAdmit(0xABCD, 1006)
	clk.Advance(61 * time.Second)
	if !l.TryAdmit(0xABCD, 1006) {
		t.Errorf("admit should succeed after TTL expires")
	}
	admitted, suppressed, _, _ := l.Stats()
	if admitted != 2 || suppressed != 0 {
		t.Errorf("admitted=%d suppressed=%d, want 2/0", admitted, suppressed)
	}
}

func TestLimiter_DifferentFlowsIndependent(t *testing.T) {
	l, _ := newLimiterAt(t, time.Minute)

	if !l.TryAdmit(0x1111, 1006) {
		t.Errorf("flow A admit failed")
	}
	if !l.TryAdmit(0x2222, 1006) {
		t.Errorf("flow B should not be suppressed by flow A")
	}
}

func TestLimiter_DifferentRulesIndependent(t *testing.T) {
	l, _ := newLimiterAt(t, time.Minute)

	if !l.TryAdmit(0xABCD, 1006) {
		t.Errorf("rule 1006 admit failed")
	}
	if !l.TryAdmit(0xABCD, 1007) {
		t.Errorf("rule 1007 should not be suppressed by rule 1006")
	}
}

func TestLimiter_SweepRemovesExpired(t *testing.T) {
	l, clk := newLimiterAt(t, time.Minute)

	l.TryAdmit(0x1, 1)
	l.TryAdmit(0x2, 2)
	l.TryAdmit(0x3, 3)
	if _, _, _, n := l.Stats(); n != 3 {
		t.Fatalf("expected 3 entries, got %d", n)
	}

	clk.Advance(61 * time.Second)
	removed := l.Sweep()
	if removed != 3 {
		t.Errorf("Sweep removed %d, want 3", removed)
	}
	if _, _, _, n := l.Stats(); n != 0 {
		t.Errorf("after sweep n=%d want 0", n)
	}
}

func TestLimiter_KeyCollisionResistance(t *testing.T) {
	// Ensure that (flow_hash, rule_id) and (rule_id, flow_hash) don't
	// collide. With XOR-only keying they would; we use rotation to avoid
	// this.
	l, _ := newLimiterAt(t, time.Minute)
	if !l.TryAdmit(0xFFFF, 0xAAAA) {
		t.Errorf("first admit failed")
	}
	if !l.TryAdmit(0xAAAA, 0xFFFF) {
		t.Errorf("swapped args must NOT collide with first; expected admit")
	}
}

func TestLimiter_ConcurrentTryAdmit(t *testing.T) {
	l, _ := newLimiterAt(t, time.Minute)

	const workers = 16
	const perWorker = 1000
	var wg sync.WaitGroup
	var totalAdmits atomic.Uint64
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				// Unique (flow, rule) per attempt → all should admit.
				flow := uint64(w)<<32 | uint64(i)
				if l.TryAdmit(flow, 1006) {
					totalAdmits.Add(1)
				}
			}
		}(w)
	}
	wg.Wait()
	if got := totalAdmits.Load(); got != workers*perWorker {
		t.Errorf("admits=%d want %d", got, workers*perWorker)
	}
	admitted, suppressed, _, _ := l.Stats()
	if admitted != workers*perWorker || suppressed != 0 {
		t.Errorf("counters drift: admitted=%d suppressed=%d", admitted, suppressed)
	}
}

func TestLimiter_EmergencySweepOnOverflow(t *testing.T) {
	c := &fakeClock{now: time.Unix(1_700_000_000, 0).UTC()}
	l := New(Config{TTL: time.Millisecond, SweepInterval: 0, MaxEntries: 5, Now: c.Now})

	// Fill above the cap with entries that will be considered expired
	// once we advance the clock.
	for i := uint64(0); i < 10; i++ {
		l.TryAdmit(i, 1)
	}
	c.Advance(2 * time.Millisecond) // > TTL

	// Next admit triggers the inline emergency sweep.
	l.TryAdmit(99, 1)
	_, _, _, n := l.Stats()
	if n > 5 {
		t.Errorf("emergency sweep failed to bound map size: n=%d", n)
	}
}
