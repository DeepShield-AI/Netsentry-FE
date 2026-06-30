package feature

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"
)

// ── Host Profile ────────────────────────────────────────────────────────────

// HostProfile is the per-internal-IP behavioural summary emitted each window.
// Uploaded as table "host_profiles" — the foundation for server-side baseline.
type HostProfile struct {
	WindowStart   time.Time `json:"window_start"`
	WindowEnd     time.Time `json:"window_end"`
	ClientIP      string    `json:"client_ip"`
	UniqueDomains int       `json:"unique_domains"`
	UniqueDstIPs  int       `json:"unique_dst_ips"`
	UniqueSNIs    int       `json:"unique_snis"`
	BytesUp       uint64    `json:"bytes_up"`
	BytesDown     uint64    `json:"bytes_down"`
	FlowCount     uint32    `json:"flow_count"`
	DNSQueries    uint32    `json:"dns_queries"`
	HTTPRequests  uint32    `json:"http_requests"`
	TLSSessions   uint32    `json:"tls_sessions"`
	AlertCount    uint32    `json:"alert_count"`
	MaxDGAScore   float64   `json:"max_dga_score"`
	SuspPathHits  uint32    `json:"susp_path_hits"`
	NonStdPorts   uint32    `json:"non_std_ports"`
	TopProto      string    `json:"top_proto,omitempty"`
}

// hostAccum accumulates metrics for a single host IP.
type hostAccum struct {
	domains    map[string]struct{}
	dstIPs     map[string]struct{}
	snis       map[string]struct{}
	bytesUp    uint64
	bytesDown  uint64
	flowCount  uint32
	dnsQueries uint32
	httpReqs   uint32
	tlsSess    uint32
	alertCount uint32
	maxDGA     float64
	suspPaths  uint32
	nonStdPort uint32
	protos     map[string]int
}

func newHostAccum() *hostAccum {
	return &hostAccum{
		domains: make(map[string]struct{}),
		dstIPs:  make(map[string]struct{}),
		snis:    make(map[string]struct{}),
		protos:  make(map[string]int),
	}
}

// ── Domain Profile ──────────────────────────────────────────────────────────

// DomainProfile is the per-domain behavioural summary emitted each window.
// Uploaded as table "domain_profiles".
type DomainProfile struct {
	WindowStart  time.Time `json:"window_start"`
	WindowEnd    time.Time `json:"window_end"`
	Domain       string    `json:"domain"`
	TLD          string    `json:"tld,omitempty"`
	SecondLD     string    `json:"second_ld,omitempty"`
	ClientCount  int       `json:"client_count"`
	QueryCount   uint32    `json:"query_count"`
	UniqueIPs    int       `json:"unique_resolved_ips"`
	AvgDGAScore  float64   `json:"avg_dga_score"`
	MaxDGAScore  float64   `json:"max_dga_score"`
	HasHTTP      bool      `json:"has_http"`
	HasTLS       bool      `json:"has_tls"`
	SuspPathHits uint32    `json:"susp_path_hits"`
}

// domainAccum accumulates metrics for a single domain.
type domainAccum struct {
	tld         string
	sld         string
	clients     map[string]struct{}
	resolvedIPs map[string]struct{}
	queryCount  uint32
	dgaSum      float64
	dgaCount    int
	maxDGA      float64
	hasHTTP     bool
	hasTLS      bool
	suspPaths   uint32
}

func newDomainAccum() *domainAccum {
	return &domainAccum{
		clients:     make(map[string]struct{}),
		resolvedIPs: make(map[string]struct{}),
	}
}

// ── Profile Aggregator ──────────────────────────────────────────────────────

// PushFunc is the callback used by ProfileAggregator to emit profile rows.
type PushFunc func(table string, row map[string]any)

// ProfileAggregator collects per-host and per-domain metrics and flushes
// them as profile rows on a periodic window.
type ProfileAggregator struct {
	mu          sync.Mutex
	window      time.Duration
	windowStart time.Time
	hosts       map[string]*hostAccum
	domains     map[string]*domainAccum
	pushFn      PushFunc
}

// NewProfileAggregator creates a profile aggregator with the given window.
func NewProfileAggregator(window time.Duration, pushFn PushFunc) *ProfileAggregator {
	if window <= 0 {
		window = 5 * time.Minute
	}
	return &ProfileAggregator{
		window:      window,
		windowStart: time.Now().Truncate(window),
		hosts:       make(map[string]*hostAccum),
		domains:     make(map[string]*domainAccum),
		pushFn:      pushFn,
	}
}

// AddDNS ingests a DNS feature into the profile aggregator.
func (a *ProfileAggregator) AddDNS(f *DNSFeature) {
	if f == nil || f.ClientIP == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	// Host profile
	h := a.getHost(f.ClientIP)
	h.dnsQueries++
	if f.Domain != "" {
		h.domains[f.Domain] = struct{}{}
	}
	if f.ServerIP != "" {
		h.dstIPs[f.ServerIP] = struct{}{}
	}
	if f.DGAScore > h.maxDGA {
		h.maxDGA = f.DGAScore
	}
	for _, ip := range f.ResponseIPs {
		h.dstIPs[ip] = struct{}{}
	}

	// Domain profile
	if f.Domain != "" {
		d := a.getDomain(f.Domain)
		d.tld = f.TLD
		d.sld = f.SecondLD
		d.clients[f.ClientIP] = struct{}{}
		d.queryCount++
		d.dgaSum += f.DGAScore
		d.dgaCount++
		if f.DGAScore > d.maxDGA {
			d.maxDGA = f.DGAScore
		}
		for _, ip := range f.ResponseIPs {
			d.resolvedIPs[ip] = struct{}{}
		}
	}
}

// AddTLS ingests a TLS feature into the profile aggregator.
func (a *ProfileAggregator) AddTLS(f *TLSFeature) {
	if f == nil || f.ClientIP == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	h := a.getHost(f.ClientIP)
	h.tlsSess++
	if f.SNI != "" {
		h.snis[f.SNI] = struct{}{}
		h.domains[f.SNI] = struct{}{}
	}
	if f.ServerIP != "" {
		h.dstIPs[f.ServerIP] = struct{}{}
	}
	if f.NonStdPort {
		h.nonStdPort++
	}

	// Domain profile
	if f.SNI != "" {
		d := a.getDomain(f.SNI)
		d.tld = f.TLD
		d.sld = f.SecondLD
		d.clients[f.ClientIP] = struct{}{}
		d.hasTLS = true
	}
}

// AddHTTP ingests an HTTP feature into the profile aggregator.
func (a *ProfileAggregator) AddHTTP(f *HTTPFeature) {
	if f == nil || f.ClientIP == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	h := a.getHost(f.ClientIP)
	h.httpReqs++
	if f.Host != "" {
		h.domains[f.Host] = struct{}{}
	}
	if f.ServerIP != "" {
		h.dstIPs[f.ServerIP] = struct{}{}
	}
	if f.IsSuspPath {
		h.suspPaths++
	}
	if f.NonStdPort {
		h.nonStdPort++
	}

	// Domain profile
	if f.Host != "" {
		d := a.getDomain(f.Host)
		d.tld = f.TLD
		d.sld = f.SecondLD
		d.clients[f.ClientIP] = struct{}{}
		d.hasHTTP = true
		if f.IsSuspPath {
			d.suspPaths++
		}
	}
}

// AddFlow ingests flow-level byte/packet counts into the host profile.
func (a *ProfileAggregator) AddFlow(clientIP, dstIP, proto string, bytesUp, bytesDown uint64) {
	if clientIP == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()

	h := a.getHost(clientIP)
	h.flowCount++
	h.bytesUp += bytesUp
	h.bytesDown += bytesDown
	if dstIP != "" {
		h.dstIPs[dstIP] = struct{}{}
	}
	if proto != "" {
		h.protos[proto]++
	}
}

// AddAlert increments the alert counter for the host.
func (a *ProfileAggregator) AddAlert(clientIP string) {
	if clientIP == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.getHost(clientIP).alertCount++
}

func (a *ProfileAggregator) getHost(ip string) *hostAccum {
	h, ok := a.hosts[ip]
	if !ok {
		h = newHostAccum()
		a.hosts[ip] = h
	}
	return h
}

func (a *ProfileAggregator) getDomain(domain string) *domainAccum {
	d, ok := a.domains[domain]
	if !ok {
		d = newDomainAccum()
		a.domains[domain] = d
	}
	return d
}

// Run starts the periodic flush loop.
func (a *ProfileAggregator) Run(ctx context.Context) {
	ticker := time.NewTicker(a.window)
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

// Flush emits all accumulated profiles and resets.
func (a *ProfileAggregator) Flush() {
	a.mu.Lock()
	hosts := a.hosts
	domains := a.domains
	wStart := a.windowStart
	a.hosts = make(map[string]*hostAccum)
	a.domains = make(map[string]*domainAccum)
	a.windowStart = time.Now().Truncate(a.window)
	a.mu.Unlock()

	if len(hosts) == 0 && len(domains) == 0 {
		return
	}

	wEnd := wStart.Add(a.window)

	// Emit host profiles
	for ip, h := range hosts {
		topProto := ""
		maxCount := 0
		for proto, count := range h.protos {
			if count > maxCount {
				topProto = proto
				maxCount = count
			}
		}

		profile := HostProfile{
			WindowStart:   wStart,
			WindowEnd:     wEnd,
			ClientIP:      ip,
			UniqueDomains: len(h.domains),
			UniqueDstIPs:  len(h.dstIPs),
			UniqueSNIs:    len(h.snis),
			BytesUp:       h.bytesUp,
			BytesDown:     h.bytesDown,
			FlowCount:     h.flowCount,
			DNSQueries:    h.dnsQueries,
			HTTPRequests:  h.httpReqs,
			TLSSessions:   h.tlsSess,
			AlertCount:    h.alertCount,
			MaxDGAScore:   h.maxDGA,
			SuspPathHits:  h.suspPaths,
			NonStdPorts:   h.nonStdPort,
			TopProto:      topProto,
		}
		a.pushFn("host_profiles", marshalStruct(profile))
	}

	// Emit domain profiles
	for domain, d := range domains {
		avgDGA := 0.0
		if d.dgaCount > 0 {
			avgDGA = d.dgaSum / float64(d.dgaCount)
		}
		profile := DomainProfile{
			WindowStart:  wStart,
			WindowEnd:    wEnd,
			Domain:       domain,
			TLD:          d.tld,
			SecondLD:     d.sld,
			ClientCount:  len(d.clients),
			QueryCount:   d.queryCount,
			UniqueIPs:    len(d.resolvedIPs),
			AvgDGAScore:  avgDGA,
			MaxDGAScore:  d.maxDGA,
			HasHTTP:      d.hasHTTP,
			HasTLS:       d.hasTLS,
			SuspPathHits: d.suspPaths,
		}
		a.pushFn("domain_profiles", marshalStruct(profile))
	}

	slog.Info("uplink: profile aggregator flushed",
		"hosts", len(hosts),
		"domains", len(domains),
		"window_start", wStart.Format(time.RFC3339))
}

// Stats returns the current aggregation state.
func (a *ProfileAggregator) Stats() (hostCount, domainCount int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.hosts), len(a.domains)
}

// marshalStruct converts a struct to map[string]any using JSON round-trip.
func marshalStruct(v any) map[string]any {
	// Use encoding/json for simplicity — these are small structs, not hot path.
	data, err := jsonMarshal(v)
	if err != nil {
		return nil
	}
	var m map[string]any
	if err := jsonUnmarshal(data, &m); err != nil {
		return nil
	}
	return m
}

func jsonMarshal(v any) ([]byte, error)      { return json.Marshal(v) }
func jsonUnmarshal(data []byte, v any) error { return json.Unmarshal(data, v) }
