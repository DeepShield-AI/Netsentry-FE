// Package trafficstats provides real-time in-memory traffic statistics
// aggregation: top connections, top applications, top domains, online users,
// and bandwidth counters. Ported from NetVisor sniffer/internal/store concepts.
package trafficstats

import (
	"sort"
	"sync"
	"time"
)

// TopEntry represents a single entry in a "top N" ranking.
type TopEntry struct {
	Key       string    `json:"key"`
	Bytes     uint64    `json:"bytes"`
	BytesIn   uint64    `json:"bytes_in"`
	BytesOut  uint64    `json:"bytes_out"`
	Packets   uint64    `json:"packets"`
	Sessions  uint32    `json:"sessions"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
}

// OnlineUser represents a user/IP currently active on the network.
type OnlineUser struct {
	IP        string    `json:"ip"`
	MAC       string    `json:"mac,omitempty"`
	Hostname  string    `json:"hostname,omitempty"`
	Bytes     uint64    `json:"bytes"`
	BytesIn   uint64    `json:"bytes_in"`
	BytesOut  uint64    `json:"bytes_out"`
	Packets   uint64    `json:"packets"`
	Sessions  uint32    `json:"sessions"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
}

// BandwidthSample is a timestamped throughput sample.
type BandwidthSample struct {
	Timestamp time.Time `json:"ts"`
	BytesIn   uint64    `json:"bytes_in"`
	BytesOut  uint64    `json:"bytes_out"`
	PktsIn    uint64    `json:"pkts_in"`
	PktsOut   uint64    `json:"pkts_out"`
	Sessions  uint64    `json:"sessions"` // new connections in this second
}

// TrafficCategoryKey is the set of UI-level traffic categories displayed on
// the dashboard bandwidth-by-category chart. They map 1-to-many from nDPI
// categories.
const (
	CatUnknown  = "unknown"
	CatCommon   = "common"
	CatP2P      = "p2p"
	CatTV       = "tv"
	CatSocial   = "social"
	CatStream   = "stream"
	CatVoIP     = "voip"
	CatGame     = "game"
	CatFinance  = "finance"
	CatBusiness = "business"
	CatOther    = "other"
	CatHTTP     = "http"
	CatMobile   = "mobile"
	CatCustom   = "custom"
)

// AllCategories is the ordered list of UI category keys.
var AllCategories = []string{
	CatUnknown, CatCommon, CatP2P, CatTV, CatSocial, CatStream,
	CatVoIP, CatGame, CatFinance, CatBusiness, CatOther, CatHTTP,
	CatMobile, CatCustom,
}

// NdpiCategoryToUICategory maps an nDPI category string (from intel.NdpiCategory)
// to one of the 14 UI-level traffic categories.
func NdpiCategoryToUICategory(ndpiCat string) string {
	switch ndpiCat {
	case "", "UNSPECIFIED":
		return CatUnknown
	case "WEB":
		return CatHTTP
	case "SOCIAL_NETWORK", "CHAT":
		return CatSocial
	case "DOWNLOAD_FT", "FILE_SHARING":
		return CatP2P
	case "GAME":
		return CatGame
	case "VOIP":
		return CatVoIP
	case "MEDIA", "STREAMING", "MUSIC", "ADULT_CONTENT":
		return CatStream
	case "VIDEO":
		return CatTV
	case "DATABASE", "REMOTE_ACCESS", "COLLABORATIVE", "RPC", "IOT_SCADA", "PRODUCTIVITY":
		return CatBusiness
	case "SHOPPING", "CRYPTO_CURRENCY":
		return CatFinance
	case "MAIL", "DATA_TRANSFER", "CLOUD", "NETWORK", "SYSTEM_OS",
		"SW_UPDATE", "CONNECTIVITY_CHECK", "CYBERSECURITY":
		return CatCommon
	case "VIRTUAL_ASSISTANT":
		return CatMobile
	case "VPN", "GAMBLING":
		return CatOther
	default:
		if len(ndpiCat) >= 6 && ndpiCat[:6] == "CUSTOM" {
			return CatCustom
		}
		return CatOther
	}
}

// CategoryBandwidthSample is a per-second breakdown of bytes, packets, and
// connections by category.
type CategoryBandwidthSample struct {
	Timestamp      time.Time         `json:"ts"`
	ByCategory     map[string]uint64 `json:"by_category"`
	PktByCategory  map[string]uint64 `json:"pkt_by_category"`
	ConnByCategory map[string]uint64 `json:"conn_by_category"`
}

// ProtocolSample is a per-second snapshot for a key protocol.
type ProtocolSample struct {
	Timestamp     time.Time `json:"ts"`
	ClientLatency float64   `json:"client_latency_ms"` // avg TCP connect / DNS query time in this second
	ServerLatency float64   `json:"server_latency_ms"` // avg server response time
	AvgLatency    float64   `json:"avg_latency_ms"`    // overall average
	PPS           uint64    `json:"pps"`               // packets in this second
}

// ProtocolPeer tracks a source or destination with latency/failure info.
type ProtocolPeer struct {
	IP         string  `json:"ip"`
	Requests   uint64  `json:"requests"`
	Failures   uint64  `json:"failures"`
	AvgLatency float64 `json:"avg_latency_ms"`
}

// ProtocolStatsResult is the API response for a key protocol.
type ProtocolStatsResult struct {
	Protocol          string            `json:"protocol"`
	Samples           []ProtocolSample  `json:"samples"`
	ClientLatencyDist map[string]uint64 `json:"client_latency_dist"` // bucket → count
	ServerLatencyDist map[string]uint64 `json:"server_latency_dist"`
	PoorSources       []ProtocolPeer    `json:"poor_sources"`
	PoorDestinations  []ProtocolPeer    `json:"poor_destinations"`
}

// protoStats tracks per-protocol metrics internally.
type protoStats struct {
	// Per-second ring buffer
	samples    []ProtocolSample
	head       int
	maxSamples int

	// Current second accumulator
	curSecond      int64
	curClientSum   float64
	curClientCount int
	curServerSum   float64
	curServerCount int
	curPkts        uint64

	// Latency distribution buckets (cumulative)
	clientLatencyDist map[string]uint64
	serverLatencyDist map[string]uint64

	// Per-IP stats for quality issues
	srcStats map[string]*peerAccum
	dstStats map[string]*peerAccum
}

type peerAccum struct {
	requests   uint64
	failures   uint64
	latencySum float64
}

func newProtoStats(maxSamples int) *protoStats {
	return &protoStats{
		samples:           make([]ProtocolSample, maxSamples),
		maxSamples:        maxSamples,
		clientLatencyDist: make(map[string]uint64),
		serverLatencyDist: make(map[string]uint64),
		srcStats:          make(map[string]*peerAccum),
		dstStats:          make(map[string]*peerAccum),
	}
}

func latencyBucket(ms float64) string {
	switch {
	case ms <= 1:
		return "≤1ms"
	case ms <= 10:
		return "1-10ms"
	case ms <= 50:
		return "10-50ms"
	case ms <= 100:
		return "50-100ms"
	case ms <= 500:
		return "100-500ms"
	default:
		return ">500ms"
	}
}

// Aggregator maintains real-time traffic statistics in memory.
type Aggregator struct {
	// Fine-grained locks. OnFlowSnapshot calls RecordDomain/App/Connection/
	// User/Bandwidth/Category/Protocol per snapshot; a single shared mutex
	// serialized ALL pump goroutines on the hot path. Each independent state
	// group now has its own lock so these calls proceed in parallel.
	topMu   sync.RWMutex // topDomains, topApps, topConnections
	usersMu sync.RWMutex // onlineUsers
	bwMu    sync.RWMutex // bwSamples / bwBuckets / bwMaxTs
	catMu   sync.RWMutex // catSamples / curCat*
	protoMu sync.RWMutex // protoMetrics (pqState has its own pq.mu)

	// Top tables
	topDomains     map[string]*TopEntry
	topApps        map[string]*TopEntry
	topConnections map[string]*TopEntry

	// Online users (key: IP)
	onlineUsers map[string]*OnlineUser

	// Rolling bandwidth (per-second samples, ring buffer)
	bwSamples    []BandwidthSample
	bwHead       int
	bwMaxSamples int

	// Windowed second-bucket accumulators. Multiple workers produce
	// packets with slightly different capture timestamps; a single
	// curSecond would flip-flop and produce partial flushes. Instead
	// we keep a small map of recent seconds and flush only when they
	// fall outside the window (bwMaxTs - bwWindow).
	bwBuckets map[int64]*bwBucket
	bwMaxTs   int64 // highest capture-second seen
	bwWindow  int64 // seconds to keep open (default 3)

	// Per-category rolling bandwidth (same ring buffer size as bwSamples).
	// Each entry tracks bytes, packets, and connections for that second.
	catSamples   []CategoryBandwidthSample
	catHead      int
	curCatBytes  map[string]uint64 // accumulator for current second
	curCatPkts   map[string]uint64
	curCatConns  map[string]uint64
	curCatSecond int64

	// Per-protocol key metrics (TCP, DNS, HTTP, HTTPS)
	protoMetrics map[string]*protoStats

	// Per-app bandwidth history (ring buffer per app name)
	appBwMu      sync.RWMutex
	appBwSamples map[string][]BandwidthSample // app name → ring buffer
	appBwHead    map[string]int               // app name → current head
	appBwMax     int                          // max samples per app (default 300)

	// Per-app user tracking (app name → user IP → stats)
	appUsersMu  sync.RWMutex
	appUsers    map[string]map[string]*OnlineUser // app name → user IP → user stats

	// Per-app connection tracking (app name → conn key → stats)
	appConnsMu  sync.RWMutex
	appConns    map[string]map[string]*TopEntry // app name → conn key → conn stats

	// Protocol quality extended state (sessions, retransmission, per-app)
	pqState *pqState

	// Security analytics state (cert, passive DNS, cross-border, DNS tunnel, IP/domain profiling)
	secState *securityState

	// TTL for online users (default 5 min)
	userTTL time.Duration

	// Per-minute accumulator (drained by SnapshotMinute). Tracks distinct src
	// IPs and finalized-flow count seen since the last snapshot so we can
	// persist 1-minute rows to ClickHouse (traffic_metrics_1m).
	minuteMu       sync.Mutex
	minuteIPs      map[string]struct{}
	minuteNewConns uint64
}

// MinuteMetric is a 1-minute rollup of bandwidth / PPS / flow / user metrics
// (populated by SnapshotMinute; persisted to traffic_metrics_1m).
type MinuteMetric struct {
	Timestamp   time.Time // minute start (UTC-aligned by caller)
	AvgBps      uint64
	MaxBps      uint64
	AvgPps      uint64
	MaxPps      uint64
	NewConns    uint64
	OnlineUsers uint32
}

// NewAggregator creates a new traffic stats aggregator.
func NewAggregator() *Aggregator {
	const maxSamples = 300
	return &Aggregator{
		topDomains:     make(map[string]*TopEntry),
		topApps:        make(map[string]*TopEntry),
		topConnections: make(map[string]*TopEntry),
		onlineUsers:    make(map[string]*OnlineUser),
		bwSamples:      make([]BandwidthSample, maxSamples), // 5 minutes of 1-second samples
		bwMaxSamples:   maxSamples,
		bwBuckets:      make(map[int64]*bwBucket, 8),
		bwWindow:       3,
		catSamples:     make([]CategoryBandwidthSample, maxSamples),
		curCatBytes:    make(map[string]uint64),
		protoMetrics: map[string]*protoStats{
			"TCP":   newProtoStats(maxSamples),
			"DNS":   newProtoStats(maxSamples),
			"HTTP":  newProtoStats(maxSamples),
			"HTTPS": newProtoStats(maxSamples),
		},
		appBwSamples: make(map[string][]BandwidthSample),
		appBwHead:    make(map[string]int),
		appBwMax:     maxSamples,
		appUsers:     make(map[string]map[string]*OnlineUser),
		appConns:     make(map[string]map[string]*TopEntry),
		pqState:      newPqState(),
		secState:     newSecurityState(),
		userTTL:      5 * time.Minute,
		minuteIPs:    make(map[string]struct{}),
	}
}

// RecordDomain updates the top domains counter with per-snapshot deltas.
func (a *Aggregator) RecordDomain(domain string, deltaBytes uint64, deltaPkts uint64, dir string) {
	a.topMu.Lock()
	defer a.topMu.Unlock()
	now := time.Now()
	e := a.topDomains[domain]
	if e == nil {
		e = &TopEntry{Key: domain, FirstSeen: now}
		a.topDomains[domain] = e
	}
	e.Bytes += deltaBytes
	e.Packets += deltaPkts
	switch dir {
	case "outbound":
		e.BytesOut += deltaBytes
	case "inbound":
		e.BytesIn += deltaBytes
	default:
		e.BytesIn += deltaBytes / 2
		e.BytesOut += deltaBytes - deltaBytes/2
	}
	e.Sessions++
	e.LastSeen = now
}

// RecordApp updates the top applications counter with per-snapshot deltas.
func (a *Aggregator) RecordApp(appName string, deltaBytes uint64, deltaPkts uint64, dir string) {
	a.topMu.Lock()
	defer a.topMu.Unlock()
	now := time.Now()
	e := a.topApps[appName]
	if e == nil {
		e = &TopEntry{Key: appName, FirstSeen: now}
		a.topApps[appName] = e
	}
	e.Bytes += deltaBytes
	e.Packets += deltaPkts
	switch dir {
	case "outbound":
		e.BytesOut += deltaBytes
	case "inbound":
		e.BytesIn += deltaBytes
	default:
		e.BytesIn += deltaBytes / 2
		e.BytesOut += deltaBytes - deltaBytes/2
	}
	e.Sessions++
	e.LastSeen = now

	// Also record per-app bandwidth history
	a.recordAppBandwidth(appName, deltaBytes, deltaPkts, dir)
}

// recordAppBandwidth records bandwidth for a specific application.
// Called from RecordApp with topMu already held.
func (a *Aggregator) recordAppBandwidth(appName string, bytesIn, bytesOut uint64, dir string) {
	a.appBwMu.Lock()
	defer a.appBwMu.Unlock()

	// Initialize ring buffer for this app if not exists
	if _, ok := a.appBwSamples[appName]; !ok {
		a.appBwSamples[appName] = make([]BandwidthSample, a.appBwMax)
		a.appBwHead[appName] = 0
	}

	samples := a.appBwSamples[appName]
	head := a.appBwHead[appName]
	now := time.Now()

	// Get current second bucket
	sec := now.Unix()
	idx := head % a.appBwMax

	// If this is a new second, create new sample
	if idx == 0 || samples[idx].Timestamp.IsZero() || samples[idx].Timestamp.Unix() != sec {
		// Move to next position
		if idx > 0 || !samples[0].Timestamp.IsZero() {
			head++
			idx = head % a.appBwMax
		}
		samples[idx] = BandwidthSample{
			Timestamp: now,
			BytesIn:   0,
			BytesOut:  0,
			PktsIn:    0,
			PktsOut:   0,
		}
	}

	// Accumulate bytes
	switch dir {
	case "outbound":
		samples[idx].BytesOut += bytesOut
		samples[idx].PktsOut++
	case "inbound":
		samples[idx].BytesIn += bytesIn
		samples[idx].PktsIn++
	default:
		samples[idx].BytesIn += bytesIn / 2
		samples[idx].BytesOut += bytesOut - bytesOut/2
		samples[idx].PktsIn++
		samples[idx].PktsOut++
	}

	a.appBwHead[appName] = head
}

// RecordAppSession increments the session count for a specific application.
func (a *Aggregator) RecordAppSession(appName string) {
	if appName == "" {
		return
	}
	a.appBwMu.Lock()
	defer a.appBwMu.Unlock()

	// Initialize ring buffer for this app if not exists
	if _, ok := a.appBwSamples[appName]; !ok {
		a.appBwSamples[appName] = make([]BandwidthSample, a.appBwMax)
		a.appBwHead[appName] = 0
	}

	samples := a.appBwSamples[appName]
	head := a.appBwHead[appName]
	now := time.Now()
	sec := now.Unix()
	idx := head % a.appBwMax

	// If this is a new second, create new sample
	if idx == 0 || samples[idx].Timestamp.IsZero() || samples[idx].Timestamp.Unix() != sec {
		if idx > 0 || !samples[0].Timestamp.IsZero() {
			head++
			idx = head % a.appBwMax
		}
		samples[idx] = BandwidthSample{
			Timestamp: now,
			BytesIn:   0,
			BytesOut:  0,
			PktsIn:    0,
			PktsOut:   0,
			Sessions:  0,
		}
	}

	samples[idx].Sessions++
	a.appBwHead[appName] = head
}

// RecordConnection updates the top connections counter with per-snapshot deltas.
func (a *Aggregator) RecordConnection(connKey string, deltaBytes uint64, deltaPkts uint64, dir string) {
	a.topMu.Lock()
	defer a.topMu.Unlock()
	now := time.Now()
	e := a.topConnections[connKey]
	if e == nil {
		e = &TopEntry{Key: connKey, FirstSeen: now}
		a.topConnections[connKey] = e
	}
	e.Bytes += deltaBytes
	e.Packets += deltaPkts
	switch dir {
	case "outbound":
		e.BytesOut += deltaBytes
	case "inbound":
		e.BytesIn += deltaBytes
	default:
		e.BytesIn += deltaBytes / 2
		e.BytesOut += deltaBytes - deltaBytes/2
	}
	e.Sessions++
	e.LastSeen = now
}

// RecordUser updates the online users table.
// direction: "out" means this IP is sending (BytesOut), "in" means receiving (BytesIn)
func (a *Aggregator) RecordUser(ip, mac, hostname string, bytes uint64, packets uint64, direction string) {
	a.usersMu.Lock()
	defer a.usersMu.Unlock()
	now := time.Now()
	u := a.onlineUsers[ip]
	if u == nil {
		u = &OnlineUser{IP: ip, MAC: mac, Hostname: hostname, FirstSeen: now}
		a.onlineUsers[ip] = u
	}
	u.Bytes += bytes
	u.Packets += packets
	u.Sessions++
	u.LastSeen = now
	// Update BytesIn/BytesOut based on direction
	if direction == "in" {
		u.BytesIn += bytes
	} else {
		u.BytesOut += bytes
	}
	if mac != "" {
		u.MAC = mac
	}
	if hostname != "" {
		u.Hostname = hostname
	}
	// Feed the per-minute rollup accumulator (drained by SnapshotMinute).
	a.minuteMu.Lock()
	if _, ok := a.minuteIPs[ip]; !ok {
		a.minuteIPs[ip] = struct{}{}
	}
	a.minuteNewConns++
	a.minuteMu.Unlock()
}

// SnapshotMinute drains the per-minute accumulator and computes a rollup row.
// `minuteStart` should be the wall-clock start of the covered 60-second window.
// Bandwidth/PPS averages and peaks are derived from the last ~60 samples of
// the internal per-second ring buffer.
func (a *Aggregator) SnapshotMinute(minuteStart time.Time) MinuteMetric {
	m := MinuteMetric{Timestamp: minuteStart}

	// Drain per-minute counters.
	a.minuteMu.Lock()
	m.OnlineUsers = uint32(len(a.minuteIPs))
	m.NewConns = a.minuteNewConns
	a.minuteIPs = make(map[string]struct{})
	a.minuteNewConns = 0
	a.minuteMu.Unlock()

	// Compute bandwidth/PPS avg + max from the last ≤60 seconds of samples.
	a.bwMu.RLock()
	defer a.bwMu.RUnlock()
	count := a.bwMaxSamples
	if a.bwHead < count {
		count = a.bwHead
	}
	if count > 60 {
		count = 60
	}
	if count == 0 {
		return m
	}
	var sumBytes, sumPkts, maxBytesSec, maxPktsSec uint64
	for i := 0; i < count; i++ {
		idx := (a.bwHead - count + i) % a.bwMaxSamples
		if idx < 0 {
			idx += a.bwMaxSamples
		}
		s := a.bwSamples[idx]
		bytes := s.BytesIn + s.BytesOut
		pkts := s.PktsIn + s.PktsOut
		sumBytes += bytes
		sumPkts += pkts
		if bytes > maxBytesSec {
			maxBytesSec = bytes
		}
		if pkts > maxPktsSec {
			maxPktsSec = pkts
		}
	}
	n := uint64(count)
	m.AvgBps = (sumBytes * 8) / n
	m.MaxBps = maxBytesSec * 8
	m.AvgPps = sumPkts / n
	m.MaxPps = maxPktsSec
	return m
}

// bwBucket is a per-second accumulator for bandwidth data.
type bwBucket struct {
	bytesIn, bytesOut uint64
	pktsIn, pktsOut   uint64
}

// RecordBandwidth accumulates bytes/packets for bandwidth timeline.
// tsNs is the packet's capture timestamp in nanoseconds (from AF_PACKET).
// Using the capture timestamp instead of time.Now() eliminates burst
// artifacts caused by batch-processing jitter in the IPC pipeline.
// Pass 0 to fall back to wall-clock (heartbeat path).
//
// Timestamps from parallel workers may arrive out of order (±1-2s).
// We maintain a small window of open buckets and flush only when a
// bucket's second falls behind (maxTs - window).
func (a *Aggregator) RecordBandwidth(tsNs uint64, bytesIn, bytesOut, pktsIn, pktsOut uint64) {
	a.bwMu.Lock()
	defer a.bwMu.Unlock()
	var sec int64
	if tsNs > 0 {
		sec = int64(tsNs / 1_000_000_000)
	} else {
		sec = time.Now().Unix()
	}
	// Discard very old timestamps (> 2× window behind max).
	if a.bwMaxTs > 0 && sec < a.bwMaxTs-a.bwWindow*2 {
		return
	}
	// Update max and find/create bucket.
	if sec > a.bwMaxTs {
		a.bwMaxTs = sec
	}
	b := a.bwBuckets[sec]
	if b == nil {
		b = &bwBucket{}
		a.bwBuckets[sec] = b
	}
	b.bytesIn += bytesIn
	b.bytesOut += bytesOut
	b.pktsIn += pktsIn
	b.pktsOut += pktsOut
	// Flush buckets that have fallen out of the window.
	a.flushOldBwBuckets()
}

// flushOldBwBuckets moves completed buckets (older than bwMaxTs-bwWindow)
// into the ring buffer in sorted order. Must be called with mu held.
func (a *Aggregator) flushOldBwBuckets() {
	cutoff := a.bwMaxTs - a.bwWindow
	if cutoff <= 0 {
		return
	}
	// Collect seconds to flush.
	var toFlush []int64
	for sec := range a.bwBuckets {
		if sec < cutoff {
			toFlush = append(toFlush, sec)
		}
	}
	if len(toFlush) == 0 {
		return
	}
	// Sort so ring buffer entries are in chronological order.
	sort.Slice(toFlush, func(i, j int) bool { return toFlush[i] < toFlush[j] })
	for _, sec := range toFlush {
		b := a.bwBuckets[sec]
		idx := a.bwHead % a.bwMaxSamples
		a.bwSamples[idx] = BandwidthSample{
			Timestamp: time.Unix(sec, 0),
			BytesIn:   b.bytesIn,
			BytesOut:  b.bytesOut,
			PktsIn:    b.pktsIn,
			PktsOut:   b.pktsOut,
		}
		a.bwHead++
		delete(a.bwBuckets, sec)
	}
}

// TopDomains returns the top N domains by bytes.
func (a *Aggregator) TopDomains(n int) []TopEntry {
	return a.topN(a.topDomains, n)
}

// TopApps returns the top N applications by bytes.
func (a *Aggregator) TopApps(n int) []TopEntry {
	return a.topN(a.topApps, n)
}

// TopConnections returns the top N connections by bytes.
func (a *Aggregator) TopConnections(n int) []TopEntry {
	return a.topN(a.topConnections, n)
}

// OnlineUsers returns currently active users (within TTL).
func (a *Aggregator) OnlineUsers() []OnlineUser {
	a.usersMu.RLock()
	defer a.usersMu.RUnlock()
	cutoff := time.Now().Add(-a.userTTL)
	out := make([]OnlineUser, 0, len(a.onlineUsers))
	for _, u := range a.onlineUsers {
		if u.LastSeen.After(cutoff) {
			out = append(out, *u)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Bytes > out[j].Bytes })
	return out
}

// BandwidthHistory returns bandwidth samples for the last N seconds.
func (a *Aggregator) BandwidthHistory(seconds int) []BandwidthSample {
	a.bwMu.RLock()
	defer a.bwMu.RUnlock()
	if seconds <= 0 || seconds > a.bwMaxSamples {
		seconds = a.bwMaxSamples
	}
	count := a.bwHead
	if count > a.bwMaxSamples {
		count = a.bwMaxSamples
	}
	if seconds < count {
		count = seconds
	}
	out := make([]BandwidthSample, 0, count)
	for i := 0; i < count; i++ {
		idx := (a.bwHead - count + i) % a.bwMaxSamples
		if idx < 0 {
			idx += a.bwMaxSamples
		}
		s := a.bwSamples[idx]
		if !s.Timestamp.IsZero() {
			out = append(out, s)
		}
	}
	return out
}

// AppBandwidthHistory returns bandwidth samples for a specific application.
func (a *Aggregator) AppBandwidthHistory(appName string, seconds int) []BandwidthSample {
	a.appBwMu.RLock()
	defer a.appBwMu.RUnlock()

	samples, ok := a.appBwSamples[appName]
	if !ok {
		return nil
	}

	head := a.appBwHead[appName]
	if seconds <= 0 || seconds > a.appBwMax {
		seconds = a.appBwMax
	}

	count := head
	if count > a.appBwMax {
		count = a.appBwMax
	}
	if seconds < count {
		count = seconds
	}

	out := make([]BandwidthSample, 0, count)
	for i := 0; i < count; i++ {
		idx := (head - count + i) % a.appBwMax
		if idx < 0 {
			idx += a.appBwMax
		}
		s := samples[idx]
		if !s.Timestamp.IsZero() {
			out = append(out, s)
		}
	}
	return out
}

// OnlineUsersByApp returns online users filtered by application.
func (a *Aggregator) OnlineUsersByApp(appName string) []OnlineUser {
	a.appUsersMu.RLock()
	defer a.appUsersMu.RUnlock()

	userMap, ok := a.appUsers[appName]
	if !ok {
		return nil
	}

	out := make([]OnlineUser, 0, len(userMap))
	for _, u := range userMap {
		out = append(out, *u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Bytes > out[j].Bytes })
	return out
}

// TopConnectionsByApp returns top connections filtered by application protocol.
func (a *Aggregator) TopConnectionsByApp(appName string, n int) []TopEntry {
	a.appConnsMu.RLock()
	defer a.appConnsMu.RUnlock()

	connMap, ok := a.appConns[appName]
	if !ok {
		return nil
	}

	all := make([]TopEntry, 0, len(connMap))
	for _, e := range connMap {
		all = append(all, *e)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Bytes > all[j].Bytes })

	if n > 0 && n < len(all) {
		return all[:n]
	}
	return all
}

// RecordUserApp records a user's activity for a specific application.
func (a *Aggregator) RecordUserApp(appName, ip, mac, hostname string, bytes uint64, packets uint64, direction string) {
	if appName == "" {
		return
	}
	a.appUsersMu.Lock()
	defer a.appUsersMu.Unlock()

	userMap, ok := a.appUsers[appName]
	if !ok {
		userMap = make(map[string]*OnlineUser)
		a.appUsers[appName] = userMap
	}

	now := time.Now()
	u, ok := userMap[ip]
	if !ok {
		u = &OnlineUser{IP: ip, MAC: mac, Hostname: hostname, FirstSeen: now}
		userMap[ip] = u
	}
	u.Bytes += bytes
	u.Packets += packets
	u.Sessions++
	u.LastSeen = now
	if direction == "in" {
		u.BytesIn += bytes
	} else {
		u.BytesOut += bytes
	}
	if mac != "" {
		u.MAC = mac
	}
	if hostname != "" {
		u.Hostname = hostname
	}
}

// RecordConnectionApp records a connection's activity for a specific application.
func (a *Aggregator) RecordConnectionApp(appName, connKey string, deltaBytes, deltaPkts uint64, dir string) {
	if appName == "" {
		return
	}
	a.appConnsMu.Lock()
	defer a.appConnsMu.Unlock()

	connMap, ok := a.appConns[appName]
	if !ok {
		connMap = make(map[string]*TopEntry)
		a.appConns[appName] = connMap
	}

	now := time.Now()
	e, ok := connMap[connKey]
	if !ok {
		e = &TopEntry{Key: connKey, FirstSeen: now}
		connMap[connKey] = e
	}
	e.Bytes += deltaBytes
	e.Packets += deltaPkts
	switch dir {
	case "outbound":
		e.BytesOut += deltaBytes
	case "inbound":
		e.BytesIn += deltaBytes
	default:
		e.BytesIn += deltaBytes / 2
		e.BytesOut += deltaBytes - deltaBytes/2
	}
	e.Sessions++
	e.LastSeen = now
}

// GC removes stale entries (called periodically).
func (a *Aggregator) GC() {
	a.usersMu.Lock()
	defer a.usersMu.Unlock()
	cutoff := time.Now().Add(-a.userTTL)
	for k, u := range a.onlineUsers {
		if u.LastSeen.Before(cutoff) {
			delete(a.onlineUsers, k)
		}
	}
}

// RecordCategoryBandwidth accumulates bytes, packets, and connections for a
// specific traffic category in the per-second ring buffer. Called from the
// dispatcher when a flow snapshot arrives with a known nDPI category.
func (a *Aggregator) RecordCategoryBandwidth(uiCategory string, bytes, packets uint64) {
	a.catMu.Lock()
	defer a.catMu.Unlock()
	now := time.Now().Unix()
	if now != a.curCatSecond {
		// Flush previous second into ring buffer.
		if a.curCatSecond > 0 && (len(a.curCatBytes) > 0 || len(a.curCatPkts) > 0) {
			idx := a.catHead % a.bwMaxSamples
			byteSnap := make(map[string]uint64, len(a.curCatBytes))
			for k, v := range a.curCatBytes {
				byteSnap[k] = v
			}
			pktSnap := make(map[string]uint64, len(a.curCatPkts))
			for k, v := range a.curCatPkts {
				pktSnap[k] = v
			}
			connSnap := make(map[string]uint64, len(a.curCatConns))
			for k, v := range a.curCatConns {
				connSnap[k] = v
			}
			a.catSamples[idx] = CategoryBandwidthSample{
				Timestamp:      time.Unix(a.curCatSecond, 0),
				ByCategory:     byteSnap,
				PktByCategory:  pktSnap,
				ConnByCategory: connSnap,
			}
			a.catHead++
		}
		a.curCatSecond = now
		a.curCatBytes = make(map[string]uint64)
		a.curCatPkts = make(map[string]uint64)
		a.curCatConns = make(map[string]uint64)
	}
	a.curCatBytes[uiCategory] += bytes
	a.curCatPkts[uiCategory] += packets
	a.curCatConns[uiCategory]++ // each call = one flow snapshot = one connection
}

// BandwidthHistoryByCategory returns per-category bandwidth samples for
// the last N seconds. Each sample contains the total bytes observed for
// each category in that 1-second window.
func (a *Aggregator) BandwidthHistoryByCategory(seconds int) []CategoryBandwidthSample {
	a.catMu.RLock()
	defer a.catMu.RUnlock()
	if seconds <= 0 || seconds > a.bwMaxSamples {
		seconds = a.bwMaxSamples
	}
	count := a.catHead
	if count > a.bwMaxSamples {
		count = a.bwMaxSamples
	}
	if seconds < count {
		count = seconds
	}
	out := make([]CategoryBandwidthSample, 0, count)
	for i := 0; i < count; i++ {
		idx := (a.catHead - count + i) % a.bwMaxSamples
		if idx < 0 {
			idx += a.bwMaxSamples
		}
		s := a.catSamples[idx]
		if !s.Timestamp.IsZero() {
			out = append(out, s)
		}
	}
	return out
}

// CategoryDistribution returns the current byte distribution across categories,
// computed from the last N seconds of per-category samples.
func (a *Aggregator) CategoryDistribution(seconds int) map[string]uint64 {
	samples := a.BandwidthHistoryByCategory(seconds)
	totals := make(map[string]uint64)
	for _, s := range samples {
		for cat, b := range s.ByCategory {
			totals[cat] += b
		}
	}
	return totals
}

func (a *Aggregator) topN(m map[string]*TopEntry, n int) []TopEntry {
	a.topMu.RLock()
	defer a.topMu.RUnlock()
	if n <= 0 {
		n = 20
	}
	entries := make([]TopEntry, 0, len(m))
	for _, e := range m {
		entries = append(entries, *e)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Bytes > entries[j].Bytes })
	if len(entries) > n {
		entries = entries[:n]
	}
	return entries
}

// RecordProtocolLatency records a latency observation for a key protocol.
// proto: "TCP", "DNS", "HTTP", "HTTPS"
// clientMs: client-side latency (TCP connect time, DNS query time)
// serverMs: server-side latency (time to first byte / response time)
// srcIP, dstIP: for quality-issue tracking
// failed: whether this transaction failed (timeout, error)
func (a *Aggregator) RecordProtocolLatency(proto string, clientMs, serverMs float64, srcIP, dstIP string, failed bool) {
	a.protoMu.Lock()
	defer a.protoMu.Unlock()
	ps := a.protoMetrics[proto]
	if ps == nil {
		return
	}
	now := time.Now().Unix()
	if now != ps.curSecond {
		// Flush previous second
		if ps.curSecond > 0 {
			var cl, sl, avg float64
			if ps.curClientCount > 0 {
				cl = ps.curClientSum / float64(ps.curClientCount)
			}
			if ps.curServerCount > 0 {
				sl = ps.curServerSum / float64(ps.curServerCount)
			}
			total := ps.curClientCount + ps.curServerCount
			if total > 0 {
				avg = (ps.curClientSum + ps.curServerSum) / float64(total)
			}
			idx := ps.head % ps.maxSamples
			ps.samples[idx] = ProtocolSample{
				Timestamp:     time.Unix(ps.curSecond, 0),
				ClientLatency: cl,
				ServerLatency: sl,
				AvgLatency:    avg,
				PPS:           ps.curPkts,
			}
			ps.head++
		}
		ps.curSecond = now
		ps.curClientSum = 0
		ps.curClientCount = 0
		ps.curServerSum = 0
		ps.curServerCount = 0
		ps.curPkts = 0
	}
	if clientMs > 0 {
		ps.curClientSum += clientMs
		ps.curClientCount++
		ps.clientLatencyDist[latencyBucket(clientMs)]++
	}
	if serverMs > 0 {
		ps.curServerSum += serverMs
		ps.curServerCount++
		ps.serverLatencyDist[latencyBucket(serverMs)]++
	}
	// Track per-IP quality stats
	if srcIP != "" {
		src := ps.srcStats[srcIP]
		if src == nil {
			src = &peerAccum{}
			ps.srcStats[srcIP] = src
		}
		src.requests++
		if failed {
			src.failures++
		}
		if clientMs > 0 {
			src.latencySum += clientMs
		}
	}
	if dstIP != "" {
		dst := ps.dstStats[dstIP]
		if dst == nil {
			dst = &peerAccum{}
			ps.dstStats[dstIP] = dst
		}
		dst.requests++
		if failed {
			dst.failures++
		}
		// Use serverMs if available; otherwise fall back to clientMs
		// (e.g. DNS: server is destination, latency measured as clientMs).
		if serverMs > 0 {
			dst.latencySum += serverMs
		} else if clientMs > 0 {
			dst.latencySum += clientMs
		}
	}
}

// RecordProtocolPackets adds packet count for a protocol's PPS tracking.
func (a *Aggregator) RecordProtocolPackets(proto string, pkts uint64) {
	a.protoMu.Lock()
	defer a.protoMu.Unlock()
	ps := a.protoMetrics[proto]
	if ps == nil {
		return
	}
	now := time.Now().Unix()
	if now != ps.curSecond {
		if ps.curSecond > 0 {
			var cl, sl, avg float64
			if ps.curClientCount > 0 {
				cl = ps.curClientSum / float64(ps.curClientCount)
			}
			if ps.curServerCount > 0 {
				sl = ps.curServerSum / float64(ps.curServerCount)
			}
			total := ps.curClientCount + ps.curServerCount
			if total > 0 {
				avg = (ps.curClientSum + ps.curServerSum) / float64(total)
			}
			idx := ps.head % ps.maxSamples
			ps.samples[idx] = ProtocolSample{
				Timestamp:     time.Unix(ps.curSecond, 0),
				ClientLatency: cl,
				ServerLatency: sl,
				AvgLatency:    avg,
				PPS:           ps.curPkts,
			}
			ps.head++
		}
		ps.curSecond = now
		ps.curClientSum = 0
		ps.curClientCount = 0
		ps.curServerSum = 0
		ps.curServerCount = 0
		ps.curPkts = 0
	}
	ps.curPkts += pkts
}

// GetProtocolStats returns the stats result for a key protocol.
func (a *Aggregator) GetProtocolStats(proto string, seconds int) *ProtocolStatsResult {
	a.protoMu.RLock()
	defer a.protoMu.RUnlock()
	ps := a.protoMetrics[proto]
	if ps == nil {
		return &ProtocolStatsResult{Protocol: proto}
	}
	if seconds <= 0 || seconds > ps.maxSamples {
		seconds = ps.maxSamples
	}
	count := ps.head
	if count > ps.maxSamples {
		count = ps.maxSamples
	}
	if seconds < count {
		count = seconds
	}
	samples := make([]ProtocolSample, 0, count)
	for i := 0; i < count; i++ {
		idx := (ps.head - count + i) % ps.maxSamples
		if idx < 0 {
			idx += ps.maxSamples
		}
		s := ps.samples[idx]
		if !s.Timestamp.IsZero() {
			samples = append(samples, s)
		}
	}

	// Build poor sources (top 10 by avg latency, min 3 requests)
	poorSrc := make([]ProtocolPeer, 0)
	for ip, acc := range ps.srcStats {
		if acc.requests >= 3 {
			avgLat := float64(0)
			if acc.requests > 0 {
				avgLat = acc.latencySum / float64(acc.requests)
			}
			poorSrc = append(poorSrc, ProtocolPeer{IP: ip, Requests: acc.requests, Failures: acc.failures, AvgLatency: avgLat})
		}
	}
	sort.Slice(poorSrc, func(i, j int) bool { return poorSrc[i].AvgLatency > poorSrc[j].AvgLatency })
	if len(poorSrc) > 10 {
		poorSrc = poorSrc[:10]
	}

	// Build poor destinations (top 10 by avg latency, min 3 requests)
	poorDst := make([]ProtocolPeer, 0)
	for ip, acc := range ps.dstStats {
		if acc.requests >= 3 {
			avgLat := float64(0)
			if acc.requests > 0 {
				avgLat = acc.latencySum / float64(acc.requests)
			}
			poorDst = append(poorDst, ProtocolPeer{IP: ip, Requests: acc.requests, Failures: acc.failures, AvgLatency: avgLat})
		}
	}
	sort.Slice(poorDst, func(i, j int) bool { return poorDst[i].AvgLatency > poorDst[j].AvgLatency })
	if len(poorDst) > 10 {
		poorDst = poorDst[:10]
	}

	return &ProtocolStatsResult{
		Protocol:          proto,
		Samples:           samples,
		ClientLatencyDist: ps.clientLatencyDist,
		ServerLatencyDist: ps.serverLatencyDist,
		PoorSources:       poorSrc,
		PoorDestinations:  poorDst,
	}
}

// ─── Security analytics delegating methods ───────────────────────────────────

func (a *Aggregator) RecordCert(rec CertRecord) { a.secState.RecordCert(rec) }
func (a *Aggregator) RecordPassiveDNS(domain string, ts time.Time, clientIP string, responseIPs []string, queryType string) {
	a.secState.RecordPassiveDNS(domain, ts, clientIP, responseIPs, queryType)
}
func (a *Aggregator) RecordCrossBorder(entry CrossBorderEntry) { a.secState.RecordCrossBorder(entry) }
func (a *Aggregator) RecordDNSQuery(baseDomain string, subdomain string, ts time.Time) {
	a.secState.RecordDNSQuery(baseDomain, subdomain, ts)
}
func (a *Aggregator) RecordIPActivity(ip string, ts time.Time, protocol string, bytesCount uint64, packetCount uint64, port uint16, domain string) {
	a.secState.RecordIPActivity(ip, ts, protocol, bytesCount, packetCount, port, domain)
}
func (a *Aggregator) RecordDomainQuery(domain string, ts time.Time, clientIP string, responseIPs []string, latencyMs float64, failed bool) {
	a.secState.RecordDomainQuery(domain, ts, clientIP, responseIPs, latencyMs, failed)
}
func (a *Aggregator) RecordDomainHTTPRequest(domain string, ts time.Time, clientIP string, serverIP string, serverPort uint16, statusCode int, latencyMs float64, failed bool) {
	a.secState.RecordDomainHTTPRequest(domain, ts, clientIP, serverIP, serverPort, statusCode, latencyMs, failed)
}
func (a *Aggregator) IncrIPAlertCount(ip string)            { a.secState.IncrIPAlertCount(ip) }
func (a *Aggregator) GetCertStats() CertStats               { return a.secState.GetCertStats() }
func (a *Aggregator) GetRecentCerts(limit int) []CertRecord { return a.secState.GetRecentCerts(limit) }
func (a *Aggregator) GetPassiveDomains(limit int) []PassiveDNSEntry {
	return a.secState.GetPassiveDomains(limit)
}
func (a *Aggregator) GetCrossBorderEntries(limit int) []CrossBorderEntry {
	return a.secState.GetCrossBorderEntries(limit)
}
func (a *Aggregator) GetDNSTunnelSuspects(limit int) []DNSTunnelEntry {
	return a.secState.GetDNSTunnelSuspects(limit)
}
func (a *Aggregator) GetIPProfile(ip string) *IPProfile { return a.secState.GetIPProfile(ip) }
func (a *Aggregator) GetTopIPs(limit int) []IPProfile   { return a.secState.GetTopIPs(limit) }
func (a *Aggregator) GetDomainProfile(domain string) *DomainProfile {
	return a.secState.GetDomainProfile(domain)
}
func (a *Aggregator) GetTopDomainProfiles(limit int) []DomainProfile {
	return a.secState.GetTopDomains(limit)
}
func (a *Aggregator) GetDomainRealtime(limit int) []DomainRealtimeEntry {
	return a.secState.GetDomainRealtime(limit)
}
func (a *Aggregator) GetDomainHistory(limit int) []DomainHistoryEntry {
	return a.secState.GetDomainHistory(limit)
}
func (a *Aggregator) GetDomainOverview(domain string) *DomainOverviewResult {
	return a.secState.GetDomainOverview(domain)
}
func (a *Aggregator) GetDomainAnalysis(domain string) *DomainAnalysisResult {
	return a.secState.GetDomainAnalysis(domain)
}
func (a *Aggregator) GetDomainDelta(start1, end1, start2, end2 int64, limit int) []DomainDeltaEntry {
	return a.secState.GetDomainDelta(start1, end1, start2, end2, limit)
}
func (a *Aggregator) GetDomainTrend() *DomainTrendResult {
	return a.secState.GetDomainTrend()
}
func (a *Aggregator) GetDomainDeltaAnalysis(domain string, start1, end1, start2, end2 int64) *DomainDeltaAnalysisResult {
	return a.secState.GetDomainDeltaAnalysis(domain, start1, end1, start2, end2)
}
