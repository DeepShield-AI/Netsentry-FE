// dispatcher.go: M1 实现 — 把 IPC frame 路由到 parser，把解析结果存到 cache。
//
// 设计原则：
//   - 同步执行，handler 内完成解析；不 spawn goroutine（避免 NetVisor 的"每包
//     5-7 个 goroutine"反模式）。
//   - 解析失败静默丢弃（绝大多数包不是 DNS/HTTP），错误数走 metrics 计数器。
//   - PacketFrame.Bytes 是 mmap 借用，handler 退出即失效；parser 同步消费没问题，
//     但塞进 cache 的 *model.Session 不能引用任何 mmap 字节（Session 只有结构化
//     字段，没有 raw bytes，天然安全）。
//
// 不在这层做的事：
//   - TCP 流重组（M1-S2 单独包 reassembly/）
//   - 异步 worker pool（M2 引入：当 store/alert 加重后再拆 channel）
//   - intel 黑名单 lookup（M1 的下一步，在这个 dispatcher 里加一行调用即可）

package pipeline

import (
	"fmt"
	"hash/fnv"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"netsentry/probe/agent/internal/alert"
	"netsentry/probe/agent/internal/anomaly"
	"netsentry/probe/agent/internal/anomaly/mazu"
	"netsentry/probe/agent/internal/cache"
	"netsentry/probe/agent/internal/correlate"
	"netsentry/probe/agent/internal/intel"
	"netsentry/probe/agent/internal/intel/ja3"
	"netsentry/probe/agent/internal/ipc"
	"netsentry/probe/agent/internal/parser"
	"netsentry/probe/agent/internal/procattr"
	"netsentry/probe/agent/internal/reassembly"
	"netsentry/probe/agent/internal/store"
	"netsentry/probe/agent/internal/trafficstats"
	"netsentry/probe/agent/internal/vpndetect"
	"netsentry/probe/agent/pkg/model"
)

// Caches 持有按协议分类的 ring buffer。容量在 New 时配置。
type Caches struct {
	DNS    *cache.Ring[model.Session]
	HTTP   *cache.Ring[model.Session]
	ICMP   *cache.Ring[model.Session]
	TLS    *cache.Ring[model.Session] // M1-S2: 经 reassembly 后解析的 TLS 会话
	Alerts *cache.Ring[model.Alert]   // M1-S3: 最近告警，供 dashboard 直接查看

	// M1-S3.1: Flows ring caches all nDPI-classified flows. This is what
	// surfaces the long tail of protocols (SSH/QUIC/SMB/Tor/...) that the
	// agent does not have a dedicated parser for — nDPI gave us a name
	// and we want the dashboard to display it.
	Flows *cache.Ring[model.Flow]

	// L2Events is a dedicated ring for L2-only frames (ARP/LLDP/STP/EAPOL
	// etc.) that have no IP layer. These are per-packet events, much rarer
	// than flow snapshots, so they need their own ring to avoid being
	// immediately overwritten by the flood of IP flow snapshots.
	L2Events *cache.Ring[model.Flow]

	// M1-S3.2: paired request/response transactions. Populated by the
	// correlator after every successful query+response match (or TTL
	// timeout). DNSTx is keyed on (5-tuple, txid); HTTPTx pairs FIFO
	// within a TCP flow.
	DNSTx  *cache.Ring[model.DNSTransaction]
	HTTPTx *cache.Ring[model.HTTPTransaction]
}

// CacheCaps holds every in-memory ring capacity. All fields are entry
// counts; zero values are clamped to a small default by NewCachesFrom.
type CacheCaps struct {
	DNS, HTTP, ICMP, TLS, Alerts, Flows, L2Events, DNSTx, HTTPTx int
}

// NewCachesFrom builds the ring set from an explicit capacity struct. This
// is the config-driven entrypoint used by the agent; capacities come from
// agent.yaml's `cache:` section.
func NewCachesFrom(c CacheCaps) *Caches {
	d := func(v, def int) int {
		if v <= 0 {
			return def
		}
		return v
	}
	return &Caches{
		DNS:      cache.New[model.Session](d(c.DNS, 1024)),
		HTTP:     cache.New[model.Session](d(c.HTTP, 1024)),
		ICMP:     cache.New[model.Session](d(c.ICMP, 512)),
		TLS:      cache.New[model.Session](d(c.TLS, 1024)),
		Alerts:   cache.New[model.Alert](d(c.Alerts, 512)),
		Flows:    cache.New[model.Flow](d(c.Flows, 4096)),
		L2Events: cache.New[model.Flow](d(c.L2Events, 512)),
		DNSTx:    cache.New[model.DNSTransaction](d(c.DNSTx, 1024)),
		HTTPTx:   cache.New[model.HTTPTransaction](d(c.HTTPTx, 1024)),
	}
}

// NewCaches 创建一组 ring，按协议分类。容量自动向上取整到 2 的幂。
// 保留旧签名供测试使用；L2Events/DNSTx/HTTPTx 取派生默认值。
func NewCaches(dnsCap, httpCap, icmpCap, tlsCap, alertCap, flowCap int) *Caches {
	return NewCachesFrom(CacheCaps{
		DNS: dnsCap, HTTP: httpCap, ICMP: icmpCap, TLS: tlsCap,
		Alerts: alertCap, Flows: flowCap,
		L2Events: 512, DNSTx: dnsCap, HTTPTx: httpCap,
	})
}

// Stats 是 dispatcher 暴露的累计计数器，atomic 安全。
type Stats struct {
	Packets     atomic.Uint64 // IPC OnPacket 调用次数
	Bytes       atomic.Uint64 // 累计 OrigLen
	Flows       atomic.Uint64 // FlowSnapshot 帧
	Heartbeats  atomic.Uint64 // Heartbeat 帧
	DNSParsed   atomic.Uint64 // 成功解析的 DNS 包数
	HTTPParsed  atomic.Uint64
	ICMPParsed  atomic.Uint64
	TLSParsed   atomic.Uint64 // M1-S2: 经 reassembly 后解析的 TLS handshake 数
	ParseErrors atomic.Uint64 // parser 返回的非 ErrNot* 错误（真正的格式错误）

	// nDPI (wire v2). All zero when capture is built without the `ndpi` feature.
	DNSTxPaired      atomic.Uint64 // DNS query+response 成功配对
	DNSTxTimeout     atomic.Uint64 // DNS query 超时未收到 response
	HTTPTxPaired     atomic.Uint64 // HTTP request+response 成功配对
	HTTPTxTimeout    atomic.Uint64 // HTTP request 超时未收到 response
	NdpiClassified   atomic.Uint64 // 数据包带非 0 app_proto
	NdpiFinal        atomic.Uint64 // 数据包被 capture 端标记为 FINAL（首次分类完成）
	NdpiRiskFlagged  atomic.Uint64 // 数据包带 NDPI_RISK_* 非 0
	AlertsEmitted    atomic.Uint64 // 派发到 store 的告警数（经 limiter 通过）
	AlertsSuppressed atomic.Uint64 // 被 (flow,rule) limiter 抑制的告警数

	// Robustness/resilience counters (forwarded from capture heartbeat).
	WorkerRestarts   atomic.Uint64
	WorkerStalls     atomic.Uint64
	IfaceDownSeconds atomic.Uint64
	PcapSkipped      atomic.Uint64
	IpcBackpressure  atomic.Uint64
	FlowEvictions    atomic.Uint64
	DroppedIPC       atomic.Uint64 // IPC ring drops reported by capture
	FlowFiltered     atomic.Uint64 // TCP flows filtered (SYN scans, below threshold)

	// Capture-side aggregate stats (accumulated from all worker heartbeats).
	// These represent what capture reports: total rx, ipc pushed, ipc dropped.
	CaptureRxPackets atomic.Uint64 // sum of all workers' rx_packets
	CaptureRxBytes   atomic.Uint64 // sum of all workers' rx_bytes
	CaptureIpcPushed atomic.Uint64 // sum of all workers' ipc_pushed
	CaptureIpcDrops  atomic.Uint64 // sum of all workers' ipc_drops
	CaptureFlowCount atomic.Uint64 // sum of all workers' active flow counts

	// Per-worker latest heartbeat values (to compute deltas on next beat).
	workerMu     sync.Mutex
	workerPrevHb map[uint32]workerHbSnap

	// Per-(master_proto, app_proto) packet counters. Keyed on uint32 =
	// (master<<16 | app), values are *atomic.Uint64. Bounded by the number
	// of distinct (master, app) pairs nDPI ever emits (~hundreds total).
	NdpiProtoCounts sync.Map

	LastHbWorker atomic.Uint32
	LastHbRxPkts atomic.Uint64
}

// workerHbSnap stores the last heartbeat snapshot for delta computation.
type workerHbSnap struct {
	RxPackets uint64
	RxBytes   uint64
	IpcPushed uint64
	IpcDrops  uint64
	FlowCount uint64
}

// IncNdpiProto bumps the per-(master, app) counter and returns the new value.
func (s *Stats) IncNdpiProto(master, app uint16) uint64 {
	key := uint32(master)<<16 | uint32(app)
	c, _ := s.NdpiProtoCounts.LoadOrStore(key, &atomic.Uint64{})
	return c.(*atomic.Uint64).Add(1)
}

// SnapshotNdpiProtoCounts returns a stable map[uint32]uint64 of the
// (master<<16 | app) → count histogram. Allocates O(unique-protocols).
func (s *Stats) SnapshotNdpiProtoCounts() map[uint32]uint64 {
	out := make(map[uint32]uint64)
	s.NdpiProtoCounts.Range(func(k, v any) bool {
		out[k.(uint32)] = v.(*atomic.Uint64).Load()
		return true
	})
	return out
}

// Dispatcher 实现 ipc.Handler 接口（OnPacket / OnFlowSnapshot / OnHeartbeat）。
type Dispatcher struct {
	caches  *Caches
	stats   *Stats
	reasm   *reassembly.Manager
	store   store.Store        // 可以为 Noop（未配置 DB 时）
	limiter *alert.RateLimiter // 可以为 nil → 不限流（每告警都派发，仅测试用）

	// M1-S3.2: request/response correlators. Both are nil-safe; when
	// nil the dispatcher just skips correlation.
	dnsCorr  *correlate.DNSCorrelator
	httpCorr *correlate.HTTPCorrelator

	// storeL2Frames gates whether link-layer frames (both L2-only events
	// and the L2 view of IP flow snapshots) are persisted into the
	// l2_frames table. Configurable via the agent's --store-l2-frames flag.
	storeL2Frames bool

	// media is the physical link medium of the capture interface
	// (ethernet/wifi/cellular/loopback/other/unknown), classified once at
	// startup and stamped onto every Flow. See cmd/agent/media.go.
	media string

	// localIPs is the set of IP literals (string keys, comparable
	// against FiveTuple.SrcIP/DstIP after agent normalisation) that
	// belong to the probe host. Used by dirFor() to label each session
	// as outbound / inbound / internal / unknown. May be nil/empty when
	// the agent could not enumerate interfaces — dirFor then returns
	// "unknown".
	localIPs map[string]struct{}

	// flowFilter: drop incomplete TCP flows (SYN scans) before writing to store.
	flowFilterEnabled     bool
	flowFilterTCPMinPkts  uint64
	flowFilterTCPMinBytes uint64
	flowFilterIgnorePorts map[uint16]struct{}

	// segmentLookup resolves a time range to segment IDs, used to populate
	// Flow.SegmentIDs at write time for O(K) PCAP extraction. May be nil.
	segmentLookup func(firstNs, lastNs int64) []uint32

	// procAttributor provides /proc-based process attribution for local
	// flows. May be nil — process fields stay zero.
	procAttributor *procattr.Attributor

	// ja3Store provides JA3 fingerprint threat intel matching. May be nil.
	ja3Store *ja3.Store

	// alertMinSeverity controls which alert levels are persisted to
	// ClickHouse. Alerts below this level are still pushed to the
	// in-memory ring (dashboard-visible) but not written to alert_logs.
	// Empty/"info" = store everything.
	alertMinSeverity string

	// ipMacWatcher tracks ARP-observed IP↔MAC bindings and flags conflicts
	// (spoofing / gateway impersonation / duplicate-IP). May be nil (disabled).
	ipMacWatcher *alert.IPMACWatcher

	// tcpConn tracks TCP SYN→SYN-ACK timing to compute connection setup
	// latency, consumed by the first HTTP/TLS evidence on that connection.
	tcpConn *correlate.TCPConnTracker

	// tlsHandshake tracks Client Hello → first server-side TLS handshake
	// record timing (approximates TLS negotiation latency).
	tlsHandshake *correlate.TLSHandshakeTracker

	// portScan / volumeBaseline detect scanning and traffic-spike anomalies.
	// Both nil-safe; nil disables the corresponding check.
	portScan       *anomaly.PortScanDetector
	volumeBaseline *anomaly.VolumeBaseline

	// vpnDetector provides multi-signal VPN/proxy/anonymizer detection.
	// Nil-safe; nil disables VPN detection.
	vpnDetector *vpndetect.Detector

	// mazuEngine runs MAZU flow-digest anomaly detection (P4 feature + AE/OCSVM).
	// Nil-safe; nil disables MAZU.
	mazuEngine *mazu.Engine
	// mazuSampleRate=N means only 1-of-N packets are fed to the MAZU engine.
	// 0/1 = every packet (no sampling). MAZU takes a global mutex per packet
	// so at wire rate this is a hot cross-core lock; sampling 4× or 8× cuts
	// contention proportionally with negligible detection-quality impact.
	mazuSampleRate uint32
	mazuPktSeq     atomic.Uint64 // deterministic counter for sampling gate

	// trafficStats aggregates real-time top-N domains/apps/connections and
	// online users for the dashboard.
	trafficStats *trafficstats.Aggregator

	// intelEnricher queries the server's threat intel API (token-billed)
	// to check IP/domain reputation. Nil-safe; nil disables.
	intelEnricher *intel.Enricher
}

// SetStoreL2Frames toggles persistence of link-layer frames into the
// l2_frames table. Call after New and before the IPC reader starts.
func (d *Dispatcher) SetStoreL2Frames(on bool) { d.storeL2Frames = on }

// SetSegmentLookup sets the callback that resolves a time range to segment IDs.
// When set, every Flow written to session_flows will have its SegmentIDs
// populated, enabling O(K) PCAP extraction.
func (d *Dispatcher) SetSegmentLookup(fn func(firstNs, lastNs int64) []uint32) {
	d.segmentLookup = fn
}

// SetProcAttributor sets the /proc-based process attributor. When set,
// outbound flows will have ProcessPID/ProcessName/ProcessExe populated.
func (d *Dispatcher) SetProcAttributor(a *procattr.Attributor) {
	d.procAttributor = a
}

// SetJA3Store sets the JA3 threat intel store. When set, TLS sessions
// with matching JA3 hashes will trigger alerts.
func (d *Dispatcher) SetJA3Store(s *ja3.Store) {
	d.ja3Store = s
}

// SetIPMACWatcher enables ARP-based IP↔MAC binding conflict detection
// (spoofing / gateway impersonation / duplicate-IP). Pass nil to disable.
func (d *Dispatcher) SetIPMACWatcher(w *alert.IPMACWatcher) {
	d.ipMacWatcher = w
}

// SetConnLatencyTrackers enables TCP connect-time and TLS handshake-time
// tracking (the connection-setup latency waterfall). Pass nil to either
// to disable that specific metric.
func (d *Dispatcher) SetConnLatencyTrackers(tcp *correlate.TCPConnTracker, tls *correlate.TLSHandshakeTracker) {
	d.tcpConn = tcp
	d.tlsHandshake = tls
}

// SetAnomalyDetectors enables port-scan and traffic-volume-spike
// detection. Pass nil to either to disable that specific check.
func (d *Dispatcher) SetAnomalyDetectors(ps *anomaly.PortScanDetector, vb *anomaly.VolumeBaseline) {
	d.portScan = ps
	d.volumeBaseline = vb
}

// SetVPNDetector sets the VPN/proxy/anonymizer detector. When set, every
// flow snapshot is analyzed for VPN signals and detections are recorded.
func (d *Dispatcher) SetVPNDetector(det *vpndetect.Detector) {
	d.vpnDetector = det
}

// SetMazuEngine enables MAZU flow-digest anomaly detection.
func (d *Dispatcher) SetMazuEngine(e *mazu.Engine) {
	d.mazuEngine = e
}

// SetMazuSampleRate sets 1-in-N packet sampling for the MAZU engine.
// rate=1 means every packet (default); rate=4 means 25% sampling, etc.
// MAZU is a statistical anomaly detector so moderate sampling (2–8) has
// negligible detection loss but eliminates the per-packet mutex bottleneck
// (Collector.OnMeta takes a global lock). Recommended at wire rate.
func (d *Dispatcher) SetMazuSampleRate(rate uint32) {
	if rate == 0 {
		rate = 1
	}
	d.mazuSampleRate = rate
}

// SetTrafficStats enables real-time traffic statistics aggregation.
func (d *Dispatcher) SetTrafficStats(a *trafficstats.Aggregator) {
	d.trafficStats = a
}

// MazuEngine returns the MAZU engine (may be nil).
func (d *Dispatcher) MazuEngine() *mazu.Engine { return d.mazuEngine }

// TrafficStats returns the traffic stats aggregator (may be nil).
func (d *Dispatcher) TrafficStats() *trafficstats.Aggregator { return d.trafficStats }

// SetIntelEnricher enables server-side threat intel enrichment (token-billed).
func (d *Dispatcher) SetIntelEnricher(e *intel.Enricher) {
	d.intelEnricher = e
}

// IntelEnricher returns the intel enricher (may be nil).
func (d *Dispatcher) IntelEnricher() *intel.Enricher { return d.intelEnricher }

// SweepDetectors is meant to be called periodically (e.g. once a second,
// alongside SweepCorrelators) to age out stale tracker state and flush
// volume-baseline ticks. Cheap when detectors are nil/empty.
func (d *Dispatcher) SweepDetectors(now time.Time) {
	if d.tcpConn != nil {
		d.tcpConn.Sweep(now)
	}
	if d.tlsHandshake != nil {
		d.tlsHandshake.Sweep(now)
	}
	if d.portScan != nil {
		d.portScan.Sweep(now)
	}
	if d.volumeBaseline != nil {
		for _, spike := range d.volumeBaseline.Tick(now) {
			d.emitVolumeSpikeAlert(spike)
		}
	}
	if d.vpnDetector != nil {
		d.vpnDetector.Sweep()
	}
}

// SetAlertMinSeverity sets the minimum alert severity for ClickHouse
// persistence. Alerts below this level are still pushed to the in-memory
// ring (dashboard-visible) but skipped for store.PushAlert.
// Valid values: "info", "warning", "error", "critical". Empty = "info".
func (d *Dispatcher) SetAlertMinSeverity(s string) {
	d.alertMinSeverity = s
}

// SetMedia sets the capture interface's link medium, stamped onto every
// Flow. Call after New and before the IPC reader starts. Empty/"" → unknown.
func (d *Dispatcher) SetMedia(media string) {
	if media == "" {
		media = "unknown"
	}
	d.media = media
}

// SetLocalIPs configures the local-IP set used to label session direction.
// Pass the IPv4/IPv6 strings from the probe interface(s). Call after New
// and before the IPC reader is started.
func (d *Dispatcher) SetLocalIPs(ips []string) {
	m := make(map[string]struct{}, len(ips))
	for _, s := range ips {
		if s != "" {
			m[s] = struct{}{}
		}
	}
	d.localIPs = m
}

// SetFlowFilter configures the incomplete-TCP-flow filter. When enabled,
// TCP flows with fewer than minPkts packets (or fewer than minBytes bytes,
// if minBytes > 0) are silently dropped before writing to session_flows.
func (d *Dispatcher) SetFlowFilter(enabled bool, minPkts, minBytes int) {
	d.flowFilterEnabled = enabled
	if minPkts <= 0 {
		minPkts = 3
	}
	d.flowFilterTCPMinPkts = uint64(minPkts)
	d.flowFilterTCPMinBytes = uint64(minBytes)
}

// SetFlowFilterIgnorePorts configures a set of destination ports whose flows
// are always dropped (never written to session_flows), regardless of packet/byte count.
func (d *Dispatcher) SetFlowFilterIgnorePorts(ports []int) {
	if len(ports) == 0 {
		return
	}
	m := make(map[uint16]struct{}, len(ports))
	for _, p := range ports {
		if p > 0 && p <= 65535 {
			m[uint16(p)] = struct{}{}
		}
	}
	d.flowFilterIgnorePorts = m
}

// attributFlow populates ProcessPID/ProcessName/ProcessExe on the flow
// by looking up the local source port in the /proc attributor.
func (d *Dispatcher) attributFlow(flow *model.Flow) {
	// For outbound flows, the local port is the source port.
	// For inbound flows, the local port is the destination port.
	// We try source port first (most common for outbound client flows).
	if entry, ok := d.procAttributor.Lookup(flow.FiveTuple.SrcPort); ok {
		flow.ProcessPID = entry.PID
		flow.ProcessName = entry.Name
		flow.ProcessExe = entry.Exe
		return
	}
	if entry, ok := d.procAttributor.Lookup(flow.FiveTuple.DstPort); ok {
		flow.ProcessPID = entry.PID
		flow.ProcessName = entry.Name
		flow.ProcessExe = entry.Exe
	}
}

// fiveTupleHash computes a FNV-1a hash of the five-tuple string for use
// as a limiter key. This doesn't need to match the capture-side hash —
// it just needs to be a stable identifier for the same flow.
func fiveTupleHash(ft model.FiveTuple) uint64 {
	h := fnv.New64a()
	fmt.Fprintf(h, "%s:%s:%d:%d:%s", ft.SrcIP, ft.DstIP, ft.SrcPort, ft.DstPort, ft.Protocol)
	return h.Sum64()
}

// dirFor returns the direction label for a (src,dst) pair relative to
// the probe's local IP set:
//
//	outbound  src ∈ local, dst ∉ local
//	inbound   src ∉ local, dst ∈ local
//	internal  both local
//	unknown   neither local (forwarded / mirrored / no local IPs known)
func (d *Dispatcher) dirFor(srcIP, dstIP string) string {
	if len(d.localIPs) == 0 {
		return "unknown"
	}
	_, srcLocal := d.localIPs[srcIP]
	_, dstLocal := d.localIPs[dstIP]
	switch {
	case srcLocal && dstLocal:
		return "internal"
	case srcLocal:
		return "outbound"
	case dstLocal:
		return "inbound"
	default:
		return "unknown"
	}
}

// New 创建 dispatcher。caches、stats、reasm、st 必须非 nil。
// 调用方应该单独 go reasm.Run(ctx) 启动后台 sweeper。
// 未配置 ClickHouse 时传 store.NewNoop()。
// limiter 可为 nil（测试中用）；生产路径必须传一个真 limiter 以避免 alert 风暴。
func New(caches *Caches, stats *Stats, reasm *reassembly.Manager, st store.Store, lim *alert.RateLimiter) *Dispatcher {
	d := &Dispatcher{caches: caches, stats: stats, reasm: reasm, store: st, limiter: lim}
	// Wire the DNS correlator: emit-callback writes into the in-memory
	// ring (and stats counter); persistence is the caller's job via
	// store.PushDNSTx if/when implemented.
	if caches != nil && caches.DNSTx != nil {
		d.dnsCorr = correlate.NewDNS(0, 0, func(tx *model.DNSTransaction) {
			tx.Direction = d.dirFor(tx.ClientIP, tx.ServerIP)
			caches.DNSTx.Push(tx)
			// Persist to ClickHouse (Noop store silently drops).
			st.PushDNSTx(tx)
			if !tx.Timeout && tx.LatencyMs > 0 {
				stats.DNSTxPaired.Add(1)
			} else if tx.Timeout {
				stats.DNSTxTimeout.Add(1)
			}
		})
	}
	if caches != nil && caches.HTTPTx != nil {
		d.httpCorr = correlate.NewHTTP(0, 0, func(tx *model.HTTPTransaction) {
			tx.Direction = d.dirFor(tx.ClientIP, tx.ServerIP)
			caches.HTTPTx.Push(tx)
			st.PushHTTPTx(tx)
			if !tx.Timeout && tx.LatencyMs > 0 {
				stats.HTTPTxPaired.Add(1)
			} else if tx.Timeout {
				stats.HTTPTxTimeout.Add(1)
			}
		})
	}
	return d
}

// FlushPacketBatch implements ipc.PacketBatchSink. The IPC pump calls this
// once per ring-drain (≈64 packets in steady state) with locally-accumulated
// packet + byte counts. This replaces the previous per-packet atomic adds
// on d.stats.Packets/Bytes and eliminates cross-core cache-line contention
// on those two 8-byte fields — the single largest remaining bottleneck
// after removing gopacket from the hot path.
//
// Correctness: the pump goroutine is single-writer for its own local
// counters, so the accumulation itself is safe; the flush uses a normal
// atomic.Add on the shared *Stats to publish.
func (d *Dispatcher) FlushPacketBatch(pkts, bytes uint64) {
	if pkts == 0 && bytes == 0 {
		return
	}
	d.stats.Packets.Add(pkts)
	d.stats.Bytes.Add(bytes)
}

// SweepCorrelators is meant to be called periodically (e.g. once a
// second from a goroutine in main) so DNS queries that never get a
// response are still emitted as Timeout transactions on idle hosts.
// Cheap when correlators are empty; bounded work otherwise.
func (d *Dispatcher) SweepCorrelators(now time.Time) {
	if d.dnsCorr != nil {
		d.dnsCorr.Sweep(now)
	}
	if d.httpCorr != nil {
		d.httpCorr.Sweep(now)
	}
}

// OnPacket 是 hot path，每个数据包调一次。在这里完成 L7 解析并入 cache。
//
// Performance note: this function is called at wire rate (millions of
// packets/sec at multi-Gbps). We deliberately avoid gopacket everywhere
// on the hot path — the Rust capture side already parsed L2/L3/L4 headers
// and populates PacketFrame.{SrcIP,DstIP,Ports,Protocol,IsV6,VlanDepth},
// so we just use parser.L4Payload for a zero-alloc payload slice and
// call the fastpath parsers (ParseDNSPayload / ParseQUICPayload / ...)
// which take pre-extracted metadata instead of re-decoding the frame.
// This drops per-packet allocations from ~50 to ~2 and lifts the
// throughput ceiling well past 10 Gbps on modest CPUs.
func (d *Dispatcher) OnPacket(p ipc.PacketFrame) {
	// Per-packet stats (Packets, Bytes) are accumulated by the pump-side
	// batched shim and flushed to d.stats every ~4096 packets — see
	// pipeline.NewBatchedHandler. Updating the shared atomic counters
	// here per-packet was the #1 remaining cross-core contention point
	// after removing gopacket from the hot path (5+ pumps hammering the
	// same cache-line).
	//
	// If callers use the raw Dispatcher directly (tests / non-pump paths)
	// they should still see accurate counts — the batched shim only wraps
	// pump→dispatcher; direct callers hit AddPacketDirect below.

	// Feed MAZU anomaly engine using the fast metadata path (no gopacket).
	// The old byte-buffer path is still exposed for tests via OnPacket.
	// Optional 1-in-N sampling gates the global lock inside Collector.OnMeta
	// so the pump doesn't serialize on MAZU at wire rate.
	if d.mazuEngine != nil && !p.IsV6 && (p.Protocol == 6 || p.Protocol == 17) &&
		(d.mazuSampleRate <= 1 || uint32(d.mazuPktSeq.Add(1))%d.mazuSampleRate == 0) {
		ts := time.Unix(0, int64(p.TsNs))
		var tcpFlags uint8
		if p.Protocol == 6 {
			if f, ok := tcpFlagsFromFrame(p.Bytes); ok {
				tcpFlags = f
			}
		}
		// payloadLen approximation: pktLen minus L3+L4 headers. Mazu only
		// uses this as a coarse counter, so a small over/under-estimate
		// (e.g. TCP options unaccounted) is harmless.
		var payloadLen uint16
		if p.OrigLen > 40 {
			payloadLen = uint16(p.OrigLen - 40)
		}
		d.mazuEngine.OnMeta(
			p.SrcIP[:4], p.DstIP[:4],
			p.Protocol,
			p.SrcPort, p.DstPort,
			p.OrigLen,
			payloadLen,
			tcpFlags,
			ts,
		)
	}

	// ── L2-only frames (ARP/LLDP/STP etc) — no flow table, push directly ──
	// These go to the dedicated L2Events ring so they aren't overwritten
	// by the much more frequent IP flow snapshots in the Flows ring.
	if p.L2Flags&ipc.L2FlagHasL3 == 0 && p.L2Proto != 0 {
		if d.caches != nil && d.caches.L2Events != nil {
			now := time.Unix(0, int64(p.TsNs))
			ft := fiveTupleFromIPC(p.SrcIP, p.DstIP, p.SrcPort, p.DstPort, p.Protocol, p.IsV6)
			flow := &model.Flow{
				Timestamp:   now,
				FiveTuple:   ft,
				FlowHash:    p.FlowHash,
				PacketCount: 1,
				BytesCount:  uint64(p.OrigLen),
				SessionType: l2SessionType(p.L2Proto),
				SrcMAC:      formatMAC(p.SrcMAC),
				DstMAC:      formatMAC(p.DstMAC),
				EtherType:   p.EtherType,
				L2Proto:     p.L2Proto,
				VlanID:      p.VlanID,
				VlanDepth:   p.VlanDepth,
				IsBroadcast: p.L2Flags&ipc.L2FlagBroadcast != 0,
				IsMulticast: p.L2Flags&ipc.L2FlagMulticast != 0,
				HasL3:       false,
				Media:       d.media,
				L3Proto:     p.L3Proto,
				Icmpv6Type:  p.Icmpv6Type,
				Ipv6ExtMask: p.Ipv6ExtMask,
				ArpOp:       p.ArpOp,
				ArpSenderIP: ip4String(p.ArpSenderIP),
				ArpTargetIP: ip4String(p.ArpTargetIP),
			}
			d.caches.L2Events.Push(flow)
			// Persist link-layer frame analysis (Noop store / disabled = no-op).
			if d.storeL2Frames {
				d.store.PushL2Frame(flow)
			}
			// ARP sender IP↔MAC binding check (asset visibility + spoofing
			// detection). Only meaningful for ARP/RARP request/reply with a
			// non-zero sender IP (skip ARP probes where sender_ip=0.0.0.0).
			if (p.L2Proto == 1 || p.L2Proto == 2) && flow.ArpSenderIP != "" && flow.ArpSenderIP != "0.0.0.0" {
				d.checkArpBinding(flow.ArpSenderIP, flow.SrcMAC, now)
			}
		}
		return
	}

	// ── nDPI metrics (wire v2; zero on v1 frames) ────────────────────
	if p.AppProto != 0 || p.MasterProto != 0 {
		d.stats.NdpiClassified.Add(1)
		d.stats.IncNdpiProto(p.MasterProto, p.AppProto)
	}
	if p.NdpiFinal() {
		d.stats.NdpiFinal.Add(1)
	}
	if p.NdpiRisk != 0 {
		d.stats.NdpiRiskFlagged.Add(1)
	}

	// 没有 payload 字节则跳过解析（capture 端通常会带，理论上可能为 nil）
	if len(p.Bytes) == 0 {
		return
	}

	// Gate L7 parsing: if this packet doesn't match ANY hot-path parser's
	// port/protocol criteria, skip all the work (no L4 payload extraction,
	// no 5-tuple string allocation, no *model.Packet).
	hotDNS := p.Protocol == 17 && (p.SrcPort == 53 || p.DstPort == 53)
	hotQUIC := p.Protocol == 17 && (isTLSPort(p.SrcPort) || isTLSPort(p.DstPort))
	hotHTTP := p.Protocol == 6 && (isHTTPPort(p.SrcPort) || isHTTPPort(p.DstPort))
	hotTLS := p.Protocol == 6 && (isTLSPort(p.SrcPort) || isTLSPort(p.DstPort))
	hotICMP := p.Protocol == 1 || p.Protocol == 58
	needTCPFlags := d.tcpConn != nil && p.Protocol == 6

	if !hotDNS && !hotQUIC && !hotHTTP && !hotTLS && !hotICMP && !needTCPFlags {
		return
	}

	now := time.Unix(0, int64(p.TsNs))

	switch p.Protocol {
	case 17: // UDP
		if !hotDNS && !hotQUIC {
			return
		}
		payload := parser.L4Payload(p.Bytes, p.IsV6, 17, p.VlanDepth)
		if len(payload) == 0 {
			return
		}
		srcIP := ipFromBytes(p.SrcIP, p.IsV6)
		dstIP := ipFromBytes(p.DstIP, p.IsV6)
		if hotDNS {
			if sess, err := parser.ParseDNSPayload(payload, srcIP, dstIP, p.SrcPort, p.DstPort, now); err == nil {
				sess.Direction = d.dirFor(srcIP, dstIP)
				d.caches.DNS.Push(sess)
				d.store.PushDNS(sess)
				d.stats.DNSParsed.Add(1)
				if d.intelEnricher != nil && sess.Domain != "" {
					d.intelEnricher.LookupDomain(sess.Domain)
				}
				if d.dnsCorr != nil {
					d.dnsCorr.Push(sess)
				}
			} else if !isExpectedParseSkip(err) {
				d.stats.ParseErrors.Add(1)
			}
		}
		// QUIC: only try long-header packets on 443/8443. Short-header
		// packets are rejected in O(1) inside ParseQUICPayload before any
		// allocation, so this is safe to call every time.
		if hotQUIC {
			if sess, err := parser.ParseQUICPayload(payload, srcIP, dstIP, p.SrcPort, p.DstPort, now); err == nil {
				sess.Direction = d.dirFor(srcIP, dstIP)
				d.caches.TLS.Push(sess)
				d.store.PushTLS(sess)
				d.stats.TLSParsed.Add(1)
			}
		}

	case 6: // TCP
		// TCP handshake tracking uses only the flags byte — cheap.
		var srcIPStr, dstIPStr string
		if needTCPFlags {
			if flags, ok := tcpFlagsFromFrame(p.Bytes); ok {
				syn := flags&tcpFlagSYN != 0
				ack := flags&tcpFlagACK != 0
				if syn && !ack {
					if srcIPStr == "" {
						srcIPStr = ipFromBytes(p.SrcIP, p.IsV6)
						dstIPStr = ipFromBytes(p.DstIP, p.IsV6)
					}
					ft := model.FiveTuple{SrcIP: srcIPStr, DstIP: dstIPStr, SrcPort: p.SrcPort, DstPort: p.DstPort, Protocol: "TCP"}
					d.tcpConn.OnSYN(ft, now)
				} else if syn && ack {
					if srcIPStr == "" {
						srcIPStr = ipFromBytes(p.SrcIP, p.IsV6)
						dstIPStr = ipFromBytes(p.DstIP, p.IsV6)
					}
					ft := model.FiveTuple{SrcIP: srcIPStr, DstIP: dstIPStr, SrcPort: p.SrcPort, DstPort: p.DstPort, Protocol: "TCP"}
					d.tcpConn.OnSYNACK(ft, now)
				}
			}
		}

		if !hotHTTP && !hotTLS {
			return
		}
		payload := parser.L4Payload(p.Bytes, p.IsV6, 6, p.VlanDepth)
		if srcIPStr == "" {
			srcIPStr = ipFromBytes(p.SrcIP, p.IsV6)
			dstIPStr = ipFromBytes(p.DstIP, p.IsV6)
		}

		if hotHTTP && len(payload) > 0 {
			if sess, err := parser.ParseHTTPPayload(payload, srcIPStr, dstIPStr, p.SrcPort, p.DstPort, now); err == nil {
				sess.Direction = d.dirFor(srcIPStr, dstIPStr)
				if d.tcpConn != nil {
					if ms, ok := d.tcpConn.ConsumeConnectMs(sess.FiveTuple, now); ok {
						sess.TCPConnectMs = ms
					}
				}
				d.caches.HTTP.Push(sess)
				d.store.PushHTTP(sess)
				d.stats.HTTPParsed.Add(1)
				if d.httpCorr != nil {
					d.httpCorr.Push(sess)
				}
			} else if !isExpectedParseSkip(err) {
				d.stats.ParseErrors.Add(1)
			}
		}
		if hotTLS {
			// TLS reassembly still needs a *model.Packet + L2/L3 bytes. This
			// is a low-frequency path (only 443 traffic first few packets of
			// each flow) so we accept the allocation here.
			pkt := parser.FromIPC(&p)
			d.processTLSStream(&p, pkt)
		}

	case 1, 58: // ICMP / ICMPv6
		payload := parser.L4Payload(p.Bytes, p.IsV6, p.Protocol, p.VlanDepth)
		if len(payload) == 0 {
			return
		}
		srcIP := ipFromBytes(p.SrcIP, p.IsV6)
		dstIP := ipFromBytes(p.DstIP, p.IsV6)
		if sess, err := parser.ParseICMPPayload(payload, srcIP, dstIP, p.IsV6, now); err == nil {
			sess.Direction = d.dirFor(srcIP, dstIP)
			d.caches.ICMP.Push(sess)
			d.store.PushICMP(sess)
			d.stats.ICMPParsed.Add(1)
		} else if !isExpectedParseSkip(err) {
			d.stats.ParseErrors.Add(1)
		}
	}
}

// OnFlowSnapshot persists per-flow records (with nDPI classification) and
// fires alerts for any NDPI_RISK_* bits set in the snapshot.
//
// One snapshot → at most one Flow row + N alert rows (one per risk bit).
func (d *Dispatcher) OnFlowSnapshot(f ipc.FlowSnapshotFrame) {
	d.stats.Flows.Add(1)

	ft := fiveTupleFromIPC(f.SrcIP, f.DstIP, f.SrcPort, f.DstPort, f.Protocol, f.IsV6)
	now := time.Unix(0, int64(f.TsNs))

	master := intel.NdpiProto(f.MasterProto)
	app := intel.NdpiProto(f.AppProto)
	cat := intel.NdpiCategory(f.Category)
	final := f.NdpiFlags&ipc.NdpiFlagFinal != 0

	// Port-based fallback: when nDPI couldn't classify (e.g. long-lived
	// connections that started before capture), infer app_proto from
	// well-known ports so the dashboard protocol distribution and protocol
	// tabs still surface these flows.
	if master == "" && app == "" {
		if ph := portHeuristic(ft.SrcPort, ft.DstPort); ph != "" {
			app = ph
		}
	}

	durMs := uint32(0)
	if f.LastSeenNs > f.FirstSeenNs {
		durMs = uint32((f.LastSeenNs - f.FirstSeenNs) / 1_000_000)
	}

	flow := &model.Flow{
		Timestamp:   now,
		FiveTuple:   ft,
		FlowHash:    f.FlowHash,
		PacketCount: f.Packets,
		BytesCount:  f.Bytes,
		DurationMs:  durMs,
		SessionType: sessionTypeFromProto(master, app, ft.Protocol, ft.SrcPort, ft.DstPort),
		MasterProto: master,
		AppProto:    app,
		Category:    cat,
		NdpiRisk:    f.NdpiRisk,
		NdpiFinal:   final,
		Host:        f.Host,
		Direction:   d.dirFor(ft.SrcIP, ft.DstIP),
		// L2 fields (v4)
		SrcMAC:         formatMAC(f.SrcMAC),
		DstMAC:         formatMAC(f.DstMAC),
		EtherType:      f.EtherType,
		InnerEtherType: f.InnerEtherType,
		L2Proto:        f.L2Proto,
		VlanID:         f.VlanID,
		VlanDepth:      f.VlanDepth,
		IsBroadcast:    f.L2Flags&ipc.L2FlagBroadcast != 0,
		IsMulticast:    f.L2Flags&ipc.L2FlagMulticast != 0,
		HasL3:          f.L2Flags&ipc.L2FlagHasL3 != 0,
		Media:          d.media,
		// L3 protocol classification (v4)
		L3Proto:     f.L3Proto,
		Icmpv6Type:  f.Icmpv6Type,
		Ipv6ExtMask: f.Ipv6ExtMask,
	}
	// Flow filter: drop flows to ignored ports and incomplete TCP flows
	// (SYN scans, RST probes) to reduce session_flows write volume.
	flowStored := true
	if d.flowFilterEnabled {
		if len(d.flowFilterIgnorePorts) > 0 {
			if _, drop := d.flowFilterIgnorePorts[flow.FiveTuple.DstPort]; drop {
				d.stats.FlowFiltered.Add(1)
				flowStored = false
			}
		}
		if flowStored && ft.Protocol == "TCP" {
			if flow.PacketCount < d.flowFilterTCPMinPkts ||
				(d.flowFilterTCPMinBytes > 0 && flow.BytesCount < d.flowFilterTCPMinBytes) {
				d.stats.FlowFiltered.Add(1)
				flowStored = false
			}
		}
	}
	if flowStored {
		// Populate segment_ids for O(K) PCAP extraction.
		if d.segmentLookup != nil && len(flow.SegmentIDs) == 0 {
			firstNs := flow.Timestamp.UnixNano()
			lastNs := firstNs + int64(flow.DurationMs)*1e6
			flow.SegmentIDs = d.segmentLookup(firstNs, lastNs)
		}
		// Populate process attribution from /proc baseline.
		if d.procAttributor != nil && flow.ProcessPID == 0 {
			d.attributFlow(flow)
		}
		d.store.PushFlow(flow)
	}
	// Mirror all flows to the in-memory ring so the dashboard can display
	// link-layer information (MAC addresses, EtherType, VLAN, L2 proto)
	// for every flow, not just nDPI-classified ones. The ring is sized to
	// hold recent snapshots; older entries are naturally evicted.
	if d.caches != nil && d.caches.Flows != nil {
		d.caches.Flows.Push(flow)
	}
	// Feed real-time traffic statistics aggregator.
	if d.trafficStats != nil {
		if flow.Host != "" {
			d.trafficStats.RecordDomain(flow.Host, flow.BytesCount, uint64(flow.PacketCount))
		}
		if app != "" {
			d.trafficStats.RecordApp(string(app), flow.BytesCount, uint64(flow.PacketCount))
		}
		connKey := fmt.Sprintf("%s:%d→%s:%d", ft.SrcIP, ft.SrcPort, ft.DstIP, ft.DstPort)
		d.trafficStats.RecordConnection(connKey, flow.BytesCount, uint64(flow.PacketCount))
		d.trafficStats.RecordUser(ft.SrcIP, flow.SrcMAC, "", flow.BytesCount, uint64(flow.PacketCount))
		// NOTE: bandwidth timeline is driven by capture heartbeat deltas in
		// OnHeartbeat() below — feeding per-flow totals here would dump the
		// entire lifetime of a long flow into a single 1-second bucket and
		// produce nonsensical Gbps spikes when big flows finalize.
	}
	// Persist the link-layer view of this flow into l2_frames (decoupled
	// from session_flows). Noop store / disabled toggle = no-op.
	if d.storeL2Frames {
		d.store.PushL2Frame(flow)
	}

	// Anomaly detection: feed port-scan detector and volume baseline.
	if d.portScan != nil {
		if triggered, count := d.portScan.Observe(ft.SrcIP, ft.DstIP, ft.DstPort, now); triggered {
			d.emitAlert(&model.Alert{
				Timestamp:  now,
				RuleID:     9300, // port scan anomaly rule range
				RuleName:   "Port Scan Detected",
				RuleType:   "port_scan",
				AlertLevel: "warning",
				FiveTuple:  ft,
				FlowHash:   f.FlowHash,
				Details:    fmt.Sprintf("src=%s contacted %d distinct targets in window", ft.SrcIP, count),
			})
		}
	}
	if d.volumeBaseline != nil {
		d.volumeBaseline.AddBytes(ft.SrcIP, f.Bytes)
	}

	// VPN/proxy/anonymizer detection: analyze every flow for tunnel signals.
	if d.vpnDetector != nil {
		vpnInput := &vpndetect.FlowInput{
			Timestamp:   now,
			FlowHash:    f.FlowHash,
			SrcIP:       ft.SrcIP,
			DstIP:       ft.DstIP,
			SrcPort:     ft.SrcPort,
			DstPort:     ft.DstPort,
			L4Protocol:  ft.Protocol,
			MasterProto: master,
			AppProto:    app,
			Category:    cat,
			Host:        f.Host,
			BytesCount:  f.Bytes,
			PacketCount: f.Packets,
			DurationMs:  durMs,
			NdpiRisk:    f.NdpiRisk,
		}
		if det := d.vpnDetector.Analyze(vpnInput); det != nil {
			d.emitAlert(&model.Alert{
				Timestamp:  now,
				RuleID:     9500, // VPN detection rule range
				RuleName:   "VPN/Proxy Detected: " + det.ProtoName,
				RuleType:   "vpn_detect",
				AlertLevel: "warning",
				FiveTuple:  ft,
				FlowHash:   f.FlowHash,
				Details:    fmt.Sprintf("type=%s confidence=%s proto=%s signals=%v", det.Type, det.Confidence, det.ProtoName, det.Signals),
			})
		}
	}

	// Fan out one alert per set risk bit, suppressing duplicates within
	// the limiter TTL window (default 60s per (flow, rule)). Without this
	// every FlowSnapshot tick re-emits the same alerts for long-lived
	// flows and drowns alert_logs in duplicates.
	if f.NdpiRisk != 0 {
		intel.IterNdpiRisks(f.NdpiRisk, func(r intel.NdpiRisk) bool {
			d.emitAlert(&model.Alert{
				Timestamp:  now,
				RuleID:     r.RuleID,
				RuleName:   r.RuleName,
				RuleType:   "ndpi",
				AlertLevel: r.Severity,
				FiveTuple:  ft,
				FlowHash:   f.FlowHash,
				Details:    "auto-detected by nDPI: " + master + "/" + app,
			})
			return true
		})
	}
}

// ───── helpers used by OnFlowSnapshot ─────────────────────────────────────

// fiveTupleFromIPC converts the raw 16-byte IP buffers from an IPC frame
// into our string-form model.FiveTuple. IPv4 addresses sit in the first 4
// bytes of a 16-byte buffer with the rest zero-filled.
func fiveTupleFromIPC(src, dst [16]byte, sp, dp uint16, proto uint8, isV6 bool) model.FiveTuple {
	return model.FiveTuple{
		SrcIP:    ipFromBytes(src, isV6),
		DstIP:    ipFromBytes(dst, isV6),
		SrcPort:  sp,
		DstPort:  dp,
		Protocol: protoName(proto),
	}
}

func ipFromBytes(b [16]byte, isV6 bool) string {
	if isV6 {
		return net.IP(b[:]).String()
	}
	return fastIPv4(b[0], b[1], b[2], b[3])
}

// fastIPv4 formats an IPv4 address as "a.b.c.d" with a SINGLE string
// allocation (~40ns), vs net.IPv4(...).String() which allocates a 16-byte
// net.IP slice AND a string (~200ns + 2 allocs). At 5M pps that's the
// difference between 1 GC cycle/sec and 30 GC cycles/sec.
func fastIPv4(a, b, c, d byte) string {
	// Max width "255.255.255.255" = 15 bytes.
	var buf [15]byte
	n := 0
	for i, v := range [4]byte{a, b, c, d} {
		switch {
		case v >= 100:
			buf[n] = '0' + v/100
			buf[n+1] = '0' + (v/10)%10
			buf[n+2] = '0' + v%10
			n += 3
		case v >= 10:
			buf[n] = '0' + v/10
			buf[n+1] = '0' + v%10
			n += 2
		default:
			buf[n] = '0' + v
			n++
		}
		if i < 3 {
			buf[n] = '.'
			n++
		}
	}
	return string(buf[:n])
}

// ip4String converts a 4-byte IPv4 address to its dotted-quad string.
// Returns "" for all-zero (empty) addresses.
func ip4String(ip [4]byte) string {
	if ip == [4]byte{} {
		return ""
	}
	return fmt.Sprintf("%d.%d.%d.%d", ip[0], ip[1], ip[2], ip[3])
}

func protoName(p uint8) string {
	switch p {
	case 6:
		return "TCP"
	case 17:
		return "UDP"
	case 1:
		return "ICMP"
	case 58:
		return "ICMPv6"
	default:
		return "OTHER"
	}
}

// sessionTypeFromProto picks the high-level family used in
// session_flows.session_type. Prefers nDPI master/app when available;
// falls back to L4 proto otherwise.
func sessionTypeFromProto(master, app, l4 string, srcPort, dstPort uint16) string {
	switch {
	case master == "TLS" || app == "TLS":
		return "TLS"
	case master == "HTTP" || app == "HTTP":
		return "HTTP"
	case master == "DNS" || app == "DNS":
		return "DNS"
	case app == "IP_ICMP" || l4 == "ICMP" || l4 == "ICMPv6":
		return "ICMP"
	case master != "" && master != "UNKNOWN":
		return master
	case app != "" && app != "UNKNOWN":
		return app
	default:
		// Port-based heuristic fallback for flows nDPI couldn't classify
		// (e.g. long-lived connections that started before capture).
		if p := portHeuristic(srcPort, dstPort); p != "" {
			return p
		}
		return "Other"
	}
}

// portHeuristic maps well-known ports to protocol family names.
// Returns "" if neither port matches a known service.
func portHeuristic(srcPort, dstPort uint16) string {
	// Pick the server side (well-known port is usually dst, but can be src
	// for inbound flows where the remote server initiated).
	p := dstPort
	if isWellKnownPort(srcPort) && !isWellKnownPort(dstPort) {
		p = srcPort
	}
	switch p {
	case 22:
		return "SSH"
	case 23:
		return "Telnet"
	case 21:
		return "FTP"
	case 25, 465, 587:
		return "SMTP"
	case 110, 995:
		return "POP3"
	case 143, 993:
		return "IMAP"
	case 3389:
		return "RDP"
	case 3306:
		return "MySQL"
	case 5432:
		return "PostgreSQL"
	case 6379:
		return "Redis"
	case 27017:
		return "MongoDB"
	case 1433:
		return "MSSQL"
	case 5900:
		return "VNC"
	case 88:
		return "Kerberos"
	case 389, 636:
		return "LDAP"
	case 1812, 1813:
		return "RADIUS"
	case 5060, 5061:
		return "SIP"
	case 1883, 8883:
		return "MQTT"
	case 5672:
		return "AMQP"
	default:
		return ""
	}
}

func isWellKnownPort(p uint16) bool {
	return p < 1024 || p == 1883 || p == 3306 || p == 3389 || p == 5432 ||
		p == 5672 || p == 5900 || p == 6379 || p == 8883 || p == 27017
}

// OnHeartbeat 记录最近一次 worker 心跳，用于健康监测。
// Accumulates per-worker deltas into capture-side aggregate counters.
func (d *Dispatcher) OnHeartbeat(hb ipc.HeartbeatFrame) {
	d.stats.Heartbeats.Add(1)
	d.stats.LastHbWorker.Store(hb.WorkerID)
	d.stats.LastHbRxPkts.Store(hb.RxPackets)

	// Delta-accumulate: each worker sends cumulative counters in its heartbeat.
	// We compute the delta since the last heartbeat and add to the aggregates.
	d.stats.workerMu.Lock()
	if d.stats.workerPrevHb == nil {
		d.stats.workerPrevHb = make(map[uint32]workerHbSnap)
	}
	prev := d.stats.workerPrevHb[hb.WorkerID]
	var dPkts, dBytes uint64
	if hb.RxPackets >= prev.RxPackets {
		dPkts = hb.RxPackets - prev.RxPackets
		d.stats.CaptureRxPackets.Add(dPkts)
	}
	if hb.RxBytes >= prev.RxBytes {
		dBytes = hb.RxBytes - prev.RxBytes
		d.stats.CaptureRxBytes.Add(dBytes)
	}
	// Feed accurate per-heartbeat deltas into the rolling bandwidth timeline.
	// Passive mirror-port taps don't have a meaningful "up vs down" split, so
	// we deposit the total observed traffic into bytes_in (as "接收/观测").
	// The UI displays this on the "接收" card; "发送" stays 0 for passive taps.
	if d.trafficStats != nil && (dBytes > 0 || dPkts > 0) {
		d.trafficStats.RecordBandwidth(dBytes, 0, dPkts, 0)
	}
	if hb.IPCPushed >= prev.IpcPushed {
		d.stats.CaptureIpcPushed.Add(hb.IPCPushed - prev.IpcPushed)
	}
	if hb.IPCDrops >= prev.IpcDrops {
		d.stats.CaptureIpcDrops.Add(hb.IPCDrops - prev.IpcDrops)
	}
	// FlowCount is a gauge (not cumulative), store the latest sum.
	d.stats.workerPrevHb[hb.WorkerID] = workerHbSnap{
		RxPackets: hb.RxPackets,
		RxBytes:   hb.RxBytes,
		IpcPushed: hb.IPCPushed,
		IpcDrops:  hb.IPCDrops,
		FlowCount: hb.FlowCount,
	}
	// Recompute total flow count across all workers.
	var totalFlows uint64
	for _, w := range d.stats.workerPrevHb {
		totalFlows += w.FlowCount
	}
	d.stats.workerMu.Unlock()
	d.stats.CaptureFlowCount.Store(totalFlows)
}

func isHTTPPort(p uint16) bool {
	return p == 80 || p == 8080 || p == 8000
}

func isTLSPort(p uint16) bool {
	return p == 443 || p == 8443
}

// processTLSStream 把 TCP segment 喂给 reassembly，然后尝试从累积字节中解析
// TLS handshake 消息（Client Hello → SNI/JA3，Certificate → cert SHA1）。
//
// 解析成功后调用 stream.Consume 释放已消费字节；当看到 Client Hello + 证书都
// 拿到后调 MarkParsed 停止追踪这条流（节省内存）。
func (d *Dispatcher) processTLSStream(p *ipc.PacketFrame, pkt *model.Packet) {
	stream, buf := d.reasm.Process(p)
	if stream == nil || len(buf) == 0 {
		return
	}
	sessions, consumed := parser.ParseTLSStream(pkt, buf)
	if consumed > 0 {
		stream.Consume(consumed)
	}
	if len(sessions) == 0 {
		return
	}
	for _, s := range sessions {
		// TLS handshake + TCP connect latency waterfall.
		if d.tlsHandshake != nil {
			if s.JA3 != "" {
				// Client Hello → record timestamp for handshake timing.
				d.tlsHandshake.OnClientHello(s.FiveTuple, s.Timestamp)
			} else if s.CertSHA1 != "" {
				// Server-side evidence (Certificate) → compute handshake latency.
				if ms, ok := d.tlsHandshake.OnServerEvidence(s.FiveTuple, s.Timestamp); ok {
					s.TLSHandshakeMs = ms
				}
			}
		}
		if d.tcpConn != nil && s.TCPConnectMs == 0 {
			if ms, ok := d.tcpConn.ConsumeConnectMs(s.FiveTuple, s.Timestamp); ok {
				s.TCPConnectMs = ms
			}
		}
		// JA3 threat intel check (RT-P2).
		if d.ja3Store != nil && s.JA3 != "" {
			if threat, ok := d.ja3Store.Lookup(s.JA3); ok {
				d.emitAlert(&model.Alert{
					Timestamp:  s.Timestamp,
					RuleID:     9000, // dedicated rule ID range for JA3 threat matches
					RuleName:   "JA3 Threat Match: " + threat.Name,
					RuleType:   "ja3_threat",
					AlertLevel: threat.Category,
					FiveTuple:  s.FiveTuple,
					FlowHash:   fiveTupleHash(s.FiveTuple),
					Details:    fmt.Sprintf("JA3 %s matched known %s: %s", s.JA3, threat.Category, threat.Name),
				})
			}
		}
		d.caches.TLS.Push(s)
		d.store.PushTLS(s)
		d.stats.TLSParsed.Add(1)
		// Intel enrichment: check SNI domain + server IP (token-billed).
		if d.intelEnricher != nil {
			if s.SNI != "" {
				d.intelEnricher.LookupDomain(s.SNI)
			}
			if s.FiveTuple.DstIP != "" {
				d.intelEnricher.LookupIP(s.FiveTuple.DstIP)
			}
		}
	}
	// 已经拿到 SNI/JA3/Cert，对 M1 来说这条半流的价值挖完了——停。
	stream.MarkParsed()
}

// isExpectedParseSkip：parser 返回的 "不是这个协议" 错误是预期的（绝大多数包），
// 不应计入 ParseErrors。这些是 ErrNotDNS / ErrNotHTTP / ErrNotICMP。
func isExpectedParseSkip(err error) bool {
	switch err {
	case parser.ErrNotDNS, parser.ErrNotHTTP, parser.ErrNotICMP:
		return true
	}
	return false
}

// formatMAC formats a 6-byte MAC address as "aa:bb:cc:dd:ee:ff".
// Returns empty string for all-zero MACs.
func formatMAC(mac [6]byte) string {
	if mac == [6]byte{} {
		return ""
	}
	return fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x",
		mac[0], mac[1], mac[2], mac[3], mac[4], mac[5])
}

// l2SessionType maps L2Proto enum to a human-readable session type string
// for L2-only frames (no IP layer).
func l2SessionType(l2proto uint8) string {
	switch l2proto {
	case 1:
		return "ARP"
	case 2:
		return "RARP"
	case 3:
		return "LLDP"
	case 4:
		return "EAPOL"
	case 5:
		return "VLAN"
	case 6:
		return "QinQ"
	case 7:
		return "MPLS"
	case 8, 9:
		return "PPPoE"
	case 11:
		return "STP"
	case 12:
		return "LLC"
	default:
		return "L2"
	}
}

// checkArpBinding records an ARP-observed IP↔MAC pair and emits an alert
// if the IP's MAC changed (ARP spoofing / gateway impersonation / duplicate-IP).
// Nil-safe: no-op when ipMacWatcher is unset.
func (d *Dispatcher) checkArpBinding(ip, mac string, ts time.Time) {
	if d.ipMacWatcher == nil {
		return
	}
	conflict, oldMAC := d.ipMacWatcher.Check(ip, mac)
	if !conflict {
		return
	}
	ft := model.FiveTuple{SrcIP: ip, Protocol: "ARP"}
	d.emitAlert(&model.Alert{
		Timestamp:  ts,
		RuleID:     9100, // ARP spoofing / IP-MAC conflict rule range
		RuleName:   "ARP IP-MAC Conflict",
		RuleType:   "arp_spoof",
		AlertLevel: "warning",
		FiveTuple:  ft,
		FlowHash:   fiveTupleHash(ft),
		Details:    fmt.Sprintf("IP %s changed MAC %s → %s (possible ARP spoofing)", ip, oldMAC, mac),
	})
}

// emitVolumeSpikeAlert emits an alert for a traffic volume anomaly detected
// by VolumeBaseline.
func (d *Dispatcher) emitVolumeSpikeAlert(spike anomaly.SpikeEvent) {
	ft := model.FiveTuple{SrcIP: spike.SrcIP, Protocol: "TRAFFIC"}
	var multiplier float64
	if spike.BaselineBps > 0 {
		multiplier = spike.RateBps / spike.BaselineBps
	}
	d.emitAlert(&model.Alert{
		Timestamp:  spike.Ts,
		RuleID:     9200, // volume spike anomaly rule range
		RuleName:   "Traffic Volume Spike",
		RuleType:   "volume_spike",
		AlertLevel: "warning",
		FiveTuple:  ft,
		FlowHash:   fiveTupleHash(ft),
		Details: fmt.Sprintf("src=%s rate=%.0f B/s baseline=%.0f B/s (%.1fx)",
			spike.SrcIP, spike.RateBps, spike.BaselineBps, multiplier),
	})
}

// tcpFlagsFromFrame extracts the TCP flags byte from a raw ethernet frame.
// Returns (flags, true) if the frame is Ethernet→IPv4/IPv6→TCP; (0, false) otherwise.
// Lightweight: only parses enough to reach the flags byte (offset 13 in TCP header).
func tcpFlagsFromFrame(b []byte) (flags uint8, ok bool) {
	if len(b) < 14 {
		return 0, false
	}
	off := 14
	etherType := uint16(b[12])<<8 | uint16(b[13])

	// Skip single VLAN tag (0x8100).
	for etherType == 0x8100 {
		off += 4
		if len(b) < off+2 {
			return 0, false
		}
		etherType = uint16(b[off-2])<<8 | uint16(b[off-1])
	}

	switch etherType {
	case 0x0800: // IPv4
		if len(b) < off+20 {
			return 0, false
		}
		ihl := int(b[off]&0x0f) * 4
		if ihl < 20 || len(b) < off+ihl+20 {
			return 0, false
		}
		if b[off+9] != 6 { // protocol != TCP
			return 0, false
		}
		return b[off+ihl+13], true

	case 0x86dd: // IPv6
		if len(b) < off+40+20 {
			return 0, false
		}
		if b[off+6] != 6 { // next header != TCP
			return 0, false
		}
		return b[off+40+13], true
	}
	return 0, false
}

// TCP flag bits.
const (
	tcpFlagSYN = 0x02
	tcpFlagACK = 0x10
)

// emitAlert applies rate limiting (per flow-hash + rule-ID) and severity
// filtering, then persists the alert to the store and mirrors it into the
// in-memory ring for immediate dashboard visibility. Centralises the
// 5-step emit sequence (rate-limit check → severity gate → store → cache →
// stats) that was previously duplicated across every alert call site
// (port scan, nDPI risk, JA3 threat, ARP conflict, volume spike).
// Returns true if the alert was actually emitted (not rate-limited).
func (d *Dispatcher) emitAlert(a *model.Alert) bool {
	if d.limiter != nil && !d.limiter.TryAdmit(a.FlowHash, a.RuleID) {
		d.stats.AlertsSuppressed.Add(1)
		return false
	}
	if severityMeetsThreshold(a.AlertLevel, d.alertMinSeverity) {
		d.store.PushAlert(a)
	}
	if d.caches != nil && d.caches.Alerts != nil {
		d.caches.Alerts.Push(a)
	}
	d.stats.AlertsEmitted.Add(1)
	return true
}

// severityMeetsThreshold returns true if the alert severity is at or above
// the configured minimum. Empty threshold = store everything (info+).
func severityMeetsThreshold(severity, threshold string) bool {
	if threshold == "" || threshold == "info" {
		return true
	}
	rank := map[string]int{"info": 0, "warning": 1, "error": 2, "critical": 3}
	r, ok := rank[severity]
	if !ok {
		return true // unknown severity → err on side of storing
	}
	t, ok := rank[threshold]
	if !ok {
		return true // unknown threshold → store everything
	}
	return r >= t
}
