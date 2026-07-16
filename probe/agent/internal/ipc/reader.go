package ipc

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"runtime"
	"sync"
	"time"
)

// Handler is invoked for each decoded frame. Implementations should be fast
// (microseconds): heavy work should be queued to a downstream worker pool.
//
// IMPORTANT: PacketFrame.Bytes references SHM memory. Copy if retained past
// the handler call.
type Handler interface {
	OnPacket(PacketFrame)
	OnFlowSnapshot(FlowSnapshotFrame)
	OnHeartbeat(HeartbeatFrame)
}

// PacketBatchSink is an OPTIONAL interface a Handler can implement to
// receive batched packet-count updates from the pump instead of counting
// each packet individually inside OnPacket. When present, the pump
// accumulates goroutine-local packet/byte totals and calls
// FlushPacketBatch every ~4096 packets (or on Flow/Heartbeat boundaries).
//
// This eliminates the primary cross-core cache-line ping-pong point on
// wire-rate hot paths: previously every packet did two atomic.Uint64.Add
// on shared counters (Packets/Bytes), which serializes across all pump
// goroutines. Batching reduces that traffic by ~4000×.
//
// Callers that don't implement this interface still get correct behaviour;
// their OnPacket must handle its own counting.
type PacketBatchSink interface {
	FlushPacketBatch(pkts, bytes uint64)
}

// ProtoCountBatchSink is an OPTIONAL interface a Handler can implement to
// receive batched per-protocol packet counts from the pump. When present,
// the pump classifies each decoded packet's Protocol/nDPI fields into local
// accumulators and flushes them once per ring-batch (same cadence as
// PacketBatchSink). This eliminates per-packet atomic.Add on shared Stats
// counters (TCPPackets, UDPPackets, ICMPPackets, NdpiClassified, NdpiFinal,
// NdpiRiskFlagged) — a ~Batchsize× reduction in cross-core cache-line
// contention for these 6 counters.
type ProtoCountBatchSink interface {
	FlushProtoCountBatch(tcp, udp, icmp, ndpiClassified, ndpiFinal, ndpiRisk uint64)
}

// NopHandler discards all frames. Useful for tests or initial wiring.
type NopHandler struct{}

func (NopHandler) OnPacket(PacketFrame)             {}
func (NopHandler) OnFlowSnapshot(FlowSnapshotFrame) {}
func (NopHandler) OnHeartbeat(HeartbeatFrame)       {}

// Reader manages one goroutine per worker ring. It discovers ring files in
// `shmDir` matching the pattern `cap-w*.ring` and pumps frames into Handler.
type Reader struct {
	shmDir    string
	pattern   string
	handler   Handler
	factory   HandlerFactory // if non-nil, each pump gets its own Handler
	logger    *slog.Logger
	pollIdle  time.Duration // sleep when ring is empty
	scanEvery time.Duration // periodic rescan for new workers

	mu      sync.Mutex
	pumps   map[string]*pump // path → pump
	stopped bool

	hbShm *HeartbeatShmReader // out-of-band heartbeat poller
}

// HandlerFactory creates a per-pump Handler instance. When set via
// SetHandlerFactory, each new pump gets its own isolated Handler instead
// of sharing the Reader-level Handler. This enables shared-nothing
// architecture where each pump goroutine operates on local state with
// zero cross-core synchronization on the hot path.
type HandlerFactory func() Handler

// Config configures the Reader.
type Config struct {
	ShmDir         string        // e.g. "/dev/shm/netsentry"
	Pattern        string        // glob; default "cap-w*.ring"
	PollIdle       time.Duration // default 100µs
	RescanInterval time.Duration // default 5s
	Logger         *slog.Logger  // default slog.Default()
}

// New constructs a Reader; call Start to begin pumping.
func New(cfg Config, h Handler) *Reader {
	if cfg.Pattern == "" {
		cfg.Pattern = "cap-w*.ring"
	}
	if cfg.PollIdle == 0 {
		cfg.PollIdle = 100 * time.Microsecond
	}
	if cfg.RescanInterval == 0 {
		cfg.RescanInterval = 5 * time.Second
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if h == nil {
		h = NopHandler{}
	}
	return &Reader{
		shmDir:    cfg.ShmDir,
		pattern:   cfg.Pattern,
		handler:   h,
		logger:    cfg.Logger,
		pollIdle:  cfg.PollIdle,
		scanEvery: cfg.RescanInterval,
		pumps:     make(map[string]*pump),
	}
}

// SetHandlerFactory configures a per-pump handler factory. Must be called
// before Start. When set, each new pump gets a fresh Handler from the
// factory instead of sharing the Reader-level handler.
func (r *Reader) SetHandlerFactory(f HandlerFactory) {
	r.factory = f
}

// Start blocks until ctx is canceled. It returns the first scan error or
// ctx.Err().
func (r *Reader) Start(ctx context.Context) error {
	if err := r.rescan(); err != nil {
		return fmt.Errorf("ipc: initial scan: %w", err)
	}

	// Start out-of-band heartbeat SHM poller. Uses the shared handler
	// (not per-pump factory) because heartbeat events must go to the
	// Dispatcher regardless of isolation mode.
	h := r.handler
	if r.factory != nil {
		// For factory mode we need one dedicated handler for heartbeats.
		// The factory returns isolated handlers; we want the shared one.
		// Fall through to use r.handler which is set to the Dispatcher.
	}
	r.hbShm = NewHeartbeatShmReader(r.shmDir, h, r.logger, 1*time.Second)
	r.hbShm.Start()

	ticker := time.NewTicker(r.scanEvery)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			r.shutdown()
			return ctx.Err()
		case <-ticker.C:
			if err := r.rescan(); err != nil {
				r.logger.Warn("ipc: rescan failed", "err", err)
			}
		}
	}
}

// rescan discovers new ring files and starts pumps for them; closes pumps
// whose files have disappeared.
func (r *Reader) rescan() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped {
		return nil
	}

	matches, err := filepath.Glob(filepath.Join(r.shmDir, r.pattern))
	if err != nil {
		return err
	}

	seen := make(map[string]struct{}, len(matches))
	for _, path := range matches {
		seen[path] = struct{}{}
		if _, ok := r.pumps[path]; ok {
			continue
		}
		ring, err := OpenRing(path)
		if err != nil {
			r.logger.Warn("ipc: open ring failed", "path", path, "err", err)
			continue
		}
		// Per-pump handler: use factory if available, else shared handler.
		h := r.handler
		if r.factory != nil {
			h = r.factory()
		}
		p := newPump(path, ring, h, r.logger, r.pollIdle)
		r.pumps[path] = p
		p.start()
		r.logger.Info("ipc: pump started", "path", path,
			"capacity", ring.Capacity(), "slot_size", ring.SlotSize())
	}

	for path, p := range r.pumps {
		if _, ok := seen[path]; !ok {
			p.stop()
			delete(r.pumps, path)
			r.logger.Info("ipc: pump stopped (file removed)", "path", path)
		}
	}
	return nil
}

func (r *Reader) shutdown() {
	r.mu.Lock()
	r.stopped = true
	pumps := make([]*pump, 0, len(r.pumps))
	for _, p := range r.pumps {
		pumps = append(pumps, p)
	}
	r.pumps = nil
	r.mu.Unlock()

	for _, p := range pumps {
		p.stop()
	}
	if r.hbShm != nil {
		r.hbShm.Stop()
	}
}

// ───── pump: one goroutine per ring ──────────────────────────────────────

type pump struct {
	path    string
	ring    *Ring
	handler Handler
	// batchSink is non-nil when the Handler implements PacketBatchSink.
	// The pump then accumulates local packet/byte counters and flushes
	// them via FlushPacketBatch instead of the Handler.OnPacket doing
	// per-packet atomic increments (see PacketBatchSink comment).
	batchSink PacketBatchSink
	// protoSink is non-nil when the Handler implements ProtoCountBatchSink.
	// The pump accumulates per-protocol counters locally and flushes them
	// alongside the packet batch.
	protoSink ProtoCountBatchSink
	logger    *slog.Logger
	idle      time.Duration

	// eventfd is an optional epoll-based wakeup mechanism. When non-nil,
	// the pump uses epoll_wait (with idle as timeout) instead of
	// time.Sleep. The Rust producer signals this fd when data is pushed
	// past a watermark, enabling instant wakeup with zero idle CPU.
	// When nil, falls back to the original adaptive sleep.
	eventfd *Eventfd

	stopCh chan struct{}
	doneCh chan struct{}
}

func newPump(path string, ring *Ring, h Handler, log *slog.Logger, idle time.Duration) *pump {
	p := &pump{
		path:    path,
		ring:    ring,
		handler: h,
		logger:  log,
		idle:    idle,
		stopCh:  make(chan struct{}),
		doneCh:  make(chan struct{}),
	}
	if bs, ok := h.(PacketBatchSink); ok {
		p.batchSink = bs
	}
	if ps, ok := h.(ProtoCountBatchSink); ok {
		p.protoSink = ps
	}
	return p
}

func (p *pump) start() {
	go p.run()
}

func (p *pump) stop() {
	close(p.stopCh)
	<-p.doneCh
	if err := p.ring.Close(); err != nil {
		p.logger.Warn("ipc: ring close error", "path", p.path, "err", err)
	}
}

func (p *pump) run() {
	defer close(p.doneCh)

	// Pin to a single OS thread so per-goroutine caches (regex, map buckets,
	// small allocs) stay warm on one CPU and the ring's read_idx cache-line
	// doesn't ping-pong across cores. Cheap and safe; only affects THIS
	// goroutine's OS thread, not the whole program.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// Adaptive backoff: start with no sleep, grow to `idle` after misses.
	misses := 0
	const maxMisses = 8 // transition to sleep quickly to avoid CPU contention
	// Batch size: drain up to N frames per ring-poll to amortize the atomic
	// read_idx store (1 store per N packets instead of 1 per packet). 2048
	// slots max — at wire rate the ring is usually deep, so large batches
	// slash cache-line contention with the producer by ~N×. At low load
	// the batch is naturally smaller (only avail slots returned).
	const batchSize = 2048
	buf := make([][]byte, batchSize)

	// Enforce minimum idle to prevent spin-wait from starving capture workers.
	// On a 96-core machine with 63 capture + 63 pump threads, spin-wait
	// causes severe CPU contention. 50µs idle gives instant wakeup when data
	// arrives while using <1% CPU per pump when idle.
	idle := p.idle
	if idle == 0 {
		idle = 50 * time.Microsecond
	}

	// Goroutine-local packet/byte accumulators, flushed to the Handler's
	// PacketBatchSink after every ring-batch (once per 64 packets in
	// steady state). Zero atomic writes on the hot path for these counters.
	// When batchSink is nil (Handler doesn't opt in) these are simply unused.
	var localPkts, localBytes uint64
	// Per-protocol counters (flushed via ProtoCountBatchSink).
	var localTCP, localUDP, localICMP uint64
	var localNdpiC, localNdpiF, localNdpiR uint64

	for {
		// Cheap stop check: reserved to the miss/backoff path so the hot
		// loop (busy → dispatch) doesn't pay for it every iteration.
		n := p.ring.PopBatch(buf)
		if n == 0 {
			// Flush any residual batch so shortly-idle pumps still update
			// counters promptly (bounded staleness = one poll cycle).
			if p.batchSink != nil && localPkts > 0 {
				p.batchSink.FlushPacketBatch(localPkts, localBytes)
				localPkts = 0
				localBytes = 0
			}
			if p.protoSink != nil && (localTCP|localUDP|localICMP|localNdpiC|localNdpiF|localNdpiR) != 0 {
				p.protoSink.FlushProtoCountBatch(localTCP, localUDP, localICMP, localNdpiC, localNdpiF, localNdpiR)
				localTCP, localUDP, localICMP = 0, 0, 0
				localNdpiC, localNdpiF, localNdpiR = 0, 0, 0
			}
			select {
			case <-p.stopCh:
				return
			default:
			}
			misses++
			if misses >= maxMisses {
				if p.eventfd != nil {
					// Efficient kernel wait: blocks until producer signals
					// or timeout expires. Zero CPU while idle.
					ms := int(idle.Milliseconds())
					if ms == 0 {
						ms = 1 // eventfd needs ≥1ms granularity
					}
					p.eventfd.Wait(ms)
				} else {
					time.Sleep(idle)
				}
				misses = maxMisses // saturate
			}
			continue
		}
		misses = 0

		for i := 0; i < n; i++ {
			// dispatch() decodes the frame header and, for FrameTypePacket,
			// records the packet's OrigLen into localBytes before invoking
			// the Handler. See dispatch().
			p.dispatch(buf[i], &localPkts, &localBytes, &localTCP, &localUDP, &localICMP, &localNdpiC, &localNdpiF, &localNdpiR)
			buf[i] = nil // drop slice reference so a paused GC doesn't retain the mmap
		}
		p.ring.CommitBatch(n)
		if p.batchSink != nil {
			p.batchSink.FlushPacketBatch(localPkts, localBytes)
			localPkts = 0
			localBytes = 0
		}
		if p.protoSink != nil && (localTCP|localUDP|localICMP|localNdpiC|localNdpiF|localNdpiR) != 0 {
			p.protoSink.FlushProtoCountBatch(localTCP, localUDP, localICMP, localNdpiC, localNdpiF, localNdpiR)
			localTCP, localUDP, localICMP = 0, 0, 0
			localNdpiC, localNdpiF, localNdpiR = 0, 0, 0
		}
	}
}

func (p *pump) dispatch(slot []byte, localPkts, localBytes *uint64, localTCP, localUDP, localICMP, localNdpiC, localNdpiF, localNdpiR *uint64) {
	hdr, err := DecodeHeader(slot)
	if err != nil {
		p.logger.Warn("ipc: header decode failed", "path", p.path, "err", err)
		return
	}
	end := FrameHeaderSize + int(hdr.PayloadLen)
	if end > len(slot) {
		p.logger.Warn("ipc: payload truncated",
			"path", p.path, "have", len(slot), "want", end)
		return
	}
	payload := slot[FrameHeaderSize:end]

	switch hdr.Type {
	case FrameTypePacket:
		pf, err := DecodePacket(hdr, payload)
		if err != nil {
			p.logger.Warn("ipc: packet decode failed", "path", p.path, "err", err)
			return
		}
		// Accumulate into the pump-local packet/byte counters. When the
		// Handler implements PacketBatchSink these are flushed once per
		// ring-batch (≈64 packets) via a single atomic add, instead of
		// twice per packet — a ~64× reduction in cross-core atomic
		// traffic on the hot path.
		if p.batchSink != nil {
			*localPkts++
			*localBytes += uint64(pf.OrigLen)
		}
		// Per-protocol classification into local accumulators.
		if p.protoSink != nil {
			switch pf.Protocol {
			case 6:
				*localTCP++
			case 17:
				*localUDP++
			case 1, 58:
				*localICMP++
			}
			if pf.AppProto != 0 || pf.MasterProto != 0 {
				*localNdpiC++
			}
			if pf.NdpiFlags&NdpiFlagFinal != 0 {
				*localNdpiF++
			}
			if pf.NdpiRisk != 0 {
				*localNdpiR++
			}
		}
		p.handler.OnPacket(pf)
	case FrameTypeFlowSnapshot:
		f, err := DecodeFlowSnapshot(hdr, payload)
		if err != nil {
			p.logger.Warn("ipc: flow_snapshot decode failed", "path", p.path, "err", err)
			return
		}
		p.handler.OnFlowSnapshot(f)
	case FrameTypeHeartbeat:
		hb, err := DecodeHeartbeat(hdr, payload)
		if err != nil {
			p.logger.Warn("ipc: heartbeat decode failed", "path", p.path, "err", err)
			return
		}
		p.handler.OnHeartbeat(hb)
	default:
		p.logger.Warn("ipc: unknown frame type", "path", p.path, "type", uint16(hdr.Type))
	}
}
