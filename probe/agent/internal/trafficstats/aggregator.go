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
	Key      string    `json:"key"`
	Bytes    uint64    `json:"bytes"`
	Packets  uint64    `json:"packets"`
	Sessions uint32    `json:"sessions"`
	LastSeen time.Time `json:"last_seen"`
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
		userTTL:        5 * time.Minute,
		minuteIPs:      make(map[string]struct{}),
	}
}

// RecordDomain updates the top domains counter.
func (a *Aggregator) RecordDomain(domain string, bytes uint64, packets uint64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	e := a.topDomains[domain]
	if e == nil {
		e = &TopEntry{Key: domain}
		a.topDomains[domain] = e
	}
	e.Bytes += bytes
	e.Packets += packets
	e.Sessions++
	e.LastSeen = time.Now()
}

// RecordApp updates the top applications counter.
func (a *Aggregator) RecordApp(appName string, bytes uint64, packets uint64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	e := a.topApps[appName]
	if e == nil {
		e = &TopEntry{Key: appName}
		a.topApps[appName] = e
	}
	e.Bytes += bytes
	e.Packets += packets
	e.Sessions++
	e.LastSeen = time.Now()
}

// RecordConnection updates the top connections counter.
func (a *Aggregator) RecordConnection(connKey string, bytes uint64, packets uint64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	e := a.topConnections[connKey]
	if e == nil {
		e = &TopEntry{Key: connKey}
		a.topConnections[connKey] = e
	}
	e.Bytes += bytes
	e.Packets += packets
	e.Sessions++
	e.LastSeen = time.Now()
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
