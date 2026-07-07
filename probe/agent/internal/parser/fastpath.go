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
		return nil, ErrParseErr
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
		// Avoid strings.TrimSuffix allocation: just check last byte.
		name := q.Name
		if len(name) > 0 && name[len(name)-1] == '.' {
			name = name[:len(name)-1]
		}
		s.Domain = name
		s.QueryType = dns.TypeToString[q.Qtype]
	}
	if nAns := len(msg.Answer); nAns > 0 {
		// Pre-size to avoid repeated append growth (most replies ≤ 4 RRs).
		cap := nAns
		if cap > 8 {
			cap = 8
		}
		ips := make([]string, 0, cap)
		for _, rr := range msg.Answer {
			var ip string
			if a, ok := rr.(*dns.A); ok {
				// fastIPv4 avoids net.IP.String() which allocs a 16-byte IP +
				// string. DNS A records are the #1 source of IP string allocs.
				ip = fastDNSIPv4(a.A)
			} else if aaaa, ok := rr.(*dns.AAAA); ok {
				ip = aaaa.AAAA.String()
			} else {
				continue
			}
			ips = append(ips, ip)
			if s.ResponseIP == "" {
				s.ResponseIP = ip
			}
		}
		s.ResponseIPs = ips
	}
	return s, nil
}

// fastDNSIPv4 formats a net.IP (that is known to be IPv4) using manual
// byte→decimal conversion identical to fastIPv4 in the pipeline package.
// Falls back to .String() for unexpected lengths.
func fastDNSIPv4(ip []byte) string {
	if len(ip) == 4 {
		return fmtIPv4(ip[0], ip[1], ip[2], ip[3])
	}
	if len(ip) == 16 {
		// IPv4-mapped in 16-byte representation
		return fmtIPv4(ip[12], ip[13], ip[14], ip[15])
	}
	return string(ip) // shouldn't happen
}

// fmtIPv4 formats a.b.c.d with a single string allocation.
func fmtIPv4(a, b, c, d byte) string {
	var buf [15]byte
	n := 0
	for i, v := range [4]byte{a, b, c, d} {
		switch {
		case v >= 100:
			buf[n] = '0' + v/100
			buf[n+1] = '0' + (v/10)%10
			buf[n+2] = '0' + v%10
			n += 3
		case v >= 10:
			buf[n] = '0' + v/10
			buf[n+1] = '0' + v%10
			n += 2
		default:
			buf[n] = '0' + v
			n++
		}
		if i < 3 {
			buf[n] = '.'
			n++
		}
	}
	return string(buf[:n])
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
//
// ZERO-ALLOC header parsing: this version scans the payload byte-by-byte
// without bufio.NewReader (4KB buffer alloc), bytes.NewReader, strings.Fields,
// strings.ToLower, or fmt.Sscanf. At 100K HTTP packets/sec the old version
// allocated ~420 MB/sec just in reader buffers; this version allocates only
// the final *model.Session + the strings stored into it (unavoidable copies
// since the payload references SHM memory that gets recycled).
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

	// ── Parse request/status line ──────────────────────────────────────
	lineEnd := findLineEnd(payload, 0)
	if lineEnd < 0 {
		return s, nil // partial packet
	}
	firstLine := payload[:lineEnd]
	// Split on first two spaces: "METHOD SP PATH SP VERSION" or "HTTP/x.y SP code SP reason"
	sp1 := indexByte(firstLine, ' ')
	if sp1 > 0 {
		sp2 := -1
		for i := sp1 + 1; i < len(firstLine); i++ {
			if firstLine[i] == ' ' {
				sp2 = i
				break
			}
		}
		if sp2 > 0 {
			tok0 := firstLine[:sp1]
			tok1 := firstLine[sp1+1 : sp2]
			if len(tok0) >= 5 && tok0[0] == 'H' && tok0[1] == 'T' && tok0[2] == 'T' && tok0[3] == 'P' && tok0[4] == '/' {
				s.StatusCode = parseUint(tok1)
			} else {
				s.Method = string(tok0)
				s.Path = string(tok1)
			}
		}
	}

	// ── Parse headers ──────────────────────────────────────────────────
	// Advance past CRLF (or LF) at end of first line.
	pos := lineEnd
	if pos < len(payload) && payload[pos] == '\r' {
		pos++
	}
	if pos < len(payload) && payload[pos] == '\n' {
		pos++
	}

	contentLength := 0
	for pos < len(payload) {
		// Empty line = end of headers.
		if payload[pos] == '\r' || payload[pos] == '\n' {
			if payload[pos] == '\r' {
				pos++
			}
			if pos < len(payload) && payload[pos] == '\n' {
				pos++
			}
			break
		}
		hdrEnd := findLineEnd(payload, pos)
		if hdrEnd < 0 {
			break // truncated
		}
		line := payload[pos:hdrEnd]
		// Advance past CRLF.
		pos = hdrEnd
		if pos < len(payload) && payload[pos] == '\r' {
			pos++
		}
		if pos < len(payload) && payload[pos] == '\n' {
			pos++
		}

		// Find colon for header name:value split.
		colon := indexByte(line, ':')
		if colon <= 0 {
			continue
		}
		name := line[:colon]
		val := trimSpaces(line[colon+1:])

		switch {
		case len(name) == 4 && eqFoldASCII4(name, 'h', 'o', 's', 't'):
			s.Host = string(val)
		case len(name) == 10 && eqFoldBytes(name, []byte("user-agent")):
			s.UserAgent = string(val)
		case len(name) == 12 && eqFoldBytes(name, []byte("content-type")):
			s.ContentType = string(val)
		case len(name) == 14 && eqFoldBytes(name, []byte("content-length")):
			contentLength = parseUint(val)
		}
	}

	// ── POST/PUT body ──────────────────────────────────────────────────
	if (s.Method == "POST" || s.Method == "PUT") && contentLength > 0 && pos < len(payload) {
		remaining := len(payload) - pos
		take := contentLength
		if take > remaining {
			take = remaining
		}
		if take > 10240 {
			take = 10240
		}
		body := payload[pos : pos+take]
		ctl := strings.ToLower(s.ContentType)
		isText := strings.Contains(ctl, "text/") ||
			strings.Contains(ctl, "json") ||
			strings.Contains(ctl, "xml") ||
			strings.Contains(ctl, "urlencoded") ||
			strings.Contains(ctl, "form-data")
		if isText || isPrintableBytes(body) {
			if strings.Contains(ctl, "urlencoded") {
				if decoded, err := decodeURLEncoded(string(body)); err == nil {
					s.PostData = decoded
				} else {
					s.PostData = string(body)
				}
			} else {
				s.PostData = string(body)
			}
		} else {
			s.PostData = fmt.Sprintf("[二进制数据, %d 字节]", contentLength)
		}
	}
	return s, nil
}

// ─── HTTP zero-alloc helpers ─────────────────────────────────────────────

// findLineEnd returns the index of the first '\r' or '\n' at or after start.
// Returns -1 if not found (payload truncated before end-of-line).
func findLineEnd(b []byte, start int) int {
	for i := start; i < len(b); i++ {
		if b[i] == '\r' || b[i] == '\n' {
			return i
		}
	}
	return -1
}

// indexByte finds first occurrence of c in b (like bytes.IndexByte but inlined
// for small slices on the hot path to avoid function-call overhead).
func indexByte(b []byte, c byte) int {
	for i, v := range b {
		if v == c {
			return i
		}
	}
	return -1
}

// trimSpaces trims leading/trailing ASCII whitespace from a byte slice without
// allocating a new string.
func trimSpaces(b []byte) []byte {
	for len(b) > 0 && (b[0] == ' ' || b[0] == '\t') {
		b = b[1:]
	}
	for len(b) > 0 && (b[len(b)-1] == ' ' || b[len(b)-1] == '\t') {
		b = b[:len(b)-1]
	}
	return b
}

// eqFoldASCII4 checks case-insensitive equality of a 4-byte header name
// against four lowercase expected characters. Zero-alloc, branchless on x86.
func eqFoldASCII4(b []byte, c0, c1, c2, c3 byte) bool {
	return (b[0]|0x20) == c0 && (b[1]|0x20) == c1 && (b[2]|0x20) == c2 && (b[3]|0x20) == c3
}

// eqFoldBytes checks case-insensitive equality of b against a lowercase
// reference. len(b) must equal len(lower). Zero allocations.
func eqFoldBytes(b, lower []byte) bool {
	if len(b) != len(lower) {
		return false
	}
	for i := range b {
		if (b[i] | 0x20) != lower[i] {
			return false
		}
	}
	return true
}

// parseUint parses a non-negative decimal integer from a byte slice without
// fmt.Sscanf or strconv.Atoi (both allocate). Returns 0 on invalid input.
func parseUint(b []byte) int {
	n := 0
	for _, c := range b {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
		if n > 1<<30 { // overflow guard
			return 0
		}
	}
	return n
}

// isPrintableBytes is a byte-slice variant of isPrintableText that avoids
// the string conversion for the common case where we just need to check
// before deciding to copy into Session.PostData.
func isPrintableBytes(b []byte) bool {
	for _, c := range b {
		if c < 0x20 && c != '\t' && c != '\n' && c != '\r' {
			return false
		}
	}
	return true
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
