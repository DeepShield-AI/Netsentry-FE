// sharded.go: 方案 B — 按 flow_hash 分片的 Dispatcher。
//
// 背景 / 问题:
//   capture 端的 fanout 并不保证「同一条流的所有包落到同一个 ring/pump」:
//     - AF_PACKET 用 PACKET_FANOUT_CPU (按收包 CPU 分流, 与流无关)
//     - AF_XDP 用网卡 RSS (大体按流, 但双向的两个半流可能落到不同队列)
//   因此单个共享 Dispatcher 里的「每流状态」(TCP 重组、DNS/HTTP 配对、
//   SYN/SYN-ACK 时延跟踪、连接累计字节表、审计去重表) 会被多个 pump
//   goroutine 并发访问, 靠单把 mutex 串行化, 在高包速下成为竞争热点。
//
// 方案 B 的做法:
//   在 agent 内部按 flow_hash % K 把包路由到 K 个独立的子 Dispatcher。
//   同一条流 (相同 flow_hash) 恒定落到同一个子 Dispatcher, 于是每个子分片
//   的「每流状态」相互隔离, 单把锁上的竞争降到原来的 1/K。
//
// 分片 vs 共享:
//   每分片独占 (隔离, 消除跨核竞争):
//     - reassembly.Manager (TCP 重组)
//     - dnsCorr / httpCorr  (请求/响应配对, New() 内按分片各建一份)
//     - tcpConn / tlsHandshake (连接/握手时延跟踪)
//     - connMaxBytes/connMaxPkts + connMaxMu (连接累计字节, New() 内各建一份)
//     - synthSeenMap + synthMu (审计去重)
//   全局共享 (跨分片单例, 因为它们做的是全局聚合, 且本就线程安全):
//     - stats / caches / store / limiter
//     - trafficStats / vpnDetector / portScan / volumeBaseline
//     - ipMacWatcher / ja3Store / intelEnricher
//
// 正确性: 路由键是 flow_hash, 与包从哪个 pump 进来无关, 因此无论 capture
// 端 fanout 如何分流, 同一条流始终由同一个子分片处理, 重组/配对状态一致。
// 全局共享组件在分片前就已被多个 pump 并发访问 (单 Dispatcher + 多 pump),
// 本就线程安全, 继续共享不引入新的竞争。

package pipeline

import (
	"context"
	"log/slog"
	"net"
	"runtime"
	"sync"
	"time"

	"netsentry/probe/agent/internal/alert"
	"netsentry/probe/agent/internal/anomaly"
	"netsentry/probe/agent/internal/correlate"
	"netsentry/probe/agent/internal/flowfeat"
	"netsentry/probe/agent/internal/intel"
	"netsentry/probe/agent/internal/intel/ja3"
	"netsentry/probe/agent/internal/ipc"
	"netsentry/probe/agent/internal/reassembly"
	"netsentry/probe/agent/internal/store"
	"netsentry/probe/agent/internal/trafficstats"
	"netsentry/probe/agent/internal/vpndetect"
	"netsentry/probe/agent/pkg/model"
)

// flowSink is the subset of Dispatcher behaviour that the IPC pump layer
// (IsolatedHandler / handlerPool) depends on. Both *Dispatcher and
// *ShardedDispatcher implement it, so the pump layer can drive either a
// single dispatcher or a sharded one transparently.
type flowSink interface {
	OnPacket(ipc.PacketFrame)
	OnFlowSnapshot(ipc.FlowSnapshotFrame)
	OnHeartbeat(ipc.HeartbeatFrame)
	FlushPacketBatch(pkts, bytes uint64)
	FlushProtoCountBatch(tcp, udp, icmp, ndpiClassified, ndpiFinal, ndpiRisk uint64)
}

// Compile-time assertions that both dispatchers satisfy flowSink.
var (
	_ flowSink = (*Dispatcher)(nil)
	_ flowSink = (*ShardedDispatcher)(nil)
)

// ShardedDispatcher fans packets/flows out to K independent child
// Dispatchers keyed by flow_hash, isolating per-flow state while sharing
// global aggregators. It implements ipc.Handler + ipc.PacketBatchSink.
type ShardedDispatcher struct {
	shards []*Dispatcher
	reasms []*reassembly.Manager
	mask   uint64 // len(shards)-1; len(shards) is always a power of two

	// Shared detector refs, retained so SweepDetectors can tick the
	// global (non-sharded) detectors exactly once instead of K times
	// (volumeBaseline.Tick emits alerts — ticking it per shard would
	// duplicate every spike alert K-fold).
	portScan       *anomaly.PortScanDetector
	volumeBaseline *anomaly.VolumeBaseline
	vpnDetector    *vpndetect.Detector
}

// DefaultShardCount returns a sensible shard count for this host: the
// largest power of two ≤ GOMAXPROCS, clamped to [1, 64]. Powers of two
// let the hot-path router use a mask instead of a modulo.
func DefaultShardCount() int {
	n := runtime.GOMAXPROCS(0)
	if n < 1 {
		n = 1
	}
	k := 1
	for k*2 <= n {
		k *= 2
	}
	if k > 64 {
		k = 64
	}
	return k
}

// NewSharded builds a ShardedDispatcher with `shards` child Dispatchers
// (rounded down to a power of two, min 1). caches/stats/st/lim are shared
// across all children; each child gets its own reassembly manager and
// connect-latency trackers. DNS/HTTP correlators and the connMax/synthSeen
// maps are created per-child inside New()/lazily, so they are isolated too.
//
// With shards == 1 this degenerates to a single dispatcher (same behaviour
// as pipeline.New) but wrapped so the call sites stay uniform.
func NewSharded(shards int, caches *Caches, stats *Stats, st store.Store, lim *alert.RateLimiter) *ShardedDispatcher {
	if shards < 1 {
		shards = 1
	}
	// Round down to a power of two so the router can mask.
	k := 1
	for k*2 <= shards {
		k *= 2
	}

	sd := &ShardedDispatcher{
		shards: make([]*Dispatcher, k),
		reasms: make([]*reassembly.Manager, k),
		mask:   uint64(k - 1),
	}
	for i := 0; i < k; i++ {
		rm := reassembly.New()
		d := New(caches, stats, rm, st, lim)
		// Per-shard connect-latency trackers (isolated). The shared
		// instances that main.go might pass to SetConnLatencyTrackers
		// are intentionally ignored — see that method.
		d.SetConnLatencyTrackers(correlate.NewTCPConnTracker(0), correlate.NewTLSHandshakeTracker(0))
		sd.shards[i] = d
		sd.reasms[i] = rm
	}
	return sd
}

// ShardCount returns the number of active shards (a power of two).
func (s *ShardedDispatcher) ShardCount() int { return len(s.shards) }

// ───── ipc.Handler + PacketBatchSink (hot path) ───────────────────────────

// OnPacket routes by flow_hash so every packet of a given flow reaches the
// same shard, keeping that shard's reassembly/correlation state consistent.
func (s *ShardedDispatcher) OnPacket(p ipc.PacketFrame) {
	s.shards[p.FlowHash&s.mask].OnPacket(p)
}

// OnFlowSnapshot routes by flow_hash for the same reason (per-connection
// byte deltas and audit dedup live on the target shard).
func (s *ShardedDispatcher) OnFlowSnapshot(f ipc.FlowSnapshotFrame) {
	s.shards[f.FlowHash&s.mask].OnFlowSnapshot(f)
}

// OnHeartbeat always goes to shard 0. Heartbeat delta accounting lives on
// the SHARED *Stats (guarded by stats.workerMu), so routing to a single
// consistent shard avoids inflating the heartbeat counter K-fold.
func (s *ShardedDispatcher) OnHeartbeat(hb ipc.HeartbeatFrame) {
	s.shards[0].OnHeartbeat(hb)
}

// FlushPacketBatch publishes pump-local packet/byte counters to the shared
// stats via shard 0 (all shards share the same *Stats).
func (s *ShardedDispatcher) FlushPacketBatch(pkts, bytes uint64) {
	s.shards[0].FlushPacketBatch(pkts, bytes)
}

// FlushProtoCountBatch publishes pump-local per-protocol counters to the
// shared stats via shard 0, and drains all shards' bandwidth buffers.
func (s *ShardedDispatcher) FlushProtoCountBatch(tcp, udp, icmp, ndpiClassified, ndpiFinal, ndpiRisk uint64) {
	s.shards[0].FlushProtoCountBatch(tcp, udp, icmp, ndpiClassified, ndpiFinal, ndpiRisk)
	// Drain bandwidth buffers on other shards too (shard 0 already drained
	// inside its FlushProtoCountBatch). Packets routed to shard N accumulate
	// bandwidth there; this periodic drain ensures they reach trafficStats.
	for i := 1; i < len(s.shards); i++ {
		s.shards[i].flushBandwidthBuf()
	}
}

// ───── Reassembly lifecycle ────────────────────────────────────────────────

// RunReassembly starts every shard's background reassembly sweeper and
// returns a channel that receives once all sweepers have exited (on ctx
// cancel). Mirrors the single-manager `go reasm.Run(ctx)` pattern.
func (s *ShardedDispatcher) RunReassembly(ctx context.Context) <-chan error {
	done := make(chan error, 1)
	var wg sync.WaitGroup
	for _, rm := range s.reasms {
		wg.Add(1)
		go func(m *reassembly.Manager) {
			defer wg.Done()
			_ = m.Run(ctx)
		}(rm)
	}
	go func() {
		wg.Wait()
		done <- ctx.Err()
	}()
	return done
}

// ───── Periodic sweeps ─────────────────────────────────────────────────────

// SweepCorrelators sweeps each shard's DNS/HTTP correlators (per-shard state).
func (s *ShardedDispatcher) SweepCorrelators(now time.Time) {
	for _, d := range s.shards {
		d.SweepCorrelators(now)
	}
}

// SweepDetectors sweeps per-shard trackers (tcpConn/tlsHandshake) on every
// shard, then ticks the SHARED detectors exactly once. Ticking the shared
// volumeBaseline per shard would emit each spike alert K times.
func (s *ShardedDispatcher) SweepDetectors(now time.Time) {
	for _, d := range s.shards {
		if d.tcpConn != nil {
			d.tcpConn.Sweep(now)
		}
		if d.tlsHandshake != nil {
			d.tlsHandshake.Sweep(now)
		}
	}
	if s.portScan != nil {
		s.portScan.Sweep(now)
	}
	if s.volumeBaseline != nil {
		for _, spike := range s.volumeBaseline.Tick(now) {
			s.shards[0].emitVolumeSpikeAlert(spike)
		}
	}
	if s.vpnDetector != nil {
		s.vpnDetector.Sweep()
	}
}

// ───── Configuration forwarding (all shards) ───────────────────────────────
// Global/config setters simply forward the SAME value/pointer to every
// shard. Shared aggregators (trafficStats/vpnDetector/anomaly/ipMacWatcher)
// are single instances reused across shards.

func (s *ShardedDispatcher) SetLocalIPs(ips []string) {
	for _, d := range s.shards {
		d.SetLocalIPs(ips)
	}
}

func (s *ShardedDispatcher) SetLocalCIDRs(cidrs []*net.IPNet) {
	for _, d := range s.shards {
		d.SetLocalCIDRs(cidrs)
	}
}

func (s *ShardedDispatcher) SetStoreL2Frames(on bool) {
	for _, d := range s.shards {
		d.SetStoreL2Frames(on)
	}
}

func (s *ShardedDispatcher) SetParseLevel(level uint8) {
	for _, d := range s.shards {
		d.SetParseLevel(level)
	}
}

func (s *ShardedDispatcher) SetMedia(media string) {
	for _, d := range s.shards {
		d.SetMedia(media)
	}
}

func (s *ShardedDispatcher) SetFlowFilter(enabled bool, minPkts, minBytes int) {
	for _, d := range s.shards {
		d.SetFlowFilter(enabled, minPkts, minBytes)
	}
}

func (s *ShardedDispatcher) SetFlowFilterIgnorePorts(ports []int) {
	for _, d := range s.shards {
		d.SetFlowFilterIgnorePorts(ports)
	}
}

func (s *ShardedDispatcher) SetAlertMinSeverity(sev string) {
	for _, d := range s.shards {
		d.SetAlertMinSeverity(sev)
	}
}

func (s *ShardedDispatcher) SetJA3Store(store *ja3.Store) {
	for _, d := range s.shards {
		d.SetJA3Store(store)
	}
}

func (s *ShardedDispatcher) SetIPMACWatcher(w *alert.IPMACWatcher) {
	for _, d := range s.shards {
		d.SetIPMACWatcher(w)
	}
}

func (s *ShardedDispatcher) SetTrafficStats(a *trafficstats.Aggregator) {
	for _, d := range s.shards {
		d.SetTrafficStats(a)
	}
}

func (s *ShardedDispatcher) SetIntelEnricher(e *intel.Enricher) {
	for _, d := range s.shards {
		d.SetIntelEnricher(e)
	}
}

func (s *ShardedDispatcher) SetSegmentLookup(fn func(firstNs, lastNs int64) []uint32) {
	for _, d := range s.shards {
		d.SetSegmentLookup(fn)
	}
}

// SetConnLatencyTrackers is a no-op on the sharded dispatcher: each shard
// already owns isolated trackers created in NewSharded. Accepting (and
// ignoring) the shared instances main.go builds keeps that call site
// unchanged while preserving per-shard isolation — sharing one tracker
// across shards would reintroduce the very lock contention we removed.
func (s *ShardedDispatcher) SetConnLatencyTrackers(_ *correlate.TCPConnTracker, _ *correlate.TLSHandshakeTracker) {
}

// SetVPNDetector shares one detector across all shards (retained for
// single-tick sweeping in SweepDetectors).
func (s *ShardedDispatcher) SetVPNDetector(det *vpndetect.Detector) {
	s.vpnDetector = det
	for _, d := range s.shards {
		d.SetVPNDetector(det)
	}
}

// SetAnomalyDetectors shares port-scan + volume-baseline detectors across
// shards (retained for single-tick sweeping in SweepDetectors).
func (s *ShardedDispatcher) SetAnomalyDetectors(ps *anomaly.PortScanDetector, vb *anomaly.VolumeBaseline) {
	s.portScan = ps
	s.volumeBaseline = vb
	for _, d := range s.shards {
		d.SetAnomalyDetectors(ps, vb)
	}
}

// IntelEnricher returns the shared enricher (identical across shards).
func (s *ShardedDispatcher) IntelEnricher() *intel.Enricher {
	return s.shards[0].IntelEnricher()
}

// SetIOCPuller shares one IOC puller across all shards. Each shard gets
// the same pointer so O(1) map lookups hit the same cached IOC set.
func (s *ShardedDispatcher) SetIOCPuller(p *intel.Puller) {
	for _, d := range s.shards {
		d.SetIOCPuller(p)
	}
}

// SetIOCHitDir sets the IOC hit output directory on all shards. Only
// shard 0 actually writes (others have iocHitDir="" to avoid duplicate
// writes), but all shards need iocPuller set for matching.
func (s *ShardedDispatcher) SetIOCHitDir(dir string) {
	if len(s.shards) > 0 {
		s.shards[0].SetIOCHitDir(dir)
	}
}

// TrafficStats returns the shared traffic aggregator (identical across shards).
func (s *ShardedDispatcher) TrafficStats() *trafficstats.Aggregator {
	return s.shards[0].TrafficStats()
}

// SetFlowFeatManagers creates and installs per-shard flow feature managers.
// Each shard gets its own Manager (no cross-shard locking) with a shared
// emitter that pushes features to the store.
func (s *ShardedDispatcher) SetFlowFeatManagers(cfg flowfeat.Config, st store.Store, log func(int) *slog.Logger) {
	for i, d := range s.shards {
		mgr := flowfeat.NewManager(cfg, func(f *model.FlowFeature) {
			st.PushFlowFeature(f)
		}, log(i))
		d.SetFlowFeatManager(mgr)
	}
}

// RunFlowFeatSweepers starts per-shard background sweepers. Blocks until ctx
// is cancelled. All sweepers run in separate goroutines; the returned channel
// signals when all have exited.
func (s *ShardedDispatcher) RunFlowFeatSweepers(ctx context.Context, interval time.Duration) <-chan struct{} {
	done := make(chan struct{})
	var wg sync.WaitGroup
	for _, d := range s.shards {
		mgr := d.FlowFeatManager()
		if mgr == nil {
			continue
		}
		wg.Add(1)
		go func(m *flowfeat.Manager) {
			defer wg.Done()
			m.RunSweeper(ctx, interval)
		}(mgr)
	}
	go func() {
		wg.Wait()
		close(done)
	}()
	return done
}
