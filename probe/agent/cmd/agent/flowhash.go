package main

// flowhash.go — Go port of the capture-side five-tuple hash.
//
// The Rust capture computes flow_hash with FNV-1a over the raw five-tuple and
// stamps it into every IPC frame + flow snapshot; the agent persists it as
// session_flows.flow_hash and the capture writes it into each .idx record (see
// probe/capture/src/pcap.rs). To extract a session's packets by five-tuple we
// must reproduce the SAME hash here so we can match .idx records.
//
// Reference (src/parser/mod.rs FiveTuple::flow_hash):
//
//	h = FNV_OFFSET
//	for b in src_ip[16] { h = (h ^ b) * PRIME }
//	for b in dst_ip[16] { h = (h ^ b) * PRIME }
//	h = (h ^ src_port_u16) * PRIME      // whole u16, not per-byte
//	h = (h ^ dst_port_u16) * PRIME
//	h = (h ^ protocol_u8) * PRIME
//
// IPv4 is stored in the first 4 bytes of the 16-byte array, rest zero (NOT
// the v4-in-v6 ::ffff: form) — see internal/parser/ipcframe.go.

import (
	"net"
	"strconv"
	"strings"
)

const (
	fnvOffset64 uint64 = 0xcbf29ce484222325
	fnvPrime64  uint64 = 0x100000001b3
)

// flowHash reproduces FiveTuple::flow_hash from the Rust capture. Go's uint64
// multiplication wraps on overflow, matching Rust's wrapping_mul.
func flowHash(srcIP, dstIP [16]byte, srcPort, dstPort uint16, proto uint8) uint64 {
	h := fnvOffset64
	for _, b := range srcIP {
		h = (h ^ uint64(b)) * fnvPrime64
	}
	for _, b := range dstIP {
		h = (h ^ uint64(b)) * fnvPrime64
	}
	h = (h ^ uint64(srcPort)) * fnvPrime64
	h = (h ^ uint64(dstPort)) * fnvPrime64
	h = (h ^ uint64(proto)) * fnvPrime64
	return h
}

// ipTo16 reproduces the capture's five-tuple IP byte layout: IPv4 goes in the
// first 4 bytes with the rest zero; IPv6 uses the full 16 bytes. Returns
// (array, ok).
func ipTo16(s string) ([16]byte, bool) {
	var out [16]byte
	ip := net.ParseIP(strings.TrimSpace(s))
	if ip == nil {
		return out, false
	}
	if v4 := ip.To4(); v4 != nil {
		copy(out[:4], v4)
		return out, true
	}
	v6 := ip.To16()
	if v6 == nil {
		return out, false
	}
	copy(out[:], v6)
	return out, true
}

// protoNumber maps a protocol token (name or numeric string) to its IP
// protocol number, mirroring internal/parser/ipcframe.go protocolName. Returns
// (number, ok). "OTHER"/unknown names fail unless given numerically.
func protoNumber(s string) (uint8, bool) {
	s = strings.TrimSpace(s)
	switch strings.ToUpper(s) {
	case "ICMP":
		return 1, true
	case "TCP":
		return 6, true
	case "UDP":
		return 17, true
	case "ICMPV6":
		return 58, true
	}
	if n, err := strconv.ParseUint(s, 10, 8); err == nil {
		return uint8(n), true
	}
	return 0, false
}
