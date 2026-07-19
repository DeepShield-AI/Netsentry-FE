// tcpheader.go — lightweight TCP header extractor for online flow features.
//
// Extracts seq, ack, flags, window, payload length, data offset, and SACK
// option info from a raw Ethernet frame. Zero-allocation on the hot path.

package parser

// TCPHeader holds the extracted TCP header fields needed by the online
// flow feature accumulator.
type TCPHeader struct {
	Seq        uint32
	Ack        uint32
	Flags      uint8  // CWR|ECE|URG|ACK|PSH|RST|SYN|FIN
	Window     uint16
	DataOffset uint8  // TCP header length in bytes (20..60)
	PayloadLen uint32 // L7 payload bytes
	HasSACK    bool
	SACKBlocks uint8 // number of SACK blocks (0..4)
	Ok         bool  // true if header was successfully parsed
}

// ExtractTCPHeader parses the TCP header from a raw Ethernet frame and returns
// the fields needed for flow feature extraction. Zero-allocation.
//
// This is more expensive than L4PayloadTCP (reads seq/ack/window/options) but
// still cheaper than gopacket (~50ns vs ~800ns on modern CPUs).
func ExtractTCPHeader(frame []byte, isV6 bool, vlanDepth uint8) TCPHeader {
	off := 14
	if vlanDepth > 0 {
		off += 4 * int(vlanDepth)
	}

	totalLen := uint32(len(frame))
	var ipPayloadLen uint32

	if !isV6 {
		if off+20 > len(frame) {
			return TCPHeader{}
		}
		ihl := int(frame[off]&0x0f) * 4
		if ihl < 20 || off+ihl > len(frame) {
			return TCPHeader{}
		}
		// IPv4 total length field
		ipTotalLen := uint32(frame[off+2])<<8 | uint32(frame[off+3])
		if ipTotalLen > 0 {
			ipPayloadLen = ipTotalLen - uint32(ihl)
		}
		off += ihl
	} else {
		if off+40 > len(frame) {
			return TCPHeader{}
		}
		// IPv6 payload length
		ipPayloadLen = uint32(frame[off+4])<<8 | uint32(frame[off+5])
		nh := frame[off+6]
		off += 40
		// Walk extension headers
		for i := 0; i < 8; i++ {
			switch nh {
			case 0, 43, 60:
				if off+8 > len(frame) {
					return TCPHeader{}
				}
				nh = frame[off]
				extLen := (int(frame[off+1]) + 1) * 8
				ipPayloadLen -= uint32(extLen)
				off += extLen
				if off > len(frame) {
					return TCPHeader{}
				}
			case 44:
				if off+8 > len(frame) {
					return TCPHeader{}
				}
				fragOffAndFlags := uint16(frame[off+2])<<8 | uint16(frame[off+3])
				if (fragOffAndFlags & 0xfff8) != 0 {
					return TCPHeader{}
				}
				nh = frame[off]
				ipPayloadLen -= 8
				off += 8
			case 51:
				if off+8 > len(frame) {
					return TCPHeader{}
				}
				nh = frame[off]
				ahLen := (int(frame[off+1]) + 2) * 4
				ipPayloadLen -= uint32(ahLen)
				off += ahLen
			default:
				goto v6Done
			}
		}
	v6Done:
		_ = nh
	}

	// TCP header starts at off
	if off+20 > len(frame) {
		return TCPHeader{}
	}

	h := TCPHeader{Ok: true}
	h.Seq = uint32(frame[off])<<24 | uint32(frame[off+1])<<16 | uint32(frame[off+2])<<8 | uint32(frame[off+3])
	h.Ack = uint32(frame[off+4])<<24 | uint32(frame[off+5])<<16 | uint32(frame[off+6])<<8 | uint32(frame[off+7])
	h.DataOffset = (frame[off+12] >> 4) * 4
	h.Flags = frame[off+13]
	h.Window = uint16(frame[off+14])<<8 | uint16(frame[off+15])

	if h.DataOffset < 20 {
		h.DataOffset = 20
	}

	// Compute payload length
	tcpHdrEnd := off + int(h.DataOffset)
	if tcpHdrEnd > len(frame) {
		// Header extends beyond captured data; mark payload as 0
		h.PayloadLen = 0
	} else if ipPayloadLen > 0 {
		// Use IP-level length for accuracy (handles padding)
		if uint32(h.DataOffset) < ipPayloadLen {
			h.PayloadLen = ipPayloadLen - uint32(h.DataOffset)
		}
	} else {
		// Fallback: use captured length
		if uint32(tcpHdrEnd) < totalLen {
			h.PayloadLen = totalLen - uint32(tcpHdrEnd)
		}
	}

	// Parse TCP options for SACK (only if header has options)
	if h.DataOffset > 20 && tcpHdrEnd <= len(frame) {
		h.parseSACKOptions(frame[off+20 : tcpHdrEnd])
	}

	return h
}

// parseSACKOptions scans TCP options for SACK blocks.
func (h *TCPHeader) parseSACKOptions(opts []byte) {
	i := 0
	for i < len(opts) {
		kind := opts[i]
		switch kind {
		case 0: // End of options
			return
		case 1: // NOP
			i++
		case 5: // SACK
			if i+1 >= len(opts) {
				return
			}
			optLen := int(opts[i+1])
			if optLen < 2 || i+optLen > len(opts) {
				return
			}
			h.HasSACK = true
			// Each SACK block is 8 bytes (left_edge + right_edge)
			dataLen := optLen - 2
			h.SACKBlocks = uint8(dataLen / 8)
			i += optLen
		default:
			if i+1 >= len(opts) {
				return
			}
			optLen := int(opts[i+1])
			if optLen < 2 || i+optLen > len(opts) {
				return
			}
			i += optLen
		}
	}
}
