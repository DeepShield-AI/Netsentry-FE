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

// Aggregator maintains real-time traffic statistics in memory.
type Aggregator struct {
	mu sync.RWMutex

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

	// Current second accumulator
	curSecond   int64
	curBytesIn  uint64
	curBytesOut uint64
	curPktsIn   uint64
	curPktsOut  uint64

	// Per-category rolling bandwidth (same ring buffer size as bwSamples).
	// Each entry tracks bytes, packets, and connections for that second.
	catSamples   []CategoryBandwidthSample
	catHead      int
	curCatBytes  map[string]uint64 // accumulator for current second
	curCatPkts   map[string]uint64
	curCatConns  map[string]uint64
	curCatSecond int64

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
	return &Aggregator{
		topDomains:     make(map[string]*TopEntry),
		topApps:        make(map[string]*TopEntry),
		topConnections: make(map[string]*TopEntry),
		onlineUsers:    make(map[string]*OnlineUser),
		bwSamples:      make([]BandwidthSample, 300), // 5 minutes of 1-second samples
		bwMaxSamples:   300,
		catSamples:     make([]CategoryBandwidthSample, 300),
		curCatBytes:    make(map[string]uint64),
		userTTL:        5 * time.Minute,
		minuteIPs:      make(map[string]struct{}),
	}
}

// RecordDomain updates the top domains counter with per-snapshot deltas.
func (a *Aggregator) RecordDomain(domain string, deltaBytes uint64, deltaPkts uint64, dir string) {
	a.mu.Lock()
	defer a.mu.Unlock()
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
	a.mu.Lock()
	defer a.mu.Unlock()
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
}

// RecordConnection updates the top connections counter with per-snapshot deltas.
func (a *Aggregator) RecordConnection(connKey string, deltaBytes uint64, deltaPkts uint64, dir string) {
	a.mu.Lock()
	defer a.mu.Unlock()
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
func (a *Aggregator) RecordUser(ip, mac, hostname string, bytes uint64, packets uint64) {
	a.mu.Lock()
	defer a.mu.Unlock()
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
	a.mu.RLock()
	defer a.mu.RUnlock()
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

// RecordBandwidth accumulates bytes/packets for bandwidth timeline.
func (a *Aggregator) RecordBandwidth(bytesIn, bytesOut, pktsIn, pktsOut uint64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now().Unix()
	if now != a.curSecond {
		// Flush previous second
		if a.curSecond > 0 {
			idx := a.bwHead % a.bwMaxSamples
			a.bwSamples[idx] = BandwidthSample{
				Timestamp: time.Unix(a.curSecond, 0),
				BytesIn:   a.curBytesIn,
				BytesOut:  a.curBytesOut,
				PktsIn:    a.curPktsIn,
				PktsOut:   a.curPktsOut,
			}
			a.bwHead++
		}
		a.curSecond = now
		a.curBytesIn = 0
		a.curBytesOut = 0
		a.curPktsIn = 0
		a.curPktsOut = 0
	}
	a.curBytesIn += bytesIn
	a.curBytesOut += bytesOut
	a.curPktsIn += pktsIn
	a.curPktsOut += pktsOut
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
	a.mu.RLock()
	defer a.mu.RUnlock()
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
	a.mu.RLock()
	defer a.mu.RUnlock()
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

// GC removes stale entries (called periodically).
func (a *Aggregator) GC() {
	a.mu.Lock()
	defer a.mu.Unlock()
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
	a.mu.Lock()
	defer a.mu.Unlock()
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
	a.mu.RLock()
	defer a.mu.RUnlock()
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
	a.mu.RLock()
	defer a.mu.RUnlock()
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
