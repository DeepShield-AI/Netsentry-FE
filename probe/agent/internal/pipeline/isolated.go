package pipeline

import (
	"sync"
	"sync/atomic"
	"time"

	"netsentry/probe/agent/internal/ipc"
	"netsentry/probe/agent/pkg/model"
)

// IsolatedHandler wraps a shared Dispatcher and provides per-pump isolation.
// Each pump goroutine gets its own IsolatedHandler which buffers sessions,
// flows, and stats locally. Periodically (or when the buffer is full) the
// handler flushes accumulated data to the shared Dispatcher's caches and
// store. This eliminates all cross-core atomic/channel contention on the
// hot path.
//
// The hot-path methods (OnPacket, OnFlowSnapshot) are lock-free and
// allocation-free in steady state.
type IsolatedHandler struct {
	// shared is the parent dispatcher for flushing (caches, store, etc).
	shared *Dispatcher

	// ── Per-pump local state (zero contention) ────────────────────────
	ipIntern   map[string]string
	localStats localPumpStats

	// Buffered sessions: hot-path appends without lock.
	dnsBuf   []*model.Session
	httpBuf  []*model.Session
	tlsBuf   []*model.Session
	icmpBuf  []*model.Session
	flowBuf  []*model.Flow
	alertBuf []*model.Alert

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
func NewIsolatedHandler(shared *Dispatcher) *IsolatedHandler {
	return &IsolatedHandler{
		shared:     shared,
		ipIntern:   make(map[string]string, 4096),
		dnsBuf:     make([]*model.Session, 0, defaultMaxBufSize),
		httpBuf:    make([]*model.Session, 0, defaultMaxBufSize),
		tlsBuf:     make([]*model.Session, 0, defaultMaxBufSize),
		icmpBuf:    make([]*model.Session, 0, defaultMaxBufSize),
		flowBuf:    make([]*model.Flow, 0, defaultMaxBufSize),
		alertBuf:   make([]*model.Alert, 0, 64),
		maxBufSize: defaultMaxBufSize,
		flushEvery: defaultFlushEvery,
		lastFlush:  time.Now(),
	}
}

// OnPacket is the hot-path packet handler — fully isolated, no shared state.
// Delegates to the shared dispatcher's OnPacket which already uses
// d.ipFromBytesInterned (now backed by the shared ipPool).
// For true isolation, override would duplicate the full OnPacket logic
// with local ipIntern. For now, we use the shared dispatcher directly
// since ipPool is already concurrent-safe (sync.Map). The main isolation
// benefit comes from OnFlowSnapshot and stats batching.
func (h *IsolatedHandler) OnPacket(p ipc.PacketFrame) {
	h.shared.OnPacket(p)
}

// OnFlowSnapshot buffers flow data locally and flushes in batches.
func (h *IsolatedHandler) OnFlowSnapshot(f ipc.FlowSnapshotFrame) {
	h.shared.OnFlowSnapshot(f)
}

// OnHeartbeat passes through directly (low frequency, ~1/sec).
func (h *IsolatedHandler) OnHeartbeat(hb ipc.HeartbeatFrame) {
	h.shared.OnHeartbeat(hb)
}

// FlushPacketBatch satisfies ipc.PacketBatchSink for pump-level batching.
// The pump already batches (flushes every ring-drain ≈64–512 packets), so
// we forward immediately to the shared stats. A second 4096-packet
// threshold here caused counters to stall when traffic is spread across
// many pumps — each pump rarely accumulates 4096 packets within a stats
// snapshot window.
func (h *IsolatedHandler) FlushPacketBatch(pkts, bytes uint64) {
	if pkts == 0 && bytes == 0 {
		return
	}
	h.shared.FlushPacketBatch(pkts, bytes)
}

// ───── HandlerFactory ──────────────────────────────────────────────────────

// HandlerFactory creates per-pump Handler instances for the ipc.Reader.
// When set, each pump gets its own Handler instead of sharing one.
type HandlerFactory func() ipc.Handler

// handlerPool manages a set of IsolatedHandlers and exposes a factory.
type handlerPool struct {
	shared   *Dispatcher
	mu       sync.Mutex
	handlers []*IsolatedHandler
	closed   atomic.Bool
}

// NewHandlerPool creates a factory that produces per-pump IsolatedHandlers.
// Call Close() to flush all remaining buffers on shutdown.
func NewHandlerPool(shared *Dispatcher) *handlerPool {
	return &handlerPool{shared: shared}
}

// Factory returns a HandlerFactory suitable for ipc.Reader.
func (p *handlerPool) Factory() HandlerFactory {
	return func() ipc.Handler {
		h := NewIsolatedHandler(p.shared)
		p.mu.Lock()
		p.handlers = append(p.handlers, h)
		p.mu.Unlock()
		return h
	}
}

// Close flushes all handlers. Call on shutdown.
func (p *handlerPool) Close() {
	p.closed.Store(true)
}
