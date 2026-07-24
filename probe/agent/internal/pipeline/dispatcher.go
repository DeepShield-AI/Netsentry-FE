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
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"netsentry/probe/agent/internal/alert"
	"netsentry/probe/agent/internal/anomaly"
	"netsentry/probe/agent/internal/cache"
	"netsentry/probe/agent/internal/correlate"
	"netsentry/probe/agent/internal/flowfeat"
	"netsentry/probe/agent/internal/intel"
	"netsentry/probe/agent/internal/intel/ja3"
	"netsentry/probe/agent/internal/ipc"
	"netsentry/probe/agent/internal/parser"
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

	// Audit protocol caches (SMTP/FTP/Telnet/Database/Auth).
	SMTP   *cache.Ring[model.Session]
	FTP    *cache.Ring[model.Session]
	Telnet *cache.Ring[model.Session]
	DB     *cache.Ring[model.Session]
	Auth   *cache.Ring[model.Session]
	SSH    *cache.Ring[model.Session]
}

// CacheCaps holds every in-memory ring capacity. All fields are entry
// counts; zero values are clamped to a small default by NewCachesFrom.
type CacheCaps struct {
	DNS, HTTP, TLS, Alerts, Flows, L2Events, DNSTx, HTTPTx int
	SMTP, FTP, Telnet, DB, Auth                            int
	SSH                                                    int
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
		TLS:      cache.New[model.Session](d(c.TLS, 1024)),
		Alerts:   cache.New[model.Alert](d(c.Alerts, 512)),
		Flows:    cache.New[model.Flow](d(c.Flows, 4096)),
		L2Events: cache.New[model.Flow](d(c.L2Events, 512)),
		DNSTx:    cache.New[model.DNSTransaction](d(c.DNSTx, 1024)),
		HTTPTx:   cache.New[model.HTTPTransaction](d(c.HTTPTx, 1024)),
		SMTP:     cache.New[model.Session](d(c.SMTP, 512)),
		FTP:      cache.New[model.Session](d(c.FTP, 512)),
		Telnet:   cache.New[model.Session](d(c.Telnet, 256)),
		DB:       cache.New[model.Session](d(c.DB, 512)),
		Auth:     cache.New[model.Session](d(c.Auth, 256)),
		SSH:      cache.New[model.Session](d(c.SSH, 256)),
	}
}

// NewCaches 创建一组 ring，按协议分类。容量自动向上取整到 2 的幂。
// 保留旧签名供测试使用；L2Events/DNSTx/HTTPTx 取派生默认值。
func NewCaches(dnsCap, httpCap, tlsCap, alertCap, flowCap int) *Caches {
	return NewCachesFrom(CacheCaps{
		DNS: dnsCap, HTTP: httpCap, TLS: tlsCap,
		Alerts: alertCap, Flows: flowCap,
		L2Events: 512, DNSTx: dnsCap, HTTPTx: httpCap,
	})
}

// Stats 是 dispatcher 暴露的累计计数器，atomic 安全。
type Stats struct {
	Packets      atomic.Uint64 // IPC OnPacket 调用次数
	Bytes        atomic.Uint64 // 累计 OrigLen
	Flows        atomic.Uint64 // FlowSnapshot 帧
	Heartbeats   atomic.Uint64 // Heartbeat 帧
	DNSParsed    atomic.Uint64 // 成功解析的 DNS 包数
	HTTPParsed   atomic.Uint64
	TLSParsed    atomic.Uint64 // M1-S2: 经 reassembly 后解析的 TLS handshake 数
	SMTPParsed   atomic.Uint64
	FTPParsed    atomic.Uint64
	TelnetParsed atomic.Uint64
	DBParsed     atomic.Uint64
	AuthParsed   atomic.Uint64
	ParseErrors  atomic.Uint64 // parser 返回的非 ErrNot* 错误（真正的格式错误）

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
	IocHits          atomic.Uint64 // IOC 匹配命中数（IP/域名/URL/证书）

	// Robustness/resilience counters (forwarded from capture heartbeat).
	WorkerRestarts    atomic.Uint64
	WorkerStalls      atomic.Uint64
	IfaceDownSeconds  atomic.Uint64
	PcapSkipped       atomic.Uint64
	IpcBackpressure   atomic.Uint64
	FlowEvictions     atomic.Uint64
	DroppedIPC        atomic.Uint64 // IPC ring drops reported by capture
	FlowFiltered      atomic.Uint64 // TCP flows filtered (SYN scans, below threshold)
	FlowSnapshotsShed atomic.Uint64 // flow snapshots dropped by the pump when async workers fell behind (keeps pump draining → prevents capture-side IPC ring FULL)

	// Per-protocol packet counters (from IPC packets, not flows).
	TCPPackets  atomic.Uint64
	UDPPackets  atomic.Uint64
	ICMPPackets atomic.Uint64

	// TCP connection latency aggregation (SYN→SYN-ACK).
	// Rolling window: last N measurements for average calculation.
	latencyMu      sync.Mutex
	latencySum     float64   // sum of recent measurements (ms)
	latencyCount   int       // count of recent measurements
	latencySamples []float64 // rolling window (capped at 256)

	// TCP retransmission detection: track seen (seq, ack) per flow.
	// Approximate: count duplicate SEQ numbers as retransmits.
	TCPRetransmits atomic.Uint64
	SYNCount       atomic.Uint64
	SYNACKCount    atomic.Uint64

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

	// Capture-global previous snapshot. All workers share one Metrics
	// instance (atomic counters), so every heartbeat carries the same
	// global cumulative values. We track a single prev to avoid counting
	// the same increment N times (once per worker).
	captureGlobalPrev workerHbSnap
	captureGlobalSeen bool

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
// Uses Load-first pattern: after warm-up (first few hundred distinct protos)
// the fast path is just an atomic pointer load + Add — no allocation. The old
// LoadOrStore allocated a fresh *atomic.Uint64 on EVERY call only to discard
// it 99.9% of the time.
func (s *Stats) IncNdpiProto(master, app uint16) uint64 {
	key := uint32(master)<<16 | uint32(app)
	if c, ok := s.NdpiProtoCounts.Load(key); ok {
		return c.(*atomic.Uint64).Add(1)
	}
	// Slow path: first time seeing this (master, app) pair.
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

	// localCIDRs defines internal network ranges (e.g. 10.0.0.0/8,
	// 172.16.0.0/12, 192.168.0.0/16) for bandwidth direction classification
	// on mirror-port deployments. src∈local→dst∉local = upstream (bytes_out),
	// src∉local→dst∈local = downstream (bytes_in).
	localCIDRs []*net.IPNet

	// flowFilter: drop incomplete TCP flows (SYN scans) before writing to store.
	flowFilterEnabled     bool
	flowFilterTCPMinPkts  uint64
	flowFilterTCPMinBytes uint64
	flowFilterIgnorePorts map[uint16]struct{}

	// segmentLookup resolves a time range to segment IDs, used to populate
	// Flow.SegmentIDs at write time for O(K) PCAP extraction. May be nil.
	segmentLookup func(firstNs, lastNs int64) []uint32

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

	// trafficStats aggregates real-time top-N domains/apps/connections and
	// online users for the dashboard.
	trafficStats *trafficstats.Aggregator

	// connMaxBytes tracks the maximum cumulative bytes seen per flow, keyed
	// by the stable per-flow FlowHash (uint64) — the same flow identity used
	// by synthSeen dedup. Delta = newMax − oldMax. Keying by the numeric hash
	// instead of a freshly-concatenated 5-tuple string avoids a per-snapshot
	// string allocation (and the string-hashing cost of the two sync.Map
	// lookups). This handles capture re-hashing a flow across snapshot cycles
	// (counters restart from 0 → rawBytes < oldMax → snapshot ignored).
	connMaxBytes sync.Map
	connMaxPkts  sync.Map

	// prevRetx tracks last-seen reassembly retransmission count to compute deltas.
	prevRetx uint64

	// intelEnricher queries the server's threat intel API (token-billed)
	// to check IP/domain reputation. Nil-safe; nil disables.
	intelEnricher *intel.Enricher

	// iocPuller provides local O(1) IOC matching against the pulled IOC
	// set (IP/domain/URL/hash). Nil-safe; nil disables.
	iocPuller *intel.Puller

	// iocHitDir is where IOC hit records are written as JSONL files.
	// Empty = no file output (alerts still go through emitAlert).
	iocHitDir string

	// iocHitFile is the open JSONL file for IOC hit logging.
	// Rotated hourly into YYYY-MM-DD/HH/ subdirectories.
	iocHitFile *os.File
	iocHitMu   sync.Mutex
	iocHitHour string // current "2006-01-02/15" to detect rotation

	// iocChecked is a double-buffered seen-set keyed by FlowHash.
	// Each flow is IOC-checked only once (first snapshot). The active
	// generation is swapped every iocSwapInterval to reclaim memory
	// from expired flows. Protected by iocMu because async flow-snapshot
	// workers can call checkIOCMatches on the same shard concurrently.
	iocMu         sync.Mutex
	iocChecked    [2]map[uint64]struct{}
	iocCheckedGen uint8     // 0 or 1 — active generation
	iocLastSwap   time.Time // last generation swap timestamp

	// flowfeatMgr is the online flow feature extractor. When non-nil, every
	// IP packet is fed to the accumulator and features are emitted on flow
	// close. Nil-safe; nil disables online extraction.
	flowfeatMgr *flowfeat.Manager

	// parseLevel controls L7 parsing depth on the hot path:
	//   0 = none (pure flow-snapshot mode, zero L7 CPU)
	//   1 = DNS + TLS/JA3 only (security essentials)
	//   2 = full (DNS + HTTP + TLS + QUIC + ICMP) — default
	parseLevel uint8

	// ipPool deduplicates IP address strings across all pumps. After warmup
	// (< 1s on most networks) every ipFromBytes returns a pointer load
	// instead of a new string allocation.
	ipPool ipIntern

	// synthMu + synthSeenMap deduplicates audit-cache entries synthesised
	// from flow-snapshot L7 fields. Key = (FlowHash, kindHash).
	synthMu      sync.Mutex
	synthSeenMap map[[2]uint64]struct{}

	// bwBuf accumulates per-packet bandwidth deltas locally (atomics, per-
	// shard). Flushed to trafficStats.RecordBandwidth on ProtoCountBatch
	// boundaries (~every 64-512 packets) instead of acquiring the shared
	// Aggregator mutex per packet.
	bwBufIn  atomic.Uint64 // accumulated bytes_in
	bwBufOut atomic.Uint64 // accumulated bytes_out
	bwPktIn  atomic.Uint64 // accumulated pkts_in
	bwPktOut atomic.Uint64 // accumulated pkts_out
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

// SetParseLevel sets the L7 parsing depth (0=none, 1=dns+tls, 2=full).
func (d *Dispatcher) SetParseLevel(level uint8) {
	if level > 2 {
		level = 2
	}
	d.parseLevel = level
}

// SetTrafficStats enables real-time traffic statistics aggregation.
func (d *Dispatcher) SetTrafficStats(a *trafficstats.Aggregator) {
	d.trafficStats = a
}

// TrafficStats returns the traffic stats aggregator (may be nil).
func (d *Dispatcher) TrafficStats() *trafficstats.Aggregator { return d.trafficStats }

// SetFlowFeatManager enables online flow feature extraction. When set, every
// IP packet is fed to the manager's accumulator and features are emitted on
// flow close or idle timeout. Pass nil to disable.
func (d *Dispatcher) SetFlowFeatManager(m *flowfeat.Manager) {
	d.flowfeatMgr = m
}

// FlowFeatManager returns the online flow feature manager (may be nil).
func (d *Dispatcher) FlowFeatManager() *flowfeat.Manager { return d.flowfeatMgr }

// SetIntelEnricher enables server-side threat intel enrichment (token-billed).
func (d *Dispatcher) SetIntelEnricher(e *intel.Enricher) {
	d.intelEnricher = e
}

// SetIOCPuller enables local IOC matching (IP/domain/URL/hash) against the
// pulled IOC set. The puller's MatchIP/MatchDomain/MatchIndicator are O(1)
// map lookups protected by RWMutex — safe for hot-path calls.
func (d *Dispatcher) SetIOCPuller(p *intel.Puller) {
	d.iocPuller = p
}

// SetIOCHitDir configures the directory for IOC hit JSONL output.
// The file is opened lazily on first hit.
func (d *Dispatcher) SetIOCHitDir(dir string) {
	if dir == "" {
		return
	}
	_ = os.MkdirAll(dir, 0755)
	d.iocHitDir = dir
}

// writeIOCHit appends a JSONL record to the IOC hits file. Called only on
// IOC matches (rare relative to packet rate), so the mutex + json.Marshal
// overhead is negligible.
// Files are rotated hourly into YYYY-MM-DD/HH/ subdirectories.
func (d *Dispatcher) writeIOCHit(rec map[string]any) {
	if d.iocHitDir == "" {
		return
	}
	d.iocHitMu.Lock()
	defer d.iocHitMu.Unlock()

	nowHour := time.Now().Format("2006-01-02/15")
	if d.iocHitFile == nil || nowHour != d.iocHitHour {
		// Rotate: close old file, open new one in the hourly directory
		if d.iocHitFile != nil {
			d.iocHitFile.Close()
			d.iocHitFile = nil
		}
		dir := filepath.Join(d.iocHitDir, nowHour)
		_ = os.MkdirAll(dir, 0755)
		path := filepath.Join(dir, "ioc_hits.jsonl")
		f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
		if err != nil {
			return
		}
		d.iocHitFile = f
		d.iocHitHour = nowHour
	}
	b, _ := json.Marshal(rec)
	d.iocHitFile.Write(b)
	d.iocHitFile.Write([]byte{'\n'})
}

// iocSwapInterval controls how often the IOC seen-set generations are
// swapped. This should be >= flow_expire_seconds to ensure expired flows
// are eventually rechecked if they reappear.
const iocSwapInterval = 5 * time.Minute

// checkIOCMatches runs all IOC checks for a flow and emits alerts + hit records.
// Each flow (identified by FlowHash) is checked only on its **first** snapshot;
// subsequent snapshots for the same flow skip the lookup entirely (~2ns map hit
// vs 37ns MatchAll). The seen-set is double-buffered and swapped every 5 min
// to reclaim memory from expired flows.
func (d *Dispatcher) checkIOCMatches(ft model.FiveTuple, flowHash uint64, host, httpURL, certSHA1 string, now time.Time) {
	if d.iocPuller == nil {
		return
	}

	// Lock: async flow-snapshot workers can call this on the same shard concurrently.
	d.iocMu.Lock()

	// ── Periodically swap generations to reclaim expired flow entries ──
	if now.Sub(d.iocLastSwap) >= iocSwapInterval {
		old := 1 - d.iocCheckedGen
		// Clear the old generation (will become the new active on next swap)
		for k := range d.iocChecked[old] {
			delete(d.iocChecked[old], k)
		}
		d.iocCheckedGen = old
		d.iocLastSwap = now
	}

	// ── Skip if this flow was already checked in either generation ──
	gen := d.iocCheckedGen
	if _, seen := d.iocChecked[gen][flowHash]; seen {
		d.iocMu.Unlock()
		return
	}
	if _, seen := d.iocChecked[1-gen][flowHash]; seen {
		d.iocMu.Unlock()
		return
	}
	// Mark as checked in the active generation
	if d.iocChecked[gen] == nil {
		d.iocChecked[gen] = make(map[uint64]struct{}, 4096)
	}
	d.iocChecked[gen][flowHash] = struct{}{}
	d.iocMu.Unlock()

	// Single RLock for all 5 lookups (src IP, dst IP, domain, URL, cert hash)
	r := d.iocPuller.MatchAll(ft.SrcIP, ft.DstIP, host, httpURL, certSHA1)

	if r.SrcIP != nil {
		d.emitAlert(&model.Alert{
			Timestamp:  now,
			RuleID:     9800001,
			RuleName:   "IOC: Malicious source IP: " + ft.SrcIP,
			RuleType:   "ioc_ip",
			AlertLevel: severityFromConfidence(r.SrcIP.Confidence),
			FiveTuple:  ft,
			FlowHash:   flowHash,
			Details:    fmt.Sprintf("src_ip=%s type=%s sources=%v threat=%s", ft.SrcIP, r.SrcIP.Type, r.SrcIP.Sources, r.SrcIP.ThreatType),
		})
		d.writeIOCHit(map[string]any{
			"ts":         now.Format(time.RFC3339Nano),
			"match_type": "ip_src",
			"indicator":  ft.SrcIP,
			"ioc":        r.SrcIP,
			"flow_hash":  flowHash,
			"five_tuple": ft,
		})
		d.stats.IocHits.Add(1)
	}
	if r.DstIP != nil {
		d.emitAlert(&model.Alert{
			Timestamp:  now,
			RuleID:     9800002,
			RuleName:   "IOC: Malicious dest IP: " + ft.DstIP,
			RuleType:   "ioc_ip",
			AlertLevel: severityFromConfidence(r.DstIP.Confidence),
			FiveTuple:  ft,
			FlowHash:   flowHash,
			Details:    fmt.Sprintf("dst_ip=%s type=%s sources=%v threat=%s", ft.DstIP, r.DstIP.Type, r.DstIP.Sources, r.DstIP.ThreatType),
		})
		d.writeIOCHit(map[string]any{
			"ts":         now.Format(time.RFC3339Nano),
			"match_type": "ip_dst",
			"indicator":  ft.DstIP,
			"ioc":        r.DstIP,
			"flow_hash":  flowHash,
			"five_tuple": ft,
		})
		d.stats.IocHits.Add(1)
	}
	if r.Domain != nil {
		d.emitAlert(&model.Alert{
			Timestamp:  now,
			RuleID:     9800003,
			RuleName:   "IOC: Malicious domain: " + host,
			RuleType:   "ioc_domain",
			AlertLevel: severityFromConfidence(r.Domain.Confidence),
			FiveTuple:  ft,
			FlowHash:   flowHash,
			Details:    fmt.Sprintf("domain=%s type=%s sources=%v threat=%s", host, r.Domain.Type, r.Domain.Sources, r.Domain.ThreatType),
		})
		d.writeIOCHit(map[string]any{
			"ts":         now.Format(time.RFC3339Nano),
			"match_type": "domain",
			"indicator":  host,
			"ioc":        r.Domain,
			"flow_hash":  flowHash,
			"five_tuple": ft,
		})
		d.stats.IocHits.Add(1)
	}
	if r.URL != nil {
		d.emitAlert(&model.Alert{
			Timestamp:  now,
			RuleID:     9800004,
			RuleName:   "IOC: Malicious URL detected",
			RuleType:   "ioc_url",
			AlertLevel: severityFromConfidence(r.URL.Confidence),
			FiveTuple:  ft,
			FlowHash:   flowHash,
			Details:    fmt.Sprintf("url=%s type=%s sources=%v threat=%s", httpURL, r.URL.Type, r.URL.Sources, r.URL.ThreatType),
		})
		d.writeIOCHit(map[string]any{
			"ts":         now.Format(time.RFC3339Nano),
			"match_type": "url",
			"indicator":  httpURL,
			"ioc":        r.URL,
			"flow_hash":  flowHash,
			"five_tuple": ft,
		})
		d.stats.IocHits.Add(1)
	}
	if r.CertHash != nil {
		d.emitAlert(&model.Alert{
			Timestamp:  now,
			RuleID:     9800005,
			RuleName:   "IOC: Malicious certificate hash: " + certSHA1,
			RuleType:   "ioc_cert",
			AlertLevel: severityFromConfidence(r.CertHash.Confidence),
			FiveTuple:  ft,
			FlowHash:   flowHash,
			Details:    fmt.Sprintf("cert_sha1=%s type=%s sources=%v threat=%s", certSHA1, r.CertHash.Type, r.CertHash.Sources, r.CertHash.ThreatType),
		})
		d.writeIOCHit(map[string]any{
			"ts":         now.Format(time.RFC3339Nano),
			"match_type": "cert_hash",
			"indicator":  certSHA1,
			"ioc":        r.CertHash,
			"flow_hash":  flowHash,
			"five_tuple": ft,
		})
		d.stats.IocHits.Add(1)
	}
}

// severityFromConfidence maps IOC confidence (0.0-1.0) to alert severity.
func severityFromConfidence(c float32) string {
	if c >= 0.8 {
		return "critical"
	}
	if c >= 0.5 {
		return "error"
	}
	if c >= 0.3 {
		return "warning"
	}
	return "info"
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

// SetLocalCIDRs configures internal network ranges for bandwidth direction
// classification. On mirror-port deployments, neither src nor dst IP belongs
// to the probe host, so localIPs alone yields "unknown" for everything.
// With CIDRs we can classify: local→external = upstream, external→local = downstream.
func (d *Dispatcher) SetLocalCIDRs(cidrs []*net.IPNet) {
	d.localCIDRs = cidrs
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

// fiveTupleHash computes a FNV-1a hash of the five-tuple for use as a
// limiter key. Uses io.WriteString + manual port encoding to avoid
// fmt.Fprintf (which allocates []interface{} + reflect per call).
func fiveTupleHash(ft model.FiveTuple) uint64 {
	h := fnv.New64a()
	_, _ = io.WriteString(h, ft.SrcIP)
	h.Write([]byte{':'})
	_, _ = io.WriteString(h, ft.DstIP)
	h.Write([]byte{':'})
	var portBuf [4]byte
	portBuf[0] = byte(ft.SrcPort >> 8)
	portBuf[1] = byte(ft.SrcPort)
	portBuf[2] = byte(ft.DstPort >> 8)
	portBuf[3] = byte(ft.DstPort)
	h.Write(portBuf[:])
	_, _ = io.WriteString(h, ft.Protocol)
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
	if len(d.localIPs) == 0 && len(d.localCIDRs) == 0 {
		return "unknown"
	}
	srcLocal := d.isLocalIP(srcIP)
	dstLocal := d.isLocalIP(dstIP)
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

// isLocalIP checks if an IP string belongs to the local network:
// first via exact match in localIPs, then via CIDR match in localCIDRs.
func (d *Dispatcher) isLocalIP(ipStr string) bool {
	if _, ok := d.localIPs[ipStr]; ok {
		return true
	}
	if len(d.localCIDRs) > 0 {
		ip := net.ParseIP(ipStr)
		if ip != nil {
			for _, cidr := range d.localCIDRs {
				if cidr.Contains(ip) {
					return true
				}
			}
		}
	}
	return false
}

// RecordLatency adds a TCP connect latency sample (ms) to the rolling window.
func (s *Stats) RecordLatency(ms float64) {
	s.latencyMu.Lock()
	defer s.latencyMu.Unlock()
	const maxSamples = 256
	if len(s.latencySamples) >= maxSamples {
		// Remove oldest
		s.latencySum -= s.latencySamples[0]
		s.latencySamples = s.latencySamples[1:]
		s.latencyCount--
	}
	s.latencySamples = append(s.latencySamples, ms)
	s.latencySum += ms
	s.latencyCount++
}

// AvgLatencyMs returns the rolling average TCP connect latency in ms.
func (s *Stats) AvgLatencyMs() float64 {
	s.latencyMu.Lock()
	defer s.latencyMu.Unlock()
	if s.latencyCount == 0 {
		return 0
	}
	return s.latencySum / float64(s.latencyCount)
}

// isLocalRawIP checks CIDR membership using raw [16]byte IP from IPC.
// Fast path for the common RFC-1918 CIDRs avoids net.IPNet.Contains and
// its per-call net.IP slice allocation (~200ns → ~5ns per packet).
func (d *Dispatcher) isLocalRawIP(ip [16]byte, isV6 bool) bool {
	if !isV6 {
		b0, b1 := ip[0], ip[1]
		if b0 == 10 {
			return true // 10.0.0.0/8
		}
		if b0 == 172 && b1 >= 16 && b1 <= 31 {
			return true // 172.16.0.0/12
		}
		if b0 == 192 && b1 == 168 {
			return true // 192.168.0.0/16
		}
		if b0 == 127 {
			return true // 127.0.0.0/8
		}
	}
	// Generic fallback for custom CIDRs or IPv6
	if isV6 {
		for _, cidr := range d.localCIDRs {
			if cidr.Contains(net.IP(ip[:])) {
				return true
			}
		}
	} else {
		for _, cidr := range d.localCIDRs {
			ones, bits := cidr.Mask.Size()
			if bits != 32 {
				continue
			}
			cip := cidr.IP.To4()
			if cip == nil {
				continue
			}
			// Already covered by fast path above
			if cip[0] == 10 || (cip[0] == 172 && cip[1] >= 16 && cip[1] <= 31) ||
				(cip[0] == 192 && cip[1] == 168) || cip[0] == 127 {
				continue
			}
			_ = ones // suppress unused
			if cidr.Contains(net.IP(ip[:4])) {
				return true
			}
		}
	}
	return false
}

// recordPacketBandwidth classifies direction and accumulates into the per-
// shard bandwidth buffer (bwBuf*). The buffer is drained to trafficStats
// by FlushProtoCountBatch at batch boundaries (~64-512 packets), replacing
// the previous per-packet trafficStats.RecordBandwidth() mutex acquisition.
func (d *Dispatcher) recordPacketBandwidth(srcIP, dstIP [16]byte, isV6 bool, origLen uint32) {
	srcLocal := d.isLocalRawIP(srcIP, isV6)
	dstLocal := d.isLocalRawIP(dstIP, isV6)
	bytes := uint64(origLen)
	switch {
	case srcLocal && !dstLocal:
		d.bwBufOut.Add(bytes)
		d.bwPktOut.Add(1)
	case !srcLocal && dstLocal:
		d.bwBufIn.Add(bytes)
		d.bwPktIn.Add(1)
	default:
		d.bwBufIn.Add(bytes)
		d.bwPktIn.Add(1)
	}
}

// New 创建 dispatcher。caches、stats、reasm、st 必须非 nil。
// 调用方应该单独 go reasm.Run(ctx) 启动后台 sweeper。
// 未配置 ClickHouse 时传 store.NewNoop()。
// limiter 可为 nil（测试中用）；生产路径必须传一个真 limiter 以避免 alert 风暴。
func New(caches *Caches, stats *Stats, reasm *reassembly.Manager, st store.Store, lim *alert.RateLimiter) *Dispatcher {
	d := &Dispatcher{caches: caches, stats: stats, reasm: reasm, store: st, limiter: lim, parseLevel: 2}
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
			// Feed key-protocol stats for DNS
			if d.trafficStats != nil {
				d.trafficStats.RecordProtocolLatency("DNS", tx.LatencyMs, 0, tx.ClientIP, tx.ServerIP, tx.Timeout)
				d.trafficStats.RecordSession(trafficstats.SessionRecord{
					Timestamp: tx.QueryTimestamp, SrcIP: tx.ClientIP, DstIP: tx.ServerIP,
					DstPort: tx.ServerPort, Protocol: "DNS", App: "DNS",
					ClientMs: tx.LatencyMs, TotalMs: tx.LatencyMs, Failed: tx.Timeout, Domain: tx.Domain,
				})
				d.trafficStats.RecordAppLatency("DNS", tx.LatencyMs, 0, tx.Timeout, 0, 0)
				d.trafficStats.RecordDomainLatency(tx.Domain, tx.LatencyMs, tx.Timeout)
				// Security analytics: passive DNS, domain profiling, DNS tunnel detection
				d.trafficStats.RecordPassiveDNS(tx.Domain, tx.QueryTimestamp, tx.ClientIP, tx.ResponseIPs, tx.QueryType)
				d.trafficStats.RecordDomainQuery(tx.Domain, tx.QueryTimestamp, tx.ClientIP, tx.ResponseIPs, tx.LatencyMs, tx.Timeout)
				if len(tx.Domain) > 0 {
					base, sub := splitDomain(tx.Domain)
					d.trafficStats.RecordDNSQuery(base, sub, tx.QueryTimestamp)
				}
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
			// Feed key-protocol stats for HTTP/HTTPS
			if d.trafficStats != nil {
				proto := "HTTP"
				if tx.ServerPort == 443 {
					proto = "HTTPS"
				}
				d.trafficStats.RecordProtocolLatency(proto, 0, tx.LatencyMs, tx.ClientIP, tx.ServerIP, tx.Timeout)
				d.trafficStats.RecordSession(trafficstats.SessionRecord{
					Timestamp: tx.RequestTimestamp, SrcIP: tx.ClientIP, DstIP: tx.ServerIP,
					SrcPort: tx.ClientPort, DstPort: tx.ServerPort, Protocol: proto, App: proto,
					ServerMs: tx.LatencyMs, TotalMs: tx.LatencyMs, Failed: tx.Timeout, Domain: tx.Host,
					Bytes: uint64(tx.RequestSize + tx.ResponseSize),
				})
				d.trafficStats.RecordAppLatency(proto, 0, tx.LatencyMs, tx.Timeout, 0, 0)
				d.trafficStats.RecordDomainLatency(tx.Host, tx.LatencyMs, tx.Timeout)
				// Record HTTP request for domain realtime/analysis
				if tx.Host != "" {
					d.trafficStats.RecordDomainHTTPRequest(
						tx.Host, tx.RequestTimestamp, tx.ClientIP, tx.ServerIP,
						tx.ServerPort, tx.StatusCode, tx.LatencyMs, tx.Timeout,
					)
				}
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

// FlushProtoCountBatch implements ipc.ProtoCountBatchSink. The IPC pump
// accumulates per-protocol packet classifications locally (goroutine-local,
// zero contention) and flushes them here once per ring-batch. This replaces
// 6 per-packet atomic.Add calls on shared Stats with one batched add per
// ~64-512 packets — eliminating cross-core cache-line bouncing on the
// TCPPackets/UDPPackets/ICMPPackets/NdpiClassified/NdpiFinal/NdpiRiskFlagged
// counters.
//
// Additionally, drains the per-shard bandwidth buffer to trafficStats
// (RecordBandwidth) so the shared Aggregator mutex is acquired at batch
// frequency instead of per-packet.
func (d *Dispatcher) FlushProtoCountBatch(tcp, udp, icmp, ndpiClassified, ndpiFinal, ndpiRisk uint64) {
	if tcp > 0 {
		d.stats.TCPPackets.Add(tcp)
	}
	if udp > 0 {
		d.stats.UDPPackets.Add(udp)
	}
	if icmp > 0 {
		d.stats.ICMPPackets.Add(icmp)
	}
	if ndpiClassified > 0 {
		d.stats.NdpiClassified.Add(ndpiClassified)
	}
	if ndpiFinal > 0 {
		d.stats.NdpiFinal.Add(ndpiFinal)
	}
	if ndpiRisk > 0 {
		d.stats.NdpiRiskFlagged.Add(ndpiRisk)
	}
	// Drain per-shard bandwidth buffer while we're here (same cadence).
	d.flushBandwidthBuf()
}

// flushBandwidthBuf drains the local bandwidth accumulators into the shared
// trafficStats.Aggregator. Called from FlushProtoCountBatch (batch cadence)
// and OnHeartbeat (periodic). The Aggregator mutex is now acquired at most
// once per batch instead of per packet.
func (d *Dispatcher) flushBandwidthBuf() {
	if d.trafficStats == nil {
		return
	}
	bIn := d.bwBufIn.Swap(0)
	bOut := d.bwBufOut.Swap(0)
	pIn := d.bwPktIn.Swap(0)
	pOut := d.bwPktOut.Swap(0)
	if bIn|bOut|pIn|pOut == 0 {
		return
	}
	d.trafficStats.RecordBandwidth(0, bIn, bOut, pIn, pOut)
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

	// Lazy timestamp: only computed on paths that need it (L2, L7 parsers).
	// For the ~70% of packets that hit neither, we skip the ~8ns conversion.
	var now time.Time
	tsComputed := false

	// ── L2-only frames (ARP/LLDP/STP etc) — no flow table, push directly ──
	// These go to the dedicated L2Events ring so they aren't overwritten
	// by the much more frequent IP flow snapshots in the Flows ring.
	if p.L2Flags&ipc.L2FlagHasL3 == 0 && p.L2Proto != 0 {
		if d.caches != nil && d.caches.L2Events != nil {
			now = time.Unix(0, int64(p.TsNs))
			tsComputed = true
			ft := d.fiveTupleFromIPC(p.SrcIP, p.DstIP, p.SrcPort, p.DstPort, p.Protocol, p.IsV6)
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

	// ── Per-protocol packet counters ─────────────────────────────────
	// NOTE: TCP/UDP/ICMP/NdpiClassified/NdpiFinal/NdpiRiskFlagged counters
	// are now batched at the IPC pump level via ProtoCountBatchSink.
	// The pump accumulates locally and calls FlushProtoCountBatch every
	// ~64-512 packets, eliminating per-packet cross-core atomic contention.
	// IncNdpiProto stays per-packet (sync.Map load + atomic add, negligible).

	// ── Per-packet bandwidth direction classification ────────────────
	// When localCIDRs is configured, classify each IP packet's direction
	// (upstream/downstream) and accumulate into per-shard bwBuf* atomics.
	// Drained to trafficStats by FlushProtoCountBatch (batch cadence).
	if d.trafficStats != nil && len(d.localCIDRs) > 0 {
		d.recordPacketBandwidth(p.SrcIP, p.DstIP, p.IsV6, p.OrigLen)
	}

	// ── nDPI per-proto map (wire v2; zero on v1 frames) ──────────────
	// NdpiProtoCounts stays per-packet: sync.Map read (hot after warmup)
	// + atomic add = no mutex, negligible contention.
	if p.AppProto != 0 || p.MasterProto != 0 {
		d.stats.IncNdpiProto(p.MasterProto, p.AppProto)
	}

	// ── Online flow feature extraction ───────────────────────────────
	// Feed EVERY IP packet (TCP/UDP/ICMP) to the flow accumulator
	// BEFORE the L7 gate so no packets are missed. The hot-path cost is
	// ~100ns per packet (counter updates + Welford add).
	if d.flowfeatMgr != nil && len(p.Bytes) > 0 && (p.Protocol == 6 || p.Protocol == 17 || p.Protocol == 1 || p.Protocol == 58) {
		d.feedFlowFeat(&p)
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
	needTCPFlags := d.tcpConn != nil && p.Protocol == 6
	hotSMTP := p.Protocol == 6 && isSMTPPort(p.SrcPort, p.DstPort)
	hotFTP := p.Protocol == 6 && (p.SrcPort == 21 || p.DstPort == 21)
	hotTelnet := p.Protocol == 6 && (p.SrcPort == 23 || p.DstPort == 23)
	hotDB := p.Protocol == 6 && isDBPort(p.SrcPort, p.DstPort)
	hotAuth := p.Protocol == 6 && isAuthPort(p.SrcPort, p.DstPort)

	// parse_level gate: restrict which parsers fire.
	//   0 = none, 1 = DNS+TLS only, 2 = full (default)
	if d.parseLevel < 2 {
		hotHTTP = false
		if d.parseLevel < 1 {
			hotDNS = false
			hotQUIC = false
			hotTLS = false
		}
	}

	hotAudit := hotSMTP || hotFTP || hotTelnet || hotDB || hotAuth
	if !hotDNS && !hotQUIC && !hotHTTP && !hotTLS && !needTCPFlags && !hotAudit {
		return
	}

	// Compute timestamp for L7 parser path.
	if !tsComputed {
		now = time.Unix(0, int64(p.TsNs))
	}

	switch p.Protocol {
	case 17: // UDP
		if !hotDNS && !hotQUIC {
			return
		}
		payload := parser.L4Payload(p.Bytes, p.IsV6, 17, p.VlanDepth)
		if len(payload) == 0 {
			return
		}
		srcIP := d.ipFromBytesInterned(p.SrcIP, p.IsV6)
		dstIP := d.ipFromBytesInterned(p.DstIP, p.IsV6)
		if hotDNS {
			if sess, err := parser.ParseDNSPayload(payload, srcIP, dstIP, p.SrcPort, p.DstPort, now); err == nil {
				sess.Direction = d.dirFor(srcIP, dstIP)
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
		// packets (steady-state 1-RTT traffic, ~95% of QUIC volume) are
		// rejected with a single byte check before we touch any string or
		// Session allocation.
		if hotQUIC && len(payload) > 0 && payload[0]&0x80 != 0 {
			if sess, err := parser.ParseQUICPayload(payload, srcIP, dstIP, p.SrcPort, p.DstPort, now); err == nil {
				sess.Direction = d.dirFor(srcIP, dstIP)
				d.caches.TLS.Push(sess)
				d.store.PushTLS(sess)
				d.stats.TLSParsed.Add(1)
			}
		}

	case 6: // TCP
		// Combined flags + payload extraction: a single header walk gives us
		// both the TCP flags byte AND the L7 payload slice — one pass over
		// the Ethernet+IP+TCP headers instead of two.
		payload, tcpFlags, hdrOk := parser.L4PayloadTCP(p.Bytes, p.IsV6, p.VlanDepth)
		var srcIPStr, dstIPStr string

		// Handshake tracking (SYN / SYN-ACK).
		if needTCPFlags && hdrOk {
			syn := tcpFlags&tcpFlagSYN != 0
			ack := tcpFlags&tcpFlagACK != 0
			if syn && !ack {
				d.stats.SYNCount.Add(1)
				srcIPStr = d.ipFromBytesInterned(p.SrcIP, p.IsV6)
				dstIPStr = d.ipFromBytesInterned(p.DstIP, p.IsV6)
				ft := model.FiveTuple{SrcIP: srcIPStr, DstIP: dstIPStr, SrcPort: p.SrcPort, DstPort: p.DstPort, Protocol: "TCP"}
				d.tcpConn.OnSYN(ft, now)
			} else if syn && ack {
				d.stats.SYNACKCount.Add(1)
				srcIPStr = d.ipFromBytesInterned(p.SrcIP, p.IsV6)
				dstIPStr = d.ipFromBytesInterned(p.DstIP, p.IsV6)
				ft := model.FiveTuple{SrcIP: srcIPStr, DstIP: dstIPStr, SrcPort: p.SrcPort, DstPort: p.DstPort, Protocol: "TCP"}
				if ms, ok := d.tcpConn.OnSYNACK(ft, now); ok {
					d.stats.RecordLatency(ms)
					// Feed TCP key-protocol stats (SYN-ACK is server→client, so
					// client = DstIP, server = SrcIP from the SYN-ACK frame).
					if d.trafficStats != nil {
						d.trafficStats.RecordProtocolLatency("TCP", ms, 0, dstIPStr, srcIPStr, false)
						d.trafficStats.RecordSession(trafficstats.SessionRecord{
							Timestamp: now, SrcIP: dstIPStr, DstIP: srcIPStr,
							SrcPort: p.DstPort, DstPort: p.SrcPort, Protocol: "TCP", App: "SYN_ACK",
							ClientMs: ms, TotalMs: ms,
						})
						d.trafficStats.RecordAppLatency("SYN_ACK", ms, 0, false, 0, 0)
					}
				}
			}
		}

		if !hotHTTP && !hotTLS && !hotAudit {
			return
		}

		// Defer IP string allocation: for HTTP-only paths (no TLS), check
		// IsHTTPData BEFORE computing ipFromBytes. On a typical network ~60%
		// of TCP data on port 80 passes this check; the remaining 40% (ACKs,
		// retransmits, non-HTTP) avoids 2 string allocations entirely.
		if hotHTTP && !hotTLS && !hotAudit && (len(payload) == 0 || !parser.IsHTTPData(payload)) {
			return
		}
		if srcIPStr == "" {
			srcIPStr = d.ipFromBytesInterned(p.SrcIP, p.IsV6)
			dstIPStr = d.ipFromBytesInterned(p.DstIP, p.IsV6)
		}

		if hotHTTP && len(payload) > 0 {
			if sess, err := parser.ParseHTTPPayload(payload, srcIPStr, dstIPStr, p.SrcPort, p.DstPort, now); err == nil {
				sess.Direction = d.dirFor(srcIPStr, dstIPStr)
				if d.tcpConn != nil {
					if ms, ok := d.tcpConn.ConsumeConnectMs(sess.FiveTuple, now); ok {
						sess.TCPConnectMs = ms
					}
				}
				d.stats.HTTPParsed.Add(1)
				if d.httpCorr != nil {
					d.httpCorr.Push(sess)
				}
			} else if !isExpectedParseSkip(err) {
				d.stats.ParseErrors.Add(1)
			}
		}
		if hotTLS {
			// processTLSStream feeds the segment into the reassembler and only
			// allocates a *model.Packet when there are accumulated handshake
			// bytes to parse (first packets of each flow). Steady-state 443
			// data packets hit the reassembler's done-stream short-circuit and
			// skip the allocation entirely — critical now that HTTPS is
			// captured and dominates the packet mix.
			d.processTLSStream(&p)
		}

		// ── Audit protocol parsers (low-frequency) ─────────────────────
		if hotAudit && len(payload) > 0 {
			if srcIPStr == "" {
				srcIPStr = d.ipFromBytesInterned(p.SrcIP, p.IsV6)
				dstIPStr = d.ipFromBytesInterned(p.DstIP, p.IsV6)
			}
			d.parseAuditTCP(payload, srcIPStr, dstIPStr, p.SrcPort, p.DstPort, now)
		}
	}
}

// OnFlowSnapshot persists per-flow records (with nDPI classification) and
// fires alerts for any NDPI_RISK_* bits set in the snapshot.
//
// One snapshot → at most one Flow row + N alert rows (one per risk bit).
func (d *Dispatcher) OnFlowSnapshot(f ipc.FlowSnapshotFrame) {
	d.stats.Flows.Add(1)

	ft := d.fiveTupleFromIPC(f.SrcIP, f.DstIP, f.SrcPort, f.DstPort, f.Protocol, f.IsV6)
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
			// Infer nDPI category from port heuristic so the bandwidth-by-
			// category chart shows proper breakdowns instead of "unknown".
			if cat == "" {
				cat = protoCategoryHeuristic(ph)
			}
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
		// v5 security fields
		JA3Hash:        formatHashHex(f.JA3Hash[:]),
		JA3SHash:       formatHashHex(f.JA3SHash[:]),
		TLSVersion:     f.TLSVersion,
		TLSCertSHA1:    formatHashHex(f.TLSCertSHA1[:]),
		HTTPMethod:     httpMethodString(f.HTTPMethod),
		HTTPStatus:     f.HTTPStatus,
		DNSAnswers:     formatDNSAnswers(f.DNSAnswers, f.DNSAnswerCount),
		DNSAnswerCount: f.DNSAnswerCount,
		// v6 extended nDPI fields
		Confidence:      f.Confidence,
		JA4Client:       f.JA4Client,
		SSHHasshClient:  f.SSHHasshClient,
		SSHHasshServer:  f.SSHHasshServer,
		TLSAlpn:         f.TLSAlpn,
		TLSIssuerDN:     f.TLSIssuerDN,
		TLSSubjectDN:    f.TLSSubjectDN,
		HTTPUrl:         f.HTTPUrl,
		HTTPUserAgent:   f.HTTPUserAgent,
		HTTPContentType: f.HTTPContentType,
		HTTPServer:      f.HTTPServer,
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
		d.store.PushFlow(flow)
	}
	// Mirror all flows to the in-memory ring so the dashboard can display
	// link-layer information (MAC addresses, EtherType, VLAN, L2 proto)
	// for every flow, not just nDPI-classified ones. The ring is sized to
	// hold recent snapshots; older entries are naturally evicted.
	if d.caches != nil && d.caches.Flows != nil {
		d.caches.Flows.Push(flow)
	}

	// ── Synthesize audit-cache entries from flow-snapshot L7 fields ──
	// The capture sidecar in AF_XDP mode sends flow snapshots (with nDPI
	// L7 metadata in v5+/v6 fields) but NOT raw packet frames. Without
	// raw packets the agent's deep parsers produce nothing — leaving the
	// audit dashboards (HTTP审计, DNS审计, HTTPS审计, etc.) empty.
	// We bridge the gap by synthesizing lightweight transaction / session
	// records from the flow metadata that IS available.
	if d.caches != nil {
		d.synthAuditFromFlow(flow, f, ft, now)
	}

	// Feed real-time traffic statistics aggregator.
	// IMPORTANT: use the raw IPC values (f.Bytes, f.Packets) — NOT
	// flow.BytesCount which has been mutated by FlowAggregator.Push above
	// (it sums cumulative snapshots and would inflate the numbers).
	if d.trafficStats != nil {
		flowDir := d.dirFor(ft.SrcIP, ft.DstIP)
		rawBytes := f.Bytes  // cumulative bytes from capture engine
		rawPkts := f.Packets // cumulative packets from capture engine
		// Track the maximum cumulative value per flow, keyed by the stable
		// FlowHash. Delta = max(rawBytes, oldMax) - oldMax. When capture
		// re-hashes a flow its counters restart from 0 (rawBytes < oldMax)
		// and we ignore those snapshots. Keying by the uint64 hash (vs a
		// freshly-concatenated 5-tuple string) removes a per-snapshot alloc
		// — a GC-pressure source that was driving pump mark-assist stalls.
		connHash := f.FlowHash
		oldMaxB := uint64(0)
		if v, ok := d.connMaxBytes.Load(connHash); ok {
			oldMaxB = v.(uint64)
		}
		oldMaxP := uint64(0)
		if v, ok := d.connMaxPkts.Load(connHash); ok {
			oldMaxP = v.(uint64)
		}
		if rawBytes > oldMaxB {
			d.connMaxBytes.Store(connHash, rawBytes)
		}
		if rawPkts > oldMaxP {
			d.connMaxPkts.Store(connHash, rawPkts)
		}
		deltaB := uint64(0)
		deltaP := uint64(0)
		if rawBytes > oldMaxB {
			deltaB = rawBytes - oldMaxB
		}
		if rawPkts > oldMaxP {
			deltaP = rawPkts - oldMaxP
		}
		if deltaB > 0 || deltaP > 0 {
			// Build the human-readable connection key only now that there is a
			// non-zero delta to record. Steady-state snapshots with no growth
			// (and re-hash resets) skip this string allocation entirely.
			connKey := ft.SrcIP + ":" + portStr(ft.SrcPort) + "→" + ft.DstIP + ":" + portStr(ft.DstPort)
			if flow.Host != "" {
				d.trafficStats.RecordDomain(flow.Host, deltaB, deltaP, flowDir)
			}
			if app != "" {
				d.trafficStats.RecordApp(app, deltaB, deltaP, flowDir)
				// Record per-app user and connection tracking
				d.trafficStats.RecordUserApp(app, ft.SrcIP, flow.SrcMAC, "", deltaB, deltaP, "out")
				d.trafficStats.RecordUserApp(app, ft.DstIP, "", "", deltaB, deltaP, "in")
				d.trafficStats.RecordConnectionApp(app, connKey, deltaB, deltaP, flowDir)
			}
			d.trafficStats.RecordConnection(connKey, deltaB, deltaP, flowDir)
			d.trafficStats.RecordUser(ft.SrcIP, flow.SrcMAC, "", deltaB, deltaP, "out")
			// Also record BytesIn for the destination IP
			d.trafficStats.RecordUser(ft.DstIP, "", "", deltaB, deltaP, "in")
			uiCat := trafficstats.NdpiCategoryToUICategory(cat)
			d.trafficStats.RecordCategoryBandwidth(uiCat, deltaB, deltaP)
			// Feed per-protocol PPS for key protocols
			appName := app
			if appName == "" {
				appName = ft.Protocol
			}
			switch {
			case ft.Protocol == "TCP" && (app == "HTTP" || app == ""):
				d.trafficStats.RecordProtocolPackets("TCP", deltaP)
			case app == "DNS":
				d.trafficStats.RecordProtocolPackets("DNS", deltaP)
			case app == "HTTP":
				d.trafficStats.RecordProtocolPackets("HTTP", deltaP)
			case app == "TLS" || app == "HTTPS" || app == "QUIC":
				d.trafficStats.RecordProtocolPackets("HTTPS", deltaP)
			}
			// Feed per-app connection count (no latency from flow snapshots)
			d.trafficStats.RecordAppLatency(appName, 0, 0, false, deltaB, 0)
			// Security analytics: IP profiling
			d.trafficStats.RecordIPActivity(ft.SrcIP, flow.Timestamp, ft.Protocol, deltaB, deltaP, ft.DstPort, flow.Host)
			d.trafficStats.RecordIPActivity(ft.DstIP, flow.Timestamp, ft.Protocol, deltaB, deltaP, ft.SrcPort, "")
		}
	}
	// Feed retransmission delta from reassembly stats
	if d.trafficStats != nil && d.reasm != nil {
		curRetx := d.reasm.Stats().SegmentsRetx.Load()
		if curRetx > d.prevRetx {
			delta := curRetx - d.prevRetx
			d.trafficStats.RecordRetransmission("TCP", flow.PacketCount, delta)
		}
		d.prevRetx = curRetx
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

	// IOC matching: check src/dst IP, domain (host), HTTP URL, and TLS cert
	// hash against the pulled IOC set. All O(1) map lookups. Called once per
	// flow snapshot — the per-packet hot path is unaffected.
	d.checkIOCMatches(ft, f.FlowHash, flow.Host, flow.HTTPUrl, flow.TLSCertSHA1, now)

	// Online flow feature extraction: when the capture engine signals this
	// flow is final (connection terminated), finalize and emit the feature
	// vector. This catches flows that closed without FIN/RST (nDPI timeout).
	if d.flowfeatMgr != nil && final {
		d.flowfeatMgr.OnFlowFinal(f.FlowHash)
	}
}

// ───── Audit cache synthesis from flow-snapshot L7 fields ──────────────────

// synthAuditFromFlow creates audit-cache entries (HTTPTransaction,
// DNSTransaction, TLS/SSH/Telnet/DB sessions) from the L7 metadata embedded
// in v5+/v6 flow snapshots. This is the sole data source for the audit
// dashboards when the capture sidecar sends flow snapshots but NOT raw
// packet frames (the typical AF_XDP configuration).
//
// Deduplication: we use a synthSeen map keyed on (FlowHash, sessionType)
// to emit at most one audit record per flow per protocol. Flow snapshots
// arrive repeatedly (every snapshot interval) for long-lived flows; without
// dedup the caches would fill with duplicates.
func (d *Dispatcher) synthAuditFromFlow(flow *model.Flow, f ipc.FlowSnapshotFrame, ft model.FiveTuple, now time.Time) {
	type synthKey struct {
		hash uint64
		kind string
	}

	// Determine the client (src) and server (dst) based on well-known port.
	clientIP, serverIP := ft.SrcIP, ft.DstIP
	clientPort, serverPort := ft.SrcPort, ft.DstPort
	if isWellKnownPort(ft.SrcPort) && !isWellKnownPort(ft.DstPort) {
		clientIP, serverIP = ft.DstIP, ft.SrcIP
		clientPort, serverPort = ft.DstPort, ft.SrcPort
	}

	dir := flow.Direction

	// ── HTTP transaction ────────────────────────────────────────────
	// Trigger on AppProto (from nDPI/portHeuristic) OR v6 L7 fields.
	if flow.AppProto == "HTTP" || flow.HTTPMethod != "" || flow.HTTPUrl != "" || flow.HTTPStatus != 0 {
		sk := synthKey{f.FlowHash, "http"}
		if !d.synthSeen(sk) {
			method := flow.HTTPMethod
			if method == "" {
				method = "GET" // assume GET when nDPI classified as HTTP but no method detail
			}
			tx := model.HTTPTransaction{
				RequestTimestamp:    now,
				ClientIP:            clientIP,
				ClientPort:          clientPort,
				ServerIP:            serverIP,
				ServerPort:          serverPort,
				Method:              method,
				Host:                flow.Host,
				Path:                flow.HTTPUrl,
				UserAgent:           flow.HTTPUserAgent,
				StatusCode:          int(flow.HTTPStatus),
				ResponseContentType: flow.HTTPContentType,
				Direction:           dir,
			}
			if flow.HTTPStatus != 0 {
				tx.ResponseTimestamp = now
			}
			tx.LatencyMs = float64(flow.DurationMs)
			d.caches.HTTPTx.Push(&tx)
			d.stats.HTTPTxPaired.Add(1)
		}
	}

	// ── DNS transaction ─────────────────────────────────────────────
	if flow.AppProto == "DNS" || flow.DNSAnswerCount > 0 {
		sk := synthKey{f.FlowHash, "dns"}
		if !d.synthSeen(sk) {
			domain := flow.Host
			if domain == "" {
				domain = flow.DNSAnswers
			}
			var respIPs []string
			if flow.DNSAnswers != "" {
				respIPs = strings.Split(flow.DNSAnswers, ",")
			}
			tx := model.DNSTransaction{
				QueryTimestamp:    now,
				ResponseTimestamp: now,
				ClientIP:          clientIP,
				ClientPort:        clientPort,
				ServerIP:          serverIP,
				ServerPort:        serverPort,
				Domain:            domain,
				QueryType:         "A",
				RcodeText:         "NOERROR",
				ResponseIPs:       respIPs,
				Direction:         dir,
			}
			d.caches.DNSTx.Push(&tx)
			d.stats.DNSTxPaired.Add(1)

			// Also feed caches.DNS for the /recent/dns endpoint
			dnsSess := model.Session{
				Timestamp:   now,
				FiveTuple:   ft,
				Type:        "DNS",
				Domain:      domain,
				QueryType:   "A",
				ResponseIPs: respIPs,
				Direction:   dir,
			}
			d.caches.DNS.Push(&dnsSess)
		}
	}

	// ── TLS / HTTPS session ─────────────────────────────────────────
	if flow.AppProto == "TLS" || flow.AppProto == "HTTPS" || flow.AppProto == "QUIC" ||
		flow.TLSVersion != 0 || flow.JA3Hash != "" || flow.JA4Client != "" {
		sk := synthKey{f.FlowHash, "tls"}
		if !d.synthSeen(sk) {
			sess := model.Session{
				Timestamp:   now,
				FiveTuple:   ft,
				Type:        "TLS",
				SNI:         flow.Host,
				JA3:         flow.JA3Hash,
				CertSHA1:    flow.TLSCertSHA1,
				TLSVersion:  tlsVersionName(flow.TLSVersion),
				ALPN:        flow.TLSAlpn,
				CertSubject: flow.TLSSubjectDN,
				CertIssuer:  flow.TLSIssuerDN,
				Direction:   dir,
			}
			d.caches.TLS.Push(&sess)
		}
	}

	// ── SSH session ─────────────────────────────────────────────────
	if flow.SSHHasshClient != "" || flow.SSHHasshServer != "" || flow.AppProto == "SSH" {
		sk := synthKey{f.FlowHash, "ssh"}
		if !d.synthSeen(sk) {
			sshSess := model.Session{
				Timestamp:     now,
				FiveTuple:     ft,
				Type:          "SSH",
				Direction:     dir,
				SSHAuthMethod: "unknown",
			}
			d.caches.SSH.Push(&sshSess)
		}
	}

	// ── Telnet session ──────────────────────────────────────────────
	if flow.AppProto == "Telnet" {
		sk := synthKey{f.FlowHash, "telnet"}
		if !d.synthSeen(sk) {
			telSess := model.Session{
				Timestamp: now,
				FiveTuple: ft,
				Type:      "Telnet",
				Direction: dir,
			}
			d.caches.Telnet.Push(&telSess)
		}
	}

	// ── Database session ────────────────────────────────────────────
	switch flow.AppProto {
	case "MySQL", "PostgreSQL", "Redis", "MongoDB", "MSSQL", "CLICKHOUSE":
		sk := synthKey{f.FlowHash, "db"}
		if !d.synthSeen(sk) {
			dbSess := model.Session{
				Timestamp: now,
				FiveTuple: ft,
				Type:      "Database",
				DBType:    flow.AppProto,
				Direction: dir,
			}
			d.caches.DB.Push(&dbSess)
		}
	}

	// ── FTP session ─────────────────────────────────────────────────
	if flow.AppProto == "FTP" {
		sk := synthKey{f.FlowHash, "ftp"}
		if !d.synthSeen(sk) {
			ftpSess := model.Session{
				Timestamp: now,
				FiveTuple: ft,
				Type:      "FTP",
				Direction: dir,
			}
			d.caches.FTP.Push(&ftpSess)
		}
	}

	// ── SMTP session ────────────────────────────────────────────────
	if flow.AppProto == "SMTP" || flow.AppProto == "POP3" || flow.AppProto == "IMAP" {
		sk := synthKey{f.FlowHash, "smtp"}
		if !d.synthSeen(sk) {
			smtpSess := model.Session{
				Timestamp: now,
				FiveTuple: ft,
				Type:      flow.AppProto,
				Direction: dir,
			}
			d.caches.SMTP.Push(&smtpSess)
		}
	}

	// ── HTTP session (for /recent/http) ─────────────────────────────
	if flow.AppProto == "HTTP" || flow.AppProto == "TLS" || flow.AppProto == "HTTPS" || flow.AppProto == "QUIC" {
		sk := synthKey{f.FlowHash, "http_sess"}
		if !d.synthSeen(sk) {
			httpSess := model.Session{
				Timestamp:   now,
				FiveTuple:   ft,
				Type:        flow.AppProto,
				Host:        flow.Host,
				Method:      flow.HTTPMethod,
				Path:        flow.HTTPUrl,
				StatusCode:  int(flow.HTTPStatus),
				UserAgent:   flow.HTTPUserAgent,
				ContentType: flow.HTTPContentType,
				Direction:   dir,
			}
			d.caches.HTTP.Push(&httpSess)
		}
	}
}

// synthSeen returns true if this key was already emitted. Thread-safe via
// the dispatcher's synthSeenMap + mutex. Entries are lazily pruned when the
// map exceeds 100k entries to bound memory.
func (d *Dispatcher) synthSeen(key struct {
	hash uint64
	kind string
}) bool {
	d.synthMu.Lock()
	defer d.synthMu.Unlock()
	if d.synthSeenMap == nil {
		d.synthSeenMap = make(map[[2]uint64]struct{}, 4096)
	}
	// Hash the kind string into a uint64 for a compact map key.
	var kindHash uint64
	for _, c := range key.kind {
		kindHash = kindHash*31 + uint64(c)
	}
	mk := [2]uint64{key.hash, kindHash}
	if _, ok := d.synthSeenMap[mk]; ok {
		return true
	}
	d.synthSeenMap[mk] = struct{}{}
	// Lazy prune: discard all entries when map grows too large. The worst
	// case is re-emitting a few duplicates after pruning, which is harmless.
	if len(d.synthSeenMap) > 100000 {
		d.synthSeenMap = make(map[[2]uint64]struct{}, 4096)
	}
	return false
}

// tlsVersionName converts an nDPI TLS version uint16 to a human-readable
// string. nDPI encodes major in high byte, minor in low byte.
func tlsVersionName(v uint16) string {
	switch v {
	case 0:
		return ""
	case 0x0300:
		return "SSL 3.0"
	case 0x0301:
		return "TLS 1.0"
	case 0x0302:
		return "TLS 1.1"
	case 0x0303:
		return "TLS 1.2"
	case 0x0304:
		return "TLS 1.3"
	default:
		return fmt.Sprintf("TLS 0x%04X", v)
	}
}

// ───── helpers used by OnFlowSnapshot ─────────────────────────────────────

// fiveTupleFromIPC converts the raw 16-byte IP buffers from an IPC frame
// into our string-form model.FiveTuple. IPv4 addresses sit in the first 4
// bytes of a 16-byte buffer with the rest zero-filled.
func (d *Dispatcher) fiveTupleFromIPC(src, dst [16]byte, sp, dp uint16, proto uint8, isV6 bool) model.FiveTuple {
	return model.FiveTuple{
		SrcIP:    d.ipFromBytesInterned(src, isV6),
		DstIP:    d.ipFromBytesInterned(dst, isV6),
		SrcPort:  sp,
		DstPort:  dp,
		Protocol: protoName(proto),
	}
}

func (d *Dispatcher) ipFromBytesInterned(b [16]byte, isV6 bool) string {
	if isV6 {
		return d.ipPool.Intern(net.IP(b[:]).String())
	}
	return d.ipPool.Intern(fastIPv4(b[0], b[1], b[2], b[3]))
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
// Returns "" for all-zero (empty) addresses. Uses fastIPv4 to avoid
// fmt.Sprintf (which allocates reflect + interface wrappers per call).
func ip4String(ip [4]byte) string {
	if ip == [4]byte{} {
		return ""
	}
	return fastIPv4(ip[0], ip[1], ip[2], ip[3])
}

// portStr converts a uint16 port to its decimal string without fmt.Sprintf.
// Uses a small stack buffer — single allocation for the returned string.
func portStr(p uint16) string {
	if p == 0 {
		return "0"
	}
	var buf [5]byte // max "65535"
	i := len(buf)
	for p > 0 {
		i--
		buf[i] = byte('0' + p%10)
		p /= 10
	}
	return string(buf[i:])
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

// protoCategoryHeuristic maps a port-heuristic protocol name to an nDPI
// category string so the bandwidth-by-category chart shows proper breakdowns
// when nDPI itself returned UNSPECIFIED.
func protoCategoryHeuristic(proto string) string {
	switch proto {
	case "HTTP", "TLS":
		return "WEB"
	case "DNS", "NTP", "DHCP", "SNMP", "SYSLOG":
		return "NETWORK"
	case "SSH", "Telnet", "RDP", "VNC":
		return "REMOTE_ACCESS"
	case "SMTP", "POP3", "IMAP":
		return "MAIL"
	case "FTP":
		return "DATA_TRANSFER"
	case "MySQL", "PostgreSQL", "Redis", "MongoDB", "MSSQL", "CLICKHOUSE":
		return "DATABASE"
	case "SIP":
		return "VOIP"
	case "Kerberos", "LDAP", "RADIUS":
		return "SYSTEM_OS"
	case "MQTT", "AMQP":
		return "IOT_SCADA"
	default:
		return ""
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
	// ── Core internet protocols ──
	case 53:
		return "DNS"
	case 80, 8080:
		return "HTTP"
	case 443, 8443:
		return "TLS"
	case 123:
		return "NTP"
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
	// ── Infrastructure ──
	case 67, 68:
		return "DHCP"
	case 161, 162:
		return "SNMP"
	case 514:
		return "SYSLOG"
	case 88:
		return "Kerberos"
	case 389, 636:
		return "LDAP"
	case 1812, 1813:
		return "RADIUS"
	// ── Remote access ──
	case 3389:
		return "RDP"
	case 5900:
		return "VNC"
	// ── Databases ──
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
	case 9000, 9440:
		return "CLICKHOUSE"
	// ── Messaging / VoIP ──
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
	return p < 1024 || p == 1433 || p == 1812 || p == 1813 || p == 1883 ||
		p == 3306 || p == 3389 || p == 5060 || p == 5061 || p == 5432 ||
		p == 5672 || p == 5900 || p == 6379 || p == 8080 || p == 8443 ||
		p == 8883 || p == 9000 || p == 9440 || p == 27017
}

// OnHeartbeat 记录最近一次 worker 心跳，用于健康监测。
// Accumulates per-worker deltas into capture-side aggregate counters.
func (d *Dispatcher) OnHeartbeat(hb ipc.HeartbeatFrame) {
	d.stats.Heartbeats.Add(1)
	d.stats.LastHbWorker.Store(hb.WorkerID)
	d.stats.LastHbRxPkts.Store(hb.RxPackets)

	// Delta-accumulate using a SINGLE global prev.
	//
	// All capture workers share one Arc<Metrics> (global atomic counters),
	// so every worker's heartbeat carries the SAME cumulative rx_packets /
	// rx_bytes / ipc_pushed / ipc_drops. If we computed per-worker deltas
	// and summed them, the real increment would be counted N times (once
	// per worker), inflating bandwidth by ~Nx.
	//
	// Fix: track one capture-global prev. Each heartbeat may carry a value
	// >= prev (if the global counter advanced) or == prev (if another
	// worker already reported this increment). We compute delta against
	// the global prev and update it to the max value seen.
	d.stats.workerMu.Lock()
	if !d.stats.captureGlobalSeen {
		// First heartbeat ever: record baseline, skip delta.
		d.stats.captureGlobalPrev = workerHbSnap{
			RxPackets: hb.RxPackets,
			RxBytes:   hb.RxBytes,
			IpcPushed: hb.IPCPushed,
			IpcDrops:  hb.IPCDrops,
			FlowCount: hb.FlowCount,
		}
		d.stats.captureGlobalSeen = true
		d.stats.workerMu.Unlock()
		d.stats.CaptureFlowCount.Store(hb.FlowCount)
		return
	}

	prev := d.stats.captureGlobalPrev
	var dPkts, dBytes uint64
	if hb.RxPackets > prev.RxPackets {
		dPkts = hb.RxPackets - prev.RxPackets
		d.stats.CaptureRxPackets.Add(dPkts)
	}
	if hb.RxBytes > prev.RxBytes {
		dBytes = hb.RxBytes - prev.RxBytes
		d.stats.CaptureRxBytes.Add(dBytes)
	}
	// Feed deltas into the rolling bandwidth timeline — but only when
	// localCIDRs is NOT configured. When CIDRs are set, per-packet
	// direction classification in OnPacket drives the bandwidth timeline
	// with proper upstream/downstream split (buffered in bwBuf*, drained
	// by FlushProtoCountBatch).
	if d.trafficStats != nil && len(d.localCIDRs) == 0 && (dBytes > 0 || dPkts > 0) {
		d.trafficStats.RecordBandwidth(0, dBytes, 0, dPkts, 0)
	}
	// Periodic fallback: drain bwBuf even if no ProtoCountBatch recently
	// fired (e.g. very low packet rate). Heartbeats arrive ~1/s.
	d.flushBandwidthBuf()
	if hb.IPCPushed > prev.IpcPushed {
		d.stats.CaptureIpcPushed.Add(hb.IPCPushed - prev.IpcPushed)
	}
	if hb.IPCDrops > prev.IpcDrops {
		d.stats.CaptureIpcDrops.Add(hb.IPCDrops - prev.IpcDrops)
	}
	// Update global prev to the max value seen.
	if hb.RxPackets > prev.RxPackets {
		d.stats.captureGlobalPrev.RxPackets = hb.RxPackets
	}
	if hb.RxBytes > prev.RxBytes {
		d.stats.captureGlobalPrev.RxBytes = hb.RxBytes
	}
	if hb.IPCPushed > prev.IpcPushed {
		d.stats.captureGlobalPrev.IpcPushed = hb.IPCPushed
	}
	if hb.IPCDrops > prev.IpcDrops {
		d.stats.captureGlobalPrev.IpcDrops = hb.IPCDrops
	}
	d.stats.captureGlobalPrev.FlowCount = hb.FlowCount
	d.stats.workerMu.Unlock()
	d.stats.CaptureFlowCount.Store(hb.FlowCount)
}

func isHTTPPort(p uint16) bool {
	return p == 80 || p == 8080 || p == 8000
}

func isTLSPort(p uint16) bool {
	return p == 443 || p == 8443
}

func isSMTPPort(src, dst uint16) bool {
	return src == 25 || dst == 25 || src == 465 || dst == 465 || src == 587 || dst == 587
}

func isDBPort(src, dst uint16) bool {
	return src == 3306 || dst == 3306 || // MySQL
		src == 5432 || dst == 5432 || // PostgreSQL
		src == 6379 || dst == 6379 || // Redis
		src == 27017 || dst == 27017 || // MongoDB
		src == 1433 || dst == 1433 // MSSQL
}

func isAuthPort(src, dst uint16) bool {
	return src == 22 || dst == 22 || // SSH
		src == 389 || dst == 389 || // LDAP
		src == 636 || dst == 636 // LDAPS
}

// parseAuditTCP dispatches TCP payloads to the appropriate audit protocol
// parser based on port numbers. Low-frequency path — these protocols are
// much rarer than HTTP/DNS/TLS.
func (d *Dispatcher) parseAuditTCP(payload []byte, srcIP, dstIP string, srcPort, dstPort uint16, now time.Time) {
	switch {
	case isSMTPPort(srcPort, dstPort):
		if sess, err := parser.ParseSMTPPayload(payload, srcIP, dstIP, srcPort, dstPort, now); err == nil {
			sess.Direction = d.dirFor(srcIP, dstIP)
			d.caches.SMTP.Push(sess)
			d.stats.SMTPParsed.Add(1)
		}
	case srcPort == 21 || dstPort == 21:
		if sess, err := parser.ParseFTPPayload(payload, srcIP, dstIP, srcPort, dstPort, now); err == nil {
			sess.Direction = d.dirFor(srcIP, dstIP)
			d.caches.FTP.Push(sess)
			d.stats.FTPParsed.Add(1)
		}
	case srcPort == 23 || dstPort == 23:
		if sess, err := parser.ParseTelnetPayload(payload, srcIP, dstIP, srcPort, dstPort, now); err == nil {
			sess.Direction = d.dirFor(srcIP, dstIP)
			d.caches.Telnet.Push(sess)
			d.stats.TelnetParsed.Add(1)
		}
	case srcPort == 3306 || dstPort == 3306:
		if sess, err := parser.ParseMySQLPayload(payload, srcIP, dstIP, srcPort, dstPort, now); err == nil {
			sess.Direction = d.dirFor(srcIP, dstIP)
			d.caches.DB.Push(sess)
			d.stats.DBParsed.Add(1)
		}
	case srcPort == 5432 || dstPort == 5432:
		if sess, err := parser.ParsePostgresPayload(payload, srcIP, dstIP, srcPort, dstPort, now); err == nil {
			sess.Direction = d.dirFor(srcIP, dstIP)
			d.caches.DB.Push(sess)
			d.stats.DBParsed.Add(1)
		}
	case srcPort == 6379 || dstPort == 6379:
		if sess, err := parser.ParseRedisPayload(payload, srcIP, dstIP, srcPort, dstPort, now); err == nil {
			sess.Direction = d.dirFor(srcIP, dstIP)
			d.caches.DB.Push(sess)
			d.stats.DBParsed.Add(1)
		}
	case srcPort == 22 || dstPort == 22:
		if sess, err := parser.ParseSSHBanner(payload, srcIP, dstIP, srcPort, dstPort, now); err == nil {
			sess.Direction = d.dirFor(srcIP, dstIP)
			d.caches.SSH.Push(sess)
			d.store.PushSSH(sess)
			d.caches.Auth.Push(sess)
			d.stats.AuthParsed.Add(1)
		}
	case srcPort == 389 || dstPort == 389 || srcPort == 636 || dstPort == 636:
		if sess, err := parser.ParseLDAPPayload(payload, srcIP, dstIP, srcPort, dstPort, now); err == nil {
			sess.Direction = d.dirFor(srcIP, dstIP)
			d.caches.Auth.Push(sess)
			d.stats.AuthParsed.Add(1)
		}
	}
}

// processTLSStream 把 TCP segment 喂给 reassembly，然后尝试从累积字节中解析
// TLS handshake 消息（Client Hello → SNI/JA3，Certificate → cert SHA1）。
//
// 解析成功后调用 stream.Consume 释放已消费字节；当看到 Client Hello + 证书都
// 拿到后调 MarkParsed 停止追踪这条流（节省内存）。
func (d *Dispatcher) processTLSStream(p *ipc.PacketFrame) {
	stream, buf := d.reasm.Process(p)
	if stream == nil || len(buf) == 0 {
		return
	}
	// Allocate the model.Packet only now that reassembly has handshake bytes
	// to parse. For steady-state 443 data (done streams) we returned above,
	// avoiding a per-packet *model.Packet + 2 IP-string allocations.
	pkt := parser.FromIPC(p)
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
		// Security analytics: certificate recording
		if d.trafficStats != nil && s.CertSHA1 != "" {
			d.trafficStats.RecordCert(trafficstats.CertRecord{
				Timestamp:  s.Timestamp,
				ServerIP:   s.FiveTuple.DstIP,
				ServerPort: s.FiveTuple.DstPort,
				Domain:     s.SNI,
				TLSVersion: s.TLSVersion,
				Subject:    s.CertSubject,
				Issuer:     s.CertIssuer,
				NotBefore:  s.CertNotBefore,
				NotAfter:   s.CertNotAfter,
				SelfSigned: s.CertSubject == s.CertIssuer && s.CertSubject != "",
				JA3:        s.JA3,
			})
		}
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
// 不应计入 ParseErrors。这些是 ErrNotDNS / ErrNotHTTP。
func isExpectedParseSkip(err error) bool {
	switch err {
	case parser.ErrNotDNS, parser.ErrNotHTTP:
		return true
	}
	return false
}

// formatMAC formats a 6-byte MAC address as "aa:bb:cc:dd:ee:ff".
// Returns empty string for all-zero MACs. Single string allocation
// (17 bytes) vs fmt.Sprintf which allocates 6 interface wrappers + buffer.
func formatMAC(mac [6]byte) string {
	if mac == [6]byte{} {
		return ""
	}
	const hex = "0123456789abcdef"
	var buf [17]byte
	buf[0] = hex[mac[0]>>4]
	buf[1] = hex[mac[0]&0x0f]
	buf[2] = ':'
	buf[3] = hex[mac[1]>>4]
	buf[4] = hex[mac[1]&0x0f]
	buf[5] = ':'
	buf[6] = hex[mac[2]>>4]
	buf[7] = hex[mac[2]&0x0f]
	buf[8] = ':'
	buf[9] = hex[mac[3]>>4]
	buf[10] = hex[mac[3]&0x0f]
	buf[11] = ':'
	buf[12] = hex[mac[4]>>4]
	buf[13] = hex[mac[4]&0x0f]
	buf[14] = ':'
	buf[15] = hex[mac[5]>>4]
	buf[16] = hex[mac[5]&0x0f]
	return string(buf[:])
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

// formatHashHex converts a binary hash to a hex string.
// Returns empty string for all-zero hashes.
func formatHashHex(b []byte) string {
	allZero := true
	for _, v := range b {
		if v != 0 {
			allZero = false
			break
		}
	}
	if allZero {
		return ""
	}
	return hex.EncodeToString(b)
}

// httpMethodString maps nDPI's ndpi_http_method enum value to a string.
func httpMethodString(m uint8) string {
	switch m {
	case 0:
		return ""
	case 1:
		return "OPTIONS"
	case 2:
		return "GET"
	case 3:
		return "HEAD"
	case 4:
		return "PATCH"
	case 5:
		return "POST"
	case 6:
		return "PUT"
	case 7:
		return "DELETE"
	case 8:
		return "CONNECT"
	case 9:
		return "PROPFIND"
	case 10:
		return "REPORT"
	default:
		return fmt.Sprintf("METHOD_%d", m)
	}
}

// formatDNSAnswers converts the 64-byte DNS answer buffer (up to 4 × 16B
// slots) into a comma-separated string of IP addresses.
func formatDNSAnswers(buf [64]byte, count uint8) string {
	if count == 0 {
		return ""
	}
	n := int(count)
	if n > 4 {
		n = 4
	}
	ips := make([]string, 0, n)
	for i := 0; i < n; i++ {
		slot := buf[i*16 : i*16+16]
		// Check if IPv6 (bytes 4-15 non-zero)
		isV6 := false
		for j := 4; j < 16; j++ {
			if slot[j] != 0 {
				isV6 = true
				break
			}
		}
		if isV6 {
			ip := net.IP(slot[:16])
			ips = append(ips, ip.String())
		} else {
			ip := net.IP(slot[:4])
			ips = append(ips, ip.String())
		}
	}
	return strings.Join(ips, ",")
}

// feedFlowFeat extracts per-packet metadata and feeds the online flow feature
// accumulator. Called on the hot path for every IP packet when the manager is
// enabled. Cost: ~150ns for TCP (header parse + counter updates), ~50ns for UDP.
func (d *Dispatcher) feedFlowFeat(p *ipc.PacketFrame) {
	srcIP := d.ipFromBytesInterned(p.SrcIP, p.IsV6)
	dstIP := d.ipFromBytesInterned(p.DstIP, p.IsV6)

	pi := flowfeat.PacketInfo{
		TsNs:     p.TsNs,
		FlowHash: p.FlowHash,
		SrcIP:    srcIP,
		DstIP:    dstIP,
		SrcPort:  p.SrcPort,
		DstPort:  p.DstPort,
		Protocol: p.Protocol,
		IsV6:     p.IsV6,
		OrigLen:  p.OrigLen,
	}

	if p.Protocol == 6 { // TCP: extract seq/ack/flags/SACK from header
		hdr := parser.ExtractTCPHeader(p.Bytes, p.IsV6, p.VlanDepth)
		if hdr.Ok {
			pi.TCPFlags = hdr.Flags
			pi.TCPSeq = hdr.Seq
			pi.TCPAck = hdr.Ack
			pi.TCPWindow = hdr.Window
			pi.TCPHdrLen = hdr.DataOffset
			pi.PayloadLen = hdr.PayloadLen
			pi.HasSACK = hdr.HasSACK
			pi.SACKBlocks = hdr.SACKBlocks
		}
	} else if p.Protocol == 17 { // UDP: payload = frame - headers
		// UDP has 8-byte header; payload estimation
		payload := parser.L4Payload(p.Bytes, p.IsV6, 17, p.VlanDepth)
		if payload != nil {
			pi.PayloadLen = uint32(len(payload))
		}
	}

	d.flowfeatMgr.Observe(&pi)
}

// splitDomain splits "sub.example.com" → base="example.com", sub="sub".
// For 2-level domains like "example.com" → base="example.com", sub="".
func splitDomain(domain string) (base, sub string) {
	parts := make([]string, 0, 4)
	start := 0
	for i := 0; i < len(domain); i++ {
		if domain[i] == '.' {
			parts = append(parts, domain[start:i])
			start = i + 1
		}
	}
	parts = append(parts, domain[start:])
	if len(parts) <= 2 {
		return domain, ""
	}
	base = parts[len(parts)-2] + "." + parts[len(parts)-1]
	sub = domain[:len(domain)-len(base)-1]
	return base, sub
}
