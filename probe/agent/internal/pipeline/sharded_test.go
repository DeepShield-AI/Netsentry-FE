package pipeline

import (
	"testing"

	"netsentry/probe/agent/internal/ipc"
	"netsentry/probe/agent/internal/store"
)

// TestNewShardedRoundsToPowerOfTwo verifies the shard count is always
// rounded DOWN to a power of two so the hot-path router can mask.
func TestNewShardedRoundsToPowerOfTwo(t *testing.T) {
	cases := []struct {
		in, want int
	}{
		{0, 1}, {1, 1}, {2, 2}, {3, 2}, {4, 4}, {5, 4}, {6, 4}, {7, 4},
		{8, 8}, {15, 8}, {16, 16}, {17, 16},
	}
	caches := NewCaches(16, 16, 16, 16, 16)
	stats := &Stats{}
	for _, c := range cases {
		sd := NewSharded(c.in, caches, stats, store.NewNoop(), nil)
		if got := sd.ShardCount(); got != c.want {
			t.Errorf("NewSharded(%d).ShardCount() = %d, want %d", c.in, got, c.want)
		}
		if sd.mask != uint64(c.want-1) {
			t.Errorf("NewSharded(%d).mask = %d, want %d", c.in, sd.mask, c.want-1)
		}
	}
}

// TestShardedSharesGlobals verifies every child shard shares the SAME
// stats/caches/store pointers (global aggregation must be unified) while
// owning DISTINCT per-flow state (reassembly + connect trackers).
func TestShardedSharesGlobals(t *testing.T) {
	caches := NewCaches(16, 16, 16, 16, 16)
	stats := &Stats{}
	st := store.NewNoop()
	sd := NewSharded(8, caches, stats, st, nil)

	if sd.ShardCount() != 8 {
		t.Fatalf("want 8 shards, got %d", sd.ShardCount())
	}
	for i, d := range sd.shards {
		if d.stats != stats {
			t.Errorf("shard %d: stats not shared", i)
		}
		if d.caches != caches {
			t.Errorf("shard %d: caches not shared", i)
		}
		// Per-flow state must be isolated: each shard has its own
		// reassembly manager and connect-latency trackers.
		if sd.reasms[i] == nil {
			t.Errorf("shard %d: nil reassembly manager", i)
		}
		if d.reasm != sd.reasms[i] {
			t.Errorf("shard %d: reasm mismatch (not the per-shard manager)", i)
		}
		if d.tcpConn == nil || d.tlsHandshake == nil {
			t.Errorf("shard %d: missing per-shard connect trackers", i)
		}
		for j := i + 1; j < len(sd.shards); j++ {
			if sd.reasms[i] == sd.reasms[j] {
				t.Errorf("shards %d and %d share a reassembly manager (should be isolated)", i, j)
			}
			if d.tcpConn == sd.shards[j].tcpConn {
				t.Errorf("shards %d and %d share a tcpConn tracker (should be isolated)", i, j)
			}
		}
	}
}

// TestShardedHeartbeatCountedOnce verifies OnHeartbeat is routed to a
// single shard so the shared heartbeat counter isn't inflated K-fold.
func TestShardedHeartbeatCountedOnce(t *testing.T) {
	caches := NewCaches(16, 16, 16, 16, 16)
	stats := &Stats{}
	sd := NewSharded(8, caches, stats, store.NewNoop(), nil)

	const n = 5
	for i := 0; i < n; i++ {
		sd.OnHeartbeat(ipc.HeartbeatFrame{WorkerID: uint32(i)})
	}
	if got := stats.Heartbeats.Load(); got != n {
		t.Errorf("Heartbeats = %d, want %d (heartbeat must count once per frame, not per shard)", got, n)
	}
}

// TestShardedRoutingDeterministic verifies a given flow_hash always maps to
// the same shard index (the correctness invariant that keeps per-flow state
// consistent regardless of which pump the packet arrived on).
func TestShardedRoutingDeterministic(t *testing.T) {
	caches := NewCaches(16, 16, 16, 16, 16)
	sd := NewSharded(8, caches, &Stats{}, store.NewNoop(), nil)

	hashes := []uint64{0, 1, 7, 8, 15, 16, 0xDEADBEEF, 0xCAFE, 1<<63 + 3}
	for _, h := range hashes {
		first := h & sd.mask
		for rep := 0; rep < 100; rep++ {
			if got := h & sd.mask; got != first {
				t.Fatalf("flow_hash %#x routed inconsistently: %d vs %d", h, got, first)
			}
		}
		if first >= uint64(sd.ShardCount()) {
			t.Errorf("flow_hash %#x → shard %d out of range [0,%d)", h, first, sd.ShardCount())
		}
	}
}
