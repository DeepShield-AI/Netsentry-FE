package trafficstats

import (
	"sort"
	"sync"
	"time"
)

// ─── Certificate Analysis ────────────────────────────────────────────────────

type CertRecord struct {
	Timestamp  time.Time `json:"timestamp"`
	ServerIP   string    `json:"server_ip"`
	ServerPort uint16    `json:"server_port"`
	Domain     string    `json:"domain"`
	TLSVersion string    `json:"tls_version"`
	Subject    string    `json:"subject"`
	Issuer     string    `json:"issuer"`
	NotBefore  time.Time `json:"not_before"`
	NotAfter   time.Time `json:"not_after"`
	SelfSigned bool      `json:"self_signed"`
	JA3        string    `json:"ja3"`
}

type CertStats struct {
	Total      int `json:"total"`
	Expiring   int `json:"expiring"`
	Expired    int `json:"expired"`
	Normal     int `json:"normal"`
	Temporary  int `json:"temporary"`
	SelfSigned int `json:"self_signed"`
	CA         int `json:"ca"`
}

// ─── Passive DNS ─────────────────────────────────────────────────────────────

type PassiveDNSEntry struct {
	Domain      string    `json:"domain"`
	FirstSeen   time.Time `json:"first_seen"`
	LastSeen    time.Time `json:"last_seen"`
	QueryCount  int       `json:"query_count"`
	ResponseIPs []string  `json:"response_ips"`
	QueryTypes  []string  `json:"query_types"`
	ClientIPs   []string  `json:"client_ips"`
}

// ─── Cross Border Detection ──────────────────────────────────────────────────

type CrossBorderEntry struct {
	Timestamp  time.Time `json:"timestamp"`
	SrcIP      string    `json:"src_ip"`
	DstIP      string    `json:"dst_ip"`
	DstCountry string    `json:"dst_country"`
	Domain     string    `json:"domain"`
	Protocol   string    `json:"protocol"`
	BytesCount uint64    `json:"bytes_count"`
}

// ─── DNS Tunnel Detection ────────────────────────────────────────────────────

type DNSTunnelEntry struct {
	Domain          string    `json:"domain"`
	FirstSeen       time.Time `json:"first_seen"`
	LastSeen        time.Time `json:"last_seen"`
	QueryCount      int       `json:"query_count"`
	AvgSubdomainLen float64   `json:"avg_subdomain_len"`
	UniqueSubdoms   int       `json:"unique_subdomains"`
	EntropyScore    float64   `json:"entropy_score"`
	Suspicious      bool      `json:"suspicious"`
}

// ─── IP Profile ──────────────────────────────────────────────────────────────

type IPProfile struct {
	IP           string    `json:"ip"`
	FirstSeen    time.Time `json:"first_seen"`
	LastSeen     time.Time `json:"last_seen"`
	TotalFlows   int       `json:"total_flows"`
	TotalBytes   uint64    `json:"total_bytes"`
	TotalPackets uint64    `json:"total_packets"`
	Protocols    []string  `json:"protocols"`
	TopDomains   []string  `json:"top_domains"`
	TopPorts     []uint16  `json:"top_ports"`
	AlertCount   int       `json:"alert_count"`
}

// ─── Domain Profile ──────────────────────────────────────────────────────────

type DomainProfile struct {
	Domain       string    `json:"domain"`
	FirstSeen    time.Time `json:"first_seen"`
	LastSeen     time.Time `json:"last_seen"`
	QueryCount   int       `json:"query_count"`
	UniqueIPs    int       `json:"unique_ips"`
	ResponseIPs  []string  `json:"response_ips"`
	ClientIPs    []string  `json:"client_ips"`
	AvgLatencyMs float64   `json:"avg_latency_ms"`
	FailureRate  float64   `json:"failure_rate"`
}

// ─── Security State (attached to Aggregator) ─────────────────────────────────

type securityState struct {
	mu sync.Mutex

	// Certificate tracking
	certs   []CertRecord
	certMax int

	// Passive DNS aggregation
	passiveDNS map[string]*PassiveDNSEntry

	// Cross-border connections
	crossBorder    []CrossBorderEntry
	crossBorderMax int

	// DNS tunnel detection
	dnsTunnel map[string]*dnsTunnelState

	// IP profiling
	ipProfiles map[string]*ipProfileState

	// Domain profiling
	domainProfiles map[string]*domainProfileState
}

type dnsTunnelState struct {
	Domain        string
	FirstSeen     time.Time
	LastSeen      time.Time
	QueryCount    int
	SubdomainLens []int
	UniqueSubdoms map[string]struct{}
}

type ipProfileState struct {
	IP           string
	FirstSeen    time.Time
	LastSeen     time.Time
	TotalFlows   int
	TotalBytes   uint64
	TotalPackets uint64
	Protocols    map[string]struct{}
	Domains      map[string]int
	Ports        map[uint16]int
	AlertCount   int
}

// domainIPStats tracks per-IP statistics for a domain (both source and destination).
type domainIPStats struct {
	Requests     int
	Failures     int
	TotalLatency float64
}

// DomainMinuteSample is a per-minute sample for a domain's time series.
type DomainMinuteSample struct {
	Minute     int64 `json:"minute"` // unix minute timestamp
	DNSCount   int   `json:"dns_count"`
	HTTPCount  int   `json:"http_count"`
	HTTPSCount int   `json:"https_count"`
	HTTP2xx    int   `json:"http_2xx"`
	HTTP3xx    int   `json:"http_3xx"`
	HTTP4xx    int   `json:"http_4xx"`
	HTTP5xx    int   `json:"http_5xx"`
	TotalCount int   `json:"total_count"`
	AvgLatency float64 `json:"avg_latency"` // average latency in ms
	LatencySum float64 `json:"-"`
	LatencyCnt int     `json:"-"`
}

type domainProfileState struct {
	Domain       string
	FirstSeen    time.Time
	LastSeen     time.Time
	QueryCount   int
	ClientIPs    map[string]struct{}
	ResponseIPs  map[string]struct{}
	TotalLatency float64
	FailCount    int

	// HTTP status code buckets
	HTTP2xx int
	HTTP3xx int
	HTTP4xx int
	HTTP5xx int

	// Per-IP stats: IP → stats
	SrcIPStats  map[string]*domainIPStats
	DstIPStats  map[string]*domainIPStats

	// Request ports seen for this domain
	RequestPorts map[uint16]struct{}

	// DNS vs HTTP request counts
	DNSCount   int
	HTTPCount  int
	HTTPSCount int

	// Per-minute time series (last 1440 minutes = 24 hours)
	MinuteSamples []DomainMinuteSample
	MinuteHead    int
	MinuteMax     int
	CurMinute     int64
	CurSample     DomainMinuteSample
}

func newSecurityState() *securityState {
	return &securityState{
		certMax:        500,
		certs:          make([]CertRecord, 0, 500),
		passiveDNS:     make(map[string]*PassiveDNSEntry),
		crossBorderMax: 500,
		crossBorder:    make([]CrossBorderEntry, 0, 500),
		dnsTunnel:      make(map[string]*dnsTunnelState),
		ipProfiles:     make(map[string]*ipProfileState),
		domainProfiles: make(map[string]*domainProfileState),
	}
}

// initDomainProfileState initializes the extended fields of a domainProfileState.
func initDomainProfileState(d *domainProfileState) {
	if d.SrcIPStats == nil {
		d.SrcIPStats = make(map[string]*domainIPStats)
	}
	if d.DstIPStats == nil {
		d.DstIPStats = make(map[string]*domainIPStats)
	}
	if d.RequestPorts == nil {
		d.RequestPorts = make(map[uint16]struct{})
	}
}

// ─── Record methods ──────────────────────────────────────────────────────────

func (s *securityState) RecordCert(rec CertRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.certs) >= s.certMax {
		s.certs = s.certs[1:]
	}
	s.certs = append(s.certs, rec)
}

func (s *securityState) RecordPassiveDNS(domain string, ts time.Time, clientIP string, responseIPs []string, queryType string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.passiveDNS[domain]
	if !ok {
		e = &PassiveDNSEntry{
			Domain:    domain,
			FirstSeen: ts,
			LastSeen:  ts,
		}
		s.passiveDNS[domain] = e
	}
	e.LastSeen = ts
	e.QueryCount++

	// Track unique response IPs (max 10)
	for _, ip := range responseIPs {
		found := false
		for _, existing := range e.ResponseIPs {
			if existing == ip {
				found = true
				break
			}
		}
		if !found && len(e.ResponseIPs) < 10 {
			e.ResponseIPs = append(e.ResponseIPs, ip)
		}
	}
	// Track unique client IPs (max 10)
	found := false
	for _, existing := range e.ClientIPs {
		if existing == clientIP {
			found = true
			break
		}
	}
	if !found && len(e.ClientIPs) < 10 {
		e.ClientIPs = append(e.ClientIPs, clientIP)
	}
	// Track query types (max 5)
	qtFound := false
	for _, qt := range e.QueryTypes {
		if qt == queryType {
			qtFound = true
			break
		}
	}
	if !qtFound && len(e.QueryTypes) < 5 {
		e.QueryTypes = append(e.QueryTypes, queryType)
	}
}

func (s *securityState) RecordCrossBorder(entry CrossBorderEntry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.crossBorder) >= s.crossBorderMax {
		s.crossBorder = s.crossBorder[1:]
	}
	s.crossBorder = append(s.crossBorder, entry)
}

func (s *securityState) RecordDNSQuery(baseDomain string, subdomain string, ts time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.dnsTunnel[baseDomain]
	if !ok {
		e = &dnsTunnelState{
			Domain:        baseDomain,
			FirstSeen:     ts,
			LastSeen:      ts,
			UniqueSubdoms: make(map[string]struct{}),
		}
		s.dnsTunnel[baseDomain] = e
	}
	e.LastSeen = ts
	e.QueryCount++
	if subdomain != "" {
		e.SubdomainLens = append(e.SubdomainLens, len(subdomain))
		if len(e.UniqueSubdoms) < 10000 {
			e.UniqueSubdoms[subdomain] = struct{}{}
		}
	}
	// Evict when over cap. O(1) sampled eviction: pick the oldest among a
	// small random sample rather than scanning the whole map (which, under
	// this global lock on the hot path, serialized all pump goroutines).
	if len(s.dnsTunnel) > 5000 {
		var oldest string
		var oldestTime time.Time
		sampled := 0
		for k, v := range s.dnsTunnel { // Go randomizes range start → random sample
			if oldest == "" || v.LastSeen.Before(oldestTime) {
				oldest = k
				oldestTime = v.LastSeen
			}
			if sampled++; sampled >= 8 {
				break
			}
		}
		if oldest != "" {
			delete(s.dnsTunnel, oldest)
		}
	}
}

func (s *securityState) RecordIPActivity(ip string, ts time.Time, protocol string, bytesCount uint64, packetCount uint64, port uint16, domain string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.ipProfiles[ip]
	if !ok {
		p = &ipProfileState{
			IP:        ip,
			FirstSeen: ts,
			LastSeen:  ts,
			Protocols: make(map[string]struct{}),
			Domains:   make(map[string]int),
			Ports:     make(map[uint16]int),
		}
		s.ipProfiles[ip] = p
	}
	p.LastSeen = ts
	p.TotalFlows++
	p.TotalBytes += bytesCount
	p.TotalPackets += packetCount
	p.Protocols[protocol] = struct{}{}
	if domain != "" {
		p.Domains[domain]++
	}
	if port > 0 {
		p.Ports[port]++
	}
	// Evict when over cap. O(1) sampled eviction (see RecordDNSQuery): scan
	// only 8 random entries instead of all 10000. The previous full-map
	// scan ran on every flow snapshot under this global lock and was the
	// dominant cause of pump serialization / IPC ring backpressure.
	if len(s.ipProfiles) > 10000 {
		var oldest string
		var oldestTime time.Time
		sampled := 0
		for k, v := range s.ipProfiles {
			if oldest == "" || v.LastSeen.Before(oldestTime) {
				oldest = k
				oldestTime = v.LastSeen
			}
			if sampled++; sampled >= 8 {
				break
			}
		}
		if oldest != "" {
			delete(s.ipProfiles, oldest)
		}
	}
}

func (s *securityState) RecordDomainQuery(domain string, ts time.Time, clientIP string, responseIPs []string, latencyMs float64, failed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.domainProfiles[domain]
	if !ok {
		d = &domainProfileState{
			Domain:      domain,
			FirstSeen:   ts,
			LastSeen:    ts,
			ClientIPs:   make(map[string]struct{}),
			ResponseIPs: make(map[string]struct{}),
		}
		initDomainProfileState(d)
		s.domainProfiles[domain] = d
	} else {
		initDomainProfileState(d)
	}
	d.LastSeen = ts
	d.QueryCount++
	d.DNSCount++
	d.TotalLatency += latencyMs
	if failed {
		d.FailCount++
	}
	if clientIP != "" && len(d.ClientIPs) < 100 {
		d.ClientIPs[clientIP] = struct{}{}
	}
	for _, ip := range responseIPs {
		if len(d.ResponseIPs) < 100 {
			d.ResponseIPs[ip] = struct{}{}
		}
	}
	// Track per-source-IP stats
	if clientIP != "" {
		st := d.SrcIPStats[clientIP]
		if st == nil {
			st = &domainIPStats{}
			d.SrcIPStats[clientIP] = st
		}
		st.Requests++
		st.TotalLatency += latencyMs
		if failed {
			st.Failures++
		}
	}
	// Evict when over cap. O(1) sampled eviction (see RecordDNSQuery).
	if len(s.domainProfiles) > 10000 {
		var oldest string
		var oldestTime time.Time
		sampled := 0
		for k, v := range s.domainProfiles {
			if oldest == "" || v.LastSeen.Before(oldestTime) {
				oldest = k
				oldestTime = v.LastSeen
			}
			if sampled++; sampled >= 8 {
				break
			}
		}
		if oldest != "" {
			delete(s.domainProfiles, oldest)
		}
	}
}

// RecordDomainHTTPRequest records an HTTP/HTTPS request for a domain.
func (s *securityState) RecordDomainHTTPRequest(domain string, ts time.Time, clientIP string, serverIP string, serverPort uint16, statusCode int, latencyMs float64, failed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.domainProfiles[domain]
	if !ok {
		d = &domainProfileState{
			Domain:      domain,
			FirstSeen:   ts,
			LastSeen:    ts,
			ClientIPs:   make(map[string]struct{}),
			ResponseIPs: make(map[string]struct{}),
			MinuteMax:   1440,
		}
		initDomainProfileState(d)
		s.domainProfiles[domain] = d
	} else {
		initDomainProfileState(d)
	}
	d.LastSeen = ts
	d.QueryCount++
	d.TotalLatency += latencyMs
	if failed {
		d.FailCount++
	}
	// HTTP status code buckets
	switch {
	case statusCode >= 200 && statusCode < 300:
		d.HTTP2xx++
	case statusCode >= 300 && statusCode < 400:
		d.HTTP3xx++
	case statusCode >= 400 && statusCode < 500:
		d.HTTP4xx++
	case statusCode >= 500:
		d.HTTP5xx++
	}
	// DNS/HTTP/HTTPS counts
	if serverPort == 443 {
		d.HTTPSCount++
	} else {
		d.HTTPCount++
	}
	// Track IPs
	if clientIP != "" && len(d.ClientIPs) < 100 {
		d.ClientIPs[clientIP] = struct{}{}
	}
	if serverIP != "" && len(d.ResponseIPs) < 100 {
		d.ResponseIPs[serverIP] = struct{}{}
	}
	// Track request ports
	if serverPort > 0 && len(d.RequestPorts) < 50 {
		d.RequestPorts[serverPort] = struct{}{}
	}
	// Track per-source-IP stats
	if clientIP != "" {
		st := d.SrcIPStats[clientIP]
		if st == nil {
			st = &domainIPStats{}
			d.SrcIPStats[clientIP] = st
		}
		st.Requests++
		st.TotalLatency += latencyMs
		if failed {
			st.Failures++
		}
	}
	// Track per-destination-IP stats
	if serverIP != "" {
		st := d.DstIPStats[serverIP]
		if st == nil {
			st = &domainIPStats{}
			d.DstIPStats[serverIP] = st
		}
		st.Requests++
		st.TotalLatency += latencyMs
		if failed {
			st.Failures++
		}
	}
	// Track minute sample
	d.recordMinuteSample(ts, 0, 1, 0, statusCode, latencyMs)
}

// recordMinuteSample updates the per-minute time series for a domain.
// Must be called with s.mu already held.
func (d *domainProfileState) recordMinuteSample(ts time.Time, dnsCount, httpCount, httpsCount int, statusCode int, latencyMs float64) {
	minute := ts.Unix() / 60
	if d.CurMinute == 0 {
		d.CurMinute = minute
		d.CurSample = DomainMinuteSample{Minute: minute}
	}
	if minute != d.CurMinute {
		// Flush current sample
		d.flushMinuteSample()
		d.CurMinute = minute
		d.CurSample = DomainMinuteSample{Minute: minute}
	}
	d.CurSample.DNSCount += dnsCount
	d.CurSample.HTTPCount += httpCount
	d.CurSample.HTTPSCount += httpsCount
	d.CurSample.TotalCount += dnsCount + httpCount + httpsCount
	d.CurSample.LatencySum += latencyMs
	d.CurSample.LatencyCnt++
	switch {
	case statusCode >= 200 && statusCode < 300:
		d.CurSample.HTTP2xx++
	case statusCode >= 300 && statusCode < 400:
		d.CurSample.HTTP3xx++
	case statusCode >= 400 && statusCode < 500:
		d.CurSample.HTTP4xx++
	case statusCode >= 500:
		d.CurSample.HTTP5xx++
	}
}

func (d *domainProfileState) flushMinuteSample() {
	if d.CurSample.TotalCount == 0 && d.CurSample.LatencyCnt == 0 {
		return
	}
	sample := d.CurSample
	if sample.LatencyCnt > 0 {
		sample.AvgLatency = sample.LatencySum / float64(sample.LatencyCnt)
	}
	if d.MinuteSamples == nil {
		d.MinuteSamples = make([]DomainMinuteSample, d.MinuteMax)
	}
	idx := d.MinuteHead % d.MinuteMax
	d.MinuteSamples[idx] = sample
	d.MinuteHead++
}

func (s *securityState) IncrIPAlertCount(ip string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.ipProfiles[ip]; ok {
		p.AlertCount++
	}
}

// ─── Query methods ───────────────────────────────────────────────────────────

func (s *securityState) GetCertStats() CertStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	var stats CertStats
	stats.Total = len(s.certs)
	for _, c := range s.certs {
		if c.NotAfter.IsZero() {
			stats.Normal++
			continue
		}
		if c.SelfSigned {
			stats.SelfSigned++
		}
		daysLeft := c.NotAfter.Sub(now).Hours() / 24
		certDuration := c.NotAfter.Sub(c.NotBefore).Hours() / 24
		switch {
		case daysLeft < 0:
			stats.Expired++
		case daysLeft < 30:
			stats.Expiring++
		case certDuration < 90:
			stats.Temporary++
		default:
			stats.Normal++
		}
	}
	return stats
}

func (s *securityState) GetRecentCerts(limit int) []CertRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.certs)
	if limit > n {
		limit = n
	}
	result := make([]CertRecord, limit)
	for i := 0; i < limit; i++ {
		result[i] = s.certs[n-1-i]
	}
	return result
}

func (s *securityState) GetPassiveDomains(limit int) []PassiveDNSEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries := make([]PassiveDNSEntry, 0, len(s.passiveDNS))
	for _, e := range s.passiveDNS {
		entries = append(entries, *e)
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].QueryCount > entries[j].QueryCount
	})
	if limit > 0 && len(entries) > limit {
		entries = entries[:limit]
	}
	return entries
}

func (s *securityState) GetCrossBorderEntries(limit int) []CrossBorderEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.crossBorder)
	if limit <= 0 || limit > n {
		limit = n
	}
	result := make([]CrossBorderEntry, limit)
	for i := 0; i < limit; i++ {
		result[i] = s.crossBorder[n-1-i]
	}
	return result
}

func (s *securityState) GetDNSTunnelSuspects(limit int) []DNSTunnelEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries := make([]DNSTunnelEntry, 0)
	for _, st := range s.dnsTunnel {
		if st.QueryCount < 5 {
			continue
		}
		avgLen := 0.0
		if len(st.SubdomainLens) > 0 {
			total := 0
			for _, l := range st.SubdomainLens {
				total += l
			}
			avgLen = float64(total) / float64(len(st.SubdomainLens))
		}
		uniqueSubs := len(st.UniqueSubdoms)
		// Entropy-like score: high unique subdomains + long subdomain names = suspicious
		entropy := float64(uniqueSubs) * avgLen / 100.0
		if entropy > 10 {
			entropy = 10
		}
		suspicious := avgLen > 20 && uniqueSubs > 10

		entries = append(entries, DNSTunnelEntry{
			Domain:          st.Domain,
			FirstSeen:       st.FirstSeen,
			LastSeen:        st.LastSeen,
			QueryCount:      st.QueryCount,
			AvgSubdomainLen: avgLen,
			UniqueSubdoms:   uniqueSubs,
			EntropyScore:    entropy,
			Suspicious:      suspicious,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].EntropyScore > entries[j].EntropyScore
	})
	if limit > 0 && len(entries) > limit {
		entries = entries[:limit]
	}
	return entries
}

func (s *securityState) GetIPProfile(ip string) *IPProfile {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.ipProfiles[ip]
	if !ok {
		return nil
	}
	profile := &IPProfile{
		IP:           p.IP,
		FirstSeen:    p.FirstSeen,
		LastSeen:     p.LastSeen,
		TotalFlows:   p.TotalFlows,
		TotalBytes:   p.TotalBytes,
		TotalPackets: p.TotalPackets,
		AlertCount:   p.AlertCount,
	}
	for proto := range p.Protocols {
		profile.Protocols = append(profile.Protocols, proto)
	}
	// Top 10 domains
	type kv struct {
		k string
		v int
	}
	var domPairs []kv
	for k, v := range p.Domains {
		domPairs = append(domPairs, kv{k, v})
	}
	sort.Slice(domPairs, func(i, j int) bool { return domPairs[i].v > domPairs[j].v })
	for i, dp := range domPairs {
		if i >= 10 {
			break
		}
		profile.TopDomains = append(profile.TopDomains, dp.k)
	}
	// Top 10 ports
	var portPairs []struct {
		p uint16
		c int
	}
	for port, cnt := range p.Ports {
		portPairs = append(portPairs, struct {
			p uint16
			c int
		}{port, cnt})
	}
	sort.Slice(portPairs, func(i, j int) bool { return portPairs[i].c > portPairs[j].c })
	for i, pp := range portPairs {
		if i >= 10 {
			break
		}
		profile.TopPorts = append(profile.TopPorts, pp.p)
	}
	return profile
}

func (s *securityState) GetTopIPs(limit int) []IPProfile {
	s.mu.Lock()
	defer s.mu.Unlock()
	type entry struct {
		ip    string
		bytes uint64
	}
	var all []entry
	for k, v := range s.ipProfiles {
		all = append(all, entry{k, v.TotalBytes})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].bytes > all[j].bytes })
	if limit > 0 && len(all) > limit {
		all = all[:limit]
	}
	result := make([]IPProfile, 0, len(all))
	for _, a := range all {
		p := s.ipProfiles[a.ip]
		protos := make([]string, 0, len(p.Protocols))
		for proto := range p.Protocols {
			protos = append(protos, proto)
		}
		result = append(result, IPProfile{
			IP:           p.IP,
			FirstSeen:    p.FirstSeen,
			LastSeen:     p.LastSeen,
			TotalFlows:   p.TotalFlows,
			TotalBytes:   p.TotalBytes,
			TotalPackets: p.TotalPackets,
			Protocols:    protos,
			AlertCount:   p.AlertCount,
		})
	}
	return result
}

func (s *securityState) GetDomainProfile(domain string) *DomainProfile {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.domainProfiles[domain]
	if !ok {
		return nil
	}
	clientIPs := make([]string, 0, len(d.ClientIPs))
	for ip := range d.ClientIPs {
		clientIPs = append(clientIPs, ip)
	}
	responseIPs := make([]string, 0, len(d.ResponseIPs))
	for ip := range d.ResponseIPs {
		responseIPs = append(responseIPs, ip)
	}
	avgLatency := 0.0
	if d.QueryCount > 0 {
		avgLatency = d.TotalLatency / float64(d.QueryCount)
	}
	failRate := 0.0
	if d.QueryCount > 0 {
		failRate = float64(d.FailCount) / float64(d.QueryCount) * 100
	}
	return &DomainProfile{
		Domain:       d.Domain,
		FirstSeen:    d.FirstSeen,
		LastSeen:     d.LastSeen,
		QueryCount:   d.QueryCount,
		UniqueIPs:    len(d.ClientIPs),
		ResponseIPs:  responseIPs,
		ClientIPs:    clientIPs,
		AvgLatencyMs: avgLatency,
		FailureRate:  failRate,
	}
}

// ─── Domain Realtime & Analysis ──────────────────────────────────────────────

// DomainRealtimeEntry is one row in the domain realtime requests table.
type DomainRealtimeEntry struct {
	Domain      string    `json:"domain"`
	RequestIP   string    `json:"request_ip"`
	RequestPort uint16    `json:"request_port"`
	LastSeen    time.Time `json:"last_seen"`
	TotalCount  int       `json:"total_count"`
	DNSCount    int       `json:"dns_count"`
	HTTPCount   int       `json:"http_count"`
	HTTPSCount  int       `json:"https_count"`
	HTTP2xx     int       `json:"http_2xx"`
	HTTP3xx     int       `json:"http_3xx"`
	HTTP4xx     int       `json:"http_4xx"`
	HTTP5xx     int       `json:"http_5xx"`
}

// DomainIPEntry is one row in the domain analysis IP tables.
type DomainIPEntry struct {
	IP           string  `json:"ip"`
	Requests     int     `json:"requests"`
	Failures     int     `json:"failures"`
	AvgLatencyMs float64 `json:"avg_latency_ms"`
}

// DomainAnalysisResult is the response for the domain analysis API.
type DomainAnalysisResult struct {
	Domain    string           `json:"domain"`
	SrcIPs    []DomainIPEntry  `json:"src_ips"`
	DstIPs    []DomainIPEntry  `json:"dst_ips"`
	TotalSrc  int              `json:"total_src"`
	TotalDst  int              `json:"total_dst"`
}

// GetDomainRealtime returns all domain profiles as realtime entries.
func (s *securityState) GetDomainRealtime(limit int) []DomainRealtimeEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries := make([]DomainRealtimeEntry, 0, len(s.domainProfiles))
	for _, d := range s.domainProfiles {
		initDomainProfileState(d)
		// Pick the most recent client IP as request_ip
		reqIP := ""
		for ip := range d.ClientIPs {
			reqIP = ip
			break
		}
		// Pick the most common port
		var reqPort uint16
		for port := range d.RequestPorts {
			reqPort = port
			break
		}
		entries = append(entries, DomainRealtimeEntry{
			Domain:      d.Domain,
			RequestIP:   reqIP,
			RequestPort: reqPort,
			LastSeen:    d.LastSeen,
			TotalCount:  d.QueryCount,
			DNSCount:    d.DNSCount,
			HTTPCount:   d.HTTPCount,
			HTTPSCount:  d.HTTPSCount,
			HTTP2xx:     d.HTTP2xx,
			HTTP3xx:     d.HTTP3xx,
			HTTP4xx:     d.HTTP4xx,
			HTTP5xx:     d.HTTP5xx,
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].TotalCount > entries[j].TotalCount
	})
	if limit > 0 && len(entries) > limit {
		entries = entries[:limit]
	}
	return entries
}

// GetDomainAnalysis returns per-IP stats for a specific domain.
func (s *securityState) GetDomainAnalysis(domain string) *DomainAnalysisResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.domainProfiles[domain]
	if !ok {
		return nil
	}
	initDomainProfileState(d)

	srcIPs := make([]DomainIPEntry, 0, len(d.SrcIPStats))
	for ip, st := range d.SrcIPStats {
		avgLat := 0.0
		if st.Requests > 0 {
			avgLat = st.TotalLatency / float64(st.Requests)
		}
		srcIPs = append(srcIPs, DomainIPEntry{
			IP:           ip,
			Requests:     st.Requests,
			Failures:     st.Failures,
			AvgLatencyMs: avgLat,
		})
	}
	sort.Slice(srcIPs, func(i, j int) bool { return srcIPs[i].Requests > srcIPs[j].Requests })

	dstIPs := make([]DomainIPEntry, 0, len(d.DstIPStats))
	for ip, st := range d.DstIPStats {
		avgLat := 0.0
		if st.Requests > 0 {
			avgLat = st.TotalLatency / float64(st.Requests)
		}
		dstIPs = append(dstIPs, DomainIPEntry{
			IP:           ip,
			Requests:     st.Requests,
			Failures:     st.Failures,
			AvgLatencyMs: avgLat,
		})
	}
	sort.Slice(dstIPs, func(i, j int) bool { return dstIPs[i].Requests > dstIPs[j].Requests })

	return &DomainAnalysisResult{
		Domain:   domain,
		SrcIPs:   srcIPs,
		DstIPs:   dstIPs,
		TotalSrc: len(srcIPs),
		TotalDst: len(dstIPs),
	}
}

// ─── Domain History & Overview ───────────────────────────────────────────────

// DomainHistoryEntry is one row in the domain history table.
// It's the same structure as DomainRealtimeEntry but represents historical data.
type DomainHistoryEntry = DomainRealtimeEntry

// DomainOverviewResult is the response for the domain overview charts API.
type DomainOverviewResult struct {
	Domain     string              `json:"domain"`
	TopSrcIPs  []DomainIPEntry     `json:"top_src_ips"`   // 访问最多用户
	TopDstIPs  []DomainIPEntry     `json:"top_dst_ips"`   // 最多访问服务器
	SlowSrcIPs []DomainIPEntry     `json:"slow_src_ips"`  // 最慢访问用户
	SlowDstIPs []DomainIPEntry     `json:"slow_dst_ips"`  // 最慢访问服务器
	ConnDist   []DomainConnDistItem `json:"conn_dist"`    // 连接分布图
	Trend      []DomainMinuteSample `json:"trend"`        // 连接趋势图
	Latency    []DomainLatencySample `json:"latency"`     // 时延趋势图
	TotalDNS   int                 `json:"total_dns"`
	TotalHTTP  int                 `json:"total_http"`
	TotalHTTPS int                 `json:"total_https"`
	Total2xx   int                 `json:"total_2xx"`
	Total3xx   int                 `json:"total_3xx"`
	Total4xx   int                 `json:"total_4xx"`
	Total5xx   int                 `json:"total_5xx"`
}

// DomainConnDistItem is one slice of the connection distribution pie chart.
type DomainConnDistItem struct {
	Name  string `json:"name"`
	Value int    `json:"value"`
}

// DomainLatencySample is a per-minute latency sample for the latency trend chart.
type DomainLatencySample struct {
	Minute     int64   `json:"minute"`
	DNSLatency float64 `json:"dns_latency"`
	HTTPLatency float64 `json:"http_latency"`
}

// GetDomainHistory returns domain profiles as history entries (same as realtime for in-memory).
func (s *securityState) GetDomainHistory(limit int) []DomainHistoryEntry {
	return s.GetDomainRealtime(limit)
}

// GetDomainOverview returns chart data for the domain overview modal.
func (s *securityState) GetDomainOverview(domain string) *DomainOverviewResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.domainProfiles[domain]
	if !ok {
		return nil
	}
	initDomainProfileState(d)

	// Top src IPs by requests (访问最多用户)
	topSrc := make([]DomainIPEntry, 0, len(d.SrcIPStats))
	for ip, st := range d.SrcIPStats {
		avgLat := 0.0
		if st.Requests > 0 {
			avgLat = st.TotalLatency / float64(st.Requests)
		}
		topSrc = append(topSrc, DomainIPEntry{IP: ip, Requests: st.Requests, Failures: st.Failures, AvgLatencyMs: avgLat})
	}
	sort.Slice(topSrc, func(i, j int) bool { return topSrc[i].Requests > topSrc[j].Requests })
	if len(topSrc) > 10 {
		topSrc = topSrc[:10]
	}

	// Top dst IPs by requests (最多访问服务器)
	topDst := make([]DomainIPEntry, 0, len(d.DstIPStats))
	for ip, st := range d.DstIPStats {
		avgLat := 0.0
		if st.Requests > 0 {
			avgLat = st.TotalLatency / float64(st.Requests)
		}
		topDst = append(topDst, DomainIPEntry{IP: ip, Requests: st.Requests, Failures: st.Failures, AvgLatencyMs: avgLat})
	}
	sort.Slice(topDst, func(i, j int) bool { return topDst[i].Requests > topDst[j].Requests })
	if len(topDst) > 10 {
		topDst = topDst[:10]
	}

	// Slowest src IPs by avg latency (最慢访问用户)
	slowSrc := make([]DomainIPEntry, len(topSrc))
	copy(slowSrc, topSrc)
	sort.Slice(slowSrc, func(i, j int) bool { return slowSrc[i].AvgLatencyMs > slowSrc[j].AvgLatencyMs })

	// Slowest dst IPs by avg latency (最慢访问服务器)
	slowDst := make([]DomainIPEntry, len(topDst))
	copy(slowDst, topDst)
	sort.Slice(slowDst, func(i, j int) bool { return slowDst[i].AvgLatencyMs > slowDst[j].AvgLatencyMs })

	// Connection distribution (连接分布图)
	connDist := []DomainConnDistItem{
		{Name: "dns", Value: d.DNSCount},
		{Name: "https", Value: d.HTTPSCount},
		{Name: "http20x", Value: d.HTTP2xx},
		{Name: "http30x", Value: d.HTTP3xx},
		{Name: "http40x", Value: d.HTTP4xx},
		{Name: "http50x", Value: d.HTTP5xx},
	}

	// Time series (连接趋势图)
	d.flushMinuteSample()
	samples := make([]DomainMinuteSample, 0)
	if d.MinuteSamples != nil && d.MinuteHead > 0 {
		count := d.MinuteHead
		if count > d.MinuteMax {
			count = d.MinuteMax
		}
		start := d.MinuteHead - count
		for i := 0; i < count; i++ {
			idx := (start + i) % d.MinuteMax
			samples = append(samples, d.MinuteSamples[idx])
		}
	}

	// Latency trend (时延趋势图)
	latencySamples := make([]DomainLatencySample, len(samples))
	for i, s := range samples {
		latencySamples[i] = DomainLatencySample{
			Minute:      s.Minute,
			DNSLatency:  0, // DNS latency tracked separately in DNS transactions
			HTTPLatency: s.AvgLatency,
		}
	}

	return &DomainOverviewResult{
		Domain:     domain,
		TopSrcIPs:  topSrc,
		TopDstIPs:  topDst,
		SlowSrcIPs: slowSrc,
		SlowDstIPs: slowDst,
		ConnDist:   connDist,
		Trend:      samples,
		Latency:    latencySamples,
		TotalDNS:   d.DNSCount,
		TotalHTTP:  d.HTTPCount,
		TotalHTTPS: d.HTTPSCount,
		Total2xx:   d.HTTP2xx,
		Total3xx:   d.HTTP3xx,
		Total4xx:   d.HTTP4xx,
		Total5xx:   d.HTTP5xx,
	}
}

// ─── Domain Trend (global time series) ─────────────────────────────────────

// DomainTrendPoint is a per-minute aggregate across all domains.
type DomainTrendPoint struct {
	Minute       int64 `json:"minute"`
	ActiveDomain int   `json:"active_domain"` // number of domains active in this minute
	DNSCount     int   `json:"dns_count"`
	HTTPCount    int   `json:"http_count"`
	HTTPSCount   int   `json:"https_count"`
	HTTP2xx      int   `json:"http_2xx"`
	HTTP3xx      int   `json:"http_3xx"`
	HTTP4xx      int   `json:"http_4xx"`
	HTTP5xx      int   `json:"http_5xx"`
	TotalCount   int   `json:"total_count"`
}

// DomainTrendResult is the response for the domain trend API.
type DomainTrendResult struct {
	Points []DomainTrendPoint `json:"points"`
}

// GetDomainTrend aggregates all domain minute samples into a global time series.
func (s *securityState) GetDomainTrend() *DomainTrendResult {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Collect all minute samples from all domain profiles.
	// minute → (active domains set, aggregated counts)
	type minuteAgg struct {
		activeDomains map[string]struct{}
		dnsCount      int
		httpCount     int
		httpsCount    int
		http2xx       int
		http3xx       int
		http4xx       int
		http5xx       int
		totalCount    int
	}
	aggMap := make(map[int64]*minuteAgg)

	for _, d := range s.domainProfiles {
		initDomainProfileState(d)
		d.flushMinuteSample()
		if d.MinuteSamples == nil || d.MinuteHead == 0 {
			continue
		}
		count := d.MinuteHead
		if count > d.MinuteMax {
			count = d.MinuteMax
		}
		start := d.MinuteHead - count
		for i := 0; i < count; i++ {
			idx := (start + i) % d.MinuteMax
			sample := d.MinuteSamples[idx]
			m, ok := aggMap[sample.Minute]
			if !ok {
				m = &minuteAgg{activeDomains: make(map[string]struct{})}
				aggMap[sample.Minute] = m
			}
			m.activeDomains[d.Domain] = struct{}{}
			m.dnsCount += sample.DNSCount
			m.httpCount += sample.HTTPCount
			m.httpsCount += sample.HTTPSCount
			m.http2xx += sample.HTTP2xx
			m.http3xx += sample.HTTP3xx
			m.http4xx += sample.HTTP4xx
			m.http5xx += sample.HTTP5xx
			m.totalCount += sample.TotalCount
		}
	}

	// Sort by minute ascending.
	minutes := make([]int64, 0, len(aggMap))
	for m := range aggMap {
		minutes = append(minutes, m)
	}
	sort.Slice(minutes, func(i, j int) bool { return minutes[i] < minutes[j] })

	points := make([]DomainTrendPoint, 0, len(minutes))
	for _, m := range minutes {
		agg := aggMap[m]
		points = append(points, DomainTrendPoint{
			Minute:       m,
			ActiveDomain: len(agg.activeDomains),
			DNSCount:     agg.dnsCount,
			HTTPCount:    agg.httpCount,
			HTTPSCount:   agg.httpsCount,
			HTTP2xx:      agg.http2xx,
			HTTP3xx:      agg.http3xx,
			HTTP4xx:      agg.http4xx,
			HTTP5xx:      agg.http5xx,
			TotalCount:   agg.totalCount,
		})
	}

	return &DomainTrendResult{Points: points}
}

// ─── Domain Delta (two-period comparison) ────────────────────────────────────

// DomainDeltaEntry is one row in the domain delta comparison table.
type DomainDeltaEntry struct {
	Domain      string `json:"domain"`
	RequestIP   string `json:"request_ip"`
	RequestPort uint16 `json:"request_port"`
	// Period 1 stats
	Total1   int `json:"total_1"`
	DNS1     int `json:"dns_1"`
	HTTP1    int `json:"http_1"`
	HTTPS1   int `json:"https_1"`
	HTTP2xx1 int `json:"http_2xx_1"`
	HTTP3xx1 int `json:"http_3xx_1"`
	HTTP4xx1 int `json:"http_4xx_1"`
	HTTP5xx1 int `json:"http_5xx_1"`
	// Period 2 stats
	Total2   int `json:"total_2"`
	DNS2     int `json:"dns_2"`
	HTTP2    int `json:"http_2"`
	HTTPS2   int `json:"https_2"`
	HTTP2xx2 int `json:"http_2xx_2"`
	HTTP3xx2 int `json:"http_3xx_2"`
	HTTP4xx2 int `json:"http_4xx_2"`
	HTTP5xx2 int `json:"http_5xx_2"`
}

// DomainDeltaIPEntry is one row in the delta analysis IP tables.
type DomainDeltaIPEntry struct {
	IP           string  `json:"ip"`
	Requests     int     `json:"requests"`
	Failures     int     `json:"failures"`
	AvgLatencyMs float64 `json:"avg_latency_ms"`
	MaxRequests  int     `json:"max_requests"` // for progress bar scaling
}

// DomainDeltaAnalysisResult is the response for the domain delta analysis API.
type DomainDeltaAnalysisResult struct {
	Domain   string                 `json:"domain"`
	SrcIPs   []DomainDeltaIPEntry   `json:"src_ips"`
	DstIPs   []DomainDeltaIPEntry   `json:"dst_ips"`
	TotalSrc int                    `json:"total_src"`
	TotalDst int                    `json:"total_dst"`
}

// GetDomainDelta returns domain entries with two-period comparison stats.
// It aggregates minute samples within each time range.
func (s *securityState) GetDomainDelta(start1, end1, start2, end2 int64, limit int) []DomainDeltaEntry {
	s.mu.Lock()
	defer s.mu.Unlock()

	entries := make([]DomainDeltaEntry, 0, len(s.domainProfiles))
	for _, d := range s.domainProfiles {
		initDomainProfileState(d)
		d.flushMinuteSample()

		// Aggregate period 1
		var p1 DomainDeltaEntry
		if d.MinuteSamples != nil && d.MinuteHead > 0 {
			count := d.MinuteHead
			if count > d.MinuteMax {
				count = d.MinuteMax
			}
			start := d.MinuteHead - count
			for i := 0; i < count; i++ {
				idx := (start + i) % d.MinuteMax
				sample := d.MinuteSamples[idx]
				minute := sample.Minute * 60
				if minute >= start1 && minute < end1 {
					p1.Total1 += sample.TotalCount
					p1.DNS1 += sample.DNSCount
					p1.HTTP1 += sample.HTTPCount
					p1.HTTPS1 += sample.HTTPSCount
					p1.HTTP2xx1 += sample.HTTP2xx
					p1.HTTP3xx1 += sample.HTTP3xx
					p1.HTTP4xx1 += sample.HTTP4xx
					p1.HTTP5xx1 += sample.HTTP5xx
				}
				if minute >= start2 && minute < end2 {
					p1.Total2 += sample.TotalCount
					p1.DNS2 += sample.DNSCount
					p1.HTTP2 += sample.HTTPCount
					p1.HTTPS2 += sample.HTTPSCount
					p1.HTTP2xx2 += sample.HTTP2xx
					p1.HTTP3xx2 += sample.HTTP3xx
					p1.HTTP4xx2 += sample.HTTP4xx
					p1.HTTP5xx2 += sample.HTTP5xx
				}
			}
		}

		// Skip if no data in either period
		if p1.Total1 == 0 && p1.Total2 == 0 {
			continue
		}

		// Pick representative IP and port
		reqIP := ""
		for ip := range d.ClientIPs {
			reqIP = ip
			break
		}
		var reqPort uint16
		for port := range d.RequestPorts {
			reqPort = port
			break
		}

		entries = append(entries, DomainDeltaEntry{
			Domain:      d.Domain,
			RequestIP:   reqIP,
			RequestPort: reqPort,
			Total1:      p1.Total1,
			DNS1:        p1.DNS1,
			HTTP1:       p1.HTTP1,
			HTTPS1:      p1.HTTPS1,
			HTTP2xx1:    p1.HTTP2xx1,
			HTTP3xx1:    p1.HTTP3xx1,
			HTTP4xx1:    p1.HTTP4xx1,
			HTTP5xx1:    p1.HTTP5xx1,
			Total2:      p1.Total2,
			DNS2:        p1.DNS2,
			HTTP2:       p1.HTTP2,
			HTTPS2:      p1.HTTPS2,
			HTTP2xx2:    p1.HTTP2xx2,
			HTTP3xx2:    p1.HTTP3xx2,
			HTTP4xx2:    p1.HTTP4xx2,
			HTTP5xx2:    p1.HTTP5xx2,
		})
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Total1+entries[i].Total2 > entries[j].Total1+entries[j].Total2
	})
	if limit > 0 && len(entries) > limit {
		entries = entries[:limit]
	}
	return entries
}

// GetDomainDeltaAnalysis returns per-IP stats for a domain within two time periods.
func (s *securityState) GetDomainDeltaAnalysis(domain string, start1, end1, start2, end2 int64) *DomainDeltaAnalysisResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.domainProfiles[domain]
	if !ok {
		return nil
	}
	initDomainProfileState(d)

	// Build src IPs (aggregate across both periods)
	srcMap := make(map[string]*domainIPStats)
	for ip, st := range d.SrcIPStats {
		srcMap[ip] = st
	}

	srcIPs := make([]DomainDeltaIPEntry, 0, len(srcMap))
	var maxSrcReq int
	for ip, st := range srcMap {
		avgLat := 0.0
		if st.Requests > 0 {
			avgLat = st.TotalLatency / float64(st.Requests)
		}
		entry := DomainDeltaIPEntry{
			IP:           ip,
			Requests:     st.Requests,
			Failures:     st.Failures,
			AvgLatencyMs: avgLat,
		}
		srcIPs = append(srcIPs, entry)
		if st.Requests > maxSrcReq {
			maxSrcReq = st.Requests
		}
	}
	sort.Slice(srcIPs, func(i, j int) bool { return srcIPs[i].Requests > srcIPs[j].Requests })
	for i := range srcIPs {
		srcIPs[i].MaxRequests = maxSrcReq
	}

	// Build dst IPs
	dstMap := make(map[string]*domainIPStats)
	for ip, st := range d.DstIPStats {
		dstMap[ip] = st
	}

	dstIPs := make([]DomainDeltaIPEntry, 0, len(dstMap))
	var maxDstReq int
	for ip, st := range dstMap {
		avgLat := 0.0
		if st.Requests > 0 {
			avgLat = st.TotalLatency / float64(st.Requests)
		}
		entry := DomainDeltaIPEntry{
			IP:           ip,
			Requests:     st.Requests,
			Failures:     st.Failures,
			AvgLatencyMs: avgLat,
		}
		dstIPs = append(dstIPs, entry)
		if st.Requests > maxDstReq {
			maxDstReq = st.Requests
		}
	}
	sort.Slice(dstIPs, func(i, j int) bool { return dstIPs[i].Requests > dstIPs[j].Requests })
	for i := range dstIPs {
		dstIPs[i].MaxRequests = maxDstReq
	}

	return &DomainDeltaAnalysisResult{
		Domain:   domain,
		SrcIPs:   srcIPs,
		DstIPs:   dstIPs,
		TotalSrc: len(srcIPs),
		TotalDst: len(dstIPs),
	}
}

func (s *securityState) GetTopDomains(limit int) []DomainProfile {
	s.mu.Lock()
	defer s.mu.Unlock()
	type entry struct {
		domain string
		count  int
	}
	var all []entry
	for k, v := range s.domainProfiles {
		all = append(all, entry{k, v.QueryCount})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].count > all[j].count })
	if limit > 0 && len(all) > limit {
		all = all[:limit]
	}
	result := make([]DomainProfile, 0, len(all))
	for _, a := range all {
		d := s.domainProfiles[a.domain]
		avgLatency := 0.0
		if d.QueryCount > 0 {
			avgLatency = d.TotalLatency / float64(d.QueryCount)
		}
		failRate := 0.0
		if d.QueryCount > 0 {
			failRate = float64(d.FailCount) / float64(d.QueryCount) * 100
		}
		result = append(result, DomainProfile{
			Domain:       d.Domain,
			FirstSeen:    d.FirstSeen,
			LastSeen:     d.LastSeen,
			QueryCount:   d.QueryCount,
			UniqueIPs:    len(d.ClientIPs),
			AvgLatencyMs: avgLatency,
			FailureRate:  failRate,
		})
	}
	return result
}
