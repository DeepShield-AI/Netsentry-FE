// fastpath.go — Gopacket-free hot-path parsers.
//
// These are the DNS / QUIC / HTTP / ICMP parsers used by the dispatcher on
// every packet. Compared to the original ParseDNS/ParseHTTP/ParseQUIC/
// ParseICMP (which each call `gopacket.NewPacket(...)` — dozens of alloca-
// tions per invocation), these variants take the pre-extracted L4 payload
// and the already-known 5-tuple, so no gopacket work is done on the hot
// path. Together with parser.L4Payload the per-packet allocation count on
// the fast path drops from ~50 to ~2 (just the *model.Session and the DNS
// message struct when applicable).
//
// Intended callers: pipeline.Dispatcher.OnPacket (the only high-frequency
// call site). The original ParseDNS/etc. remain for tests + fallback so
// this refactor is source-compatible.

package parser

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"netsentry/probe/agent/pkg/model"

	"github.com/miekg/dns"
)

// dnsMsgPool recycles *dns.Msg objects across DNS parses on the hot path.
// Each successful Unpack fills in Question/Answer/etc.; we clear those
// fields on Put so the next Get returns a clean struct. The wire-level
// Unpack allocates its own internal slices, which we can't pool without
// forking miekg/dns — but the outer struct itself (~200 bytes) and its
// slice headers are the dominant cost at DNS-heavy wire rates.
var dnsMsgPool = sync.Pool{
	New: func() any { return new(dns.Msg) },
}

func getDNSMsg() *dns.Msg {
	m := dnsMsgPool.Get().(*dns.Msg)
	// Best-effort reset — Unpack repopulates these but clearing avoids
	// carrying garbage on the rare error path.
	m.MsgHdr = dns.MsgHdr{}
	m.Compress = false
	m.Question = m.Question[:0]
	m.Answer = m.Answer[:0]
	m.Ns = m.Ns[:0]
	m.Extra = m.Extra[:0]
	return m
}

func putDNSMsg(m *dns.Msg) {
	// Drop slice references so pooled Msg doesn't retain arbitrary RR
	// objects across parses (would defeat GC of A/AAAA/CNAME etc.).
	m.Question = nil
	m.Answer = nil
	m.Ns = nil
	m.Extra = nil
	dnsMsgPool.Put(m)
}

// ─── DNS ────────────────────────────────────────────────────────────────

// ParseDNSPayload unpacks a DNS message from the given UDP payload without
// touching gopacket. Returns ErrNotDNS if the payload is too short to hold
// a DNS header; ErrParseErr on malformed wire format.
func ParseDNSPayload(payload []byte, srcIP, dstIP string, srcPort, dstPort uint16, ts time.Time) (*model.Session, error) {
	if len(payload) < 12 {
		return nil, ErrNotDNS
	}
	msg := getDNSMsg()
	defer putDNSMsg(msg)
	if err := msg.Unpack(payload); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrParseErr, err)
	}
	s := &model.Session{
		Timestamp: ts,
		FiveTuple: model.FiveTuple{
			SrcIP: srcIP, DstIP: dstIP,
			SrcPort: srcPort, DstPort: dstPort,
			Protocol: "UDP",
		},
		Type:        "DNS",
		PayloadSize: len(payload),
		TTL:         ts.Add(7 * 24 * time.Hour),
		DNSTxID:     msg.Id,
		DNSIsResp:   msg.Response,
		DNSRcode:    msg.Rcode,
	}
	if len(msg.Question) > 0 {
		q := msg.Question[0]
		s.Domain = strings.TrimSuffix(q.Name, ".")
		s.QueryType = dns.TypeToString[q.Qtype]
	}
	for _, rr := range msg.Answer {
		var ip string
		if a, ok := rr.(*dns.A); ok {
			ip = a.A.String()
		} else if aaaa, ok := rr.(*dns.AAAA); ok {
			ip = aaaa.AAAA.String()
		} else {
			continue
		}
		s.ResponseIPs = append(s.ResponseIPs, ip)
		if s.ResponseIP == "" {
			s.ResponseIP = ip
		}
	}
	return s, nil
}

// ─── QUIC ───────────────────────────────────────────────────────────────

var errShortHeaderQUIC = errors.New("quic short header")

// ParseQUICPayload extracts QUIC long-header metadata (version/DCID/SCID)
// and best-effort SNI from a UDP payload. Short-header packets are
// rejected immediately without allocations.
func ParseQUICPayload(payload []byte, srcIP, dstIP string, srcPort, dstPort uint16, ts time.Time) (*model.Session, error) {
	if len(payload) < 7 {
		return nil, ErrNotQUIC
	}
	firstByte := payload[0]
	// Long-header only (short-header is 1-RTT after key exchange and
	// cannot be decoded without connection state — bail immediately so
	// we don't waste allocations for every steady-state QUIC packet).
	if firstByte&0x80 == 0 {
		return nil, errShortHeaderQUIC
	}

	version := binary.BigEndian.Uint32(payload[1:5])
	if version == 0 {
		return nil, ErrNotQUIC // version negotiation packet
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

	pktType := (firstByte >> 4) & 0x03
	isInitial := pktType == quicInitial

	s := &model.Session{
		Timestamp: ts,
		FiveTuple: model.FiveTuple{
			SrcIP: srcIP, DstIP: dstIP,
			SrcPort: srcPort, DstPort: dstPort,
			Protocol: "UDP",
		},
		Type:        "QUIC",
		PayloadSize: len(payload),
		TTL:         ts.Add(7 * 24 * time.Hour),
	}
	s.Host = "quic-v" + uint32Hex(version)
	if isInitial {
		s.Method = "INITIAL"
	} else {
		s.Method = "LONG_HEADER"
	}

	// Best-effort SNI scan — cheap and works on some drafts. The result
	// is used purely for reporting; the flow-level nDPI on the capture
	// side is authoritative for QUIC classification.
	_ = dcid
	_ = scid
	if isInitial && offset < len(payload) {
		tokenLen, consumed := decodeVarint(payload[offset:])
		offset += consumed + int(tokenLen)
		if offset < len(payload) {
			_, consumed = decodeVarint(payload[offset:])
			offset += consumed
			if offset < len(payload) {
				pnLen := int(firstByte&0x03) + 1
				offset += pnLen
				if offset < len(payload) {
					if sni := scanForSNI(payload[offset:]); sni != "" {
						s.SNI = sni
						s.Domain = sni
						s.Host = sni
					}
				}
			}
		}
	}
	return s, nil
}

// IsQUICShortHeader reports whether this is a QUIC short-header (1-RTT)
// packet. Dispatchers should treat these as non-parseable at the L7 layer
// and skip further QUIC processing. Zero-cost check.
func IsQUICShortHeader(payload []byte) bool {
	return len(payload) > 0 && payload[0]&0x80 == 0
}

// ─── HTTP/1.x ───────────────────────────────────────────────────────────

// ParseHTTPPayload parses HTTP/1.x request or response headers (and the
// body for POST/PUT when Content-Type is text-ish) from a TCP payload.
// Returns ErrNotHTTP if the payload doesn't look like HTTP.
func ParseHTTPPayload(payload []byte, srcIP, dstIP string, srcPort, dstPort uint16, ts time.Time) (*model.Session, error) {
	if len(payload) == 0 {
		return nil, ErrNotHTTP
	}
	if !isHTTPData(payload) {
		return nil, ErrNotHTTP
	}
	s := &model.Session{
		Timestamp: ts,
		FiveTuple: model.FiveTuple{
			SrcIP: srcIP, DstIP: dstIP,
			SrcPort: srcPort, DstPort: dstPort,
			Protocol: "TCP",
		},
		Type:        "HTTP",
		PayloadSize: len(payload),
		TTL:         ts.Add(7 * 24 * time.Hour),
	}

	reader := bufio.NewReader(bytes.NewReader(payload))
	firstLine, err := reader.ReadString('\n')
	if err != nil {
		return s, nil // partial: keep 5-tuple, drop details
	}
	firstLine = strings.TrimSpace(firstLine)
	parts := strings.Fields(firstLine)
	if len(parts) >= 3 {
		if strings.HasPrefix(parts[0], "HTTP/") {
			var code int
			if _, err := fmt.Sscanf(parts[1], "%d", &code); err == nil {
				s.StatusCode = code
			}
		} else {
			s.Method = parts[0]
			s.Path = parts[1]
		}
	}

	contentLength := 0
	for {
		line, err := reader.ReadString('\n')
		if err != nil || line == "\r\n" || line == "\n" {
			break
		}
		line = strings.TrimSpace(line)
		ll := strings.ToLower(line)
		switch {
		case strings.HasPrefix(ll, "host:"):
			s.Host = strings.TrimSpace(line[5:])
		case strings.HasPrefix(ll, "user-agent:"):
			s.UserAgent = strings.TrimSpace(line[11:])
		case strings.HasPrefix(ll, "content-type:"):
			s.ContentType = strings.TrimSpace(line[13:])
		case strings.HasPrefix(ll, "content-length:"):
			fmt.Sscanf(line[15:], "%d", &contentLength)
		}
	}

	if (s.Method == "POST" || s.Method == "PUT") && contentLength > 0 {
		maxRead := contentLength
		if maxRead > 10240 {
			maxRead = 10240
		}
		buf := make([]byte, maxRead)
		if n, _ := reader.Read(buf); n > 0 {
			body := string(buf[:n])
			ctl := strings.ToLower(s.ContentType)
			isText := strings.Contains(ctl, "text/") ||
				strings.Contains(ctl, "json") ||
				strings.Contains(ctl, "xml") ||
				strings.Contains(ctl, "urlencoded") ||
				strings.Contains(ctl, "form-data")
			if isText || isPrintableText(body) {
				if strings.Contains(ctl, "urlencoded") {
					if decoded, err := decodeURLEncoded(body); err == nil {
						s.PostData = decoded
					} else {
						s.PostData = body
					}
				} else {
					s.PostData = body
				}
			} else {
				s.PostData = fmt.Sprintf("[二进制数据, %d 字节]", contentLength)
			}
		}
	}
	return s, nil
}

// ─── ICMP ───────────────────────────────────────────────────────────────

// ParseICMPPayload parses an ICMP or ICMPv6 header from the L3 payload
// (i.e. L4Payload(..., proto=1|58) which returns the ICMP header itself,
// without advancing past it).
func ParseICMPPayload(l3Payload []byte, srcIP, dstIP string, isV6 bool, ts time.Time) (*model.Session, error) {
	if len(l3Payload) < 4 {
		return nil, ErrNotICMP
	}
	s := &model.Session{
		Timestamp: ts,
		FiveTuple: model.FiveTuple{
			SrcIP: srcIP, DstIP: dstIP, Protocol: "ICMP",
		},
		Type:        "ICMP",
		PayloadSize: len(l3Payload),
		TTL:         ts.Add(7 * 24 * time.Hour),
		ICMPType:    l3Payload[0],
		ICMPCode:    l3Payload[1],
	}
	// Sequence number lives at bytes 6–7 for echo request/reply
	// (types 0/8 for ICMPv4, 128/129 for ICMPv6).
	if !isV6 && (l3Payload[0] == 0 || l3Payload[0] == 8) && len(l3Payload) >= 8 {
		s.ICMPSeq = binary.BigEndian.Uint16(l3Payload[6:8])
	} else if isV6 && (l3Payload[0] == 128 || l3Payload[0] == 129) && len(l3Payload) >= 8 {
		s.ICMPSeq = binary.BigEndian.Uint16(l3Payload[6:8])
	}
	return s, nil
}
