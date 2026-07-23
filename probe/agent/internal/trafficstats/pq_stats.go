package trafficstats

import (
	"sort"
	"sync"
	"time"
)

// ─── Session-level latency recording ─────────────────────────────────────────

// SessionRecord is a single observed session/transaction with latency.
type SessionRecord struct {
	Timestamp time.Time `json:"timestamp"`
	SrcIP     string    `json:"src_ip"`
	SrcPort   uint16    `json:"src_port"`
	DstIP     string    `json:"dst_ip"`
	DstPort   uint16    `json:"dst_port"`
	Protocol  string    `json:"protocol"`  // TCP, DNS, HTTP, HTTPS
	App       string    `json:"app"`       // nDPI app name
	ClientMs  float64   `json:"client_ms"` // client-side latency
	ServerMs  float64   `json:"server_ms"` // server-side latency
	TotalMs   float64   `json:"total_ms"`  // overall latency
	Failed    bool      `json:"failed"`
	Domain    string    `json:"domain,omitempty"`
	Bytes     uint64    `json:"bytes,omitempty"` // session traffic volume
}

// ─── Per-app latency stats ───────────────────────────────────────────────────

// AppLatencyEntry tracks latency stats for a single application/protocol.
type AppLatencyEntry struct {
	Name       string  `json:"name"`
	MaxLatency float64 `json:"max_latency"`
	MinLatency float64 `json:"min_latency"`
	ClientMs   float64 `json:"client_ms"`
	ServerMs   float64 `json:"server_ms"`
	AvgLatency float64 `json:"avg_latency"`
	Online     uint64  `json:"online"`    // current active connections
	NewConn    uint64  `json:"new_conn"`  // recent new connections
	FailRate   float64 `json:"fail_rate"` // failure rate percentage
	BytesIn    uint64  `json:"bytes_in"`
	BytesOut   uint64  `json:"bytes_out"`
	Requests   uint64  `json:"requests"`
	Failures   uint64  `json:"failures"`
}

// ─── Retransmission stats ────────────────────────────────────────────────────

// RetransmitEntry tracks retransmission stats per protocol/app.
type RetransmitEntry struct {
	Name        string  `json:"name"`
	Connections uint64  `json:"connections"`
	TotalPkts   uint64  `json:"total_pkts"`
	RetransPkts uint64  `json:"retrans_pkts"`
	Rate        float64 `json:"rate"` // retransmission rate percentage
}

// RetransmitSample is a per-second retransmission snapshot.
type RetransmitSample struct {
	Timestamp   time.Time `json:"ts"`
	TotalPkts   uint64    `json:"total_pkts"`
	RetransPkts uint64    `json:"retrans_pkts"`
	Rate        float64   `json:"rate"`
}

// ─── Overview response ───────────────────────────────────────────────────────

// PqOverviewResult is returned by /traffic/pq-overview.
type PqOverviewResult struct {
	Samples     []ProtocolSample  `json:"samples"`      // aggregate latency/PPS timeseries
	LatencyDist map[string]uint64 `json:"latency_dist"` // aggregate latency distribution
	PoorSources []ProtocolPeer    `json:"poor_sources"`
	PoorDests   []ProtocolPeer    `json:"poor_destinations"`
	FailureRate float64           `json:"failure_rate"` // overall failure %
	TotalReqs   uint64            `json:"total_requests"`
	TotalFails  uint64            `json:"total_failures"`
}

// ─── Diagnosis response ──────────────────────────────────────────────────────

type DiagnosisRow struct {
	Name     string  `json:"name"`
	Requests uint64  `json:"requests"`
	Failures uint64  `json:"failures"`
	AvgMs    float64 `json:"avg_ms"`
}

type PqDiagnosisResult struct {
	SessionTrend []ProtocolSample `json:"session_trend"`
	ByProtocol   []DiagnosisRow   `json:"by_protocol"`
	BySrcIP      []DiagnosisRow   `json:"by_src_ip"`
	ByDstIP      []DiagnosisRow   `json:"by_dst_ip"`
	ByDomain     []DiagnosisRow   `json:"by_domain"`
}

// ─── PQ state in aggregator ──────────────────────────────────────────────────

// pqState holds extra state for protocol quality pages.
type pqState struct {
	mu sync.Mutex

	// Session ring buffer (last N records)
	sessions []SessionRecord
	sessHead int
	sessMax  int

	// Per-app latency accumulators
	appStats map[string]*appAccum

	// Per-domain stats
	domainStats map[string]*peerAccum

	// Retransmission: per-app
	retransStats map[string]*retransAccum

	// Retransmission time series (per-second ring)
	retransSamples []RetransmitSample
	retransHead    int
	retransMax     int
	curRetransSec  int64
	curTotalPkts   uint64
	curRetransPkts uint64
}

type appAccum struct {
	requests    uint64
	failures    uint64
	clientSum   float64
	serverSum   float64
	latencyMax  float64
	latencyMin  float64
	totalSum    float64
	connections uint64
	bytesIn     uint64
	bytesOut    uint64
}

type retransAccum struct {
	connections uint64
	totalPkts   uint64
	retransPkts uint64
}

func newPqState() *pqState {
	const maxSessions = 200
	const maxRetrans = 300
	return &pqState{
		sessions:       make([]SessionRecord, maxSessions),
		sessMax:        maxSessions,
		appStats:       make(map[string]*appAccum),
		domainStats:    make(map[string]*peerAccum),
		retransStats:   make(map[string]*retransAccum),
		retransSamples: make([]RetransmitSample, maxRetrans),
		retransMax:     maxRetrans,
	}
}

// ─── Recording methods (called from dispatcher) ──────────────────────────────

// RecordSession records a single session/transaction for the session latency view.
func (a *Aggregator) RecordSession(rec SessionRecord) {
	pq := a.pqState
	pq.mu.Lock()
	defer pq.mu.Unlock()
	idx := pq.sessHead % pq.sessMax
	pq.sessions[idx] = rec
	pq.sessHead++
}

// RecordAppLatency records latency for the per-app latency table.
func (a *Aggregator) RecordAppLatency(app string, clientMs, serverMs float64, failed bool, bytesIn, bytesOut uint64) {
	if app == "" {
		return
	}
	pq := a.pqState
	pq.mu.Lock()
	defer pq.mu.Unlock()
	acc := pq.appStats[app]
	if acc == nil {
		acc = &appAccum{latencyMin: clientMs + serverMs}
		pq.appStats[app] = acc
	}
	acc.requests++
	if failed {
		acc.failures++
	}
	acc.clientSum += clientMs
	acc.serverSum += serverMs
	total := clientMs + serverMs
	acc.totalSum += total
	if total > acc.latencyMax {
		acc.latencyMax = total
	}
	if total < acc.latencyMin && total > 0 {
		acc.latencyMin = total
	}
	acc.connections++
	acc.bytesIn += bytesIn
	acc.bytesOut += bytesOut
}

// RecordDomainLatency records latency for per-domain quality tracking.
func (a *Aggregator) RecordDomainLatency(domain string, latencyMs float64, failed bool) {
	if domain == "" {
		return
	}
	pq := a.pqState
	pq.mu.Lock()
	defer pq.mu.Unlock()
	d := pq.domainStats[domain]
	if d == nil {
		d = &peerAccum{}
		pq.domainStats[domain] = d
	}
	d.requests++
	if failed {
		d.failures++
	}
	d.latencySum += latencyMs
}

// RecordRetransmission records a retransmission event for a protocol.
func (a *Aggregator) RecordRetransmission(app string, totalPkts, retransPkts uint64) {
	pq := a.pqState
	pq.mu.Lock()
	defer pq.mu.Unlock()

	// Per-app accumulator
	ra := pq.retransStats[app]
	if ra == nil {
		ra = &retransAccum{}
		pq.retransStats[app] = ra
	}
	ra.connections++
	ra.totalPkts += totalPkts
	ra.retransPkts += retransPkts

	// Time series
	now := time.Now().Unix()
	if now != pq.curRetransSec {
		if pq.curRetransSec > 0 {
			rate := float64(0)
			if pq.curTotalPkts > 0 {
				rate = float64(pq.curRetransPkts) / float64(pq.curTotalPkts) * 100
			}
			idx := pq.retransHead % pq.retransMax
			pq.retransSamples[idx] = RetransmitSample{
				Timestamp:   time.Unix(pq.curRetransSec, 0),
				TotalPkts:   pq.curTotalPkts,
				RetransPkts: pq.curRetransPkts,
				Rate:        rate,
			}
			pq.retransHead++
		}
		pq.curRetransSec = now
		pq.curTotalPkts = 0
		pq.curRetransPkts = 0
	}
	pq.curTotalPkts += totalPkts
	pq.curRetransPkts += retransPkts
}

// ─── Query methods (called from handlers) ────────────────────────────────────

// GetPqOverview returns aggregated quality overview across all protocols.
func (a *Aggregator) GetPqOverview(seconds int) *PqOverviewResult {
	// Aggregate samples from all protocols
	a.protoMu.RLock()
	allSamples := make(map[int64]*ProtocolSample) // ts → aggregated
	latencyDist := make(map[string]uint64)
	var totalReqs, totalFails uint64

	for _, ps := range a.protoMetrics {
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
		for i := 0; i < count; i++ {
			idx := (ps.head - count + i) % ps.maxSamples
			if idx < 0 {
				idx += ps.maxSamples
			}
			s := ps.samples[idx]
			if s.Timestamp.IsZero() {
				continue
			}
			ts := s.Timestamp.Unix()
			agg := allSamples[ts]
			if agg == nil {
				agg = &ProtocolSample{Timestamp: s.Timestamp}
				allSamples[ts] = agg
			}
			if s.ClientLatency > 0 {
				agg.ClientLatency = (agg.ClientLatency + s.ClientLatency) / 2
			}
			if s.ServerLatency > 0 {
				agg.ServerLatency = (agg.ServerLatency + s.ServerLatency) / 2
			}
			if s.AvgLatency > 0 {
				agg.AvgLatency = (agg.AvgLatency + s.AvgLatency) / 2
			}
			agg.PPS += s.PPS
		}
		for k, v := range ps.clientLatencyDist {
			latencyDist[k] += v
		}
		for k, v := range ps.serverLatencyDist {
			latencyDist[k] += v
		}
		// Count requests from peers
		for _, p := range ps.srcStats {
			totalReqs += p.requests
			totalFails += p.failures
		}
	}
	a.protoMu.RUnlock()

	// Sort samples by timestamp
	samples := make([]ProtocolSample, 0, len(allSamples))
	for _, s := range allSamples {
		samples = append(samples, *s)
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i].Timestamp.Before(samples[j].Timestamp) })

	// Aggregate poor sources/dests from all protocols
	srcMap := make(map[string]*peerAccum)
	dstMap := make(map[string]*peerAccum)
	a.protoMu.RLock()
	for _, ps := range a.protoMetrics {
		for ip, acc := range ps.srcStats {
			s := srcMap[ip]
			if s == nil {
				s = &peerAccum{}
				srcMap[ip] = s
			}
			s.requests += acc.requests
			s.failures += acc.failures
			s.latencySum += acc.latencySum
		}
		for ip, acc := range ps.dstStats {
			d := dstMap[ip]
			if d == nil {
				d = &peerAccum{}
				dstMap[ip] = d
			}
			d.requests += acc.requests
			d.failures += acc.failures
			d.latencySum += acc.latencySum
		}
	}
	a.protoMu.RUnlock()

	poorSrc := buildPoorPeers(srcMap, 10)
	poorDst := buildPoorPeers(dstMap, 10)

	failRate := float64(0)
	if totalReqs > 0 {
		failRate = float64(totalFails) / float64(totalReqs) * 100
	}

	return &PqOverviewResult{
		Samples:     samples,
		LatencyDist: latencyDist,
		PoorSources: poorSrc,
		PoorDests:   poorDst,
		FailureRate: failRate,
		TotalReqs:   totalReqs,
		TotalFails:  totalFails,
	}
}

// GetPqDiagnosis returns quality breakdown by protocol, source, dest, domain.
func (a *Aggregator) GetPqDiagnosis(seconds int) *PqDiagnosisResult {
	// Session trend = aggregated samples
	overview := a.GetPqOverview(seconds)

	// By protocol
	a.protoMu.RLock()
	byProto := make([]DiagnosisRow, 0)
	for proto, ps := range a.protoMetrics {
		var reqs, fails uint64
		var latSum float64
		for _, acc := range ps.srcStats {
			reqs += acc.requests
			fails += acc.failures
			latSum += acc.latencySum
		}
		if reqs > 0 {
			byProto = append(byProto, DiagnosisRow{Name: proto, Requests: reqs, Failures: fails, AvgMs: latSum / float64(reqs)})
		}
	}
	a.protoMu.RUnlock()
	sort.Slice(byProto, func(i, j int) bool { return byProto[i].Requests > byProto[j].Requests })

	// By source IP, dest IP
	bySrc := make([]DiagnosisRow, 0)
	byDst := make([]DiagnosisRow, 0)
	a.protoMu.RLock()
	for _, ps := range a.protoMetrics {
		for ip, acc := range ps.srcStats {
			bySrc = append(bySrc, DiagnosisRow{Name: ip, Requests: acc.requests, Failures: acc.failures, AvgMs: safeDiv(acc.latencySum, acc.requests)})
		}
		for ip, acc := range ps.dstStats {
			byDst = append(byDst, DiagnosisRow{Name: ip, Requests: acc.requests, Failures: acc.failures, AvgMs: safeDiv(acc.latencySum, acc.requests)})
		}
	}
	a.protoMu.RUnlock()

	// Merge by name
	bySrc = mergeDiagRows(bySrc, 10)
	byDst = mergeDiagRows(byDst, 10)

	// By domain
	pq := a.pqState
	pq.mu.Lock()
	byDomain := make([]DiagnosisRow, 0, len(pq.domainStats))
	for domain, acc := range pq.domainStats {
		if acc.requests >= 2 {
			byDomain = append(byDomain, DiagnosisRow{Name: domain, Requests: acc.requests, Failures: acc.failures, AvgMs: safeDiv(acc.latencySum, acc.requests)})
		}
	}
	pq.mu.Unlock()
	sort.Slice(byDomain, func(i, j int) bool { return byDomain[i].Requests > byDomain[j].Requests })
	if len(byDomain) > 10 {
		byDomain = byDomain[:10]
	}

	return &PqDiagnosisResult{
		SessionTrend: overview.Samples,
		ByProtocol:   byProto,
		BySrcIP:      bySrc,
		ByDstIP:      byDst,
		ByDomain:     byDomain,
	}
}

// GetPqSessions returns recent session latency records.
func (a *Aggregator) GetPqSessions(limit int) []SessionRecord {
	if limit <= 0 {
		limit = 100
	}
	pq := a.pqState
	pq.mu.Lock()
	defer pq.mu.Unlock()

	count := pq.sessHead
	if count > pq.sessMax {
		count = pq.sessMax
	}
	if limit < count {
		count = limit
	}
	out := make([]SessionRecord, 0, count)
	for i := 0; i < count; i++ {
		idx := (pq.sessHead - count + i) % pq.sessMax
		if idx < 0 {
			idx += pq.sessMax
		}
		r := pq.sessions[idx]
		if !r.Timestamp.IsZero() {
			out = append(out, r)
		}
	}
	// Reverse: newest first
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// GetAppLatency returns per-app latency stats for the protocol latency table.
func (a *Aggregator) GetAppLatency() []AppLatencyEntry {
	pq := a.pqState
	pq.mu.Lock()
	defer pq.mu.Unlock()

	entries := make([]AppLatencyEntry, 0, len(pq.appStats))
	for name, acc := range pq.appStats {
		if acc.requests == 0 {
			continue
		}
		failRate := float64(0)
		if acc.requests > 0 {
			failRate = float64(acc.failures) / float64(acc.requests) * 100
		}
		entries = append(entries, AppLatencyEntry{
			Name:       name,
			MaxLatency: acc.latencyMax,
			MinLatency: acc.latencyMin,
			ClientMs:   acc.clientSum / float64(acc.requests),
			ServerMs:   acc.serverSum / float64(acc.requests),
			AvgLatency: acc.totalSum / float64(acc.requests),
			Online:     acc.connections,
			NewConn:    acc.connections,
			FailRate:   failRate,
			BytesIn:    acc.bytesIn,
			BytesOut:   acc.bytesOut,
			Requests:   acc.requests,
			Failures:   acc.failures,
		})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Requests > entries[j].Requests })
	return entries
}

// GetRetransmissionStats returns per-protocol retransmission data.
func (a *Aggregator) GetRetransmissionStats(seconds int) ([]RetransmitEntry, []RetransmitSample) {
	pq := a.pqState
	pq.mu.Lock()
	defer pq.mu.Unlock()

	entries := make([]RetransmitEntry, 0, len(pq.retransStats))
	for name, acc := range pq.retransStats {
		rate := float64(0)
		if acc.totalPkts > 0 {
			rate = float64(acc.retransPkts) / float64(acc.totalPkts) * 100
		}
		entries = append(entries, RetransmitEntry{
			Name:        name,
			Connections: acc.connections,
			TotalPkts:   acc.totalPkts,
			RetransPkts: acc.retransPkts,
			Rate:        rate,
		})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].TotalPkts > entries[j].TotalPkts })

	// Time series
	if seconds <= 0 || seconds > pq.retransMax {
		seconds = pq.retransMax
	}
	count := pq.retransHead
	if count > pq.retransMax {
		count = pq.retransMax
	}
	if seconds < count {
		count = seconds
	}
	samples := make([]RetransmitSample, 0, count)
	for i := 0; i < count; i++ {
		idx := (pq.retransHead - count + i) % pq.retransMax
		if idx < 0 {
			idx += pq.retransMax
		}
		s := pq.retransSamples[idx]
		if !s.Timestamp.IsZero() {
			samples = append(samples, s)
		}
	}

	return entries, samples
}

// ─── helpers ─────────────────────────────────────────────────────────────────

func buildPoorPeers(m map[string]*peerAccum, n int) []ProtocolPeer {
	peers := make([]ProtocolPeer, 0, len(m))
	for ip, acc := range m {
		if acc.requests >= 3 {
			avgLat := safeDiv(acc.latencySum, acc.requests)
			peers = append(peers, ProtocolPeer{IP: ip, Requests: acc.requests, Failures: acc.failures, AvgLatency: avgLat})
		}
	}
	sort.Slice(peers, func(i, j int) bool { return peers[i].AvgLatency > peers[j].AvgLatency })
	if len(peers) > n {
		peers = peers[:n]
	}
	return peers
}

func safeDiv(sum float64, count uint64) float64 {
	if count == 0 {
		return 0
	}
	return sum / float64(count)
}

func mergeDiagRows(rows []DiagnosisRow, limit int) []DiagnosisRow {
	merged := make(map[string]*DiagnosisRow)
	for i := range rows {
		r := &rows[i]
		m := merged[r.Name]
		if m == nil {
			m = &DiagnosisRow{Name: r.Name}
			merged[r.Name] = m
		}
		m.Requests += r.Requests
		m.Failures += r.Failures
		m.AvgMs = safeDiv(m.AvgMs*float64(m.Requests-r.Requests)+r.AvgMs*float64(r.Requests), m.Requests)
	}
	out := make([]DiagnosisRow, 0, len(merged))
	for _, m := range merged {
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Requests > out[j].Requests })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}
