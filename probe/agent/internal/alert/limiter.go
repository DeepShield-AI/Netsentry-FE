// Package alert: rate-limiter for noisy alert sources (M1 — used by the
// nDPI risk → alert fan-out path in the dispatcher).
//
// Problem
// ─────────────────────────────────────────────────────────────────────────
// nDPI sets risk bits on a flow once and they remain set for the lifetime
// of that flow. capture pushes a FlowSnapshot every snapshot_interval_ms
// for every active flow, so if we naively emit one Alert per (snapshot,
// risk-bit) we get N alerts per flow per second per bit. In a real LAN
// this floods alert_logs with duplicates and renders the table useless.
//
// Solution
// ─────────────────────────────────────────────────────────────────────────
// A small concurrency-safe map keyed on (flow_hash, rule_id) that stores
// the last-fired timestamp. Subsequent attempts within TTL are suppressed.
// A periodic Sweep() removes stale entries so the map doesn't grow
// unbounded.
//
// This is the standard SIEM "alert flapping" suppression strategy. The
// dispatcher emits an alert only when TryAdmit returns true.
//
// Properties
// ─────────────────────────────────────────────────────────────────────────
//   - O(1) admit/lookup, single map access
//   - Concurrency-safe (mu-protected; OnFlowSnapshot can run on multiple
//     goroutines in the future without changes here)
//   - Bounded memory: Sweep() amortises cleanup; an additional MaxEntries
//     hard-cap forces an emergency sweep if the limiter is misused
//   - Zero allocations on the admit-allowed path; one map insert/update
//     on the admit path; nothing on the suppressed path
//
// Lifetime
// ─────────────────────────────────────────────────────────────────────────
// Caller is expected to spawn Run(ctx) once on startup; it returns when
// ctx is cancelled and is safe to ignore in tests (call Sweep directly).

package alert

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// Config controls the RateLimiter behavior. Zero values fall back to the
// defaults declared as constants below.
type Config struct {
	// TTL is the suppression window — within TTL of an admitted alert for
	// the same (flow, rule), subsequent attempts are rejected.
	TTL time.Duration

	// SweepInterval is how often the background goroutine clears expired
	// entries. Set to 0 to disable the background sweeper (tests).
	SweepInterval time.Duration

	// MaxEntries triggers an emergency sweep if the live map exceeds it
	// (regardless of TTL). Sized to bound peak memory on hostile inputs.
	MaxEntries int

	// Now lets tests inject a fake clock. Production leaves this nil →
	// time.Now is used.
	Now func() time.Time
}

const (
	DefaultTTL           = 60 * time.Second
	DefaultSweepInterval = 30 * time.Second
	DefaultMaxEntries    = 100_000
)

// numShards is the number of independent lock+map shards. The limiter is
// on the hot path of every flow-snapshot risk-bit fan-out (called tens of
// millions of times/sec across all pump goroutines). A single mutex here
// serializes ALL pumps and parks them on the futex — the #1 cause of IPC
// ring backpressure. Sharding by key spreads contention 256× so pumps
// almost never collide. Must be a power of two (mask indexing).
const numShards = 256

type limiterShard struct {
	mu      sync.Mutex
	entries map[uint64]time.Time // key → last-fired wall time
	_pad    [40]byte             // pad to avoid false sharing across shards
}

// RateLimiter suppresses repeated alerts for the same (flow, rule) within
// a TTL window. Sharded for lock-contention-free concurrent access.
type RateLimiter struct {
	cfg Config
	now func() time.Time

	shards [numShards]limiterShard

	// Stats (read by callers via Stats()).
	admitted   atomic.Uint64
	suppressed atomic.Uint64
	swept      atomic.Uint64
}

// New constructs a RateLimiter. Caller should spawn (*RateLimiter).Run in
// a goroutine to enable the background sweeper.
func New(cfg Config) *RateLimiter {
	if cfg.TTL <= 0 {
		cfg.TTL = DefaultTTL
	}
	if cfg.SweepInterval < 0 {
		cfg.SweepInterval = DefaultSweepInterval
	}
	if cfg.MaxEntries <= 0 {
		cfg.MaxEntries = DefaultMaxEntries
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	l := &RateLimiter{
		cfg: cfg,
		now: cfg.Now,
	}
	for i := range l.shards {
		l.shards[i].entries = make(map[uint64]time.Time)
	}
	return l
}

// shardFor returns the shard for a given key. Uses the high bits (which
// carry the flow-hash entropy) to pick the shard.
func (l *RateLimiter) shardFor(k uint64) *limiterShard {
	return &l.shards[(k>>7)&(numShards-1)]
}

// key combines a flow hash and rule ID into a single uint64 map key.
// We rotate flow_hash by 16 bits before XORing rule_id to spread the
// rule_id (small, low entropy) over the hash bits.
func key(flowHash, ruleID uint64) uint64 {
	return (flowHash<<16 | flowHash>>(64-16)) ^ ruleID
}

// TryAdmit returns true if an alert for the given (flowHash, ruleID)
// should be emitted, false if it's within the suppression window of a
// recent identical alert.
//
// On admit, the internal map is updated; on suppress, it is not.
func (l *RateLimiter) TryAdmit(flowHash, ruleID uint64) bool {
	k := key(flowHash, ruleID)
	now := l.now()
	s := l.shardFor(k)

	s.mu.Lock()
	last, ok := s.entries[k]
	if ok && now.Sub(last) < l.cfg.TTL {
		s.mu.Unlock()
		l.suppressed.Add(1)
		return false
	}
	s.entries[k] = now
	// Cheap overflow guard: per-shard cap (MaxEntries spread across shards).
	doEmergencySweep := len(s.entries) > l.cfg.MaxEntries/numShards+1
	s.mu.Unlock()

	l.admitted.Add(1)
	if doEmergencySweep {
		l.Sweep()
	}
	return true
}

// Sweep removes entries whose last-fired time is older than TTL. Safe to
// call concurrently with TryAdmit (it just locks the map briefly).
//
// Returns the number of entries removed.
func (l *RateLimiter) Sweep() int {
	cutoff := l.now().Add(-l.cfg.TTL)
	removed := 0

	for i := range l.shards {
		s := &l.shards[i]
		s.mu.Lock()
		for k, t := range s.entries {
			if t.Before(cutoff) {
				delete(s.entries, k)
				removed++
			}
		}
		s.mu.Unlock()
	}

	if removed > 0 {
		l.swept.Add(uint64(removed))
	}
	return removed
}

// Run starts the background sweep loop. Exits when ctx is cancelled.
// Safe to call once per limiter. If SweepInterval is 0, returns
// immediately (tests).
func (l *RateLimiter) Run(ctx context.Context) {
	if l.cfg.SweepInterval == 0 {
		return
	}
	t := time.NewTicker(l.cfg.SweepInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			l.Sweep()
		}
	}
}

// Stats returns the current admit/suppress/sweep counters. Concurrency-safe.
func (l *RateLimiter) Stats() (admitted, suppressed, swept uint64, liveEntries int) {
	for i := range l.shards {
		s := &l.shards[i]
		s.mu.Lock()
		liveEntries += len(s.entries)
		s.mu.Unlock()
	}
	return l.admitted.Load(), l.suppressed.Load(), l.swept.Load(), liveEntries
}
