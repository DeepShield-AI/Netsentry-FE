// l4payload.go — zero-allocation L4 payload extractor for hot-path parsers.
//
// The Rust capture side has already parsed L2/L3/L4 headers and populates
// SrcIP/DstIP/SrcPort/DstPort/Protocol/VlanDepth in the IPC PacketFrame.
// The Go side therefore does not need to run gopacket on every packet just
// to reach the L7 payload — plain header arithmetic gets us there in ~30ns.
//
// Handled: Ethernet(14) + up to 4 stacked 802.1Q VLAN tags(4 each) +
//   IPv4(with options via IHL) or IPv6(40 bytes + basic ext headers) +
//   TCP(with options via DataOffset) or UDP(fixed 8) or ICMP/ICMPv6(no
//   advance — ICMP caller wants the ICMP header).
//
// Not handled: IPv6 fragment continuation packets, MPLS, PPPoE, GRE, ESP.
// L4Payload returns nil for anything unrecognized; the dispatcher then
// silently skips L7 parsing for that packet (flow-level nDPI on the Rust
// side already covers those cases at the flow granularity).

package parser

// L4Payload returns the L4 payload slice inside `frame`. Zero-allocation.
//
// Args:
//   - frame:      raw Ethernet frame from the capture ring (borrowed slice)
//   - isV6:       true if the L3 protocol is IPv6 (from IPC PacketFrame)
//   - l4Proto:    L4 protocol number (6=TCP, 17=UDP, 1=ICMP, 58=ICMPv6)
//   - vlanDepth:  number of stacked 802.1Q tags (0..4), from IPC frame
//
// For TCP/UDP the returned slice starts at the L7 payload.
// For ICMP/ICMPv6 the returned slice starts at the ICMP header (so callers
// can read type/code/seq without further math).
// Returns nil if the frame is truncated or headers look malformed.
func L4Payload(frame []byte, isV6 bool, l4Proto uint8, vlanDepth uint8) []byte {
	off := 14
	if vlanDepth > 0 {
		off += 4 * int(vlanDepth)
	}

	if !isV6 {
		// IPv4: need at least 20 bytes for the fixed header.
		if off+20 > len(frame) {
			return nil
		}
		ihl := int(frame[off]&0x0f) * 4
		if ihl < 20 || off+ihl > len(frame) {
			return nil
		}
		off += ihl
	} else {
		// IPv6: fixed 40-byte header.
		if off+40 > len(frame) {
			return nil
		}
		nh := frame[off+6]
		off += 40
		// Walk common extension headers (Hop-by-Hop / Routing / Dest opts /
		// Fragment / AH). Bounded to 8 hops to avoid pathological chains.
		for i := 0; i < 8; i++ {
			switch nh {
			case 0, 43, 60: // Hop-by-Hop, Routing, Destination-Options
				if off+8 > len(frame) {
					return nil
				}
				nh = frame[off]
				extLen := (int(frame[off+1]) + 1) * 8
				off += extLen
				if off > len(frame) {
					return nil
				}
			case 44: // Fragment — 8 bytes; abort if not first fragment
				if off+8 > len(frame) {
					return nil
				}
				// Fragment offset is bits [16..29] of the fragment header;
				// non-zero means we don't have the L4 header in this packet.
				fragOffAndFlags := uint16(frame[off+2])<<8 | uint16(frame[off+3])
				if (fragOffAndFlags & 0xfff8) != 0 {
					return nil
				}
				nh = frame[off]
				off += 8
			case 51: // Authentication Header
				if off+8 > len(frame) {
					return nil
				}
				nh = frame[off]
				ahLen := (int(frame[off+1]) + 2) * 4
				off += ahLen
			default:
				goto v6Done
			}
		}
	v6Done:
		_ = nh
	}

	switch l4Proto {
	case 6: // TCP
		if off+20 > len(frame) {
			return nil
		}
		dataOff := int(frame[off+12]>>4) * 4
		if dataOff < 20 || off+dataOff > len(frame) {
			return nil
		}
		off += dataOff
	case 17: // UDP
		if off+8 > len(frame) {
			return nil
		}
		off += 8
	case 1, 58: // ICMP / ICMPv6 — return starting at ICMP header
		// no advance
	default:
		return nil
	}

	if off > len(frame) {
		return nil
	}
	return frame[off:]
}

// L4PayloadTCP is a specialized variant of L4Payload for TCP (proto=6)
// that also returns the TCP flags byte. This avoids a second header walk
// that tcpFlagsFromFrame would otherwise perform.
//
// Returns (payload, flags, true) on success; (nil, 0, false) on truncation.
// The flags byte is at TCP header offset 13 (CWR|ECE|URG|ACK|PSH|RST|SYN|FIN).
func L4PayloadTCP(frame []byte, isV6 bool, vlanDepth uint8) (payload []byte, flags uint8, ok bool) {
	off := 14
	if vlanDepth > 0 {
		off += 4 * int(vlanDepth)
	}

	if !isV6 {
		if off+20 > len(frame) {
			return nil, 0, false
		}
		ihl := int(frame[off]&0x0f) * 4
		if ihl < 20 || off+ihl > len(frame) {
			return nil, 0, false
		}
		off += ihl
	} else {
		if off+40 > len(frame) {
			return nil, 0, false
		}
		nh := frame[off+6]
		off += 40
		for i := 0; i < 8; i++ {
			switch nh {
			case 0, 43, 60:
				if off+8 > len(frame) {
					return nil, 0, false
				}
				nh = frame[off]
				extLen := (int(frame[off+1]) + 1) * 8
				off += extLen
				if off > len(frame) {
					return nil, 0, false
				}
			case 44:
				if off+8 > len(frame) {
					return nil, 0, false
				}
				fragOffAndFlags := uint16(frame[off+2])<<8 | uint16(frame[off+3])
				if (fragOffAndFlags & 0xfff8) != 0 {
					return nil, 0, false
				}
				nh = frame[off]
				off += 8
			case 51:
				if off+8 > len(frame) {
					return nil, 0, false
				}
				nh = frame[off]
				ahLen := (int(frame[off+1]) + 2) * 4
				off += ahLen
			default:
				goto v6DoneTCP
			}
		}
	v6DoneTCP:
		_ = nh
	}

	// TCP header — extract flags at offset 13, then advance past header.
	if off+20 > len(frame) {
		return nil, 0, false
	}
	flags = frame[off+13]
	dataOff := int(frame[off+12]>>4) * 4
	if dataOff < 20 || off+dataOff > len(frame) {
		return nil, flags, true // flags valid, payload truncated
	}
	off += dataOff
	if off > len(frame) {
		return nil, flags, true
	}
	return frame[off:], flags, true
}
