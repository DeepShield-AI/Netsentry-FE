package causal

import (
	"net"
	"strconv"
	"strings"
	"time"
)

// parseTimestamp parses a timestamp string that may be in various formats:
// - DateTime string like "2026-06-30 12:34:56.789"
// - Epoch seconds like "1782817249"
// - Epoch with fractional seconds like "1782817249.123"
func parseTimestamp(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, nil
	}

	// Try common datetime layouts.
	layouts := []string{
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05.999999999",
		"2006-01-02T15:04:05",
		time.RFC3339Nano,
		time.RFC3339,
	}
	for _, layout := range layouts {
		if ts, err := time.Parse(layout, s); err == nil {
			return ts, nil
		}
	}

	// Try epoch seconds (possibly with fractional part).
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		sec := int64(f)
		nsec := int64((f - float64(sec)) * 1e9)
		return time.Unix(sec, nsec), nil
	}

	return time.Time{}, nil
}

// parseIPList parses a comma-separated or space-separated list of IP addresses
// from a string (as stored in old ClickHouse String columns).
func parseIPList(s string) []net.IP {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}

	var ips []net.IP
	// Handle both comma-separated and space-separated formats.
	parts := strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '[' || r == ']' || r == '\''
	})
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if ip := net.ParseIP(part); ip != nil {
			ips = append(ips, ip)
		}
	}
	return ips
}

// parseFiveTuple parses a five-tuple string in the format:
// "proto://src_ip:src_port->dst_ip:dst_port"
// Returns (srcIP, dstIP, srcPort, dstPort).
func parseFiveTuple(s string) (srcIP, dstIP net.IP, srcPort, dstPort uint16) {
	s = strings.TrimSpace(s)
	if s == "" {
		return
	}

	// Strip protocol prefix if present.
	if idx := strings.Index(s, "://"); idx >= 0 {
		s = s[idx+3:]
	}

	// Split on "->" to get src and dst parts.
	parts := strings.SplitN(s, "->", 2)
	if len(parts) != 2 {
		return
	}

	srcIP, srcPort = parseHostPort(strings.TrimSpace(parts[0]))
	dstIP, dstPort = parseHostPort(strings.TrimSpace(parts[1]))
	return
}

// parseHostPort parses "ip:port" and returns the IP and port.
func parseHostPort(s string) (net.IP, uint16) {
	// Handle IPv6 addresses in brackets: [::1]:443
	if strings.HasPrefix(s, "[") {
		end := strings.LastIndex(s, "]")
		if end < 0 {
			return nil, 0
		}
		ipStr := s[1:end]
		rest := s[end+1:]
		if strings.HasPrefix(rest, ":") {
			port, _ := strconv.Atoi(rest[1:])
			return net.ParseIP(ipStr), uint16(port)
		}
		return net.ParseIP(ipStr), 0
	}

	// IPv4: "1.2.3.4:443"
	idx := strings.LastIndex(s, ":")
	if idx < 0 {
		return net.ParseIP(s), 0
	}
	ipStr := s[:idx]
	port, _ := strconv.Atoi(s[idx+1:])
	return net.ParseIP(ipStr), uint16(port)
}
