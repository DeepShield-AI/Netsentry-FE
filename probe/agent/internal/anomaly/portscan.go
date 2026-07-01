// portscan.go: sliding-window port/host scan detector.
//
// Heuristic: within a short window, a single source IP contacting an
// unusually large number of distinct (dst_ip, dst_port) pairs is the
// classic signature of a port scan or host sweep. This is intentionally
// simple (no ML, no learned baseline) — a bounded, explainable rule that
// a campus security analyst can reason about and tune via two numbers.
package anomaly

import (
	"sync"
	"time"
)

// PortScanConfig controls detection sensitivity.
type PortScanConfig struct {
	// Window is the sliding time window over which distinct-target count
	// is measured.
	Window time.Duration
	// Threshold is the number of distinct (dst_ip,dst_port) pairs within
	// Window that triggers a detection.
	Threshold int
	// MaxTrackedSources bounds memory: oldest-touched source IP is
	// evicted once this cap is exceeded.
	MaxTrackedSources int
}

// DefaultPortScanConfig: 60s window, 20 distinct targets → scan.
func DefaultPortScanConfig() PortScanConfig {
	return PortScanConfig{Window: 60 * time.Second, Threshold: 20, MaxTrackedSources: 16384}
}

type scanTarget struct {
	key string // dstIP + ":" + dstPort
	ts  time.Time
}

type srcState struct {
	targets  map[string]time.Time // target key → last-seen ts
	order    []scanTarget         // insertion order for pruning
	lastSeen time.Time
	// alerted suppresses re-firing every packet once threshold is
	// crossed; cleared when the source falls back under threshold.
	alerted bool
}

// PortScanDetector tracks per-source-IP distinct-target counts within a
// sliding window. Not concurrency-safe by construction (dispatcher is
// single-threaded on the hot path); the mutex is defense-in-depth.
type PortScanDetector struct {
	mu   sync.Mutex
	cfg  PortScanConfig
	srcs map[string]*srcState
	// srcOrder tracks insertion order of source IPs for cap eviction.
	srcOrder []string
}

// NewPortScanDetector creates a detector with the given config. Zero
// Window/Threshold falls back to DefaultPortScanConfig.
func NewPortScanDetector(cfg PortScanConfig) *PortScanDetector {
	if cfg.Window <= 0 || cfg.Threshold <= 0 {
		cfg = DefaultPortScanConfig()
	}
	if cfg.MaxTrackedSources <= 0 {
		cfg.MaxTrackedSources = 16384
	}
	return &PortScanDetector{cfg: cfg, srcs: make(map[string]*srcState, 256)}
}

// Observe records one (srcIP → dstIP:dstPort) connection attempt at ts.
// Returns (triggered=true, distinctCount) the first time this source
// crosses the threshold within the window; returns false on subsequent
// calls for the same source until it falls back under threshold (so
// callers get one alert per scan burst, not one per packet).
func (d *PortScanDetector) Observe(srcIP, dstIP string, dstPort uint16, ts time.Time) (triggered bool, distinctCount int) {
	if srcIP == "" {
		return false, 0
	}
	key := dstIP + ":" + portStr(dstPort)

	d.mu.Lock()
	defer d.mu.Unlock()

	s, ok := d.srcs[srcIP]
	if !ok {
		if len(d.srcOrder) >= d.cfg.MaxTrackedSources {
			victim := d.srcOrder[0]
			d.srcOrder = d.srcOrder[1:]
			delete(d.srcs, victim)
		}
		s = &srcState{targets: make(map[string]time.Time, 8)}
		d.srcs[srcIP] = s
		d.srcOrder = append(d.srcOrder, srcIP)
	}
	s.lastSeen = ts
	if _, seen := s.targets[key]; !seen {
		s.order = append(s.order, scanTarget{key: key, ts: ts})
	}
	s.targets[key] = ts

	// Prune targets outside the window.
	cutoff := ts.Add(-d.cfg.Window)
	i := 0
	for i < len(s.order) && s.order[i].ts.Before(cutoff) {
		delete(s.targets, s.order[i].key)
		i++
	}
	if i > 0 {
		s.order = s.order[i:]
	}

	count := len(s.targets)
	if count >= d.cfg.Threshold {
		if s.alerted {
			return false, count
		}
		s.alerted = true
		return true, count
	}
	s.alerted = false
	return false, count
}

// Sweep drops source-IP state idle longer than 2×Window, bounding memory
// for sources that stop sending entirely (no more Observe calls to prune
// them naturally).
func (d *PortScanDetector) Sweep(now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	cutoff := now.Add(-2 * d.cfg.Window)
	for ip, s := range d.srcs {
		if s.lastSeen.Before(cutoff) {
			delete(d.srcs, ip)
		}
	}
}

func portStr(p uint16) string {
	// Cheap manual itoa to avoid strconv import for a 5-digit number in
	// the hot path — negligible, but keeps this file dependency-free.
	if p == 0 {
		return "0"
	}
	var buf [5]byte
	i := len(buf)
	for p > 0 {
		i--
		buf[i] = byte('0' + p%10)
		p /= 10
	}
	return string(buf[i:])
}
