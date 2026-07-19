// manager.go — manages the lifecycle of online flow feature accumulators.
//
// The Manager owns a map[flowHash]*FlowAccumulator, creates accumulators on
// first packet, feeds every subsequent packet, and finalizes + emits features
// when flows close (FIN/RST) or idle-timeout. A background Sweep goroutine
// runs periodically to evict stale flows.
//
// Thread-safety: designed to be called from a single shard (per-shard
// Dispatcher). No internal locking needed — the sharded architecture ensures
// all packets for a given flow_hash arrive on the same goroutine.

package flowfeat

import (
	"context"
	"log/slog"
	"time"

	"netsentry/probe/agent/pkg/model"
)

// Emitter is the callback for flushing finalized flow features.
// Typically wired to store.ClickHouse.PushFlowFeature.
type Emitter func(*model.FlowFeature)

// Manager manages all active flow accumulators for one shard.
type Manager struct {
	cfg   Config
	flows map[uint64]*FlowAccumulator
	emit  Emitter
	log   *slog.Logger

	// Host-pair last-seen tracking for time_since_last_conn feature.
	hostPairLastSeen map[string]uint64 // "srcIP|dstIP" → last close timestamp (ns)

	// Stats
	Created   uint64
	Finalized uint64
	Evicted   uint64
}

// NewManager creates a Manager with the given config and emitter callback.
func NewManager(cfg Config, emit Emitter, log *slog.Logger) *Manager {
	if cfg.FFTTopN <= 0 {
		cfg.FFTTopN = 10
	}
	if cfg.MaxIATSamples <= 0 {
		cfg.MaxIATSamples = 10000
	}
	if cfg.IdleTimeout <= 0 {
		cfg.IdleTimeout = 120 * time.Second
	}
	if cfg.TDigestComp <= 0 {
		cfg.TDigestComp = 100
	}
	return &Manager{
		cfg:              cfg,
		flows:            make(map[uint64]*FlowAccumulator, 4096),
		emit:             emit,
		log:              log,
		hostPairLastSeen: make(map[string]uint64, 1024),
	}
}

// Observe processes a single packet. Creates a new accumulator if this is
// the first packet for the flow. Returns quickly (~100ns for counter updates).
func (m *Manager) Observe(pi *PacketInfo) {
	acc, ok := m.flows[pi.FlowHash]
	if !ok {
		// New flow — check capacity limit.
		if m.cfg.MaxFlows > 0 && len(m.flows) >= m.cfg.MaxFlows {
			// At capacity. Skip this flow to prevent OOM.
			return
		}
		acc = NewAccumulator(pi.FlowHash, pi, m.cfg)
		// Set time_since_last_conn from host-pair tracking.
		hpKey := pi.SrcIP + "|" + pi.DstIP
		if lastNs, found := m.hostPairLastSeen[hpKey]; found && pi.TsNs > lastNs {
			acc.timeSinceLastConn = float64(pi.TsNs-lastNs) / 1e9
		}
		m.flows[pi.FlowHash] = acc
		m.Created++
	}
	acc.Observe(pi)

	// Check for TCP close — finalize immediately.
	if acc.IsClosed() {
		m.finalizeFlow(pi.FlowHash, acc)
	}
}

// OnFlowFinal is called when the capture engine signals a flow is final
// (NdpiFlagFinal set on FlowSnapshotFrame). If we have an accumulator
// for this flow, finalize it.
func (m *Manager) OnFlowFinal(flowHash uint64) {
	if acc, ok := m.flows[flowHash]; ok {
		m.finalizeFlow(flowHash, acc)
	}
}

// finalizeFlow emits the feature vector and removes the accumulator.
func (m *Manager) finalizeFlow(flowHash uint64, acc *FlowAccumulator) {
	ff := acc.Finalize()
	m.emit(ff)
	m.Finalized++

	// Update host-pair last-seen for time_since_last_conn.
	hpKey := acc.srcIP + "|" + acc.dstIP
	m.hostPairLastSeen[hpKey] = acc.lastTsNs
	// Also reverse direction
	hpKeyRev := acc.dstIP + "|" + acc.srcIP
	m.hostPairLastSeen[hpKeyRev] = acc.lastTsNs

	delete(m.flows, flowHash)
}

// Sweep evicts flows that have been idle for longer than IdleTimeout.
// Called periodically by the background sweeper (not on the hot path).
func (m *Manager) Sweep(nowNs uint64) {
	idleThreshNs := uint64(m.cfg.IdleTimeout.Nanoseconds())
	var toEvict []uint64

	for fh, acc := range m.flows {
		if nowNs > acc.LastSeenNs() && (nowNs-acc.LastSeenNs()) > idleThreshNs {
			toEvict = append(toEvict, fh)
		}
	}

	for _, fh := range toEvict {
		acc := m.flows[fh]
		m.finalizeFlow(fh, acc)
		m.Evicted++
	}

	// Also sweep stale host-pair entries (older than 10× idle timeout)
	// to prevent unbounded growth.
	hpThreshNs := idleThreshNs * 10
	for k, lastNs := range m.hostPairLastSeen {
		if nowNs > lastNs && (nowNs-lastNs) > hpThreshNs {
			delete(m.hostPairLastSeen, k)
		}
	}
}

// FlushAll finalizes all remaining flows (used at shutdown).
func (m *Manager) FlushAll() {
	for fh, acc := range m.flows {
		m.finalizeFlow(fh, acc)
	}
}

// ActiveFlows returns the number of currently tracked flows.
func (m *Manager) ActiveFlows() int { return len(m.flows) }

// RunSweeper starts a background goroutine that calls Sweep periodically.
// Blocks until ctx is cancelled.
func (m *Manager) RunSweeper(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	t := time.NewTicker(interval)
	defer t.Stop()

	m.log.Info("flowfeat: online sweep started",
		"interval", interval, "idle_timeout", m.cfg.IdleTimeout, "max_flows", m.cfg.MaxFlows)

	for {
		select {
		case <-ctx.Done():
			m.log.Info("flowfeat: online sweep stopping, flushing remaining flows",
				"active", len(m.flows), "finalized", m.Finalized, "evicted", m.Evicted)
			m.FlushAll()
			return
		case now := <-t.C:
			m.Sweep(uint64(now.UnixNano()))
		}
	}
}
