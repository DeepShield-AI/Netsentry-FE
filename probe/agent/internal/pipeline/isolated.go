package pipeline

import (
	"sync"
	"sync/atomic"
	"time"

	"netsentry/probe/agent/internal/ipc"
)

// IsolatedHandler wraps a shared Dispatcher and provides per-pump isolation.
// Each pump goroutine gets its own IsolatedHandler which buffers sessions,
// flows, and stats locally. Periodically (or when the buffer is full) the
// handler flushes accumulated data to the shared Dispatcher's caches and
// store. This eliminates all cross-core atomic/channel contention on the
// hot path.
//
// Architecture (Shared-Nothing Pipeline — Phase 1):
//
//	pump[N] → IsolatedHandler[N] → localFlowBuf ─┐
//	                                              ├─→ merge (single flush call)
//	pump[M] → IsolatedHandler[M] → localFlowBuf ─┘
//
// Hot-path OnFlowSnapshot is lock-free: pure local append.
// OnPacket delegates to shared Dispatcher (ipPool is already concurrent-safe
// via sync.Map; L7 parsing is stateless except for correlate trackers which
// are already sharded). The main contention win is the flow path which has
// mutexes (connMaxMu) and cache ring locks.
type IsolatedHandler struct {
	// shared is the parent dispatcher for flushing (caches, store, etc).
	// Typed as flowSink so a *Dispatcher OR a *ShardedDispatcher can drive
	// the pump layer transparently.
	shared flowSink

	// pool, when non-nil, provides an async worker pool that processes
	// flushed flow-snapshot batches OFF the pump goroutine. This keeps the
	// pump draining the ring during Go GC (the heavy *model.Flow build in
	// OnFlowSnapshot would otherwise incur GC mark-assist on the pump,
	// stalling ring drain → the 3s snapshot burst overflows → IPC drops).
	// nil → synchronous fallback (tests / direct construction).
	pool *handlerPool

	// ── Per-pump local state (zero contention) ────────────────────────
	ipIntern   map[string]string
	localStats localPumpStats

	// Buffered flows: hot-path appends without lock.
	flowBuf []ipc.FlowSnapshotFrame

	// Flush control.
	maxBufSize int
	lastFlush  time.Time
	flushEvery time.Duration
}

// localPumpStats accumulates counters locally, flushed to shared Stats.
type localPumpStats struct {
	packets        uint64
	bytes          uint64
	flows          uint64
	dnsParsed      uint64
	httpParsed     uint64
	tlsParsed      uint64
	icmpParsed     uint64
	parseErrors    uint64
	ndpiClassified uint64
	alertsEmitted  uint64
}

const (
	defaultMaxBufSize = 256
	defaultFlushEvery = 2 * time.Millisecond
)

// NewIsolatedHandler creates a per-pump isolated handler that buffers
// work locally and flushes to the shared dispatcher periodically.
func NewIsolatedHandler(shared flowSink) *IsolatedHandler {
	return &IsolatedHandler{
		shared:     shared,
		ipIntern:   make(map[string]string, 4096),
		flowBuf:    make([]ipc.FlowSnapshotFrame, 0, defaultMaxBufSize),
		maxBufSize: defaultMaxBufSize,
		flushEvery: defaultFlushEvery,
		lastFlush:  time.Now(),
	}
}

// OnPacket is the hot-path packet handler. Delegates to the shared
// dispatcher since ipPool (sync.Map) and L7 parsers are already
// concurrent-safe. The primary contention source (stats atomics) is
// amortized via PacketBatchSink. Session pushes (cache/store) are
// lock-free ring operations that scale well under concurrency.
func (h *IsolatedHandler) OnPacket(p ipc.PacketFrame) {
	h.shared.OnPacket(p)
}

// OnFlowSnapshot buffers flow snapshots locally (zero locks on hot path)
// and flushes to the shared dispatcher in batches when:
//   - buffer reaches maxBufSize (256 flows), OR
//   - time since last flush exceeds flushEvery (2ms)
//
// This eliminates per-flow connMaxMu lock, cache ring lock, trafficStats
// locks, and channel sends from the hot path — replacing them with a
// single batched flush (one lock acquisition per 256 flows instead of 1
// per flow = 256× contention reduction).
func (h *IsolatedHandler) OnFlowSnapshot(f ipc.FlowSnapshotFrame) {
	h.flowBuf = append(h.flowBuf, f)
	h.localStats.flows++

	if len(h.flowBuf) >= h.maxBufSize {
		h.flushFlows(true)
		return
	}

	// Time-based flush: at low rates (< 16 buffered), check every flow;
	// at high rates, check every 16th flow to amortize clock overhead.
	if len(h.flowBuf) < 16 || len(h.flowBuf)&0xF == 0 {
		if time.Since(h.lastFlush) >= h.flushEvery {
			h.flushFlows(true)
		}
	}
}

// flushFlows drains the local flow buffer. When an async pool is wired,
// the whole batch is handed off to the worker pool so the pump goroutine
// does NOT run the heavy per-flow processing (and thus never accrues GC
// mark-assist debt that would stall ring draining). Otherwise it falls
// back to synchronous processing on the caller goroutine.
//
// mayShed controls the behaviour when the async channel is full:
//   - true  (hot-path callers on the pump): SHED the batch — drop it and
//     bump FlowSnapshotsShed. The pump must NEVER block or run heavy
//     inline work here: packets and flow snapshots share one ring, so a
//     stalled pump stops draining → the capture side sees the ring FULL
//     and drops real packets. Flow snapshots carry CUMULATIVE counters and
//     are re-emitted every interval, so a shed snapshot self-heals on the
//     next tick (we lose dashboard granularity, never packets).
//   - false (shutdown Drain): BLOCK on the send so no final data is lost;
//     the pump is stopping anyway, so there is nothing left to stall.
//
// Called from the pump goroutine — no concurrent access to h.flowBuf.
func (h *IsolatedHandler) flushFlows(mayShed bool) {
	if h.pool != nil && h.pool.snapCh != nil {
		batch := h.flowBuf
		if !mayShed {
			// Shutdown drain: block until the workers accept the batch.
			h.pool.snapCh <- batch
			h.flowBuf = make([]ipc.FlowSnapshotFrame, 0, h.maxBufSize)
			h.lastFlush = time.Now()
			h.localStats.flows = 0
			return
		}
		select {
		case h.pool.snapCh <- batch:
			// Ownership handed to the workers; take a fresh backing array.
			h.flowBuf = make([]ipc.FlowSnapshotFrame, 0, h.maxBufSize)
		default:
			// Channel full (workers behind, e.g. mid-GC snapshot burst). SHED
			// rather than process inline — inline work would stall the pump
			// and cause real packet drops on the shared ring. Reuse the buffer.
			if h.pool.stats != nil {
				h.pool.stats.FlowSnapshotsShed.Add(uint64(len(h.flowBuf)))
			}
			h.flowBuf = h.flowBuf[:0]
		}
		h.lastFlush = time.Now()
		h.localStats.flows = 0
		return
	}
	for i := range h.flowBuf {
		h.shared.OnFlowSnapshot(h.flowBuf[i])
	}
	// Reset buffer (reuse backing array).
	h.flowBuf = h.flowBuf[:0]
	h.lastFlush = time.Now()

	// Flush accumulated flow count to shared stats in one atomic add.
	if h.localStats.flows > 0 {
		// Note: shared.OnFlowSnapshot already increments d.stats.Flows,
		// so we don't double-count here. The localStats.flows is for
		// future use when we fully isolate the flow processing.
		h.localStats.flows = 0
	}
}

// OnHeartbeat passes through directly (low frequency, ~1/sec).
func (h *IsolatedHandler) OnHeartbeat(hb ipc.HeartbeatFrame) {
	// Heartbeats also trigger a flow flush to bound staleness. On the pump
	// goroutine → may shed if workers are behind (never block).
	if len(h.flowBuf) > 0 {
		h.flushFlows(true)
	}
	h.shared.OnHeartbeat(hb)
}

// FlushPacketBatch satisfies ipc.PacketBatchSink for pump-level batching.
// Forwards batch counters to shared stats in a single atomic add.
func (h *IsolatedHandler) FlushPacketBatch(pkts, bytes uint64) {
	if pkts == 0 && bytes == 0 {
		return
	}
	// Also flush any pending flows to maintain bounded staleness. On the
	// pump goroutine → may shed if workers are behind (never block).
	if len(h.flowBuf) > 0 && time.Since(h.lastFlush) >= h.flushEvery {
		h.flushFlows(true)
	}
	h.shared.FlushPacketBatch(pkts, bytes)
}

// FlushProtoCountBatch satisfies ipc.ProtoCountBatchSink for pump-level
// batching of per-protocol packet counters and bandwidth drain.
func (h *IsolatedHandler) FlushProtoCountBatch(tcp, udp, icmp, ndpiClassified, ndpiFinal, ndpiRisk uint64) {
	h.shared.FlushProtoCountBatch(tcp, udp, icmp, ndpiClassified, ndpiFinal, ndpiRisk)
}

// Drain flushes all remaining buffered data. Called on shutdown — blocks
// on the async handoff so no final snapshots are lost.
func (h *IsolatedHandler) Drain() {
	if len(h.flowBuf) > 0 {
		h.flushFlows(false)
	}
}

// ───── HandlerFactory ──────────────────────────────────────────────────────

// HandlerFactory creates per-pump Handler instances for the ipc.Reader.
// When set, each pump gets its own Handler instead of sharing one.
type HandlerFactory func() ipc.Handler

// handlerPool manages a set of IsolatedHandlers and exposes a factory.
type handlerPool struct {
	shared   flowSink
	mu       sync.Mutex
	handlers []*IsolatedHandler
	closed   atomic.Bool

	// stats, when non-nil, receives the count of flow snapshots shed by the
	// pump when the async workers fall behind (FlowSnapshotsShed). Optional;
	// nil in tests that construct the pool directly.
	stats *Stats

	// Async flow-snapshot worker pool (see StartAsync). When snapCh is nil
	// the handlers process flushed batches synchronously on the pump.
	snapCh chan []ipc.FlowSnapshotFrame
	wg     sync.WaitGroup
}

// NewHandlerPool creates a factory that produces per-pump IsolatedHandlers.
// Call Close() to flush all remaining buffers on shutdown.
func NewHandlerPool(shared flowSink) *handlerPool {
	return &handlerPool{shared: shared}
}

// SetStats wires the shared Stats so shed flow-snapshot batches (async
// workers behind) are counted in FlowSnapshotsShed for observability.
func (p *handlerPool) SetStats(s *Stats) {
	p.stats = s
}

// StartAsync launches `workers` goroutines that process flushed
// flow-snapshot batches off the pump goroutines. `capBatches` is the
// channel depth (number of in-flight batches); it must comfortably absorb
// one snapshot burst worth of batches plus a GC pause. Passing workers<=0
// keeps the pool in synchronous mode (no decoupling).
func (p *handlerPool) StartAsync(workers, capBatches int) {
	if workers <= 0 {
		return
	}
	if capBatches < workers {
		capBatches = workers
	}
	p.snapCh = make(chan []ipc.FlowSnapshotFrame, capBatches)
	for i := 0; i < workers; i++ {
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			for batch := range p.snapCh {
				for j := range batch {
					p.shared.OnFlowSnapshot(batch[j])
				}
			}
		}()
	}
}

// Factory returns a HandlerFactory suitable for ipc.Reader.
func (p *handlerPool) Factory() HandlerFactory {
	return func() ipc.Handler {
		h := NewIsolatedHandler(p.shared)
		h.pool = p
		p.mu.Lock()
		p.handlers = append(p.handlers, h)
		p.mu.Unlock()
		return h
	}
}

// Close flushes all handlers and stops the async workers. Call on shutdown.
func (p *handlerPool) Close() {
	p.closed.Store(true)
	p.mu.Lock()
	for _, h := range p.handlers {
		h.Drain()
	}
	p.mu.Unlock()
	// Stop async workers after all buffers are drained into the channel.
	if p.snapCh != nil {
		close(p.snapCh)
		p.wg.Wait()
	}
}
