// Package vpndetect implements multi-signal VPN/proxy/anonymizer detection.
//
// Detection signals:
//   1. nDPI protocol match (OPENVPN, WIREGUARD, TOR, SOCKS, etc.)
//   2. Known VPN port patterns (e.g. 1194/UDP for OpenVPN, 51820/UDP for WireGuard)
//   3. SNI/host pattern matching against known VPN providers
//   4. JA3 fingerprint matching against known VPN TLS signatures
//   5. Behavioral heuristics:
//      - High-entropy payloads with uniform packet sizes (encrypted tunnels)
//      - Long-lived UDP flows with consistent packet rates (WireGuard-like)
//      - TLS on non-standard ports with no recognizable SNI
//      - Unusual keepalive patterns
//
// The detector processes each flow snapshot and emits VpnDetection events
// that are stored in the agent's detection ring and served via /api/vpn/detections.

package vpndetect

import (
	"strings"
	"sync"
	"time"
)

// DetectionType classifies the kind of tunnel/proxy detected.
type DetectionType string

const (
	TypeVPN   DetectionType = "vpn"
	TypeAnon  DetectionType = "anon"
	TypeProxy DetectionType = "proxy"
)

// Confidence indicates how sure we are about the detection.
type Confidence string

const (
	ConfHigh   Confidence = "high"   // nDPI identified or multiple signals
	ConfMedium Confidence = "medium" // single strong signal (port+behavior)
	ConfLow    Confidence = "low"    // heuristic only
)

// Detection represents a single VPN/proxy/anon detection event.
type Detection struct {
	Timestamp  time.Time     `json:"timestamp"`
	FlowHash   uint64        `json:"flow_hash"`
	SrcIP      string        `json:"src_ip"`
	DstIP      string        `json:"dst_ip"`
	SrcPort    uint16        `json:"src_port"`
	DstPort    uint16        `json:"dst_port"`
	Protocol   string        `json:"protocol"`    // TCP/UDP
	ProtoName  string        `json:"proto_name"`  // e.g. "OpenVPN", "WireGuard", "Tor"
	Type       DetectionType `json:"type"`        // vpn/anon/proxy
	Confidence Confidence    `json:"confidence"`  // high/medium/low
	Signals    []string      `json:"signals"`     // which signals matched
	Host       string        `json:"host,omitempty"`
	BytesCount uint64        `json:"bytes_count"`
	PacketCount uint64       `json:"packet_count"`
	DurationMs uint32        `json:"duration_ms"`
}

// FlowInput is the flow data fed to the detector (subset of model.Flow fields).
type FlowInput struct {
	Timestamp   time.Time
	FlowHash    uint64
	SrcIP       string
	DstIP       string
	SrcPort     uint16
	DstPort     uint16
	L4Protocol  string // "TCP" or "UDP"
	MasterProto string // nDPI master protocol name
	AppProto    string // nDPI application protocol name
	Category    string // nDPI category
	Host        string // SNI / HTTP Host / DNS query
	BytesCount  uint64
	PacketCount uint64
	DurationMs  uint32
	NdpiRisk    uint64
}

// Config for the detector.
type Config struct {
	// MaxDetections is the ring buffer size for recent detections.
	MaxDetections int
	// EnableBehavioral turns on heuristic detection (port+size patterns).
	EnableBehavioral bool
}

// Detector is the VPN detection engine.
type Detector struct {
	cfg Config

	mu         sync.RWMutex
	detections []Detection
	head       int
	count      int

	// Deduplication: avoid emitting the same flow_hash repeatedly.
	seen     map[uint64]time.Time
	seenMu   sync.Mutex
}

// New creates a VPN detector with the given config.
func New(cfg Config) *Detector {
	if cfg.MaxDetections <= 0 {
		cfg.MaxDetections = 1000
	}
	return &Detector{
		cfg:        cfg,
		detections: make([]Detection, cfg.MaxDetections),
		seen:       make(map[uint64]time.Time),
	}
}

// Analyze processes a flow and returns a detection if VPN/proxy/anon is found.
// Returns nil if no VPN activity detected.
func (d *Detector) Analyze(f *FlowInput) *Detection {
	if f == nil {
		return nil
	}

	// Dedup: don't re-emit for the same flow within 60s
	d.seenMu.Lock()
	if lastSeen, ok := d.seen[f.FlowHash]; ok && time.Since(lastSeen) < 60*time.Second {
		d.seenMu.Unlock()
		return nil
	}
	d.seenMu.Unlock()

	var signals []string
	var protoName string
	var detType DetectionType
	var conf Confidence

	// ── Signal 1: nDPI protocol name ──
	ndpiProto := matchNdpiVPN(f.AppProto, f.MasterProto)
	if ndpiProto != "" {
		signals = append(signals, "ndpi:"+ndpiProto)
		protoName = ndpiProto
		detType, conf = classifyNdpi(ndpiProto)
	}

	// ── Signal 2: nDPI category == VPN ──
	if strings.EqualFold(f.Category, "VPN") && ndpiProto == "" {
		signals = append(signals, "ndpi_category:VPN")
		if protoName == "" {
			protoName = f.AppProto
			if protoName == "" {
				protoName = "Unknown VPN"
			}
		}
		detType = TypeVPN
		conf = ConfHigh
	}

	// ── Signal 3: Known VPN port patterns ──
	if portProto := matchVPNPort(f.DstPort, f.L4Protocol); portProto != "" {
		signals = append(signals, "port:"+portProto)
		if protoName == "" {
			protoName = portProto
			detType = TypeVPN
		}
	}

	// ── Signal 4: SNI/Host pattern ──
	if hostProto := matchVPNHost(f.Host); hostProto != "" {
		signals = append(signals, "host:"+hostProto)
		if protoName == "" {
			protoName = hostProto
			detType = TypeVPN
		}
	}

	// ── Signal 5: Behavioral heuristics ──
	if d.cfg.EnableBehavioral {
		if behaviorSignal := d.behavioralCheck(f); behaviorSignal != "" {
			signals = append(signals, "behavior:"+behaviorSignal)
			if protoName == "" {
				protoName = "Suspected Tunnel"
				detType = TypeVPN
			}
		}
	}

	// No signals → no detection
	if len(signals) == 0 {
		return nil
	}

	// Upgrade confidence based on signal count
	if conf == "" {
		if len(signals) >= 2 {
			conf = ConfMedium
		} else {
			conf = ConfLow
		}
	} else if conf == ConfMedium && len(signals) >= 2 {
		conf = ConfHigh
	}
	if detType == "" {
		detType = TypeVPN
	}

	det := &Detection{
		Timestamp:   f.Timestamp,
		FlowHash:    f.FlowHash,
		SrcIP:       f.SrcIP,
		DstIP:       f.DstIP,
		SrcPort:     f.SrcPort,
		DstPort:     f.DstPort,
		Protocol:    f.L4Protocol,
		ProtoName:   protoName,
		Type:        detType,
		Confidence:  conf,
		Signals:     signals,
		Host:        f.Host,
		BytesCount:  f.BytesCount,
		PacketCount: f.PacketCount,
		DurationMs:  f.DurationMs,
	}

	// Record in ring buffer
	d.push(det)

	// Mark as seen
	d.seenMu.Lock()
	d.seen[f.FlowHash] = time.Now()
	d.seenMu.Unlock()

	return det
}

// Recent returns up to `n` most recent detections (newest first).
func (d *Detector) Recent(n int) []Detection {
	d.mu.RLock()
	defer d.mu.RUnlock()

	if n <= 0 || d.count == 0 {
		return nil
	}
	if n > d.count {
		n = d.count
	}
	result := make([]Detection, n)
	for i := 0; i < n; i++ {
		idx := (d.head - 1 - i + len(d.detections)) % len(d.detections)
		result[i] = d.detections[idx]
	}
	return result
}

// Stats returns aggregate statistics.
func (d *Detector) Stats() DetectionStats {
	d.mu.RLock()
	defer d.mu.RUnlock()

	var stats DetectionStats
	stats.TotalDetections = d.count

	for i := 0; i < d.count; i++ {
		idx := (d.head - 1 - i + len(d.detections)) % len(d.detections)
		det := d.detections[idx]
		switch det.Type {
		case TypeVPN:
			stats.VPNFlows++
		case TypeAnon:
			stats.AnonFlows++
		case TypeProxy:
			stats.ProxyFlows++
		}
		switch det.Confidence {
		case ConfHigh:
			stats.HighConf++
		case ConfMedium:
			stats.MediumConf++
		case ConfLow:
			stats.LowConf++
		}
	}
	return stats
}

// Sweep removes old entries from the dedup map. Call periodically.
func (d *Detector) Sweep() {
	d.seenMu.Lock()
	defer d.seenMu.Unlock()
	cutoff := time.Now().Add(-2 * time.Minute)
	for k, t := range d.seen {
		if t.Before(cutoff) {
			delete(d.seen, k)
		}
	}
}

// DetectionStats holds aggregate counts.
type DetectionStats struct {
	TotalDetections int `json:"total_detections"`
	VPNFlows        int `json:"vpn_flows"`
	AnonFlows       int `json:"anon_flows"`
	ProxyFlows      int `json:"proxy_flows"`
	HighConf        int `json:"high_conf"`
	MediumConf      int `json:"medium_conf"`
	LowConf         int `json:"low_conf"`
}

func (d *Detector) push(det *Detection) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.detections[d.head] = *det
	d.head = (d.head + 1) % len(d.detections)
	if d.count < len(d.detections) {
		d.count++
	}
}
