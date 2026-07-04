package vpndetect

import (
	"strings"
)

// ── Signal 1: nDPI protocol name matching ──────────────────────────────────

// vpnProtoNames maps nDPI protocol names to their display name and type.
var vpnProtoNames = map[string]struct {
	Name string
	Type DetectionType
}{
	// VPN protocols
	"IPSEC":          {"IPSec", TypeVPN},
	"PPTP":           {"PPTP", TypeVPN},
	"OPENVPN":        {"OpenVPN", TypeVPN},
	"CISCOVPN":       {"CiscoVPN", TypeVPN},
	"WIREGUARD":      {"WireGuard", TypeVPN},
	"SOFTETHER":      {"SoftEther", TypeVPN},
	"TAILSCALE":      {"Tailscale", TypeVPN},
	"TINC":           {"Tinc", TypeVPN},
	"TUNNELBEAR":     {"TunnelBear", TypeVPN},
	"CLOUDFLARE_WARP": {"Cloudflare WARP", TypeVPN},
	"HOTSPOT_SHIELD": {"Hotspot Shield", TypeVPN},
	"OPERA_VPN":      {"Opera VPN", TypeVPN},
	"PROTONVPN":      {"ProtonVPN", TypeVPN},
	"MULLVAD":        {"Mullvad", TypeVPN},
	"PIA":            {"PIA", TypeVPN},
	"NORDVPN":        {"NordVPN", TypeVPN},
	"SURFSHARK":      {"Surfshark", TypeVPN},
	"CACTUSVPN":      {"CactusVPN", TypeVPN},
	"WINDSCRIBE":     {"Windscribe", TypeVPN},
	"FORTICLIENT":    {"FortiClient", TypeVPN},
	"IP_GRE":         {"GRE Tunnel", TypeVPN},
	"IP_IP_IN_IP":    {"IP-in-IP", TypeVPN},
	"TEREDO":         {"Teredo", TypeVPN},
	"VXLAN":          {"VXLAN", TypeVPN},

	// Anonymizer networks
	"TOR":       {"Tor", TypeAnon},
	"PSIPHON":   {"Psiphon", TypeAnon},
	"ULTRASURF": {"Ultrasurf", TypeAnon},

	// Proxy protocols
	"SOCKS":        {"SOCKS", TypeProxy},
	"HTTP_CONNECT": {"HTTP CONNECT", TypeProxy},
	"HTTP_PROXY":   {"HTTP Proxy", TypeProxy},
}

func matchNdpiVPN(appProto, masterProto string) string {
	app := strings.ToUpper(appProto)
	master := strings.ToUpper(masterProto)
	if info, ok := vpnProtoNames[app]; ok {
		return info.Name
	}
	if info, ok := vpnProtoNames[master]; ok {
		return info.Name
	}
	return ""
}

func classifyNdpi(name string) (DetectionType, Confidence) {
	for _, info := range vpnProtoNames {
		if info.Name == name {
			return info.Type, ConfHigh
		}
	}
	return TypeVPN, ConfHigh
}

// ── Signal 2: Known VPN port patterns ──────────────────────────────────────

type portRule struct {
	Port     uint16
	L4       string // "TCP", "UDP", or "" for both
	Name     string
}

var vpnPortRules = []portRule{
	// OpenVPN
	{1194, "UDP", "OpenVPN"},
	{1194, "TCP", "OpenVPN"},
	// WireGuard
	{51820, "UDP", "WireGuard"},
	{51821, "UDP", "WireGuard"},
	// IPSec
	{500, "UDP", "IPSec/IKE"},
	{4500, "UDP", "IPSec/NAT-T"},
	// L2TP
	{1701, "UDP", "L2TP"},
	// PPTP
	{1723, "TCP", "PPTP"},
	// SSTP
	{4433, "TCP", "SSTP"},
	// SoftEther
	{5555, "TCP", "SoftEther"},
	{992, "TCP", "SoftEther"},
	// Tor (OR port)
	{9001, "TCP", "Tor"},
	{9030, "TCP", "Tor Directory"},
	// SOCKS
	{1080, "TCP", "SOCKS"},
	// Shadowsocks common ports
	{8388, "TCP", "Shadowsocks"},
	{8388, "UDP", "Shadowsocks"},
	// V2Ray common
	{10086, "TCP", "V2Ray"},
	// Psiphon
	{3000, "TCP", "Psiphon"},
	// Tinc
	{655, "TCP", "Tinc"},
	{655, "UDP", "Tinc"},
	// ZeroTier
	{9993, "UDP", "ZeroTier"},
	// Nebula
	{4242, "UDP", "Nebula"},
}

func matchVPNPort(dstPort uint16, l4 string) string {
	l4Upper := strings.ToUpper(l4)
	for _, r := range vpnPortRules {
		if r.Port == dstPort && (r.L4 == "" || r.L4 == l4Upper) {
			return r.Name
		}
	}
	return ""
}

// ── Signal 3: SNI/Host pattern matching ────────────────────────────────────

type hostPattern struct {
	Pattern string
	Name    string
	Type    DetectionType
}

var vpnHostPatterns = []hostPattern{
	// Commercial VPN providers
	{"nordvpn.com", "NordVPN", TypeVPN},
	{"expressvpn.com", "ExpressVPN", TypeVPN},
	{"surfshark.com", "Surfshark", TypeVPN},
	{"protonvpn.com", "ProtonVPN", TypeVPN},
	{"protonvpn.ch", "ProtonVPN", TypeVPN},
	{"mullvad.net", "Mullvad", TypeVPN},
	{"privateinternetaccess.com", "PIA", TypeVPN},
	{"windscribe.com", "Windscribe", TypeVPN},
	{"tunnelbear.com", "TunnelBear", TypeVPN},
	{"hotspotshield.com", "Hotspot Shield", TypeVPN},
	{"cyberghostvpn.com", "CyberGhost", TypeVPN},
	{"ipvanish.com", "IPVanish", TypeVPN},
	{"hidemyass.com", "HMA VPN", TypeVPN},
	{"purevpn.com", "PureVPN", TypeVPN},
	{"strongvpn.com", "StrongVPN", TypeVPN},
	{"vyprvpn.com", "VyprVPN", TypeVPN},
	{"astrill.com", "Astrill", TypeVPN},
	{"cactusvpn.com", "CactusVPN", TypeVPN},
	{"tailscale.com", "Tailscale", TypeVPN},
	{"zerotier.com", "ZeroTier", TypeVPN},

	// Cloudflare WARP
	{"cloudflareclient.com", "Cloudflare WARP", TypeVPN},
	{"cloudflare-dns.com", "Cloudflare WARP", TypeVPN},

	// Tor
	{"torproject.org", "Tor", TypeAnon},
	{".onion.", "Tor", TypeAnon},

	// Psiphon
	{"psiphon.ca", "Psiphon", TypeAnon},
	{"psiphon3.com", "Psiphon", TypeAnon},

	// Proxy services
	{"shadowsocks.org", "Shadowsocks", TypeProxy},
	{"v2ray.com", "V2Ray", TypeProxy},
	{"xray.com", "Xray", TypeProxy},

	// Chinese VPN services
	{"lantern.", "Lantern", TypeAnon},
	{"getlantern.org", "Lantern", TypeAnon},
	{"freegate.org", "Freegate", TypeAnon},
	{"ultrasurf.us", "Ultrasurf", TypeAnon},
}

func matchVPNHost(host string) string {
	if host == "" {
		return ""
	}
	h := strings.ToLower(host)
	for _, p := range vpnHostPatterns {
		if strings.Contains(h, p.Pattern) {
			return p.Name
		}
	}
	return ""
}

// ── Signal 5: Behavioral heuristics ────────────────────────────────────────

func (d *Detector) behavioralCheck(f *FlowInput) string {
	if !d.cfg.EnableBehavioral {
		return ""
	}

	// Skip very short flows (not enough data for behavioral analysis)
	if f.PacketCount < 10 || f.DurationMs < 5000 {
		return ""
	}

	// Heuristic 1: Long-lived UDP flow with consistent packet rate
	// (characteristic of WireGuard/OpenVPN keepalives)
	if strings.EqualFold(f.L4Protocol, "UDP") {
		avgPktSize := float64(f.BytesCount) / float64(f.PacketCount)
		durationS := float64(f.DurationMs) / 1000.0
		pps := float64(f.PacketCount) / durationS

		// WireGuard-like: long-lived, small packets, steady rate
		if f.DurationMs > 30000 && avgPktSize > 60 && avgPktSize < 200 && pps > 0.5 && pps < 5 {
			return "udp_keepalive_tunnel"
		}
		// OpenVPN-like: UDP on non-standard port, medium packets
		if f.DstPort > 1024 && f.DstPort != 53 && f.DstPort != 123 &&
			avgPktSize > 100 && avgPktSize < 1500 && f.DurationMs > 60000 {
			return "udp_encrypted_tunnel"
		}
	}

	// Heuristic 2: TLS on non-standard port with no SNI
	// (obfuscated VPN often wraps in TLS on random ports)
	if strings.EqualFold(f.L4Protocol, "TCP") && strings.EqualFold(f.MasterProto, "TLS") {
		if f.Host == "" && f.DstPort != 443 && f.DstPort != 8443 && f.DstPort != 993 &&
			f.DstPort != 995 && f.DstPort != 465 && f.DstPort != 636 {
			avgPktSize := float64(f.BytesCount) / float64(f.PacketCount)
			// Consistent packet sizes suggest tunnel (not web browsing)
			if avgPktSize > 200 && avgPktSize < 800 && f.DurationMs > 30000 {
				return "tls_nonstandard_port_no_sni"
			}
		}
	}

	// Heuristic 3: Very long-lived TCP flow with steady throughput
	// (VPN tunnels tend to have long sessions with continuous data)
	if strings.EqualFold(f.L4Protocol, "TCP") && f.DurationMs > 120000 {
		durationS := float64(f.DurationMs) / 1000.0
		bps := float64(f.BytesCount) / durationS
		// Sustained moderate throughput for over 2 minutes
		if bps > 1000 && bps < 10000000 && f.PacketCount > 100 {
			avgPktSize := float64(f.BytesCount) / float64(f.PacketCount)
			// Uniform-ish packet sizes (tunnel encapsulation)
			if avgPktSize > 500 && avgPktSize < 1460 {
				return "long_lived_uniform_tunnel"
			}
		}
	}

	return ""
}
