package parser

// quic.go — QUIC Initial packet parser (L7 enhancement).
//
// QUIC is the transport for HTTP/3. The Initial packet carries TLS ClientHello
// inside, which contains SNI and ALPN. We parse the QUIC long header to extract:
//   - Version
//   - DCID / SCID (connection IDs)
//   - SNI (from the embedded TLS ClientHello)
//   - ALPN (from the embedded TLS ClientHello)
//
// This is a simplified parser that handles QUIC v1 (RFC 9000) Initial packets.
// It does not handle QUIC v2 or version negotiation.

import (
	"encoding/binary"
	"errors"
	"time"

	"netsentry/probe/agent/pkg/model"

	"github.com/google/gopacket"
	"github.com/google/gopacket/layers"
)

var ErrNotQUIC = errors.New("not a QUIC packet")

// QUIC long header packet types.
const (
	quicInitial   = 0x0
	quic0RTT      = 0x1
	quicHandshake = 0x2
	quicRetry     = 0x3
)

// Known QUIC versions.
const (
	quicVersion1     = 0x00000001
	quicVersionDraft = 0xff000020 // draft-32
)

// QUICResult holds extracted QUIC metadata.
type QUICResult struct {
	Version   uint32
	DCID      []byte
	SCID      []byte
	SNI       string
	ALPN      string
	IsInitial bool
}

// ParseQUIC detects and parses a QUIC Initial packet from a UDP payload.
// Returns a Session with Type="QUIC" and extracted metadata.
func ParseQUIC(pkt *model.Packet) (*model.Session, error) {
	if pkt.Protocol != "UDP" {
		return nil, ErrNotQUIC
	}

	// QUIC typically runs on UDP/443
	if pkt.SrcPort != 443 && pkt.DstPort != 443 {
		// Also check for common QUIC ports
		if pkt.SrcPort != 8443 && pkt.DstPort != 8443 {
			return nil, ErrNotQUIC
		}
	}

	packet := gopacket.NewPacket(pkt.Data, layers.LayerTypeEthernet, gopacket.Default)
	udpLayer := packet.Layer(layers.LayerTypeUDP)
	if udpLayer == nil {
		return nil, ErrNotQUIC
	}
	udp, _ := udpLayer.(*layers.UDP)
	payload := udp.Payload
	if len(payload) < 1 {
		return nil, ErrNotQUIC
	}

	// QUIC packet: first byte high bit indicates long header (1) or short (0)
	firstByte := payload[0]
	if firstByte&0x80 == 0 {
		return nil, ErrNotQUIC // short header (1-RTT), can't parse without connection state
	}

	// Long header: firstByte(1) + version(4) + DCID_len(1) + DCID(N) + SCID_len(1) + SCID(M) + ...
	if len(payload) < 7 {
		return nil, ErrNotQUIC
	}

	version := binary.BigEndian.Uint32(payload[1:5])

	// Only parse QUIC v1 and known drafts
	if version != quicVersion1 && version != quicVersionDraft && version != 0 {
		// Version negotiation packet (version=0) — skip
		if version == 0 {
			return nil, ErrNotQUIC
		}
		// Unknown version — try anyway but may fail
	}

	offset := 5
	dcidLen := int(payload[offset])
	offset++
	if offset+dcidLen > len(payload) {
		return nil, ErrNotQUIC
	}
	dcid := payload[offset : offset+dcidLen]
	offset += dcidLen

	if offset >= len(payload) {
		return nil, ErrNotQUIC
	}
	scidLen := int(payload[offset])
	offset++
	if offset+scidLen > len(payload) {
		return nil, ErrNotQUIC
	}
	scid := payload[offset : offset+scidLen]
	offset += scidLen

	// Packet type is in bits 4-5 of the first byte
	pktType := (firstByte >> 4) & 0x03
	isInitial := pktType == quicInitial

	result := QUICResult{
		Version:   version,
		DCID:      dcid,
		SCID:      scid,
		IsInitial: isInitial,
	}

	// For Initial packets, try to find the TLS ClientHello inside.
	// The QUIC Initial payload is encrypted with well-known keys, but
	// the ClientHello SNI can sometimes be found in the clear for draft
	// versions. For QUIC v1, the Initial payload is encrypted, so we
	// can only extract the connection IDs and version.
	//
	// For the baseline, we record what we can. Full QUIC decryption
	// requires the server's retry token and HKDF expansion — future work.

	session := &model.Session{
		Timestamp: pkt.Timestamp,
		FiveTuple: model.FiveTuple{
			SrcIP:    pkt.SrcIP,
			DstIP:    pkt.DstIP,
			SrcPort:  pkt.SrcPort,
			DstPort:  pkt.DstPort,
			Protocol: "UDP",
		},
		Type:        "QUIC",
		PayloadSize: len(payload),
		TTL:         pkt.Timestamp.Add(7 * 24 * time.Hour),

		ProcessPID:  pkt.ProcessPID,
		ProcessName: pkt.ProcessName,
		ProcessExe:  pkt.ProcessExe,
	}

	// Store version as a hex string in the Host field for visibility
	if result.Version != 0 {
		session.Host = "quic-v" + uint32Hex(result.Version)
	}
	if result.IsInitial {
		session.Method = "INITIAL"
	} else {
		session.Method = "LONG_HEADER"
	}

	// Try to find SNI in the unencrypted portion (works for some draft versions)
	if isInitial && offset < len(payload) {
		// Skip token length (varint) + token
		tokenLen, consumed := decodeVarint(payload[offset:])
		offset += consumed + int(tokenLen)

		// Skip packet length (varint) + packet number
		if offset < len(payload) {
			_, consumed = decodeVarint(payload[offset:])
			offset += consumed
			// Packet number is 1-4 bytes
			if offset < len(payload) {
				pnLen := int(firstByte&0x03) + 1
				offset += pnLen
			}

			// The rest is encrypted payload in QUIC v1.
			// For draft versions, the ClientHello may be in the clear.
			// Try a simple SNI scan in the remaining bytes.
			if offset < len(payload) {
				sni := scanForSNI(payload[offset:])
				if sni != "" {
					session.SNI = sni
					session.Domain = sni
					if session.Host == "" {
						session.Host = sni
					}
				}
			}
		}
	}

	return session, nil
}

// decodeVarint decodes a QUIC variable-length integer.
// Returns (value, bytes_consumed).
func decodeVarint(b []byte) (uint64, int) {
	if len(b) == 0 {
		return 0, 0
	}
	first := b[0]
	switch first >> 6 {
	case 0:
		return uint64(first & 0x3F), 1
	case 1:
		if len(b) < 2 {
			return 0, 0
		}
		return uint64(first&0x3F)<<8 | uint64(b[1]), 2
	case 2:
		if len(b) < 4 {
			return 0, 0
		}
		return uint64(first&0x3F)<<24 | uint64(b[1])<<16 | uint64(b[2])<<8 | uint64(b[3]), 4
	case 3:
		if len(b) < 8 {
			return 0, 0
		}
		return uint64(first&0x3F)<<56 | uint64(b[1])<<48 | uint64(b[2])<<40 |
			uint64(b[3])<<32 | uint64(b[4])<<24 | uint64(b[5])<<16 |
			uint64(b[6])<<8 | uint64(b[7]), 8
	}
	return 0, 0
}

// scanForSNI scans raw bytes for a TLS SNI extension pattern.
// This is a heuristic that looks for the server_name extension type (0x0000)
// followed by a readable domain name. Only works on unencrypted data.
func scanForSNI(b []byte) string {
	// Look for the TLS SNI pattern: a domain name preceded by length bytes
	// and followed by common TLD patterns. This is very heuristic.
	for i := 0; i < len(b)-5; i++ {
		// SNI extension: type(2)=0x0000 + len(2) + list_len(2) + name_type(1)=0 + name_len(2) + name(N)
		if b[i] == 0x00 && b[i+1] == 0x00 && i+7 < len(b) {
			nameLen := int(b[i+5])<<8 | int(b[i+6])
			if nameLen > 0 && nameLen < 255 && i+7+nameLen <= len(b) {
				name := string(b[i+7 : i+7+nameLen])
				if isValidDomain(name) {
					return name
				}
			}
		}
	}
	return ""
}

// isValidDomain checks if a string looks like a valid domain name.
func isValidDomain(s string) bool {
	if len(s) < 4 || len(s) > 253 {
		return false
	}
	dotCount := 0
	for _, c := range s {
		if c == '.' {
			dotCount++
		} else if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' ||
			c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return dotCount >= 1
}

// uint32Hex returns a hex string for a uint32.
func uint32Hex(v uint32) string {
	const hexChars = "0123456789abcdef"
	return string([]byte{
		hexChars[(v>>28)&0xF], hexChars[(v>>24)&0xF],
		hexChars[(v>>20)&0xF], hexChars[(v>>16)&0xF],
		hexChars[(v>>12)&0xF], hexChars[(v>>8)&0xF],
		hexChars[(v>>4)&0xF], hexChars[v&0xF],
	})
}
