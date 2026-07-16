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

type domainProfileState struct {
	Domain       string
	FirstSeen    time.Time
	LastSeen     time.Time
	QueryCount   int
	ClientIPs    map[string]struct{}
	ResponseIPs  map[string]struct{}
	TotalLatency float64
	FailCount    int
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
		s.domainProfiles[domain] = d
	}
	d.LastSeen = ts
	d.QueryCount++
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
