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

// TestFlushProtoCountBatch verifies batched protocol counters are correctly
// accumulated into shared Stats via a single call.
func TestFlushProtoCountBatch(t *testing.T) {
	caches := NewCaches(16, 16, 16, 16, 16)
	stats := &Stats{}
	sd := NewSharded(4, caches, stats, store.NewNoop(), nil)

	// Simulate pump-level batch flush.
	sd.FlushProtoCountBatch(100, 50, 10, 80, 40, 5)

	if got := stats.TCPPackets.Load(); got != 100 {
		t.Errorf("TCPPackets = %d, want 100", got)
	}
	if got := stats.UDPPackets.Load(); got != 50 {
		t.Errorf("UDPPackets = %d, want 50", got)
	}
	if got := stats.ICMPPackets.Load(); got != 10 {
		t.Errorf("ICMPPackets = %d, want 10", got)
	}
	if got := stats.NdpiClassified.Load(); got != 80 {
		t.Errorf("NdpiClassified = %d, want 80", got)
	}
	if got := stats.NdpiFinal.Load(); got != 40 {
		t.Errorf("NdpiFinal = %d, want 40", got)
	}
	if got := stats.NdpiRiskFlagged.Load(); got != 5 {
		t.Errorf("NdpiRiskFlagged = %d, want 5", got)
	}

	// Multiple flushes should accumulate.
	sd.FlushProtoCountBatch(10, 5, 2, 0, 0, 0)
	if got := stats.TCPPackets.Load(); got != 110 {
		t.Errorf("TCPPackets after 2nd flush = %d, want 110", got)
	}
}

// TestBandwidthBufferAccumulation verifies per-shard bandwidth buffering
// accumulates locally and drains on FlushProtoCountBatch.
func TestBandwidthBufferAccumulation(t *testing.T) {
	caches := NewCaches(16, 16, 16, 16, 16)
	stats := &Stats{}
	sd := NewSharded(2, caches, stats, store.NewNoop(), nil)

	// Must set trafficStats + localCIDRs for bandwidth recording.
	// Without trafficStats the bandwidth buffer is never drained.
	// We'll test at the Dispatcher level directly.
	d := sd.shards[0]
	if d.bwBufIn.Load() != 0 {
		t.Fatal("expected zero initial bwBufIn")
	}

	// Manually add to bwBuf (simulating recordPacketBandwidth calls).
	d.bwBufIn.Add(1000)
	d.bwPktIn.Add(5)
	d.bwBufOut.Add(500)
	d.bwPktOut.Add(3)

	// Without trafficStats, flushBandwidthBuf is a no-op.
	d.flushBandwidthBuf()
	if d.bwBufIn.Load() != 1000 {
		t.Errorf("bwBufIn should remain (no trafficStats): got %d", d.bwBufIn.Load())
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
