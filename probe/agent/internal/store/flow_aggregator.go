package store

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"netsentry/probe/agent/pkg/model"
)

// FlowAggregator accumulates per-flow_hash snapshots and flushes one
// aggregated row per active flow every flushInterval (default 30s).
// This reduces session_flows volume by ~25x compared to writing every
// snapshot directly.
//
// Metrics aggregated:
//   - packet_count, bytes_count: sum of all snapshots
//   - duration_ms: max across all snapshots
//   - timestamp: latest snapshot timestamp
//   - nDPI fields (master_proto, app_proto, category, ndpi_risk, ndpi_final,
//     host): latest non-empty/non-zero values (nDPI refines over time)
//   - segment_ids: latest non-empty
//   - process info: latest non-empty
type FlowAggregator struct {
	mu            sync.Mutex
	buckets       map[uint64]*flowAccum
	flushInterval time.Duration
	store         Store
}

type flowAccum struct {
	latest *model.Flow
	pktSum uint64
	bytSum uint64
	maxDur uint32
	count  int
}

// NewFlowAggregator creates a flow aggregator that flushes to the given
// store every interval. If interval <= 0, defaults to 30s.
func NewFlowAggregator(store Store, interval time.Duration) *FlowAggregator {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	return &FlowAggregator{
		buckets:       make(map[uint64]*flowAccum),
		flushInterval: interval,
		store:         store,
	}
}

// Push accumulates a flow snapshot. The flow is merged into the bucket
// keyed by flow_hash.
func (a *FlowAggregator) Push(f *model.Flow) {
	if f == nil || f.FlowHash == 0 {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	acc, ok := a.buckets[f.FlowHash]
	if !ok {
		acc = &flowAccum{latest: f}
		a.buckets[f.FlowHash] = acc
	}

	acc.count++
	acc.pktSum += f.PacketCount
	acc.bytSum += f.BytesCount
	if f.DurationMs > acc.maxDur {
		acc.maxDur = f.DurationMs
	}

	// Keep latest snapshot as base, but update nDPI/process fields if
	// the new snapshot has richer info.
	latest := acc.latest
	if f.Timestamp.After(latest.Timestamp) {
		acc.latest = f
		// Preserve accumulated sums on the latest snapshot
		f.PacketCount = acc.pktSum
		f.BytesCount = acc.bytSum
		f.DurationMs = acc.maxDur
	} else {
		// Older snapshot — just accumulate counters, but maybe enrich nDPI
		if latest.MasterProto == "" && f.MasterProto != "" {
			latest.MasterProto = f.MasterProto
		}
		if latest.AppProto == "" && f.AppProto != "" {
			latest.AppProto = f.AppProto
		}
		if latest.Category == "" && f.Category != "" {
			latest.Category = f.Category
		}
		if latest.Host == "" && f.Host != "" {
			latest.Host = f.Host
		}
		if latest.NdpiRisk == 0 && f.NdpiRisk != 0 {
			latest.NdpiRisk = f.NdpiRisk
		}
		if !latest.NdpiFinal && f.NdpiFinal {
			latest.NdpiFinal = f.NdpiFinal
		}
		if len(latest.SegmentIDs) == 0 && len(f.SegmentIDs) > 0 {
			latest.SegmentIDs = f.SegmentIDs
		}
		if latest.ProcessName == "" && f.ProcessName != "" {
			latest.ProcessName = f.ProcessName
			latest.ProcessPID = f.ProcessPID
			latest.ProcessExe = f.ProcessExe
		}
		// Update accumulated counters on latest
		latest.PacketCount = acc.pktSum
		latest.BytesCount = acc.bytSum
		latest.DurationMs = acc.maxDur
	}
}

// Run starts the periodic flush loop. Blocks until ctx is cancelled.
// On cancellation, flushes remaining buckets.
func (a *FlowAggregator) Run(ctx context.Context) {
	ticker := time.NewTicker(a.flushInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			a.Flush()
			return
		case <-ticker.C:
			a.Flush()
		}
	}
}

// Flush emits all accumulated flows to the store and resets buckets.
func (a *FlowAggregator) Flush() {
	a.mu.Lock()
	buckets := a.buckets
	a.buckets = make(map[uint64]*flowAccum)
	a.mu.Unlock()

	if len(buckets) == 0 {
		return
	}

	count := 0
	for _, acc := range buckets {
		a.store.PushFlow(acc.latest)
		count++
	}

	slog.Debug("flow aggregator flushed",
		"flows", count,
		"interval", a.flushInterval.String(),
	)
}

// PendingCount returns the number of accumulated flows waiting for next flush.
func (a *FlowAggregator) PendingCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.buckets)
}
